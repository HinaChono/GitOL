// Package gitx wraps the system git binary via subprocesses. It never
// implements Git protocol or object packing itself.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

var versionRe = regexp.MustCompile(`git version (\d+)\.(\d+)(?:\.(\d+))?`)

// Error describes a failed git subprocess invocation.
type Error struct {
	Args   []string
	Dir    string
	Stderr string
	Err    error
	Code   int
}

func (e *Error) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if len(msg) > 2000 {
		msg = msg[:2000] + "...(truncated)"
	}
	if msg == "" {
		return fmt.Sprintf("git %s failed: %v", strings.Join(e.Args, " "), e.Err)
	}
	return fmt.Sprintf("git %s failed: %v: %s", strings.Join(e.Args, " "), e.Err, msg)
}

func (e *Error) Unwrap() error { return e.Err }

// Runner executes git with a sanitized environment and a specific home/tmp dir.
type Runner struct {
	Binary  string
	HomeDir string
	TmpDir  string
	Version string
	baseEnv []string
}

// NewRunner locates git, checks the version, and prepares the sanitized env.
func NewRunner(binary, minVersion, homeDir, tmpDir string) (*Runner, error) {
	if binary == "" {
		binary = "git"
	}
	resolved, err := exec.LookPath(binary)
	if err != nil {
		return nil, fmt.Errorf("git binary %q not found in PATH: %w", binary, err)
	}
	if homeDir == "" {
		homeDir = filepath.Join(tmpDir, "git-home")
	}
	if tmpDir == "" {
		tmpDir = os.TempDir()
	}
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		return nil, fmt.Errorf("create git home: %w", err)
	}
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return nil, fmt.Errorf("create git tmp: %w", err)
	}
	emptyConfig := filepath.Join(homeDir, "gitconfig")
	if _, err := os.Stat(emptyConfig); err != nil {
		if err := os.WriteFile(emptyConfig, nil, 0o600); err != nil {
			return nil, err
		}
	}
	r := &Runner{Binary: resolved, HomeDir: homeDir, TmpDir: tmpDir}
	r.baseEnv = r.buildEnv(emptyConfig, nil)
	// Probe version with the sanitized env.
	cmd := exec.Command(resolved, "--version")
	cmd.Env = r.baseEnv
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("run git --version: %w: %s", err, strings.TrimSpace(string(out)))
	}
	m := versionRe.FindStringSubmatch(string(out))
	if m == nil {
		return nil, fmt.Errorf("unrecognized git version output: %q", strings.TrimSpace(string(out)))
	}
	r.Version = strings.TrimPrefix(strings.TrimSpace(strings.Split(string(out), "\n")[0]), "git version ")
	cur := []int{atoi(m[1]), atoi(m[2]), atoi(m[3])}
	if minVersion != "" {
		want, err := parseVersion(minVersion)
		if err != nil {
			return nil, fmt.Errorf("invalid min git version %q: %w", minVersion, err)
		}
		if compareVersion(cur, want) < 0 {
			return nil, fmt.Errorf("git %s is too old: GitOL requires git >= %s", r.Version, minVersion)
		}
	}
	return r, nil
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

func parseVersion(v string) ([]int, error) {
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".")
	if len(parts) < 2 || len(parts) > 3 {
		return nil, errors.New("expected MAJOR.MINOR[.PATCH]")
	}
	out := make([]int, 3)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, err
		}
		out[i] = n
	}
	return out, nil
}

func compareVersion(a, b []int) int {
	for i := 0; i < 3; i++ {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	return 0
}

func (r *Runner) buildEnv(emptyConfig string, extra []string) []string {
	var env []string
	keep := map[string]bool{
		"PATH": true, "SystemRoot": true, "SYSTEMROOT": true, "windir": true,
		"COMSPEC": true, "ComSpec": true, "PATHEXT": true, "Path": true,
	}
	for _, kv := range os.Environ() {
		k := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			k = kv[:i]
		}
		if keep[k] {
			env = append(env, kv)
		}
	}
	if runtime.GOOS == "windows" {
		env = append(env, "TEMP="+r.TmpDir, "TMP="+r.TmpDir)
	} else {
		env = append(env, "TMPDIR="+r.TmpDir)
	}
	env = append(env,
		"HOME="+r.HomeDir,
		"XDG_CONFIG_HOME="+filepath.Join(r.HomeDir, ".config"),
		"LC_ALL=C",
		"LANG=C",
		"TZ=UTC",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+emptyConfig,
		"GIT_ATTR_NOSYSTEM=1",
		"GIT_ASKPASS=",
		"GIT_PAGER=cat",
		"PAGER=cat",
	)
	return append(env, extra...)
}

// Env returns the sanitized environment with extra KEY=VALUE entries appended.
func (r *Runner) Env(extra ...string) []string {
	out := make([]string, 0, len(r.baseEnv)+len(extra))
	out = append(out, r.baseEnv...)
	out = append(out, extra...)
	return out
}

// Command builds an exec.Cmd configured with dir, sanitized env and extra env.
func (r *Runner) Command(ctx context.Context, dir string, extraEnv []string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, r.Binary, args...)
	cmd.Dir = dir
	cmd.Env = r.Env(extraEnv...)
	return cmd
}

type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (l *limitedBuffer) String() string { return l.buf.String() }

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.max <= 0 {
		return len(p), nil
	}
	remain := l.max - l.buf.Len()
	if remain > 0 {
		if len(p) > remain {
			l.buf.Write(p[:remain])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}

// Run executes git in dir and returns captured stdout/stderr (stderr capped at 64KiB).
func (r *Runner) Run(ctx context.Context, dir string, args ...string) (stdout []byte, stderr []byte, err error) {
	cmd := r.Command(ctx, dir, nil, args...)
	var out bytes.Buffer
	errBuf := &limitedBuffer{max: 64 * 1024}
	cmd.Stdout = &out
	cmd.Stderr = errBuf
	if runErr := cmd.Run(); runErr != nil {
		ge := &Error{Args: append([]string(nil), args...), Dir: dir, Stderr: errBuf.buf.String(), Err: runErr}
		var ee *exec.ExitError
		if errors.As(runErr, &ee) {
			ge.Code = ee.ExitCode()
		}
		return out.Bytes(), errBuf.buf.Bytes(), ge
	}
	return out.Bytes(), errBuf.buf.Bytes(), nil
}

// RunInput executes git with explicit stdin/stdout/stderr writers.
func (r *Runner) RunInput(ctx context.Context, dir string, extraEnv []string, stdin io.Reader, stdout, stderr io.Writer, args ...string) error {
	cmd := r.Command(ctx, dir, extraEnv, args...)
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	var errBuf bytes.Buffer
	if stderr != nil {
		cmd.Stderr = io.MultiWriter(stderr, &limitedBuffer{max: 64 * 1024, buf: errBuf})
	} else {
		cmd.Stderr = &limitedBuffer{max: 64 * 1024, buf: errBuf}
	}
	if err := cmd.Run(); err != nil {
		ge := &Error{Args: append([]string(nil), args...), Dir: dir, Stderr: errBuf.String(), Err: err}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			ge.Code = ee.ExitCode()
		}
		return ge
	}
	return nil
}

// RunInputCapture runs git with stdin and captures stdout (stderr limited), useful for plumbing.
func (r *Runner) RunInputCapture(ctx context.Context, dir string, stdin io.Reader, args ...string) ([]byte, []byte, error) {
	cmd := r.Command(ctx, dir, nil, args...)
	var out bytes.Buffer
	errBuf := &limitedBuffer{max: 64 * 1024}
	cmd.Stdin = stdin
	cmd.Stdout = &out
	cmd.Stderr = errBuf
	if err := cmd.Run(); err != nil {
		ge := &Error{Args: append([]string(nil), args...), Dir: dir, Stderr: errBuf.String(), Err: err}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			ge.Code = ee.ExitCode()
		}
		return out.Bytes(), errBuf.buf.Bytes(), ge
	}
	return out.Bytes(), errBuf.buf.Bytes(), nil
}
