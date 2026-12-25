<p align="center">
  <img src="docs/assets/loadout-logo.png" alt="loadout" width="560">
</p>

# loadout

Your agentic gear kit. loadout keeps AI-agent configs — skills, instructions, slash commands, hooks, settings — in one canonical, git-friendly store and installs them into each coding agent's native home through pluggable adapters.

Skills use the open [Agent Skills](https://agentskills.io) standard (`SKILL.md`), so the canonical format is the native format: loadout places them, tracks them, and keeps them in sync everywhere.

**Current release: v0.4.0** — a hook now goes to Claude Code, Codex, Gemini CLI and Cursor, with one script for all of them, and loadout says which agent doesn't get it ([ROADMAP.md](ROADMAP.md)). Do you have hooks, or run `sync --yes` in a script? Read [Coming from 0.3.0](#hooks) first. Still on v0.1.0? Please update: it has known security problems. Pre-1.0: minor versions may still move things around.

**New here? Read [EXAMPLES.md](EXAMPLES.md)** — a hands-on walkthrough ending with a real Claude session using loadout-installed `/spec` and `/handoff`.

<p align="center">
  <img src="docs/assets/armory-demo.gif" alt="loadout web UI — browse the store, spot drift, review and apply a sync, generate a kit with the builder" width="820">
</p>

## Why

Agent configs are fragmented across `~/.claude`, `~/.codex`, `~/.gemini`, `~/.cursor` and project `.agents/` directories: no sync, no versioning, no team-sharing, no reinstall story. loadout treats them like dotfiles with a package manager on top:

- **One canonical store** — a plain directory (and git repo) holding your whole setup.
- **Pluggable adapters** — install into Claude Code, Codex, Gemini CLI, Antigravity and Cursor.
- **Drift detection** — see per artifact and per agent what is in sync, edited on disk, updated in the store, or missing.
- **Never writes without asking** — every apply goes through a confirmation gate; user-authored content outside loadout's managed blocks is never touched.

## Install

```bash
curl -fsSL https://raw.githubusercontent.com/AxeForging/loadout/main/install.sh | sh
```

The installer resolves the latest release, downloads the binary for your
platform and verifies its SHA-256 checksum before installing. Set
`LOADOUT_VERSION=v0.4.0` to pin a release or `LOADOUT_INSTALL_DIR=~/.local/bin`
to choose the destination. Installing from a private fork? Export a
`GITHUB_TOKEN` with repo read access — the installer switches to the GitHub
REST API automatically (private release assets are not served on the plain
download URLs). `go install github.com/AxeForging/loadout/cmd/loadout@latest`
remains supported.

## Pull request quality gates

PR validation runs [Structlint](https://github.com/AxeForging/structlint) and
[Dupehound](https://github.com/AxeForging/dupehound) through
[Gauntlet](https://github.com/AxeForging/gauntlet). Structural findings apply to
the whole run; duplication findings are scoped to lines changed by the PR.

## Quick start

```bash
loadout init                      # create the canonical store
loadout new skill code-review    # scaffold a skill (SKILL.md standard)
loadout new instruction style    # shared instructions for every agent
loadout status                   # drift matrix: artifact × agent
loadout sync                     # install into detected agents (asks first)
```

## Commands

| Command | Purpose |
|---------|---------|
| `loadout init` | Create the canonical store (git-friendly directory with a starter manifest) |
| `loadout status [artifact...]` | Drift matrix: every artifact's sync state per agent (`--json`) |
| `loadout diff [artifact...]` | Unified diffs of what sync would change, including held-back conflicts and local edits — or `loadout diff <skill> --upstream` to diff a sourced skill against its upstream repo |
| `loadout sync [artifact...]` | Install/update artifacts in agent homes — always asks before writing; files you edited by hand are kept unless you pass `--force` (`--dry-run`, `--yes`, `--allow <item>` for what runs something, `--use <setting>=<item>` to pick a setting's value, `--agent`, `--force`, `--project` for project-scoped MCP configs) |
| `loadout install <agent>` | First-time full install into one agent (`--force`) |
| `loadout adopt <artifact> --agent <agent>` | Copy your local edits of an installed artifact back into the store (shows the store diff, asks first; `--dry-run`, `--yes`). Refuses when the agent stores the artifact in its own format |
| `loadout adopt --agent <agent>` | List the settings in the agent's own file (`--json`); `--settings <name>,<name>` puts those into the store, `--as <item>` says where |
| `loadout restore [snapshot-id]` | List pre-write snapshots, or restore one (`--yes`, `--force`) — recover files an overwrite replaced, including store files a `source-update`, `bundle-import` or `lint-fix` rewrote |
| `loadout new <kind> <name>` | Scaffold a `skill`, `instruction`, `command`, `hook` or `mcp` — or draft a skill with `--ai "description"` via your logged-in agent |
| `loadout add <path>` | Adopt an existing native artifact (skill/hook/mcp dir, command/instruction file) into the store |
| `loadout rm <artifact>...` | Remove artifacts: uninstall from every agent (files deleted, managed blocks stripped, merged JSON entries removed) and delete from the store — always asks first (`--dry-run`, `--yes`, `--force` for targets you edited since install, `--keep-store` to only uninstall) |
| `loadout source add\|list\|remove\|import` | Track skills from external git repos (pinned in `sources.lock.yaml`); `add --alias <upstream>=<local>` and `import <source> <item> --as <local>` take an item under a different local name that still tracks the real one; `import … --settings <names>` picks settings; `list` shows an offline STATE column (`ok`/`edited`/`legacy`) and the hold (`--json`) |
| `loadout source add <url> --only <skill>` / `--none` | Choose what to take; later ones are offered, never taken by themselves |
| `loadout source undo <source> <item>` | Go back one version for one item (shows the difference, asks) and keep it there until the repo changes it again |
| `loadout source keep-back <source> <item>...` | Say no to the version the repo has now; nothing you have changes |
| `loadout source versions\|pin\|unpin <name>` | List a source's tags and recent commits; move it to a tag, commit or branch (forwards or back, `--previous` for the pin before the last update) through the update plan, and hold it there; `unpin` lets `update` follow it again — see [Versions, pin and go back](#versions-pin-and-go-back) |
| `loadout panel --json` | The state of your sources and of a sync, for a panel in Grove; `--check` asks the repos at most once a day, see [In Grove](#in-grove) |
| `loadout check` (also `source check`) | Check the repos you follow: how each item you have compares, and what each holds that you don't have, by kind and name. Downloads new commits into loadout's own copy and changes nothing in your store; no hooks, filters, submodules or LFS of the repo or your git config run (`--json`) |
| `loadout update [source [item...]]` | Fetch updates (with items, only those) and classify every skill three-way (upstream-changed / locally-edited / conflict), apply after confirmation — your local edits are never discarded unless you pass `--force-discard` (`--yes` alone never does); skips held sources; `--dry-run` prints the plan and writes nothing (`--dry-run --json`) |
| `loadout share <url> [item...]` | Put items of your store into a git repo others follow: shows every line that would go out, commits on this machine, and asks again before it sends (`--all`, `--remove <item>`, `--dry-run`, `--yes`, `--push`, `--json`) |
| `loadout bundle export [--archive\|--flat]` | Export the store as a shareable directory, `.loadout.tar.gz`, or a single self-contained `.loadout.yaml` document (`--flat`) — everything by default, or exactly `--artifacts`/`--profiles`/`--library` (repeatable) plus `--sources` |
| `loadout bundle import <path>` | Validate a bundle (directory, `.tar.gz`, or flat YAML — auto-detected), show the merge plan (`--on-conflict skip\|overwrite`), apply after confirmation |
| `loadout spec init\|list\|status\|check\|uncheck\|sync` | Spec-driven development: numbered specs whose checklists live in the files or in one GitHub issue per spec (`--backend github`, via your `gh` CLI). `check` is the agents' completion loop; `status --require-complete` is a CI gate |
| `loadout wizard` (alias `create`) | Guided builder: stack + engineering conventions + SDD → generated skills/instructions/commands (`--preset`, `--profile`, `--answers`, `--save-profile`, `--yes`). Set an optional namespace prefix so generated commands become `/af-plan`, `/af-spec`, … instead of clashing with agent built-ins like `/plan` |
| `loadout profile list\|show\|rm` | Save, list, inspect and delete named wizard answer sets (see `--save-profile` above) |
| `loadout loadouts save\|list\|show\|switch\|rm` | Named, switchable sets of active artifacts — `switch` installs the set and removes whatever isn't in it (always asks before writing; `--yes` and `--allow` as in `sync`) |
| `loadout tui` (alias `dash`) | Interactive dashboard: drift matrix, store browser with preview, sources, diff view, gated sync |
| `loadout serve` | Local web UI on `127.0.0.1:4600` — overview, store browser, drift matrix with diffs, sources, the Builder, bundle export/import |
| `loadout agents` | List supported agents and whether they are installed |
| `loadout lint [artifact...]` | Check skills (and commands' frontmatter) before they reach an agent: stable rule IDs, `file:line`, exit 1 on errors (`--strict` on warnings too, `--json`, `--path <dir>` for a skills folder that is not a store, `--fix` for mechanical fixes after a diff and a prompt, `--include-upstream`) — see [Linting skills](#linting-skills) |
| `loadout doctor` | Verify the store, agent homes, managed-block markers and install state; names installed copies of items that can't be used any more, and agent files other users can read; one line summarises `loadout lint` (only lint errors count as problems) |
| `loadout version` | Print build version information |
| `loadout completion <shell>` | Shell completion scripts (bash, zsh, fish) |

Global flags: `--store <path>` (env `LOADOUT_STORE`), `--log-level` (env `LOADOUT_LOG_LEVEL`), `--no-color`.

## The canonical store

By default at `~/.local/share/loadout/store` (override with `storePath` in `~/.config/loadout/config.yaml` or `--store`). It is a plain directory — point it at your dotfiles repo if you like:

```
store/
├── loadout.yaml            # manifest: artifacts, kinds, targets
├── skills/<name>/SKILL.md  # Agent Skills standard, verbatim
├── instructions/*.md       # concatenated into managed blocks in CLAUDE.md etc.
├── commands/<name>.md      # slash-command prompts
├── hooks/<name>/           # hook.yaml (event/matcher/timeout) + run.sh
├── settings/<agent>.yaml   # per-agent settings fragments (merged, never replaced)
└── mcps/<name>/mcp.yaml    # MCP server definitions (merged into each agent's native MCP config)
```

Machine-local install state (content hashes per artifact × agent) lives separately in the platform data dir — the store repo stays shareable.

A file in the store may be a link to another file in the store: agents get its content. A link to a folder, a broken link, or one that leaves the store stops `sync`, `status` and `diff` with an error naming the file; replace it with a real copy or delete it. The store itself may sit behind a link.

### Sync states

| State | Meaning |
|-------|---------|
| `in-sync` | Agent file matches the store |
| `unrecorded` | Agent file matches the store, but loadout has no record of putting it there, for example after `loadout add` or `loadout restore`. The next sync makes the record, and from then on `rm` removes that copy too, also a skill of your own that equals the store's |
| `missing` | Not installed yet |
| `drifted-local` | The agent file was edited after install |
| `drifted-store` | The store was updated after install |
| `conflict` | Both changed, or an unmanaged file is in the way |
| `n/a` | The agent does not support this artifact kind |

### Managed blocks

Instructions render into agents' global instruction files (e.g. `~/.claude/CLAUDE.md`) between sentinel markers:

```markdown
<!-- loadout:begin style -->
...your instruction content...
<!-- loadout:end style -->
```

Everything outside the markers is preserved byte-for-byte. Hooks and settings fragments deep-merge into the agent's own JSON file (`settings.json`, for Codex hooks `hooks.json`) instead of replacing it.

## Linting skills

A skill whose description never says when to use it, that links to a file that isn't there, or that still says `TODO` installs fine and then silently never gets picked up. `loadout lint` catches that before `sync` does:

```bash
loadout lint                       # every skill and command in the store
loadout lint go-fmt --strict       # one skill; warnings fail too
loadout lint --path ./skills       # a source repo's skills folder (CI), no store needed
loadout lint --json                # stable document for editors and CI
loadout lint --fix                 # mechanical fixes only: shows the diff, asks first (--yes skips)
```

```
go-fmt (skill, local)
  name-mismatch          error   name "gofmt" differs from the skill folder "go-fmt"  (SKILL.md:3)
  description-no-trigger warn    description never says when to use the skill (a heuristic: …)  (SKILL.md:2)
  broken-reference       error   guide.md is not in the skill folder  (SKILL.md:8)
```

| Rule | Severity | Fails when |
|---|---|---|
| `frontmatter-missing` | error | no `---` block, or one that never closes |
| `frontmatter-invalid` | error | the `---` block is not a YAML mapping; the message gives the line and, for an unquoted value holding `: `, says to quote it |
| `name-format` | error | `name` is missing or not 1–64 chars of `a-z0-9-` (no leading, trailing or doubled hyphen) |
| `name-mismatch` | error | `name` differs from the folder / artifact ID (an aliased source skill: from its upstream name) |
| `description-missing` | error | no description, or an empty one |
| `description-todo` | error | the description still starts with the scaffold's `TODO` |
| `description-length` | error / warn | over 1024 characters / under 40 |
| `description-no-trigger` | warn | the description never says *when* ("when", "use this", "use for", "whenever", "before", "after") — a heuristic |
| `body-empty` | error | nothing after the frontmatter |
| `body-long` | warn | `SKILL.md` over 500 lines |
| `broken-reference` | error / warn | error: a relative markdown link (or a backticked `./path`) names a file that isn't there, or climbs out of the folder. warn: a backticked path under one of the skill's folders (or `scripts/`, `references/`, `assets/`, …) that isn't there — a guess, since it may describe your project's layout. Links inside code spans and fenced blocks are examples, never checked. A link to a sibling skill (`../other-skill/SKILL.md`) is fine when that skill is linted too (in the store, or beside it under `--path`), a warning when it isn't here. A severity override applies to every kind |
| `unreferenced-file` | warn | files nothing points an agent to: `SKILL.md` never mentions them, nor their folder, nor any file reached from it. Mentions are followed all the way (markdown and scripts alike; each file read once, at most 500 per skill): a path, a base name, a folder, or a script's import (`require('./x')` / `import … from './x'` without an extension, Python `import pkg.mod` / `from pkg import mod`). One finding per skill, naming the first few (`evals/` is exempt) |
| `secret-looking-file` | error | `.env*` (not the `.env.example`, `.sample`, `.template`, `.dist` placeholders), `credentials*`, `*.pem`, `*.key`, SSH private keys in the skill folder |
| `duplicate-description` | warn | two skills with the same description (case and spacing ignored); an exact copy (same `SKILL.md`) is reported once, as "identical to …", not also as `near-duplicate` |
| `near-duplicate` | warn | two skills whose bodies share at least 80% of their words — a heuristic |
| `reserved-name` | warn | the name shadows a built-in agent command |

Commands get `frontmatter-missing`, `frontmatter-invalid`, `description-missing`, `description-todo`, `body-empty` and `reserved-name`.

- Under `--path`, two skills with the same folder name in different folders are each named by their path from the root (in the text, `id` and messages), so a finding names the other copy.
- Exit code: 1 when there is an error, 0 otherwise; `--strict` also fails on warnings.
- `--json`: `{"artifacts":[{"id","kind","origin","findings":[{"rule","severity","message","file","line","fixable"}]}],"errors":N,"warnings":N}`. Every artifact checked is listed (an empty `findings` means clean); `line` is 0 and `file` may be empty when there is no position; `errors`/`warnings` count what counts toward the exit code.
- Source-owned skills (origin `source:*`) are linted but their findings are marked `upstream`, don't count unless `--include-upstream`, and are never fixed — editing them would turn every later `loadout update` into a conflict. Fix them upstream.
- `--fix` only does mechanical edits to `SKILL.md` (or the command file): `name` and `description` first in the frontmatter, `name` set to the artifact ID for `name-mismatch`, CRLF to LF, one final newline. It never rewrites prose and leaves trailing whitespace alone (two spaces are a markdown line break; YAML block scalars keep them). A pre-write snapshot is taken (`loadout restore` lists it as `lint-fix`).

Tune it per store in `loadout.yaml` (an unknown rule name is an error):

```yaml
lint:
  disable: [near-duplicate]
  severity: { description-no-trigger: error }
  limits: { bodyLines: 300, descriptionMin: 60 }
```

## MCP servers — one definition, every agent

Define an MCP server once and loadout merges it into each agent's native MCP config:

```bash
loadout new mcp github     # scaffolds mcps/github/mcp.yaml — edit it
loadout sync               # merges it into every agent's MCP config (asks first)
```

Prefer a form over YAML? The web UI (`loadout serve`) has a dedicated **MCP** page: pick the transport, fill command/args or URL, add `${VAR}`-placeholder env/headers, and it lands in the store with the same validation — installing into agents still goes through the gated sync.

The same page also lists MCP servers **already configured in your agents' own configs** that loadout doesn't manage yet, and adopts them into the store in one click (read-only on the agent file — sync takes over afterwards). Literal secret values found in an agent config are converted to `${VAR}` placeholders during adoption and never enter the store or even the browser: the page tells you which variables to export instead.

```yaml
# mcps/github/mcp.yaml
transport: stdio            # stdio (default) | http | sse
command: npx
args: ["-y", "@modelcontextprotocol/server-github"]
env:
  GITHUB_TOKEN: ${GITHUB_TOKEN}   # placeholders only — see below
scope: user                 # user (global config) | project
```

Where it lands (always deep-merged — only the `mcpServers.<name>` entry loadout manages is touched; your other servers and settings are preserved):

| Agent | `scope: user` | `scope: project` |
|-------|---------------|------------------|
| Claude Code | `~/.claude.json` (inside `CLAUDE_CONFIG_DIR` when set) | `<project>/.mcp.json` |
| Gemini CLI | `~/.gemini/settings.json` | `<project>/.gemini/settings.json` |
| Cursor | `~/.cursor/mcp.json` | `<project>/.cursor/mcp.json` |
| Codex / Antigravity | `n/a` for now (see ROADMAP) | — |

Project scope resolves against `--project <dir>`, or the current directory when it contains a `.git` (no walk-up, no guessing — without a project root the artifact reports `n/a`). A project someone else made can't send loadout elsewhere: when its file is a link that leads out of the project (or into its `.git`), a pipe or another special file, that server is left out, the reason is shown and nothing is read or written there; the rest goes on. `loadout spec` has the same rule for spec files. Links inside the project work.

**Secrets never enter the store.** Values under secret-looking names (`*_KEY`, `*_TOKEN`, `*_SECRET`, `*password*`, `PGPASS`, `Authorization`) must be `${VAR}` placeholders, wherever they are: env, headers, arguments (`--token x`, `KEY=x`), the command and the URL (`user:password@`, `?api_key=x`). So must values with a known token format (`ghp_…`, `sk-…`, private keys), whatever their name. The error names the place, never the value. Paths, `--max-tokens 100`, commit ids and digests are left alone — they are written to agent configs verbatim and resolve from your environment at agent runtime. Adopting from an agent also replaces long random-looking text (a personal URL, say); put it back by hand if it is no secret. Literal values are rejected at `new`/`add`, by `loadout doctor`, at bundle import, and again at sync render time. `loadout rm` removes the merged `mcpServers.<name>` entry (and hook settings fragments) surgically — your other servers and settings keep their exact bytes, and values you edited by hand are left in place unless you pass `--force`.

## Safety: conflicts and snapshots

loadout will never silently destroy config you already had. Three guards protect you when you sync:

- **Conflicts are skipped by default.** A whole-file artifact (skill, command, hook script) whose target already exists on disk but was *never installed by loadout* is reported as a `conflict` and left untouched. `sync` tells you what it skipped and stops there. Re-run with `--force` to overwrite them on purpose — for example when a store's `plan` command collides with a `~/.claude/commands/plan.md` you wrote yourself.

- **Files you edited by hand are kept.** `--force` replaces them with the store's version; a copy is saved first, and `loadout restore` brings it back. If you hand-edit a skill, command or managed instruction block that loadout installed (`drifted-local`, or `conflict` when the store moved too), `sync` does not quietly put the store version back. The plan marks it `! keep` and tells you how to resolve it:

  ```
  Plan: 1 change(s)
    create claude-code: skills/other/SKILL.md  (other)
    ! keep   claude-code: CLAUDE.md  (conventions) — edited locally since install; not overwritten

  1 file(s) have local edits that are not in the store — kept as-is.
    look at them:
          loadout diff conventions --agent claude-code
    copy them into the store:
          loadout adopt conventions --agent claude-code
    discard them: re-run with --force (a snapshot is taken first)
  ```

  With `--force` the line becomes `! overwrite-local` and the edit is snapshotted before it is replaced.

  In settings and MCP files, which you, the agent and loadout share, the same goes for each value. loadout remembers what it last wrote per key. A value you changed or took out stays that way; everything else keeps following the store, also in the same file and the same MCP server:

  ```
    update claude-code: settings.json  (team)
           changes on disk: env.LOG_LEVEL
    ! keep   claude-code: settings.json  (team) — yours is kept: model, permissions.allow
  ```

  - Lists (such as `permissions.allow`) are compared entry by entry, except the arguments of an MCP server, which are one value.
  - What the store no longer sets is taken out again, unless you changed it or another artifact sets it too.
  - A value that was there before loadout came is yours: `! skip … already set: model`. So is a whole MCP server with the same name.
  - After an update from an older loadout, which didn't remember the values, a difference nobody can explain counts as yours. It stays until `loadout sync <artifact> --force`.
  - An entry you *edited* in a list or a hook can't be told from one of your own any more, so `--force` adds the store's next to it. Delete yours if you don't want both.
  - The plan names keys, never values (they can be secrets). `loadout diff` shows the lines.

  `rm`, `loadouts switch` and `restore` follow the same rule.

- **What you didn't get to see is not touched.** `sync`, `rm` and `loadouts switch` start from the files as they are when you answer, so anything else written to `CLAUDE.md` or `~/.claude.json` while the question was open stays. If the artifact's own part changed in the meantime, or its file appeared, it is left alone, also with `--force`, and listed as `! kept`; run the command again to see the new plan.

- **You see what can run.** Before every question (`sync`, `bundle import`, `update`, `source pin`, `loadouts switch`, `restore`, the TUI and the web reviews), and also with `--yes`, loadout lists what the change newly lets run or allows. `source add` and `source import` don't ask, so they list it afterwards; nothing runs until you sync.

  ```text
  What this can run or allow — check it before you agree:
    ! runs     hook guard (claude-code): hook: ~/.claude/hooks/loadout-guard.sh on PreToolUse, for Bash
    ! runs     mcp db (claude-code, cursor): MCP server db starts npx db-server; gets DB_TOKEN
    ! allows  settings team (claude-code): permissions.allow: Bash(git:*)
    ! runs     skill tool (claude-code): runs when it is used: `git status`
    ! removes settings team (claude-code): protection that goes away: permissions.deny: Read(.env)
  ```

  Nothing is left out silently: a hook with more than a command, other hook types, arguments, variables and unknown settings are shown as they are, padding is counted (`[900 spaces or empty lines]`), and what can't be read for sure says "can't tell" and shows the text as it is: a skill's header is only quiet when all of it is plain text under names like `name` and `description`. A script is shown in full below its line, and once when several agents get exactly the same one: its title names them all, and a version that differs by a single character is shown by itself (`run.sh, only for codex`). One over 200 lines or 20 KB with its size and the place where you can read it before you answer. In commands, arguments, scripts and shell blocks only a token is hidden, where a name in front of it says that a secret stands there (`--token`, `API_KEY=`, `Authorization:`), and the line then says "looks like a token". Names of programs, files and addresses are always shown. Elsewhere `***` stands for a value that is a secret. Settings with a secret in any other form are refused, with the advice to use a variable. Plain text adds no line. A setting loadout doesn't know is listed as `unknown` and counts as one that runs something.
- **What runs something needs a yes of its own.** Hooks, MCP servers, skills and commands with scripts or `` !`…` ``, and settings that start a program, set variables, loosen permissions or no longer protect are asked for one by one, after the question about the rest. In the web review each has its own box, and none is ticked for you.

  ```text
  Apply 3 change(s)? [y/N]: y

  Install hook guard in claude-code, codex? [y/N]: y

    ! runs    mcp db (claude-code): MCP server db starts npx -y db-server; downloads the newest version each time
  It changed since your last yes. Install mcp db in claude-code? [y/N]: n
  Applied 4 change(s).
    ! not installed: mcp db: changed since your last yes
  ```

  - The yes counts for exactly that content in the agents the question names. When the content changes, or a further agent would get it, loadout asks again. (For a settings item, only the settings that run or loosen something count.)
  - It is kept on this machine, outside the store. A cloned store or an imported bundle brings none along.
  - `--yes` doesn't answer it. For a script, name the items: `loadout sync --yes --allow guard,db`. Without that they are left out, and the command says so and exits with an error.
  - `loadouts switch` asks the same way before it takes away something that protects you: a guard hook or a list of denied commands. With `--yes` it stays, unless you name it in `--allow`.
- **One bad thing doesn't stop the rest.** A settings file of an agent with a syntax error stays as it is: `sync`, `status`, `diff` and `loadouts switch` name it with its path, leave out the items that go into it, do the rest, and exit 1. A source that can't be reached is named by `update`, the others are updated, and it exits 1 too.
- **A setting has one value, and you say whose.** When two items in your store set the same setting differently, neither is written. loadout names both, and you pick; the answer is kept on this machine only:

  ```
  ! choose claude-code: model — items in your store disagree, so none of them is written:
         "opus" from team-base (from team): --use model=team-base
         "haiku" from mine (your own): --use model=mine
  ```

  - `loadout sync --use model=mine` picks for one setting, `--use mine` wherever that item disagrees with another. In the web review it is a choice next to each setting. `--force` doesn't choose between items.
  - Until you pick, a value that is installed stays. With `--yes` the command says what was left out and exits with an error.
  - When the chosen item gets a new value, loadout says so. When it stops setting it, loadout asks again instead of taking the other one.
  - Lists add up, and the same value from both is no question. Loadouts may differ: only items in the one you switch to count.
- **Your own value comes back.** A setting you had yourself is kept. `loadout sync --use model=team-base` takes the item's value instead, for that setting only (`--force`: for all). When the item goes, or stops setting it, you get back what you had, or nothing if there was nothing, as long as the value is still the one loadout wrote. If you changed it since, yours stays.
  - loadout keeps these old values in `replaced.json` next to its state file, readable only by you and never in the store.
  - A value that looks like a secret isn't kept. loadout says so before you agree, and `loadout restore` still has the copy of the whole file.
- **Some content is refused, whatever you answer.** A skill that is also a plugin (`.claude-plugin/`, `.codex-plugin/`, `hooks/hooks.json`, `.mcp.json` and the like in its folder) would start hooks or servers without anyone using it: install it as a plugin in the agent, or take those files out. The same goes for an instruction with loadout's own block marks in its text, and for two files whose names differ in upper and lower case only, and `add`, sources and bundles bring in nothing with a private key in it. `add`, `source import` and `bundle import` stop; `source add`, `update` and `sync` leave that one item out, say why, and do the rest. If a copy of it is already installed, the agent goes on using it: `status`, `sync`, `diff`, `doctor` and the web UI say where it is and which command removes it, and `sync` offers to remove it with a question of its own that `--yes` never answers.
- **Permissions are yours.** An existing file keeps its mode, so a private `~/.claude.json` stays private; hook scripts only gain the execute bits they need. Settings and MCP files that loadout creates are `0600`, and `doctor` names those that other users of the machine can read.

- **A run can end halfway**, by a write that fails or a kill, and loadout still knows what it wrote. Before the first write it notes what is about to change, and the next command looks at the files to see how far it came. So `status` is right, `sync` goes on from there, and `rm` takes everything out. A hook or an instruction block that has no record, because an older version was interrupted, is found by its name too.
- **A snapshot is taken before any overwrite or delete.** Right before `sync`, a loadout `switch`, an `rm`, or a `--force` write touches an existing file, loadout copies the originals into a timestamped snapshot under the machine-local data dir (`<data>/loadout/backups/<timestamp>/`), which only you can open. An `rm` snapshot also captures the artifact's store files (manifest entry + content), so restoring it resurrects the artifact even in a store that isn't git-tracked. Recover them any time:

  ```
  loadout restore                 # list snapshots, newest first
  loadout restore 20260709-150257 # restore that snapshot (asks first)
  ```

  A settings or MCP file is only put back where loadout's write had changed it. What the agent or you wrote since stays and is named; `--force` puts the whole file back. What you restore counts as yours, so the next `sync` keeps it.

  Restores are themselves snapshotted, so they're undoable too. loadout keeps the most recent snapshots and prunes older ones — configure the count with `backups.keep` in `~/.config/loadout/config.yaml` (default 10; a negative value keeps all). Snapshots never touch install state, so `loadout status` stays honest after a restore.

### What a manifest may say

A store or bundle can come from someone else, so loadout checks every entry before it uses it — when it opens a store, and before a bundle of any format is unpacked or planned:

- `path` is inside the folder of its kind (`skills/…`, `commands/…`), without `..`. It doesn't have to match the `id`, so an artifact you renamed by hand keeps working.
- `id` is a single name: no slashes, no leading dot. Prefer lowercase letters, digits and dashes; `loadout new` and `add` insist on them. In a store written by hand, letters of any alphabet, capitals, digits, spaces and `. _ + @ -` work as well, except that a hook can't have a space and an instruction needs the letters a to z. An item with any other character is left out, with what to rename, and the rest of the store goes on; but a name that is empty or too long, has a slash or a control character, or starts with a dot or a dash stops the whole store.
- An `id` appears once per kind, and no two ids or paths differ in upper and lower case only. A bundle can't reuse a path that a different artifact of yours already has.

An entry that breaks a rule stops the command before anything is written, and the error names it: fix or remove it in `loadout.yaml`. Deleting never reaches outside the store or the agent's own skills folder, not even through a link, and files that a second artifact still uses are kept.

Links are followed only while they stay inside the store or bundle and out of its `.git`. Import and every form of `bundle export` stop at any other link and name the file; `loadout add` refuses a path that is itself a link, so add the real path instead.

## External sources

Track skill repos (yours, your team's, public collections) and stay pinned:

```bash
loadout source add git@github.com:acme/team-skills.git   # or acme/team-skills, or a tree link
loadout check            # what is new, and what you don't have; changes nothing
loadout update           # shows the commits and the changed text, asks, applies to the STORE
loadout sync             # then rolls the store out to your agents (asks again)
```

Pins live in `sources.lock.yaml` inside the store, so a shared store reproduces the exact same skill versions everywhere. Git operations shell out to your system `git` — private repos work through your existing SSH agent or credential helper, and loadout never stores credentials. Variables that point git at another repository (`GIT_DIR`, `GIT_WORK_TREE`, `GIT_INDEX_FILE` and the like, set inside git hooks and by some dotfiles setups) are ignored, so loadout only ever touches its own clones. Skills that disappear upstream are kept and relabeled `local`, never deleted.

Accepted source URLs — anything else is refused before git runs, whether it comes from `source add`, the web UI, a shared `sources.lock.yaml` or a bundle:

| Form | Example |
|------|---------|
| `https://` | `https://github.com/acme/team-skills.git` |
| `ssh://` | `ssh://git@github.com/acme/team-skills.git` |
| scp-like | `git@github.com:acme/team-skills.git` |
| `http://` — loopback hosts only | `http://127.0.0.1:8080/skills.git` |
| local repository — absolute path or `file:///` (`./repo` is made absolute by `source add`; never from a bundle) | `/home/me/skills`, `file:///home/me/skills` |
| `owner/repo` shorthand — `source add` and the web UI only (an existing local path wins) | `acme/team-skills` → `https://github.com/acme/team-skills` |
| GitHub page link — `source add` and the web UI only | `https://github.com/acme/team-skills/tree/main/skills` → URL, `--ref main`, `--subdir skills` (`/blob/<ref>/<path>/SKILL.md` → the file's folder) |
| GitLab page link (groups can nest) — `source add` and the web UI only | `https://gitlab.com/acme/ai/team-skills/-/tree/main/skills` → URL, `--ref main`, `--subdir skills` |

The shorthand and page links are conveniences of `source add`: they are turned into a plain URL (plus ref and subdir) before validation, `source add` prints what it made of them (`adding https://github.com/acme/team-skills, ref main, subdir skills`), explicit `--ref`/`--subdir` win over the link, and the lock stores only the plain URL. A lock file or bundle must already hold a plain URL. A ref with a slash can't be told from a path in a link: the first segment is taken as the ref, and when the source has no such ref the error says to pass the repository URL with `--ref` and `--subdir`. A link's segments are percent-decoded and then checked: one that is empty, `.`/`..`, starts with `-`, or holds a slash, whitespace or a control character refuses the link, as do credentials in it.

Private https sources use git's own credentials. When git fails to authenticate, the error ends with one hint: for `github.com` with `gh` installed, run ``gh auth setup-git`` once so git uses your gh login; otherwise configure a git credential helper or use the ssh form of the URL. loadout never asks `gh` for a token and stores nothing.

Refused: `git://` (plain text, unauthenticated), `http://` to other hosts, a URL with a token or password in it (`https://<token>@host/…`: it would be saved in the lock file your team shares; use a credential helper or the ssh form), `<transport>::` forms such as `ext::`/`fd::` (they run commands), and any URL, `--ref` or `--subdir` that starts with `-`, holds whitespace or control characters, or (for `--subdir`) leaves the repository. git itself only gets `https`, `ssh`, `http` and `file` transports (`GIT_ALLOW_PROTOCOL`). A link inside an upstream skill is copied as content only when it points at a file inside that skill; a skill with a link to anything outside it (think `~/.ssh/id_rsa`) is named and left out. A `--subdir` that goes through a link leading outside the repository is refused too; links between folders of the repository are followed.

### One item at a time

You can say yes, no and "back again" for each item of a repo, without holding the whole repo:

```bash
loadout source add acme/team-skills --only review   # take one; --none takes nothing yet
loadout source import team-skills lint              # take another one later
loadout source import team-skills base --settings model,permissions   # of settings, only these
loadout check                                       # what each item is doing
loadout update team-skills review                   # take only this one
loadout source undo team-skills review              # worse? go back one version
loadout source keep-back team-skills lint           # no to the version the repo has now
```

`check` says for each item one of:

| It says | It means | What `update` does |
|---------|----------|--------------------|
| nothing listed (`up-to-date`) | you have the repo's version | nothing |
| update ready (`update-ready`) | the repo has a newer version | takes it, after your yes |
| you edited it: yours is kept (`edited: true`) | you changed your copy by hand | keeps yours, unless `--force-discard` |
| kept back (`kept-back`) | you undid or refused the version the repo has now | leaves it, until the repo changes the item again |
| the version in the repo can't be used (`unreadable`) | it is empty, has a syntax error, or a setting you took became a secret | keeps yours |
| removed from the repo (`removed`) | the repo dropped it | your copy stays and gets no more updates; loadout still knows whose it was |
| in the repo, you don't have it (`not-taken`) | you never chose it, or removed it with `loadout rm` | leaves it |

- **Undo** goes back to the version before the one you have. It can't when the repo no longer has that version (a rewritten history), and says so. To take the newer one after all: `loadout update <source> <item>`.
- **Answering no** to an update writes nothing: it is offered again next time. `keep-back` is the lasting no.
- Without `--only` or `--none`, an update still takes the repo's new skills too, after your yes. With either, new ones are only offered. Everything else that is new is always only offered.
- **Stop following a repo:** `loadout source remove <source>` keeps its items. `--purge` deletes them too: it saves a copy first (`loadout restore` brings it back), and asks when you edited one (`--yes` for scripts).
- An item you take out with `loadout rm` stays out, for sources added or updated since this version.
- This is written down in `sources.items.yaml` in the store: for each item, the commit it came from, the one before, and the version you said no to. Commit it with the store. It is left out of bundles.
- **An older loadout on the same store** doesn't read that file and doesn't change it, so nothing in it is lost, but it doesn't follow it either: its `update` takes versions you kept back and skills you left out. Update loadout on every machine that shares the store.

### What a repo holds that you don't have

`source add` takes the repo's skills, and the commands and instructions its own `loadout.yaml` lists. Everything else is named, there and by `loadout check`, for you to take with `source import`: many repos have a folder `commands/` that isn't meant for you. An instruction is shown in full when you take it, because it steers your agents.

```
Added source "team" pinned at 8131faf923
  + skill review
  + command ship
  + instruction house-style
  house-style will tell your agents:
    | Ask before you delete files.
  In the repo, you don't have it:
    1 command: notes
    1 settings file: base
      claude-code  apiKey             can't be shared: it looks like a secret
      claude-code  model              "opus"
      claude-code  permissions.allow  ["Bash(npm test:*)"]  runs or allows something
      choose some, or all:
        loadout source import team base --settings <name>,<name>
    1 hook: fmt
      hook fmt: run.sh on post-tool
      run.sh:
        | #!/bin/sh
        | npx prettier --write "$1"
    1 MCP server: github
      MCP server github: starts npx -y @acme/github-mcp; downloads the newest version each time; gets GITHUB_TOKEN
      github needs GITHUB_TOKEN: not set here. Set it where your agent starts, never in the store
  In the repo, but it can't be used:
    1 skill: draft (frontmatter has no description)
```

- When a skill and a command share a name, say which: `command/deploy`. In your store a name stands for one item, so the second one needs `--as`.
- **A name that can't be one here** (`My_Skill`: only lowercase letters, digits and dashes) leaves out that item, whatever its kind. Take it under a name of yours: `loadout source import team skill/My_Skill --as my-skill`.
- An item no agent could load is named with the reason and not taken; the rest works. For a skill: no header, one with a syntax error, or no name or description in it. Anything else `loadout lint` finds doesn't stop it. An update that breaks an item you have is left out and yours stays. A skill you already had like that goes on as before, and `check` says it.
- **Hooks and MCP servers** are never taken by `add` or `update` on their own: `loadout source import team github`. What they start is shown before, and `sync` asks for each by itself, again when what it runs changes and on every other machine. A script they bring, or one a skill runs, is shown in full. One over 200 lines or 20 KB is named with its size and where to read it, with `--json` also its hash.
- **Secrets of an MCP server** are variables (`${GITHUB_TOKEN}`). loadout names the ones it needs and whether this machine has them, when you take it, in `check` and in `doctor`. The value is never read into the store or shown. A server with a secret written into it is refused.

With `--json` each is in `leftOut` with a `reason`: `new`, `not-taken`, `kept-back` (you said no to this version), `name-taken` (you have an item with that name from somewhere else), `same-name` (several folders share it, see `paths`), `bad-name` (it needs another name: `--as`), or `unreadable` (see `problem`). `settings` lists what a settings file has to choose from, `review` what a hook or MCP server runs, `needs` its variables. With `--subdir`, only that folder is looked at. A held source is looked at where it is held.

### Share settings, one by one

Pick from what your agent has now (Claude Code and Gemini CLI):

```bash
loadout adopt --agent claude-code                                    # lists them, changes nothing
loadout adopt --agent claude-code --settings model,permissions --as base
```

This only reads the agent's file. [Share it](#share-with-a-git-repo), and somebody who follows the repo chooses which of them to take:

```bash
loadout source import team base --settings model    # again with other names to change the choice
loadout sync                                        # shows what changes in your settings, and asks
```

- **Only what you name is taken.** A setting the repo adds later is reported by `check`, not added. `permissions` stands for everything below it, `all` for all.
- **Never shared:** a value that looks like a secret, or one with a path in a home folder. Every other value is shown in full before you share or take it.
- **What runs something or loosens permissions** needs its own yes at `sync`, and again when it changes.
- Everything else in your settings file stays as it is, and [your own value comes back](#safety-conflicts-and-snapshots) when you drop the item.
- A settings file with a syntax error is named and left alone.

In the web UI: "Choose settings" next to the item on **Sources**, and "Add to the store" on **Store**.

### Share with a git repo

```bash
loadout share git@github.com:team/kit.git review house-style base   # the first time: name the items
loadout share git@github.com:team/kit.git                           # later: bring those up to date with yours
loadout share git@github.com:team/kit.git --remove house-style      # take one out
loadout share                                                       # the repos you share with
```

A team, from the first share to the way back. Alice shares a skill:

```bash
loadout share git@github.com:team/kit.git review
```

Bob takes it:

```bash
loadout source add git@github.com:team/kit.git
loadout sync                      # puts it into his agents
```

Alice changes the skill and shares again: `loadout share git@github.com:team/kit.git`. Bob looks, takes it, and goes back when he liked the old one better:

```bash
loadout check                     # update ready: review
loadout update kit review         # shows what changes, and asks
loadout sync
loadout source undo kit review    # back to the version before
loadout sync
```

You see every line that changes in the repo, who can read it there, and as whom you commit. Then it asks twice: once for the commit, which stays on this machine, and once for sending it.

```
  ~ skill review: changed
Not shared:
  ! settings file base, setting env.API_TOKEN: looks like a secret

This is all that changes in the repo:
--- a/skills/review/SKILL.md
+++ b/skills/review/SKILL.md
…
To:      git@github.com:team/kit.git, branch main
Readers: only people with access to this repo
As:      Alice <alice@example.com>
Message: update skill review

Make this commit? It stays on this machine for now. [y/N]: y
Committed 3723124ce1 on this machine, in ~/.local/share/loadout/shares/kit-3b237b1f
Send it to git@github.com:team/kit.git, branch main? [y/N]:
```

- **Only what you chose goes out:** its files, and a `loadout.yaml` that lists it. Not your other items, profiles, saved instructions or which repos you follow. Other files in the repo stay as they are, and so do comments and other fields in that `loadout.yaml`. If it is written in a way loadout can't add a line to, it is written anew without its comments and those fields, and loadout names what goes first.
- **`--remove` wins over `--all`.** Naming an item to share and to take out is an error.
- **Two of yours for one place**, such as `lint` and `lint-theirs`: the one you sent last goes. If loadout can't tell, neither does, and it prints the command for each.
- **What looks like a secret** keeps its item here, with the file and line. If it is none, say so: `--not-secret <item>`. In settings, a secret or a path in your home folder leaves out just that setting; no flag overrules that.
- **What somebody else changed or took out** since you last shared it is left alone, with who and when, and the commands that put theirs next to yours, so you can bring the two together. `--force` puts yours in its place. If the repo changes while you are deciding, nothing is sent.
- **An item from someone else's repo** goes along only when you name it, also with `--all`, and also after that repo dropped it.
- **"Anyone can read this repo"** is said when loadout could read it without signing in. If that can't be found out, it says so.
- **You can't write there?** Ask the owner, share with a repo of your own (a fork, say), or send a [bundle](#bundles--share-your-whole-setup).
- For scripts: `--yes` only commits, `--yes --push` also sends. When something was left out the command says so and exits with an error.

It uses your own git: your name, your sign-in and your `commit.gpgsign`. No hooks or filters run. In the web UI it is on **Share**.

### Updates never eat your edits — three-way classification

Every imported skill records the content hash it had at import time (`sourceHash` in the manifest). `loadout update` compares that baseline, your store copy, and the new upstream copy, and classifies each skill instead of blindly overwriting:

```
team-skills: 8131faf923 → 0c6c31bf60
    0c6c31b feat: improve review skill
  ~ update skill review (upstream changed)          # safe — you never touched it
  ! skill deploy locally edited — left alone        # your edit wins, still tracked
  !! skill plan — conflict: edited locally AND changed upstream; skipped
     (inspect with 'loadout diff plan --upstream', apply with --force-discard)
  . skill lint exists locally with a different origin — not touched
  . skill sync in the repo can't be used, not taken: skill "sync" is also a plugin: …
  ! notes: the version in the repo can't be used, yours stays — …
```

- **Locally edited** skills (you changed them, upstream didn't) are reported and left alone — forever, until you decide otherwise.
- **Conflicts** (both sides changed) are skipped by default. `--yes` never discards your edits; only an explicit `loadout update --force-discard` takes upstream's version — and the store is snapshotted first, so `loadout restore` can bring your edits back.
- A skill is tracked by its folder's name. When **several folders share a name** (`a/lint`, `b/lint`), loadout can't tell which one you mean: it names both and imports or updates neither (one you already imported stays as it is). Pick one with `source add --subdir a`.
- `loadout diff <skill> --upstream` shows exactly what differs between your copy and upstream before you decide.
- `loadout source list` shows an offline STATE column per source (`3 ok, 1 edited, 1 legacy`) — `legacy` means the skill was imported before baselines existed; its baseline is reconstructed from the pinned commit on the next update.
- Stores from older loadout versions migrate automatically: the first `update` backfills missing baselines from the pinned commit (unreachable pins degrade to the old two-way behavior, clearly labeled).

Text that comes from a source (names, tags, commit subjects, `diff --upstream`) is printed with terminal escape sequences and text-direction characters shown as `\x1b` or `\u202e`, so it can't redraw the plan you are asked to confirm. `--json` keeps the original text.

The web UI (`loadout serve` → Sources) has the same flow: plan, review the classification, apply — discarding local edits requires ticking a checkbox that names exactly which skills it would overwrite (`POST /api/sources/update/plan` + `/apply` behind a one-shot plan token, like sync).

### Versions, pin and go back

`update` follows the tracked branch forward. To see what else a source offers, stay on one version, or go back when an update made a skill worse:

```bash
loadout source versions team-skills        # tags (newest first, semver-aware) + last 20 commits, * marks the pin
loadout source pin team-skills v1.2.0      # a tag, a commit (full or unique prefix) or a branch
loadout source pin team-skills --previous  # back to the pin before the last update or pin
loadout source unpin team-skills           # stop holding; content unchanged
```

```
team-skills: 0c6c31bf60 → 8131faf923 (tag v1.2.0, going back 2 commit(s))
    0c6c31b feat: improve review skill
    4f1e2aa feat: add lint skill
  ~ update skill review (upstream changed)
  = lint not in v1.2.0, kept (still tracked by team-skills; moving forward again updates it)
Pin "team-skills" at v1.2.0 and hold it there? [y/N]:
```

`pin` is the update plan with an explicit target: the same three-way classification, the same confirmation, the same `--yes`/`--force-discard` meaning (local edits are kept; conflicts only with `--force-discard`), the same store snapshot. A pinned source is **held**: `loadout update` skips it in one line and `loadout check` says `held at v1.2.0; v1.3.0 is available`, until `loadout source unpin`. The lock records it (all optional, so older lock files keep working and older loadout builds ignore them):

```yaml
sources:
  - name: team-skills
    url: git@github.com:acme/team-skills.git
    commit: 8131faf923…   # what the store holds
    held: true
    heldAt: v1.2.0        # what you asked for
    previous: 0c6c31bf60… # the pin before the last update or pin (set by both)
```

Going back is reversible. A skill that doesn't exist at the pin's target (it was added upstream later) stays in the store, unchanged and still owned by the source: the plan lists it as `not in <rev>, kept` (`notAtTarget` in `--json`; one you edited locally is also listed as locally edited, and `--force-discard` never touches it). Pin forward again, or `unpin` and `update`, and it is classified and updated as if the trip back never happened. Only `update` following the tracked ref relabels a skill `local`, because there upstream really removed it. `loadout source import` on a held source imports from the pinned commit, and fails naming the source, skill and pin when the pin doesn't have that skill.

A revision that the source doesn't have fails before anything is written, naming the source and the revision; an ambiguous commit prefix asks for more digits. A full commit hash only ever means that commit, whatever tags or branches the source publishes; a short hash that is also a tag or branch name is refused, asking for the full hash. For the same reason `source add --ref` takes a branch or tag, never a hash: add the source, then `source pin` the commit. Revisions follow the same rules as refs (no leading `-`, no whitespace, control characters or `~ ^ : @{ ..`) and reach git only after `--end-of-options`. The cached clone is a full clone with tags (measured on public skill repos: under a second, a few MB).

### JSON for other tools

`--json` prints one stable document on stdout and nothing else (hints and logs go to stderr); every key is always present and lists are `[]`, never `null`:

| Command | Document |
|---------|----------|
| `loadout check --json` | `{"sources":[{"name","pinned","remote","hasUpdate","held","heldAt","newerTag","error","items":[{"kind","name","id","state","edited","commit","previous","refused","message","problem","settings":[<setting>]}],"leftOut":[{"kind","name","reason","paths","problem","settings":[<setting>]}]}]}`, `<setting>`: `{"agent","name","value","runs","refused","taken"}` |
| `loadout source add <url> --json` | `{"source","url","ref","subdir","pinned","added","items":[{"kind","id"}],"skipped","ambiguous","leftOut","review"}` (this one does add the source) |
| `loadout adopt --agent <agent> --json` | `{"agent","file","sum","settings":[<setting>]}` |
| `loadout share <url> … --json` | `{"address","branch","public","author","message","items":[{"kind","id","yours","state","from"}],"files":[{"path","state","executable","bytes","diff"}],"leftOut":[{"kind","id","setting","file","line","why","secret","theirs"}],"stays","listAnew","listLoses","commit","sent"}`; without `--yes` nothing is committed. `public` is `yes`, `no`, `unknown`, or empty for a folder on this machine |
| `loadout source list --json` | `{"sources":[{"name","url","ref","pinned","subdir","held","heldAt","previous","skills":{"ok","edited","legacy"}}]}` |
| `loadout source versions <name> --json` | `{"source","ref","pinned","held","heldAt","tags":[{"name","commit","date","subject","current"}],"commits":[{"commit","date","subject","current"}]}` |
| `loadout status --json` | `{"artifacts":[{"artifact","kind","agent","state"}],"skipped":[{"agent","reason"}],"notFor":[{"artifact","agent","reason","partly","active"}],"broken":[{"artifact","kind","reason","agent","file"}],"settings":[{"agent","setting","chosen","options":[{"item","source","value"}],"gone","changed"}]}` — `settings` are the ones items in your store disagree about |
| `loadout sync --dry-run --json` | `{"changes":[<change>],"conflicts":[<change>],"notFor":[{"artifact","agent","reason","partly","active"}],"broken":[{"artifact","kind","reason","agent","file","active"}],"skipped":[{"agent","reason"}],"review":[…],"asks":[{"artifact","kind","agents","again","review"}],"settings":[…]}`, `<change>`: `{"op","agent","artifact","relPath"}`, for settings also `changedKeys`, `settings` and `notes` where there are any. The plan the web UI shows: `conflicts` stay as they are without `--force`, `asks` need a yes of their own |
| `loadout panel --json` | A panel for Grove, see [In Grove](#in-grove) |
| `loadout source undo <source> <item> --dry-run --json` | `<plan>`, with `undo: true` and the difference in `diff` |
| `loadout update --dry-run --json` | `{"plans":[<plan>],"errors":[{"source","error"}]}` |
| `loadout source pin <name> <rev> --dry-run --json` | `<plan>`: `{"source","from","to","target":{"revision","kind","commit"}\|null,"held","upToDate","back","log","added","changed","locallyEdited","conflicts","removed","notAtTarget","ownedElsewhere","legacyBaseline","ambiguous":[{"name","paths"}],"only","keptBack","leftOut","items","undo","diff"}` |

`broken` names artifacts whose files in the store are missing or can't be used; with `agent` and `file` it is that file of the agent that can't be read. `status`, `diff` and `sync` leave those out, do the rest, and exit 1.

`--json` on `sync`/`update`/`source pin` requires `--dry-run`, so a tool can never write by accident. In a plan, `held` is whether the source is held once applied (a held source skipped by `update` has `held: true`, `target: null` and empty lists), `back` counts the commits a pin goes back, `removed` lists items gone from the tracked ref (your copy stays, its `origin` becomes `dropped-by:<source>`) and `notAtTarget` lists skills a pin's target lacks, which stay the source's.

### Aliases — reuse a skill under your own name

If a source ships a skill whose name you already use (or you just want your own naming), import it under an alias — the artifact remembers its real upstream name and keeps tracking it on every update and upstream diff:

```bash
loadout source add git@github.com:acme/team-skills.git --alias plan=team-plan
# or after the fact, for a skill that was skipped at add time:
loadout source import team-skills plan --as team-plan
loadout update            # shows: ~ update skill plan (as team-plan)
loadout diff team-plan --upstream
```

### Write safety

Store metadata (`loadout.yaml`, `sources.lock.yaml`, install state) is written atomically — a crash mid-write can never leave a corrupt half-file. Store mutations take a machine-local lock, and read the store again once they have it, so commands, the dashboard and `loadout serve` can all be used at the same time without losing an entry. The second one waits (up to 20 seconds, then it names the program it waited for); the lock of a program that was killed is gone with it. Every update or bundle import that overwrites store files snapshots them first (`loadout restore` lists these under the `source-update` / `bundle-import` triggers) — no snapshot, no write.

### Knowing when there is something new

loadout remembers what the last check of your sources found, on this machine only and never in the store. `loadout check`, `loadout update` and the web UI's check renew it; what you take, refuse or remove afterwards no longer counts.

- **In a terminal**, `loadout status` and `loadout sync` end with one line, like `2 updates from your sources (checked 3 h ago): loadout update`. After a week it only says how long ago the last check was. They don't ask the network for it unless you switch that on (below), and `--json` and piped output don't have the line.
- **In the web UI**, *Sources* in the menu shows how many updates wait, or a quiet "new" when there are only new items.
- **Opening the web UI can check your sources**: at most once a day in the background, and when you open the Sources page. It contacts only the repos you follow and takes nothing. The switch for it is on the Sources page; it holds for this machine, and for [the panel in Grove](#in-grove) too.

To have `status` and `sync` check by themselves, switch it on in `~/.config/loadout/config.yaml` (off by default):

```yaml
updates:
  checkOnRun: true     # in a terminal, check after the command's own output
  intervalHours: 24    # at most this often; 24 is the least
```

That check may take 5 seconds, takes nothing, and says nothing when you are offline.

### In Grove

Grove can show loadout in a panel: the repos you follow, whether an update is ready, what a sync would do, and forms to follow a repo and to share. How many updates wait stands beside the panel's name in Grove, also before you open it. The plugin file for it is [`docs/grove/grove-plugin.json`](docs/grove/grove-plugin.json), an example of what the panel gets is [`docs/grove/panel.json`](docs/grove/panel.json).

- **It asks your repos once a day.** The plugin file runs `loadout panel --json --check`, which asks the repos you follow what is new: at most once a day, together with the check of the web UI, and after a failed try not again for an hour. It takes about 5 seconds at most, and changes nothing in your store or your agents. When you are offline, the last known state shows.
- **When a repo says "takes too long to look at here"**, 5 seconds were not enough, often because the repo is large. Run `loadout check` once (the button *Check for updates*): it takes more time for it, and afterwards only what is new has to be downloaded.
- **It never asks for a password.** Git and ssh are told to fail instead. Other programs they use can still open a window of their own: a locked keyring, an SSH agent that asks each time, or a security key. A repo that only your SSH agent opens can't be reached this way: *Check for updates* does it in a terminal.
- **To switch that off:** `loadout serve`, *Sources*, *Check for updates by itself*. It is one switch for the web UI and the panel, on this machine.
- **Follow a repo:** its address, and a name if you like. This runs `loadout source add` in a terminal, which takes its items into your store at once. Your agents get them with the next sync, which asks.
- **Share:** pick an item and a repo, or one you shared with before. This runs `loadout share`, which shows everything that would go out and asks before it commits and again before it sends.
- Without `--check`, `loadout panel --json` only reads what is on this machine. It asks no repo, writes nothing, and ends with exit code 0 also when something is wrong: the panel then says what, and which command tells more.
- A button starts a normal loadout command in a terminal. What changes your agents or a repo shows its plan and asks there, as always; no button answers for you. The plugin file needs a Grove that knows the number beside a panel's name; Grove 0.2.7 and older have no plugins.

## The wizard — conventions in, artifacts out

`loadout wizard` interviews you about what you build (app types, languages, toolchain, docker), your **engineering conventions** (lefthook git hooks, linters, branching model, commit convention, PR-title convention), your **testing strategy** (which levels are mandatory — unit/component/integration/e2e — per framework and runner, plus a mocking policy) and whether you want **spec-driven development** and **cross-agent context handoff**. Wherever the built-in options (Go, TypeScript, Python; a handful of package managers, linters, unit-test runners) don't cover your stack, an "Other" free-text field takes any custom value straight into the generated docs. It generates ready-to-sync artifacts:

- `core`, `toolchain`, `conventions`, `testing` instructions (managed blocks in every agent's instruction file)
- `custom-instructions` — your own house rules, one per line, only generated when you add at least one (see below)
- a `commit-and-pr` skill — commit/branch/PR rules with the validation regex, plus a ready `lefthook.yml` in its references
- a `linting` skill with run/fix commands per linter, and `docker-workflows` if you use docker
- `/plan` + `/spec` commands and an `sdd-workflow` skill (light or full spec templates)
- `/handoff` + `/resume` commands and a `context-handoff` skill (see below)

**Custom instructions** — the Standards station has a `standards.custom` field for house rules that don't fit the built-in questions (e.g. "always write tests before fixing a bug"). In the CLI it's a multiline field, one instruction per line; in the web Builder it's a row editor — type one, press Enter, click a row to edit it in place, delete rows individually. Any row can be saved to a store-wide **instruction library** (`store/library/instructions.yaml`) and re-added with one click in a later wizard run, so you don't retype the same house rules for every project. Library entries can be organized into **groups** (`store/library/groups.yaml`) — name a set of entries once, then add the whole set to a wizard run in one click instead of picking each individually. The web UI's **Library** page is the dedicated place to browse, search, delete, and manage groups; entries are content-addressed, so the library never offers renaming an entry in place — delete and re-add if the wording needs to change.

Non-interactive: `loadout wizard --preset go-cli --yes` (presets: `go-cli`, `web-app`, `sdd`) or `--answers answers.yaml`. Existing artifacts are never overwritten — the wizard skips them. Everything generated is plain markdown in the store — edit freely, it's yours.

**Name the commands and skills yourself** — `/spec`, `/plan`, `/handoff`, `/resume` and the `sdd-workflow` skill each have a naming question (e.g. rename `sdd-workflow` to `fe-sdd-workflow` for a frontend-specific flow). Every generated cross-reference (the workflow skill mentioning `/plan`, the resume command's description, and so on) uses the name you chose — nothing is left pointing at the old one.

**Namespace prefix — safe by default** — the Naming station's prefix defaults to `ld`, so an untouched questionnaire generates `/ld-plan`, `/ld-spec`, `/ld-handoff`, … and never masks an agent's built-in `/plan` or `/resume` by accident. Set your own prefix (e.g. `af` → `/af-plan`) or clear it for bare names — the prefix applies to every *defaulted* command/skill name at once, and an explicit per-name rename always wins over it. The web Builder shows the exact resolved name live under each field (`→ installs as /ld-plan`). Whenever a generated (or scaffolded, or imported) command/skill name would shadow a built-in, loadout prints an advisory `!` warning — in the wizard, `loadout new`, `loadout bundle import`, and `loadout doctor` — but never blocks it: shadowing is allowed when you mean to. (Dot names like `ld.plan` aren't possible — agents only accept lowercase letters, digits and dashes.)

**Tell it how aggressively to change your codebase** — `sdd.changeScope` (minimal / balanced / thorough) becomes a "Change scope" section in the generated `sdd-workflow` skill: *minimal* scopes every change to the fewest files, insists on reusing existing code over duplicating it, and favors several small reviewable PRs; *thorough* allows broader changes when they clearly help; *balanced* (default) is the middle ground.

**Crash-safe by design** — `/plan` writes a checkbox-tracked plan file to disk next to the spec; a killed session (crash, restart, laptop closed) loses nothing, because `/resume` reads that file — not the conversation — and continues at the first unchecked step:

<p align="center">
  <img src="docs/assets/sdd-demo.gif" alt="A live Claude Code session: /spec drafts a spec, /plan writes a persistent checklist to disk, the session is killed, and a brand-new session's /resume reads the same file and keeps going" width="820">
</p>

## Spec-driven development — checklists agents can't lose

`loadout spec` manages numbered specs (`docs/specs/NNN-<name>.md`) whose checklist steps carry stable IDs, so completion state survives rewording, reordering, restarts and agent switches:

```markdown
- [ ] wire the adapter <!-- sdd:wire-adapter -->
```

```bash
loadout spec init checkout-flow      # claims the next number, scaffolds the template
loadout spec check 001 wire-adapter  # the completion loop — idempotent, byte-preserving
loadout spec status --require-complete   # CI gate: non-zero while steps are open
```

Where the checklist lives is per-project (`docs/specs/sdd.yaml`):

- **`backend: local`** (default) — state lives in the spec file itself.
- **`backend: github`** — one tracking issue per spec. `init` opens it, `check` and `uncheck` mark a step in it, `sync` replaces its text. Each names the issue and the repository (`repo:` in `sdd.yaml`, or `origin`) and asks first; `--yes` skips the question, and without a yes nothing changes and the command fails. Labels are configurable. Requires the [`gh` CLI](https://cli.github.com) — loadout shells out to it, so your existing auth just works and loadout never stores a token. `loadout spec sync` reconciles file ↔ issue: structure always flows local → GitHub, while check-state divergence is reported and only resolved with an explicit `--from-local` / `--from-github` — never guessed.

The `sdd` wizard preset (`loadout wizard --preset sdd`) installs `/spec`, `/plan` and the `sdd-workflow` skill into every agent, all instructing the same loop: scaffold via `spec init`, mark steps with `spec check` the moment they're done, resume from `spec status`. One tested code path instead of four agents hand-editing checkboxes. `loadout spec` only touches project files — never the store or agent homes.

The wizard's spec-driven section also asks **where spec checklists live** (`sdd.backend`: local files or GitHub issues) — the generated `/spec` command, `sdd` instruction and workflow skill then all point at the matching `loadout spec init` invocation (`--backend github` when the team tracks specs in issues), in the CLI questionnaire and the web Builder alike.

## Profiles — reuse your answers across projects and teams

Presets (`go-cli`, `web-app`) are built in and read-only. Profiles are yours: save any wizard run's answers under a name, reuse them for the next repo, or commit them so your whole team starts from the same conventions.

```bash
loadout wizard --preset go-cli --save-profile acme-backend --yes   # save while generating
loadout wizard --profile acme-backend --yes                        # reuse it elsewhere
loadout profile list                                                # see what's saved
loadout profile show acme-backend                                   # print its answers
loadout profile rm acme-backend                                     # delete it
```

Profiles live at `store/profiles/<name>.yaml` — plain YAML in the canonical store, so they travel with it through git or a bundle. The web Builder has the same picker next to the preset chips, plus a "Save as profile" action on the review step. (Profiles save a whole answer set; the instruction library above saves individual custom-instruction lines — the two are independent and can be used together.)

## Loadouts — switch your active artifact set

A profile saves wizard *answers*; a **loadout** saves the *artifact set itself* — which skills, instructions, commands, hooks and settings are actually active. `loadout loadouts switch <name>` is a real switch: it installs everything the target loadout has, and **removes** whatever was previously installed but isn't in it — not just an additive sync.

```bash
loadout loadouts save frontend demo style   # save named artifacts as a loadout
loadout loadouts list                       # see what's saved (marks the active one)
loadout loadouts show frontend              # print its artifact list
loadout loadouts switch frontend            # install it, remove what's not in it — asks first
loadout loadouts rm frontend                # delete the definition only, never installed artifacts
```

The first time you touch the feature, loadout auto-saves a `default` loadout — a frozen snapshot of everything that was in the manifest at that moment — as a safety net you never have to think to create. `default` can never be saved over or removed, so `loadout loadouts switch default` is always there as a way back. `rm` only ever deletes a saved loadout's *definition*; real removal from agent homes only happens through `switch`, which always shows a plan and asks before writing.

Hooks, settings and MCP servers leave the shared files again when you switch away, except values you edited and values another installed artifact also sets.

## Context handoff — continue anywhere

Session context dies with the session. The wizard's continuity artifacts standardize the fix across every agent:

- `/handoff` — the agent dumps a structured handoff (goal, current state, decisions, next steps, gotchas) to `.agents/context/handoff.md` in the project.
- `/resume` — any agent (Claude Code, Codex, Gemini CLI, …) reads it, verifies it against git state, and continues.

Dump from Claude Code, resume in Codex. Or restart tomorrow and pick up exactly where you left off.

## AI drafting — powered by the agents you already pay for

If you're logged into Claude Code, Codex, Antigravity or Gemini CLI, loadout can use them headlessly — no API keys, it rides your existing plan:

```bash
loadout new skill release-notes --ai "draft release notes from merged PRs since the last tag"
loadout wizard --preset web-app --ai        # deepens testing/conventions/toolchain for your exact stack
loadout agents                               # HEADLESS column shows what's available
```

Reliability model: deterministic templates are always the base (offline, reproducible); AI output is validated (a drafted skill with any `loadout lint` error is rejected) and shown in full (as a diff when it replaces a file) before the same question as everything else. `--runner claude|codex|agy|gemini` picks the agent explicitly.

The agent is only meant to answer, so it starts in an empty folder with every limit its program offers. What a program can't switch off, loadout tells you, and asks before starting it (`--yes` prints it too):

| Runner | Tools | Your MCP servers | Your hooks | Saved session |
|---|---|---|---|---|
| `claude` | none | off | off | none |
| `codex` | no shell, read-only; a few built-ins such as sub-agents stay | off | off | none |
| `gemini` | none | off | **still run** | saved in `~/.gemini` |
| `agy` | denied by rules, not verified | **still start** | **still run** | may be saved |

Your personal instructions and what your organisation manages centrally can still apply.

## The web UI

`loadout serve` opens the armory in the browser (embedded in the binary — no separate install), wearing the AxeForge family look (forge flavor): overview with per-agent drift counts, store browser, drift matrix with inline diffs, sources (follow a repo; whether it has something new shows by itself, and nothing changes until you take the update), a dedicated **MCP** page for defining MCP servers as store artifacts (transport, `${VAR}`-placeholder env/headers — literal secrets are rejected before anything is written), one-click bundle export and import, the **Builder** — the wizard as a multi-step form where every command/skill name question shows a live "installs as `/name`" preview (namespace prefix applied, built-in shadowing flagged), a dedicated **Library** page for browsing/searching/deleting custom instructions and managing groups, and a dedicated **Share** page for picking exactly what to share. Applying changes is a visible two-step ritual: a docked pending bar → review the exact plan → apply. The apply endpoint only accepts a token minted by the plan you just reviewed, so the no-silent-writes promise holds over HTTP too.

`serve` prints the address to open, for example `http://127.0.0.1:4600/#3f…`. The part after `#` is a key, new on every run; a browser never sends it to a server. The page takes it out of the address bar, keeps it in its own storage, which no other port of your machine can read, and sends it with every call, so new tabs and reloads work until the server stops. There is no cookie. Without the key the API answers nothing, and the page only says to open the printed address, as it does for an old bookmark. Don't share the address while the server runs.

The server listens on `127.0.0.1:4600` (`--addr` or `LOADOUT_ADDR`; port `0` picks a free one). It also refuses:

- requests whose `Host` isn't the address it serves (through an SSH tunnel, use the same port on both sides);
- writes coming from any other web page;
- bodies that aren't `Content-Type: application/json` (bundle uploads may also be multipart), or are over 4 MB (50 MB for bundles).

Diffs in the UI show only what loadout changes: other keys of a settings or MCP file are counted, not shown, text outside loadout's block is left out, and secrets read `***`.

Scripts send the same key as a header, and JSON as such:

```bash
KEY=${ADDRESS#*#}        # of the printed address
curl -H "Authorization: Bearer $KEY" http://127.0.0.1:4600/api/status
curl -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' -d '{}' http://127.0.0.1:4600/api/sync/plan
```

With an `--addr` other machines can reach, `serve` prints a warning: nothing is encrypted on the way, so whoever can listen in on the network can read the address and change your store. It then answers to its IP address, or to the name you gave in `--addr`.

UI development: run `loadout serve --dev` next to `pnpm dev` in `web/`, and open the second address it prints. `--dev` also accepts pages served from other localhost ports.

## Bundles — share your whole setup

```bash
loadout bundle export --archive          # → team-kit.loadout.tar.gz
# send it to a teammate / new machine
loadout bundle import team-kit.loadout.tar.gz   # shows the merge plan, asks
loadout sync                                    # installs into their agents
```

A bundle is the store tree plus `bundle.yaml` metadata — a plain directory by default (commit it to a repo) or a single archive with `--archive`. Import never merges silently: new artifacts and unregistered sources are listed, ID conflicts are skipped unless you pass `--on-conflict overwrite`, and nothing happens without confirmation. Saved wizard profiles and the custom-instructions library travel with the bundle too — new profiles are added, conflicting ones follow the same `--on-conflict` policy as artifacts, and library entries always merge (they're deduplicated by content, so re-importing one is a safe no-op).

By default `bundle export` packages the whole store. To share less, pass any of `--artifacts`, `--profiles`, `--library` (repeatable, e.g. `--artifacts demo --artifacts style`) and the export contains exactly what you listed instead:

```bash
loadout bundle export --archive --artifacts demo --profiles acme-backend   # → just those two, nothing else
```

`--sources` additionally includes `sources.lock.yaml` in a selective export (it's always included in a full, unfiltered one).

For sharing a small selection somewhere text-shaped — a gist, a doc, a chat message — `--flat` writes one self-contained YAML document (`apiVersion: loadout-config/v1`) instead of a directory or archive:

```bash
loadout bundle export --flat --artifacts demo --profiles acme-backend -o config.yaml
loadout bundle import config.yaml --yes   # same merge plan/apply path as any other bundle
```

A bundle that unpacks to more than 256 MB or 20,000 files is refused. `bundle import` auto-detects the input shape (directory, `.tar.gz`, or flat YAML) from content, not the file extension, so there's no separate import command to remember.

The web UI covers the same import flow: from the dashboard's "share" section, either upload a bundle file (`.loadout.tar.gz` **or** `.loadout.yaml`) or paste a flat YAML document directly into a textarea, review the plan (new / conflicting / identical artifacts, new sources, plus any reserved-name warnings), toggle skip-vs-overwrite for conflicts, and confirm — then run a sync to install into your agents. Directory bundles (the non-`--archive` export) are import-able from the CLI only. For picking exactly what to share instead of exporting everything, the dashboard's share section links to a dedicated **Export** page: chip-select artifacts (grouped by kind, with per-kind and select-all shortcuts), profiles, and library entries or whole groups, then either download a `.loadout.tar.gz` or render a copyable/downloadable flat YAML document.

## Supported agents

| Agent | Skills | Instructions | Commands | Hooks | Settings | MCP |
|-------|--------|--------------|----------|-------|----------|-----|
| Claude Code | ✔ `~/.claude/skills/` | ✔ `CLAUDE.md` block | ✔ `commands/` | ✔ script + `settings.json` merge | ✔ JSON merge | ✔ `~/.claude.json` / `.mcp.json` |
| Codex | ✔ `~/.codex/skills/` | ✔ `AGENTS.md` block | ✔ as skill | ✔ script + `hooks.json` merge | — (`config.toml` merge parked: comment-preserving TOML needed) | — (same TOML blocker) |
| Gemini CLI | ✔ `~/.gemini/skills/` | ✔ `GEMINI.md` block | ✔ as skill | ✔ script + `settings.json` merge | ✔ JSON merge | ✔ `settings.json` merge |
| Antigravity | ✔ `~/.gemini/antigravity-cli/skills/` | ✔ shared `GEMINI.md` | project-scoped (roadmap) | — | — | — (config path unverified, roadmap) |
| Cursor | ✔ `~/.cursor/skills/` | project-scoped `.mdc` rules (roadmap) | ✔ as skill | ✔ script + `hooks.json` merge (not run yet) | — | ✔ `mcp.json` / `.cursor/mcp.json` |

Commands render "as skill" on agents whose slash commands are backed by the Agent Skills standard. Unsupported cells show as `n/a` in `loadout status` — nothing is silently skipped.

### Hooks

`loadout new hook fmt` writes a hook that finds the files an agent edited, whichever agent it is. `hook.yaml` says when it runs, and loadout translates that for each agent:

```yaml
event: post-tool        # pre-tool | post-tool | prompt-submit | stop
matcher: Edit|Write     # Claude Code's names of tools, with | between them; leave it out for all
timeoutSeconds: 30
script: run.sh
```

| | Claude Code | Codex | Gemini CLI | Cursor (not run) |
|---|---|---|---|---|
| Events, in that order | `PreToolUse`, `PostToolUse`, `UserPromptSubmit`, `Stop` | the same | `BeforeTool`, `AfterTool`, `BeforeAgent`, `AfterAgent` | `preToolUse`, `postToolUse`, `beforeSubmitPrompt`, `stop` |
| `Bash` | `Bash` | `Bash` | `run_shell_command` | `Shell` |
| `Edit`, `Write` | `Edit`, `Write` | `apply_patch` | `replace`, `write_file` | `Write` |
| `Read`, `Grep` | the same | not known | `read_file`, `grep_search` | `Read`, `Grep` |
| `Glob` | the same | not known | `glob` | not known |
| `WebFetch`, `WebSearch` | the same | not known | `web_fetch`, `google_web_search` | the same |
| Any other tool | as you write it, patterns too | said by name, not installed | said by name, not installed | `Task`; others said by name, not installed |
| Command in the input | `.tool_input.command` | `.tool_input.command` | `.tool_input.command` | `.tool_input.command` |
| Edited file in the input | `.tool_input.file_path` | only inside the patch in `.tool_input.command` | `.tool_input.file_path` | `.tool_input.file_path` |

The script runs directly, without loadout in between, and gets the agent's own JSON on stdin. `.cwd`, `.hook_event_name`, `.tool_name` and `.prompt` are called the same everywhere. For a script that works in every agent:

- `exit 0` goes on, `exit 2` with the reason on stderr blocks, and `exit 1` goes on with a warning. Use no other code: Gemini CLI takes any other one as a block.
- Print nothing on stdout. In a `stop` hook, Codex counts plain text there as an error.
- A `stop` hook that always ends with 2 never lets the agent finish: check `.stop_hook_active`. In Gemini CLI, blocking there runs the `prompt-submit` hooks again.

A guard is as short as this:

```bash
#!/usr/bin/env bash
command -v jq >/dev/null || { echo "guard needs jq" >&2; exit 2; }
case $(jq -r '.tool_input.command // ""') in
*"push --force"*) echo "no force pushes here" >&2; exit 2 ;;
esac
```

- **Who doesn't get it is said**, in `sync`, `status`, the terminal UI and the web review:

  ```text
    ~ not for antigravity: hook guard — a script can't block there the way it does elsewhere, so a guard would let everything through without a word
    ~ only partly for codex: hook log — loadout knows no tool there for Read
  ```

- **Codex asks you to trust each hook**, and skips it until then: open Codex and type `/hooks`. It ties that to the hook's place in `hooks.json`. So loadout adds its own at the end, changes them where they are, and tells you when some moved because one before them was removed. loadout never marks a hook as trusted. Codex doesn't notice when only the script changes; loadout asks you then.
- **Nobody has run loadout's hooks in Cursor yet.** What it does here comes from its documentation and code, and `sync` says so when the first hook goes there.
- **Cursor also runs Claude Code's hooks**, those in the usual `~/.claude/settings.json`, unless that is switched off in its settings. So that a hook never runs twice, Cursor gets the same command as Claude Code, and starts the same script. When Claude Code isn't there, `CLAUDE_CONFIG_DIR` names another folder, or Claude Code's copy won't be the store's version after the sync (you edited it, say), Cursor gets a copy of its own. A hook that Cursor doesn't get from loadout may still run there this way, and `sync` and `status` say it.
- **An entry never stays without its script.** An entry is written after its script and taken out before it, because Gemini CLI blocks its tools when the script is missing. If you changed an entry, `rm` leaves it and its script, and says so. If you changed the script, or something else stands in its place, the entry isn't written or changed either: what the question shows is what runs.
- **Coming from 0.3.0:** a hook for all agents now also goes to Codex, Gemini CLI and Cursor, so `sync` asks for it again and names the agents. With `sync --yes` it stays out there, and the command ends with an error, until you add `--allow <name>`.
- On Windows only Claude Code gets hooks for now.
- To choose the agents a hook is for, set `targets` for it in the store's `loadout.yaml`. If another agent has it already, `sync` and `status` say that it still runs there and how to take it out.

### Agents with a moved folder

loadout uses the folder the agent itself uses in your shell:

| Variable | Agent folder |
|----------|--------------|
| `CLAUDE_CONFIG_DIR=/path` | `/path` for everything, including `/path/.claude.json` for MCP servers |
| `CODEX_HOME=/path` | `/path` |
| `GEMINI_CLI_HOME=/path` | `/path/.gemini` |

Unset or empty means the default folder. The value must be a full path: agents don't expand a literal `~` and look up a relative path from wherever they are started, so loadout skips the agent and says why. A folder that doesn't exist is reported and not created. `loadout serve` keeps the environment it was started with.

`agents`, `status` and `sync` name the folder when a variable chose it. Install records are kept per folder, so one Claude folder never looks installed or drifted because of another. Installs in a folder that isn't in use are named and left alone:

```
$ CLAUDE_CONFIG_DIR=$HOME/.claude-personal loadout status
...
  ~ claude-code uses /home/you/.claude-personal (set by CLAUDE_CONFIG_DIR)
  ! claude-code: installed earlier in /home/you/.claude and not used here, left as is: guard, review
```

To clean up the old folder, uninstall with that folder in use and keep the store: `env -u CLAUDE_CONFIG_DIR loadout rm --keep-store guard review`.

## Roadmap

See [ROADMAP.md](ROADMAP.md) — all adapters, external skill sources, shareable bundles, a guided builder wizard (including engineering-conventions and spec-driven-development presets), TUI and an embedded web UI.

## Development

**With Nix (recommended):** install [Nix](https://nixos.org/download) and
[direnv](https://direnv.net), clone, then `direnv allow` (or `nix develop`
without direnv). The flake's dev shell brings the exact toolchain CI uses (Go,
golangci-lint, gofumpt, goimports, Node, pnpm, lefthook, structlint, dupehound,
gauntlet, gitleaks, shellcheck, actionlint, goreleaser, gh) and installs the git
hooks. Versions are pinned in `flake.lock` (Go itself in `flake.nix`, the same as `toolchain` in `go.mod`); bump them with `nix flake update` in a PR
of its own. The shell covers Linux (x86_64, arm64) and Apple Silicon Macs;
nixpkgs no longer builds for Intel Macs, which use the plain-Go path below.

**With only Go:** `make build` and `make test` need nothing else. Hooks
(`go install github.com/evilmartians/lefthook@latest && lefthook install`) skip,
with a one-line note, any check whose tool is missing; CI still runs it.
`make build-web` needs Node and pnpm.

The pre-push hook and CI fail on duplicated code that isn't in `.dupehound-baseline.json`
(what existed when it was written). Fix the copy, or accept it by rewriting the file:
`dupehound scan --write-baseline .dupehound-baseline.json`.

```bash
make build              # build bin/loadout
make test               # unit tests (race)
make test-integration   # end-to-end CLI tests against a temp HOME
make ci                 # tidy + lint + test + build
make gauntlet           # the PR's quality gates against origin/main (Nix shell)
make vuln               # govulncheck: fails on a vulnerable dependency loadout calls; lists
                        # Go standard-library findings (fixed by a newer Go: raise it in flake.nix and go.mod)
```

## License

MIT
