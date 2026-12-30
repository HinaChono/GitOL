<div align="center">
  <img src="assets/logo.svg" alt="Aurora Notes" width="220" />
  <h1>Aurora Notes</h1>
  <p><strong>Offline-first Markdown notes, synced through Git.</strong></p>
  <p>
    <code>Go 1.24+</code> · <code>React 19</code> · <code>MIT</code>
  </p>
</div>

Aurora Notes keeps every note as a plain Markdown file inside a Git repository. Edit offline, queue changes while disconnected, and let the sync engine turn them into small, readable commits.

## Why Aurora

- **Files first.** Notes are `.md` files on disk — grep them, back them up, or open them in any editor.
- **Boring sync.** One commit per batch of edits. No proprietary database, no lock-in.
- **Works offline.** The queue records mutations locally and replays them when the network returns.

## Quick start

```bash
git clone https://example.invalid/acme/aurora-notes.git
cd aurora-notes
go run ./cmd/aurora -vault ./vault
```

Then open the editor:

```bash
cd web
npm install
npm run dev
```

## How sync works

| Phase | What happens | Conflict policy |
| :--- | :--- | :--- |
| Pull | Fetches `origin/main` and fast-forwards local notes | Fast-forward only |
| Apply | Replays queued offline mutations | Last writer wins |
| Push | Batches edits into a single commit | Retries once on reject |

```go
engine := &sync.Engine{Remote: "origin", Debounce: 2 * time.Second}
if updated, err := engine.Pull(ctx); err == nil {
    log.Printf("pulled %d notes", updated)
}
```

## Roadmap

- [x] Markdown vault and CLI entrypoint
- [x] Incremental sync engine
- [x] Notes list and editor UI
- [ ] Full-text search across the vault
- [ ] Mobile share sheet

## Documentation

- [Getting started](docs/getting-started.md)
- [Sync model](docs/getting-started.md#sync-model)
- [License](LICENSE)

---

<sub>Demo repository seeded for the GitOL end-to-end test suite. Every push above is a real Git push.</sub>
