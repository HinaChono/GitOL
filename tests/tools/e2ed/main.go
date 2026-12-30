// Command e2ed is a development-only end-to-end demo harness for GitOL. It boots
// an in-process GitOL server backed by an in-memory WebDAV server, seeds demo
// repositories with real git pushes, and writes connection info for Playwright.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/HinaChono/GitOL/internal/config"
	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/storage/webdav"
	"github.com/HinaChono/GitOL/internal/core/storage/webdav/webdavtest"
	"github.com/HinaChono/GitOL/internal/instance"
	"github.com/HinaChono/GitOL/internal/server"
	"github.com/HinaChono/GitOL/internal/server/auth"
)

type reposInfo struct {
	Main  string `json:"main"`
	Small string `json:"small"`
	Empty string `json:"empty"`
}

type info struct {
	BaseURL          string    `json:"base_url"`
	Owner            string    `json:"owner"`
	StorageID        string    `json:"storage_id"`
	AdminPassword    string    `json:"admin_password"`
	PAT              string    `json:"pat"`
	NewStorageURL    string    `json:"new_storage_url"`
	NewStorageUser   string    `json:"new_storage_user"`
	NewStoragePass   string    `json:"new_storage_password"`
	AttachStorageURL string    `json:"attach_storage_url"`
	Repos            reposInfo `json:"repos"`
	PID              int       `json:"pid"`
	DataDir          string    `json:"data_dir"`
	SeededAt         string    `json:"seeded_at"`
}

const (
	owner     = "acme"
	storageID = "dav-demo"
)

func main() {
	infoPath := flag.String("info", "", "path to write harness info JSON")
	dataParent := flag.String("data-parent", "", "directory under which to create the GitOL data dir")
	flag.Parse()
	if *infoPath == "" {
		fmt.Fprintln(os.Stderr, "e2ed: -info is required")
		os.Exit(2)
	}
	password := os.Getenv("GITOL_E2E_PASSWORD")
	if len(password) < 12 {
		fmt.Fprintln(os.Stderr, "e2ed: GITOL_E2E_PASSWORD must be set (>= 12 chars)")
		os.Exit(2)
	}
	if err := run(*infoPath, *dataParent, password); err != nil {
		fmt.Fprintln(os.Stderr, "e2ed:", err)
		os.Exit(1)
	}
}

func run(infoPath, dataParent, password string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	baseDir, err := os.MkdirTemp(dataParent, "gitol-e2e-")
	if err != nil {
		return fmt.Errorf("mkdir temp: %w", err)
	}
	// Keep the directory for the lifetime of the harness so screenshots/tests can
	// inspect it; it lives under the OS temp dir and is removed by global teardown.
	configPath := filepath.Join(baseDir, "gitol.toml")
	dataDir := filepath.Join(baseDir, "data")

	// Primary storage: full-featured WebDAV (conditional PUT + server LOCK).
	mainDav := webdavtest.NewServer(webdavtest.Options{BasePath: "/dav", ConditionalPut: true, ServerLock: true})
	defer mainDav.Close()
	// Secondary empty folder used by E2E tests that exercise the "add storage" UI.
	newDav := webdavtest.NewServer(webdavtest.Options{BasePath: "/dav", ConditionalPut: true, ServerLock: true, AuthUser: "davuser", AuthPass: password})
	defer newDav.Close()
	// Pre-initialized but unconnected folder used to exercise "attach existing" UI.
	attachDav := webdavtest.NewServer(webdavtest.Options{BasePath: "/dav", ConditionalPut: true, ServerLock: true})
	defer attachDav.Close()
	attachBackend, err := webdav.New(webdav.Config{URL: attachDav.URL})
	if err != nil {
		return fmt.Errorf("attach webdav backend: %w", err)
	}
	if _, err := server.InitManifest(ctx, attachBackend, storage.ModeCAS, time.Now()); err != nil {
		return fmt.Errorf("init attach manifest: %w", err)
	}

	rawBackend, err := webdav.New(webdav.Config{URL: mainDav.URL})
	if err != nil {
		return fmt.Errorf("webdav backend: %w", err)
	}
	if _, err := server.InitManifest(ctx, rawBackend, storage.ModeCAS, time.Now()); err != nil {
		return fmt.Errorf("init manifest: %w", err)
	}
	// Seed one incomplete repository residue (objects without state.json) so the
	// dashboard cleanup flow and its typed confirmation are covered by E2E.
	if _, err := rawBackend.Put(ctx, "repos/leftover/junk.txt", strings.NewReader("orphaned residue"), int64(len("orphaned residue")), nil); err != nil {
		return fmt.Errorf("seed residue: %w", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	addr := ln.Addr().String()
	baseURL := "http://" + addr

	cfg := config.Default()
	cfg.Server.Bind = addr
	cfg.Server.PublicURL = baseURL
	cfg.Server.DataDir = dataDir
	cfg.Server.DefaultOwner = owner
	cfg.Server.TLSEnabled = false
	cfg.Storages = []config.StorageConfig{{
		ID: storageID, Type: "webdav", Description: "Home NAS (demo)", URL: mainDav.URL, Coordination: "auto",
	}}
	if err := config.SaveNew(configPath, cfg); err != nil {
		_ = ln.Close()
		return fmt.Errorf("save config: %w", err)
	}
	loaded, err := config.Load(configPath)
	if err != nil {
		_ = ln.Close()
		return fmt.Errorf("load config: %w", err)
	}
	paths := instance.NewPaths(loaded.DataDirPath(configPath))
	if err := instance.EnsureDirs(paths); err != nil {
		_ = ln.Close()
		return fmt.Errorf("ensure data dirs: %w", err)
	}
	store, err := auth.InitStore(paths.AuthFile, password, time.Now)
	if err != nil {
		_ = ln.Close()
		return fmt.Errorf("init auth: %w", err)
	}
	_, pat, err := store.CreateToken("e2e-fixture", []auth.Scope{auth.ScopeRead, auth.ScopeWrite})
	if err != nil {
		_ = ln.Close()
		return fmt.Errorf("create token: %w", err)
	}

	app, err := server.New(server.Options{
		ConfigPath:  configPath,
		Config:      loaded,
		ConfigStore: &config.Store{Path: configPath},
		Logger:      logger,
		Version:     "0.0.1-e2e",
	})
	if err != nil {
		_ = ln.Close()
		return fmt.Errorf("server.New: %w", err)
	}
	defer func() { _ = app.Close() }()

	repos := reposInfo{Main: "aurora-notes", Small: "dotfiles", Empty: "scratch"}
	descriptions := map[string]string{
		repos.Main:  "Offline-first notes with Git-backed sync — reference project for the GitOL demo.",
		repos.Small: "My portable shell, editor and git configuration.",
		repos.Empty: "Scratchpad for experiments. Nothing pushed here yet.",
	}
	for _, name := range []string{repos.Main, repos.Small, repos.Empty} {
		if _, err := app.RepoManager().CreateRepoForSeed(ctx, owner, name, descriptions[name], "main", formatSHA1, []string{storageID}); err != nil {
			_ = ln.Close()
			return fmt.Errorf("create repo %s: %w", name, err)
		}
	}

	httpSrv := &http.Server{Handler: app.Handler(), ReadHeaderTimeout: 15 * time.Second}
	serveErr := make(chan error, 1)
	go func() { serveErr <- httpSrv.Serve(ln) }()
	defer func() {
		shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shCtx)
	}()

	seedCtx, cancelSeed := context.WithTimeout(ctx, 90*time.Second)
	defer cancelSeed()
	seedRoot, err := os.MkdirTemp("", "gitol-e2e-seed-")
	if err != nil {
		return fmt.Errorf("mkdir seed: %w", err)
	}
	seeder := &gitSeeder{ctx: seedCtx, root: seedRoot, baseURL: baseURL, owner: owner, token: pat}
	if err := seeder.seedMain(repos.Main); err != nil {
		return fmt.Errorf("seed %s: %w", repos.Main, err)
	}
	if err := seeder.seedSmall(repos.Small); err != nil {
		return fmt.Errorf("seed %s: %w", repos.Small, err)
	}
	for _, name := range []string{repos.Main, repos.Small, repos.Empty} {
		meta, rerr := app.RepoManager().Resolve(seedCtx, owner, name)
		if rerr != nil {
			return fmt.Errorf("resolve seeded %s: %w", name, rerr)
		}
		if werr := app.RepoManager().WaitForRepoIdle(seedCtx, meta.RepoID); werr != nil {
			return fmt.Errorf("wait seeded %s synced: %w", name, werr)
		}
	}
	_ = os.RemoveAll(seedRoot)

	inf := info{
		BaseURL: baseURL, Owner: owner, StorageID: storageID,
		AdminPassword: password, PAT: pat,
		NewStorageURL: newDav.URL, NewStorageUser: "davuser", NewStoragePass: password,
		AttachStorageURL: attachDav.URL,
		Repos:            repos, PID: os.Getpid(), DataDir: dataDir, SeededAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := writeInfo(infoPath, inf); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "e2ed: ready %s (owner %s, main repo %s)\n", baseURL, owner, repos.Main)

	select {
	case <-ctx.Done():
		return nil
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}

const formatSHA1 = "sha1"

func writeInfo(path string, inf info) error {
	data, err := json.MarshalIndent(inf, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

type commitSpec struct {
	Message string
	Date    string
	Files   map[string]string
}

type gitSeeder struct {
	ctx     context.Context
	root    string
	baseURL string
	owner   string
	token   string
}

func (s *gitSeeder) run(dir string, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(s.ctx, "git", append([]string{"-c", "credential.helper="}, args...)...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("git %s: %w\n%s", strings.Join(args, " "), err, string(out))
	}
	return string(out), nil
}

func (s *gitSeeder) baseEnv(name, email string) ([]string, error) {
	cfgFile := filepath.Join(s.root, "empty.gitconfig")
	if err := os.WriteFile(cfgFile, []byte("[init]\n\tdefaultBranch = main\n[core]\n\tautocrlf = false\n"), 0o600); err != nil {
		return nil, err
	}
	env := []string{}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GIT_") || strings.HasPrefix(kv, "HOME=") || strings.HasPrefix(kv, "XDG_CONFIG_HOME=") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"HOME="+s.root,
		"GIT_CONFIG_GLOBAL="+cfgFile,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME="+name, "GIT_AUTHOR_EMAIL="+email,
		"GIT_COMMITTER_NAME="+name, "GIT_COMMITTER_EMAIL="+email,
	)
	return env, nil
}

func (s *gitSeeder) cloneURL(repo string) string {
	host := strings.TrimPrefix(s.baseURL, "http://")
	return fmt.Sprintf("http://%s:%s@%s/%s/%s.git", s.owner, s.token, host, s.owner, repo)
}

func writeFiles(dir string, files map[string]string) error {
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func (s *gitSeeder) commit(dir string, baseEnv []string, spec commitSpec) error {
	if err := writeFiles(dir, spec.Files); err != nil {
		return err
	}
	env := append(append([]string{}, baseEnv...), "GIT_AUTHOR_DATE="+spec.Date, "GIT_COMMITTER_DATE="+spec.Date)
	if _, err := s.run(dir, env, "add", "-A"); err != nil {
		return err
	}
	_, err := s.run(dir, env, "commit", "-q", "-m", spec.Message)
	return err
}

func (s *gitSeeder) seedMain(repo string) error {
	dir := filepath.Join(s.root, repo)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	env, err := s.baseEnv("Mina Zhou", "mina@aurora.dev")
	if err != nil {
		return err
	}
	if _, err := s.run(dir, env, "init", "-q", "-b", "main"); err != nil {
		return err
	}
	commits := []commitSpec{
		{
			Message: "chore: bootstrap aurora-notes workspace", Date: "2026-12-18T09:12:00Z",
			Files: map[string]string{
				".gitignore":              "node_modules/\ndist/\n*.local\n.DS_Store\n",
				"LICENSE":                 "MIT License\n\nCopyright (c) 2026 Aurora Notes contributors\n\nPermission is hereby granted, free of charge, to any person obtaining a copy\nof this software and associated documentation files (the \"Software\"), to deal\nin the Software without restriction, including without limitation the rights\nto use, copy, modify, merge, publish, distribute, sublicense, and/or sell\ncopies of the Software, and to permit persons to whom the Software is\nfurnished to do so, subject to the following conditions:\n\nThe above copyright notice and this permission notice shall be included in all\ncopies or substantial portions of the Software.\n",
				"cmd/aurora/main.go":      "package main\n\nimport (\n\t\"flag\"\n\t\"fmt\"\n\t\"os\"\n\n\t\"aurora/internal/notes\"\n)\n\nfunc main() {\n\tvault := flag.String(\"vault\", \"./vault\", \"path to the notes vault\")\n\tflag.Parse()\n\n\tstore, err := notes.Open(*vault)\n\tif err != nil {\n\t\tfmt.Fprintln(os.Stderr, \"open vault:\", err)\n\t\tos.Exit(1)\n\t}\n\tdefer store.Close()\n\n\tfmt.Printf(\"aurora-notes ready: %d notes in %s\\n\", store.Count(), *vault)\n}\n",
				"internal/notes/store.go": "package notes\n\nimport (\n\t\"os\"\n\t\"path/filepath\"\n\t\"strings\"\n)\n\n// Store is a tiny markdown vault backed by a directory.\ntype Store struct {\n\troot string\n}\n\nfunc Open(root string) (*Store, error) {\n\tif err := os.MkdirAll(root, 0o755); err != nil {\n\t\treturn nil, err\n\t}\n\treturn &Store{root: root}, nil\n}\n\nfunc (s *Store) Close() error { return nil }\n\n// Count returns the number of markdown files in the vault.\nfunc (s *Store) Count() int {\n\tentries, err := os.ReadDir(s.root)\n\tif err != nil {\n\t\treturn 0\n\t}\n\tn := 0\n\tfor _, e := range entries {\n\t\tif !e.IsDir() && strings.HasSuffix(filepath.Ext(e.Name()), \".md\") {\n\t\t\tn++\n\t\t}\n\t}\n\treturn n\n}\n",
				"README.md":               "# Aurora Notes\n\nA small offline-first notes app. This repository is the reference demo project hosted on GitOL.\n\n## Status\n\nEarly bootstrap. Push your notes, keep them in Git.\n",
			},
		},
		{
			Message: "feat(sync): add incremental sync engine", Date: "2026-12-20T14:40:00Z",
			Files: map[string]string{
				"internal/sync/engine.go":      "package sync\n\nimport (\n\t\"context\"\n\t\"errors\"\n\t\"time\"\n)\n\n// Engine reconciles local notes with a Git remote using small, incremental commits.\ntype Engine struct {\n\tRemote   string\n\tDebounce time.Duration\n}\n\nvar ErrNoChanges = errors.New(\"sync: nothing to commit\")\n\n// Pull fetches remote changes and returns the number of updated notes.\nfunc (e *Engine) Pull(ctx context.Context) (int, error) {\n\tselect {\n\tcase <-ctx.Done():\n\t\treturn 0, ctx.Err()\n\tdefault:\n\t}\n\tif e.Remote == \"\" {\n\t\treturn 0, errors.New(\"sync: remote is not configured\")\n\t}\n\treturn 0, nil\n}\n\n// Push batches pending edits into a single commit.\nfunc (e *Engine) Push(ctx context.Context, pending int) error {\n\tif pending == 0 {\n\t\treturn ErrNoChanges\n\t}\n\tif e.Debounce == 0 {\n\t\te.Debounce = 2 * time.Second\n\t}\n\t<-ctx.Done()\n\treturn ctx.Err()\n}\n",
				"internal/sync/engine_test.go": "package sync\n\nimport (\n\t\"context\"\n\t\"errors\"\n\t\"testing\"\n)\n\nfunc TestPushWithoutPendingIsNoop(t *testing.T) {\n\te := &Engine{}\n\tif err := e.Push(context.Background(), 0); !errors.Is(err, ErrNoChanges) {\n\t\tt.Fatalf(\"got %v, want ErrNoChanges\", err)\n\t}\n}\n",
				"README.md":                    "# Aurora Notes\n\nA small offline-first notes app. This repository is the reference demo project hosted on GitOL.\n\n## Sync\n\nNotes are stored as plain Markdown. The sync engine batches local edits into incremental Git commits and pulls remote changes before every push.\n",
				"cmd/aurora/main.go":           "package main\n\nimport (\n\t\"context\"\n\t\"flag\"\n\t\"fmt\"\n\t\"os\"\n\n\t\"aurora/internal/notes\"\n\t\"aurora/internal/sync\"\n)\n\nfunc main() {\n\tvault := flag.String(\"vault\", \"./vault\", \"path to the notes vault\")\n\tremote := flag.String(\"remote\", \"origin\", \"git remote used for sync\")\n\tflag.Parse()\n\n\tstore, err := notes.Open(*vault)\n\tif err != nil {\n\t\tfmt.Fprintln(os.Stderr, \"open vault:\", err)\n\t\tos.Exit(1)\n\t}\n\tdefer store.Close()\n\n\tengine := &sync.Engine{Remote: *remote}\n\tif updated, err := engine.Pull(context.Background()); err == nil {\n\t\tfmt.Printf(\"pulled %d notes\\n\", updated)\n\t}\n\tfmt.Printf(\"aurora-notes ready: %d notes in %s\\n\", store.Count(), *vault)\n}\n",
			},
		},
		{
			Message: "feat(ui): add notes list and markdown editor", Date: "2026-12-22T11:05:00Z",
			Files: map[string]string{
				"web/package.json":        "{\n  \"name\": \"aurora-web\",\n  \"private\": true,\n  \"version\": \"0.0.1\",\n  \"type\": \"module\",\n  \"scripts\": {\n    \"dev\": \"vite\",\n    \"build\": \"vite build\"\n  }\n}\n",
				"web/src/app.tsx":         "import { useState } from 'react'\n\ninterface Note {\n  id: string\n  title: string\n  body: string\n}\n\nconst seed: Note[] = [\n  { id: 'welcome', title: 'Welcome', body: '# Welcome\\n\\nAurora keeps every note as a Markdown file.' },\n]\n\nexport function App() {\n  const [notes, setNotes] = useState<Note[]>(seed)\n  const [active, setActive] = useState(seed[0].id)\n  const current = notes.find((n) => n.id === active) ?? notes[0]\n\n  return (\n    <main className=\"layout\">\n      <aside>\n        {notes.map((n) => (\n          <button key={n.id} onClick={() => setActive(n.id)} data-active={n.id === active}>\n            {n.title}\n          </button>\n        ))}\n      </aside>\n      <article>\n        <textarea\n          value={current.body}\n          onChange={(e) =>\n            setNotes((all) => all.map((n) => (n.id === current.id ? { ...n, body: e.target.value } : n)))\n          }\n        />\n      </article>\n    </main>\n  )\n}\n",
				"docs/getting-started.md": "# Getting started\n\n1. Install Go 1.24 or newer.\n2. Build the CLI: `go build ./cmd/aurora`.\n3. Run `aurora -vault ./notes` and start writing.\n\n> Every save is plain Markdown on disk, so you can inspect history with `git log`.\n",
				"README.md":               "# Aurora Notes\n\nA small offline-first notes app. This repository is the reference demo project hosted on GitOL.\n\n## Sync\n\nNotes are stored as plain Markdown. The sync engine batches local edits into incremental Git commits and pulls remote changes before every push.\n\n## Editor\n\nThe web editor keeps an in-memory draft per note and renders Markdown previews as you type.\n",
			},
		},
		{
			Message: "docs: polish README for the v0.0.1 release", Date: "2026-12-24T17:30:00Z",
			Files: map[string]string{
				"README.md":                auroraReadme,
				"assets/logo.svg":          "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 220 56\" width=\"220\" height=\"56\">\n  <rect width=\"220\" height=\"56\" rx=\"14\" fill=\"#10231c\"/>\n  <circle cx=\"30\" cy=\"28\" r=\"10\" fill=\"none\" stroke=\"#57b89a\" stroke-width=\"4\"/>\n  <path d=\"M30 38v6c0 5-8 4-8 9\" fill=\"none\" stroke=\"#e4b04a\" stroke-width=\"4\" stroke-linecap=\"round\"/>\n  <text x=\"54\" y=\"34\" fill=\"#eef5ef\" font-family=\"Space Grotesk, Manrope, sans-serif\" font-size=\"20\" font-weight=\"700\">Aurora Notes</text>\n</svg>\n",
				"docs/getting-started.md":  "# Getting started\n\n1. Install Go 1.24 or newer and Node 22 for the web editor.\n2. Build the CLI: `go build ./cmd/aurora`.\n3. Start the editor: `cd web && npm install && npm run dev`.\n4. Run `aurora -vault ./notes` and start writing.\n\n> Every save is plain Markdown on disk, so you can inspect history with `git log`.\n\n## Sync model\n\n| Phase | What happens |\n| --- | --- |\n| Pull | Fetch `origin/main` and fast-forward local notes |\n| Merge | Last-writer-wins per note, conflicts saved as `.conflict.md` |\n| Push | Batch edits into one commit and push to `origin` |\n",
				".github/workflows/ci.yml": "name: CI\n\non: [push, pull_request]\n\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v4\n      - uses: actions/setup-go@v5\n        with:\n          go-version: \"1.24\"\n      - run: go test ./...\n        working-directory: internal/sync\n",
			},
		},
	}
	for _, c := range commits {
		if err := s.commit(dir, env, c); err != nil {
			return err
		}
	}
	mainSHA, err := s.run(dir, env, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	mainSHA = strings.TrimSpace(mainSHA)
	if _, err := s.run(dir, env, "remote", "add", "origin", s.cloneURL(repo)); err != nil {
		return err
	}
	if _, err := s.run(dir, env, "push", "-q", "-u", "origin", "main"); err != nil {
		return err
	}

	// Annotated release tag on the README polish commit.
	tagEnv := append(append([]string{}, env...), "GIT_COMMITTER_DATE=2026-12-24T18:00:00Z")
	if _, err := s.run(dir, tagEnv, "tag", "-a", "v0.0.1", "-m", "v0.0.1 — first public release", mainSHA); err != nil {
		return err
	}
	if _, err := s.run(dir, env, "push", "-q", "origin", "v0.0.1"); err != nil {
		return err
	}

	// Feature branch with one extra commit (not merged).
	if _, err := s.run(dir, env, "checkout", "-q", "-b", "feature/sync-engine"); err != nil {
		return err
	}
	if err := s.commit(dir, env, commitSpec{
		Message: "feat(sync): queue offline mutations while disconnected", Date: "2026-12-26T10:20:00Z",
		Files: map[string]string{
			"internal/sync/queue.go":      "package sync\n\n// Mutation describes a single pending edit waiting to be pushed.\ntype Mutation struct {\n\tNoteID string\n\tBody   string\n\tQueued bool\n}\n\n// Queue keeps edits made while the remote is unreachable.\ntype Queue struct {\n\titems []Mutation\n}\n\nfunc (q *Queue) Enqueue(m Mutation) {\n\tm.Queued = true\n\tq.items = append(q.items, m)\n}\n\nfunc (q *Queue) Len() int { return len(q.items) }\n",
			"internal/sync/queue_test.go": "package sync\n\nimport \"testing\"\n\nfunc TestQueueEnqueue(t *testing.T) {\n\tvar q Queue\n\tq.Enqueue(Mutation{NoteID: \"welcome\", Body: \"offline edit\"})\n\tif q.Len() != 1 {\n\t\tt.Fatalf(\"len = %d, want 1\", q.Len())\n\t}\n}\n",
		},
	}); err != nil {
		return err
	}
	if _, err := s.run(dir, env, "push", "-q", "-u", "origin", "feature/sync-engine"); err != nil {
		return err
	}
	return nil
}

func (s *gitSeeder) seedSmall(repo string) error {
	dir := filepath.Join(s.root, repo)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	env, err := s.baseEnv("Kai Ito", "kai@dotfiles.local")
	if err != nil {
		return err
	}
	if _, err := s.run(dir, env, "init", "-q", "-b", "main"); err != nil {
		return err
	}
	if err := s.commit(dir, env, commitSpec{
		Message: "chore: import portable dotfiles", Date: "2026-12-15T08:00:00Z",
		Files: map[string]string{
			"README.md":  "# dotfiles\n\nPortable shell, editor and git configuration.\n\n```bash\ngit clone https://example.invalid/acme/dotfiles.git ~/.dotfiles\n~/.dotfiles/install.sh\n```\n",
			"install.sh": "#!/usr/bin/env bash\nset -euo pipefail\nln -sf \"$PWD/bashrc\" \"$HOME/.bashrc\"\nln -sf \"$PWD/gitconfig\" \"$HOME/.gitconfig\"\necho \"dotfiles linked\"\n",
			"bashrc":     "export EDITOR=nvim\nexport PAGER=less\nalias gs='git status -sb'\nalias gl='git log --oneline --graph --decorate -20'\n",
			"gitconfig":  "[init]\n\tdefaultBranch = main\n[pull]\n\trebase = true\n[push]\n\tautoSetupRemote = true\n",
		},
	}); err != nil {
		return err
	}
	if _, err := s.run(dir, env, "remote", "add", "origin", s.cloneURL(repo)); err != nil {
		return err
	}
	_, err = s.run(dir, env, "push", "-q", "-u", "origin", "main")
	return err
}
