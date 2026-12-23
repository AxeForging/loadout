# CLAUDE.md — loadout

AI assistant instructions for working with the loadout codebase.

## Project Overview

loadout is a Go CLI tool ("dotfiles manager + package manager for AI-agent configs"). It keeps skills, instructions, slash commands, hooks and settings in one canonical, git-friendly store and installs them into each coding agent's native home (claude-code today; codex, gemini-cli, antigravity, cursor planned) through pluggable adapters, with drift detection and a hard confirmation gate before any write.

**Repository:** https://github.com/AxeForging/loadout
**Organization:** https://github.com/AxeForging

---

## Safety Invariants (NON-NEGOTIABLE)

1. **The engine is the ONLY package that writes into agent homes.** Adapters are pure translators (artifact in → target files out); CLI/TUI/web orchestrate.
2. **Nothing is written without confirmation.** `engine.Apply` requires a confirm callback returning true; nil or false writes nothing. The integration suite has a permanent invariant test for this — never weaken it.
3. **User content is never touched.** Instructions go into sentinel-marked managed blocks (`<!-- loadout:begin <id> -->`); settings and hooks deep-merge into JSON, never replace files, and a value in there that is not the one loadout last installed is the user's (`internal/engine/keys.go`). Content outside markers is preserved byte-for-byte.
4. **The store stays shareable.** Machine-local state (install hashes) lives in the platform data dir, never inside the store repo. No secrets in the store.
5. **Manifests and bundles are untrusted input.** IDs, paths and file names are checked in `internal/store/placement.go`, for every kind and bundle format, before the first write (temp folders included). A recursive delete of a path that came from a manifest goes through `store.RemoveInside`. Folders come in through `ReadTree`, `CopyIncoming` or `CopyArtifact`, which leave out any `.git`; YAML is read with `domain.UnmarshalYAML`, which refuses aliases that grow out of hand.
6. **Everything printed is cleaned.** Commands print with `say`, `warn`, `table`, `writeJSON` and `ask` from `internal/cli/say.go`, never with `fmt` or `os.Stdout`; the TUI with `sprintf` and `style.Render` from `view.go`.

---

## Directory Structure

```
loadout/
├── cmd/loadout/main.go         # Binary entry point
├── internal/
│   ├── app/app.go              # Root CLI command wiring
│   ├── cli/                    # One file per command; root.go registers all; helpers.go builds the adapter registry
│   ├── domain/                 # Pure shared types (Artifact, Manifest, SyncState, HookSpec) — imports nothing local
│   ├── store/                  # Canonical store: manifest IO, artifact content, hashing, scaffolds
│   ├── adapter/                # Adapter interface + registry + managed-block helpers
│   │   └── claudecode/         # One package per agent
│   ├── engine/                 # Plan/Status/Apply, merge strategies, drift classification, state lockfile
│   ├── source/                 # External git skill repos: sources.lock.yaml, discovery, check/update (system git via exec)
│   ├── bundle/                 # Shareable bundles: export (dir/tar.gz) + validated, gated import
│   ├── wizard/                 # Builder questionnaire: schema (single source of truth), answers, generators, embedded presets
│   ├── tui/                    # Bubble Tea dashboard (model.go state/keys, view.go rendering; sync gated by confirm modal)
│   ├── runner/                 # Headless logged-in agents (claude -p / codex exec / agy -p / gemini -p): draft + enrich, validated output
│   ├── web/                    # Localhost JSON API + embedded SPA (embed all:dist); two-phase sync gate (plan token → apply)
│   ├── share/                  # Puts chosen items into a git repo others follow: plan → commit in loadout's own clone → push, a yes each
│   ├── gitcmd/                 # The one place that starts git (a test checks it)
│   ├── config/                 # loadout's own config + platform paths
│   ├── review/                 # What a change lets run or allows (hooks, MCP, settings, scripts, !`…`); shown before every question
│   ├── safetext/               # Escapes terminal/bidi control characters in text loadout did not write; print it with cli.say
│   ├── build/info.go           # Version info injected at build time
│   └── logging/logging.go      # Zerolog setup
├── web/                        # SPA source (React 19 + Vite + Tailwind v4 + TanStack Router/Query; NO Zustand)
├── integration/                # Integration tests (build tag: integration, temp HOME)
└── Makefile
```

Frontend rule: `internal/web/dist` is COMMITTED (single-binary `go install` ships the real UI). After changing anything under `web/`, run `make build-web` and commit the refreshed dist in the same PR. Design context lives in `.impeccable.md` — follow it for any UI work.

```
```

Import direction: `domain` imports nothing local; `store` and `adapter/*` import `domain` only; adapters never import `engine`, `store` or each other; `engine` imports `domain`/`store`/`adapter`; `source` imports `domain`/`store`; `share` imports `domain`/`store`/`source`/`settings`/`lint`/`gitcmd`; `review` imports `domain`/`safetext` and is used by `engine`, `bundle`, `source` and `cli`; every entrance to the store and every plan calls `review.Check`; a file in a project or store is opened after `store.CheckFile` (or through `store.ReadInside`); `cli` orchestrates everything; nothing imports `cli`.

Git rule: all git invocations shell out to the system `git` (never go-git) through `internal/gitcmd`, so user credentials (SSH agent, credential helpers) just work and loadout never stores secrets. It never uses the settings of the folder the person stands in.

---

## Development Rules

1. **README stays in sync** — any flag/command/output change updates README.md in the same PR.
2. **Tests are mandatory** — behavior-named unit tests alongside every file with logic; integration tests (build tag `integration`) drive the real binary against a temp HOME with fake agent homes. No coverage theater.
3. **Adding a new command**: `internal/cli/<name>.go` with `<name>Cmd() *cli.Command`, register in root.go, README section, update completion scripts and `.structlint.yaml` if structurally required.
4. **Adding a new agent adapter**: `internal/adapter/<agent>/`, implement the `adapter.Adapter` interface with agent paths kept in data (not scattered logic; `adapter.HomeRule` finds the folder, including the variable that moves it), register in `internal/cli/helpers.go`, add render unit tests (golden files for tricky formats) and an integration scenario with a fake home.
5. **PR titles** — Conventional Commits (`feat|fix|docs|style|refactor|test|chore|build|ci|perf|revert`), enforced by CI.
6. **Run before pushing:** `make ci` and `make test-integration`.

---

## Key Dependencies

| Package | Role |
|---------|------|
| `github.com/urfave/cli/v3` | CLI framework |
| `github.com/rs/zerolog` | Structured logging |
| `github.com/goccy/go-yaml` | Manifest/state/config YAML (+ YAMLToJSON for settings fragments) |
| `github.com/pmezard/go-difflib` | Unified diffs for `loadout diff` |
