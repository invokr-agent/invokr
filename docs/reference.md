# Invokr reference

Detailed reference for every feature, command, and subsystem. The quickstart lives in [README.md](../README.md); this is the long-form index.

# Reference

Config lives in `~/.invokr/config.json` (written by `setup`) and environment
overrides use the `INVOKR_` prefix — the on-disk names predate the rename and
are kept for compatibility.

## Commands

Command output is rendered for a human on a terminal and plain everywhere else
— see [docs/cli-output.md](docs/cli-output.md). Group commands act on a bare
invocation: `invokr sessions` is the history view,
`invokr jobs` lists jobs, `invokr config` prints the effective config.

```bash
invokr agent                 # interactive TUI (default)
invokr --resume              # pick a session from a menu, then resume it in the TUI
invokr --resume <id>         # resume a specific stored session in the TUI
invokr --last                # resume the most recent session in this directory
invokr exec "prompt"         # one-shot, non-interactive; --json emits a JSONL ledger
invokr exec --last "prompt"  # continue the most recent session (or --resume <id>)
invokr sessions              # history view; search/show/rm to drill in, --json to script it
invokr acp                   # run the agent as an ACP agent over stdio (editor or agent-relay)
invokr jobs                  # scheduled-job store: add/list/rm/purge/run (add takes --allow <tier>)
invokr index                 # build the optional retrieval tool's index of .md/.txt files; `index status` reports it
invokr doctor                # diagnose provider, model, sandbox, interpreters, MCP
invokr provider              # list/install verified model-provider binaries; set-key stores credentials
invokr config                # print effective config (secrets redacted); profiles/use switch profiles
invokr version               # same as --version
invokr completion <shell>    # print the completion script for bash, zsh, fish or powershell
invokr setup                 # first-run configuration
```

## Exec JSONL ledger

`invokr exec --json` writes one JSON object per line to stdout: `thread.started`
(the session the run owns), `item.started` / `item.completed` / `item.progress`
and `error` for tool calls, `notice`, `turn.completed`, `system_prompt`, `reasoning`,
and finally `thread.completed` with the answer, model, usage and outcome ledger. `usage`
is emitted after every model call with the turn's running token usage, so a caller
can meter the context window while the run is still going: the context window is
set and the session is priced the way `thread.completed` will report it. Like the
other observation-only types it carries no `item` and no thread outcome, and it
never changes the final per-turn usage. Events from a delegated subagent's session
(its runner shares the bus) stay out of this ledger.

## Exit codes

`invokr exec`, `invokr jobs run` and a prompt piped into `invokr` exit with:

| Code | Meaning |
|---|---|
| 0 | The run finished with the model's own answer. |
| 1 | The run failed, or a tool call was refused. |
| 3 | The run stopped before it was done: turn, token, cost or time limit, repeated calls, or no usable answer. `stop_reason` in the ledger names which. |

An unknown name in `--allow` or `--tools` is refused before the first request,
with the valid names. Off a terminal, or with `NO_COLOR` set, the output carries
no colours or control codes.

## Approvals

An interactive run that spends its turn budget (`max_turns`, default 40) asks the approval panel `turn budget spent (40/40, last progress turn 38). Continue 40 more?` with y or n only (Esc stops; there is no `always`, since each grant is one batch), while ACP, `exec`, jobs and piped plain mode never ask.

`exec` (including `--resume`/`--last` runs) auto-denies tool approvals by
default. Opt in
with `--allow <tier>` (repeatable; `--allow read-only` covers the read-only
tiers) or `--allow-all` (approves everything — unattended arbitrary tool
execution). Neither combines with `--mode`. A refused call is reported once,
with the flag that allows it, and the run exits non-zero. `jobs add` takes the same
`--allow <tier>`/`--allow-all` flags.

In the TUI, `@` and tab attach a file; an image is attached as
`[image 1: name, size]`, as is one whose path you paste or drop, or one you
paste from the clipboard with `ctrl+v`.

Background commands show as `N running (/ps)` in the status line, and a line in
the chat says when one ends. `/ps` lists them, `/ps log <n>` shows the end of a
log and `/ps stop <n>` ends one.

In the TUI, batched approvals collect in one panel. Keys:
`y` yes, `a` always, `n` no, `v` details, `Y` yes all, `N`/`esc` no all.
`a` stores a standing grant for 24 hours in this project, so it also covers later calls.
`↑/↓` move between requests. A key decides only 0.3 s after a change of the panel or another key, and 1 s after typed text. Shift+Tab cycles Manual → Auto → Plan; `/mode manual|auto|plan`
selects one directly. Auto approves workspace edits
and confined execution. Plan permits inspection and verification with read-only
sources. Ctrl+O → Auto mode sets whether publishing and network ask in Auto.
`/reads workspace|ask` sets whether `read` and `file_search` may reach paths
outside the workspace for this session; with `ask` every such read prompts in
every mode, and `a` grants the containing directory for 24 hours in this project. Persist it with
`workspace.reads` (`INVOKR_WORKSPACE_READS`), Ctrl+O → Setup, or `invokr setup`.
`--mode auto` and `--mode plan` also work with `exec`, which denies any remaining
interactive approval requests. Modes reset on launch, including resumed sessions.
In a non-git workspace, Auto removes a newly created root `.git` directory and
fails the call, so root `git init` cannot succeed. Initialize the repository in
Manual mode or your terminal before switching to Auto.
`--yolo` is CLI-only, bypasses Invokr approval/sandbox/workspace restrictions,
keeps explicit denials, and displays a permanent warning until restart.
Standing grants (`~/.invokr/grants.json`) make a narrow, expiring
auto-approval persistent — see the security model page.

## Configuration

These are the settings that matter. They go into `~/.invokr/config.json`
(`provider.model` is `{"provider": {"model": ...}}`); a variable wins over the
file, and a flag over both.

| Key | Variable | What it does |
| --- | --- | --- |
| `provider.base_url` | `INVOKR_BASE_URL` | Address of the model server; `--base-url` |
| `provider.model` | `INVOKR_MODEL` | Model name; unset takes the first one the server lists; `--model` |
| `provider.api_key` | `INVOKR_PROVIDER_API_KEY` | Key for that server. `OPENAI_API_KEY` is used for `https://api.openai.com` only; to send it to another server, set `INVOKR_PROVIDER_API_KEY="$OPENAI_API_KEY"` |
| `provider.context_window_tokens` | `INVOKR_CONTEXT_WINDOW_TOKENS` | Window size, for a server that does not report it |
| `provider.reasoning_format` | `INVOKR_REASONING_FORMAT` | How a server invokr does not know takes the [reasoning level](model-options.md#reasoning-level) |
| `agent.reasoning_effort` | `INVOKR_REASONING_EFFORT` | Reasoning level for models without one of their own |
| `agent.model_options` | | Output limit, temperature and top p [per model](model-options.md) |
| `agent.n_predict` | `INVOKR_N_PREDICT` | Output limit of one reply, 16384 tokens |
| `agent.max_turns` | `INVOKR_AGENT_MAX_TURNS` | Turn budget of a run, 40 |
| `agent.max_session_cost` | `INVOKR_AGENT_MAX_SESSION_COST` | Stop at this cost; needs the prices under `provider.pricing` |
| `session_mode` | | `manual` (default), `auto` or `plan`; `--mode` |
| `workspace.reads` | `INVOKR_WORKSPACE_READS` | `ask` before reads outside the project, or `workspace` to refuse them |
| `workspace.extra_roots` | `INVOKR_WORKSPACE_EXTRA_ROOTS` | More folders the agent may work in |
| `workspace.readonly_roots` | `INVOKR_WORKSPACE_READONLY_ROOTS` | More folders the agent may read |
| `shell.allowed_commands` | `INVOKR_SHELL_ALLOWED_COMMANDS` | Commands that may run; see [Shell tool](#shell-tool) |
| `shell.env_passthrough` | `INVOKR_SHELL_ENV_PASSTHROUGH` | Variables shell commands may see |
| `tools.allowlist` | `INVOKR_TOOLS` | Offer the model only these tools; `--tools` |
| `mcp.servers` | | MCP servers |
| `memory.dir` | `INVOKR_MEMORY_DIR` | Where memory and sessions are kept |
| `ui.theme` | `INVOKR_THEME` | See [Themes](#themes) |
| `ui.notify` | `INVOKR_NOTIFY` | `off` (default), `bell` or `desktop` when a turn ends |

`INVOKR_HOME` moves `~/.invokr`. A list in a variable is separated by commas.
Every other setting is advanced: [all of them, with defaults](advanced-settings.md).

`tools.allowlist` cuts tool-selection dilution, which small models are sensitive
to: every tool stays registered, but only the named ones are offered, each with
its full schema. Unset offers every tool, but only the core set (`shell`, `read`,
`edit`, `apply_patch`, `file_search`, `git_read`, `git_write`, `tools`, `todo`)
ships its full schema each turn; the rest is listed by name and switched on
through `tools` or by its first call, with the same approvals. A tool you switch
off in `/tools` stays off for the model. `tools.core` (`INVOKR_CORE_TOOLS`) adds
tools to the core set, where they cannot be switched off. `retrieval`, the search
over `.md`/`.txt` files and memory, does not cover code and is there only when
one of the two names it.

Runtime config is centralized in `config.AppConfig`.

## Model selection

At startup Invokr checks the configured model against the provider's
`/v1/models` list, falls back to the first advertised model if it is missing, and
says so. A name given with `--model`, `INVOKR_MODEL` or `/model` is used as it is,
with a notice when the server does not list it. Inside the TUI, `/model` lists available models and
`/model <id>` switches for the session. Set the default with `INVOKR_MODEL` or
`provider.model` in config.

## Themes

The settings View tab (`ctrl+o`) lists the themes. Moving through the list
recolors the screen, `enter` keeps the theme and `esc` goes back to the old one.
The choice is remembered and shadows `ui.theme`.

| Theme | Look |
| --- | --- |
| `invokr` | the default: the terminal's own background, light or dark |
| `black` | absolute black |
| `light` | white |
| `contrast` | high contrast; done is blue and failed is orange, not green and red |
| `gruvbox` | warm and muted |
| `catppuccin` | soft and dark (Mocha) |

Set the default with `ui.theme` in config or `INVOKR_THEME`. `ui.colors` changes
single colors of that theme, for example the background of the default look:

```json
{ "ui": { "colors": { "background": "#000000" } } }
```

Your own theme is a file `~/.invokr/themes/<name>.json`. It holds only names and
`#rrggbb` colors, so it is safe to share:

```json
{
  "syntax": "nord",
  "colors": { "background": "#0b0f1a", "text": "#dfe6f5", "brand": "#7cc4ff" },
  "light": { "brand": "#0969da" }
}
```

- Every field is optional. What is left out comes from the default look, in its
  light or dark variant to match the background.
- Colors: `background`, `text`, `thinking`, `muted`, `border`, `brand`, `accent`,
  `ok`, `warn`, `error`, `notice`, `chip` (the box behind a command),
  `selection`, `diff_add`, `diff_del`, and `gradient_1` to `gradient_4`.
- `light` holds colors that differ on a light background.
- `syntax` names the stylesheet for code. A syntax theme you picked yourself wins.
- The [shipped themes](../surface/ui/themes) are files of the same kind. A file
  of yours with the same name replaces one.

A mistake in a theme leaves the default look, and the chat says what is wrong.
Themes need a terminal with 256 colors that reports its background color; other
terminals keep the default look. `NO_COLOR` turns the background off.
`invokr exec` and the listing commands always use the default look.
If Invokr was killed and the shell keeps the theme's background, run
`printf '\e]111\a'`.

## Syntax highlighting

Fenced code in an answer is highlighted by chroma. The TUI's settings View tab
lists the 64 stylesheets it ships under "Syntax theme" and applies the choice
immediately; picking `auto` goes back to following the theme. The
choice is remembered. There is no `/syntax` slash command: the theme is a
permanent preference, so it is edited where the other permanent preferences are.

Set the default with `ui.syntax_theme` in config, `INVOKR_SYNTAX_THEME`, or the
optional question in `invokr setup`. Leave it empty for `auto`. A name chosen in
the TUI shadows the configured one, on the same principle as the other view
preferences.

## Shell tool

Shell command execution is a built-in native tool, separate from dynamic toolbox
tools:

```json
{
  "shell": {
    "enabled": true,
    "allowed_commands": ["ls", "pwd", "cat", "head", "tail", "wc", "find", "grep", "rg", "git", "go", "gofmt"],
    "env_passthrough": ["MY_EXTRA_VAR"]
  }
}
```

A usable command needs two halves: an `allowed_commands` entry (may run with
approval) and a tier rule in `tools/system/shell/rules.go` (may run without
one). A command with no rule prompts on every call — run `invokr doctor` to
spot that and to get a paste-ready `allowed_commands` line for your project
type (e.g. `npm` on a Node checkout).

Shell commands do not inherit the host environment: they see only `PATH`,
`HOME`, `LANG`, `TERM`, `TMPDIR` plus anything named in `env_passthrough`, so
host secrets (e.g. `OPENAI_API_KEY`) stay invisible. Set `"isolate_env": false`
(or `INVOKR_SHELL_ISOLATE_ENV=false`) to restore full inheritance.

## Skipped servers and tools

An MCP server that does not start, a toolbox tool, skill or agent definition
that does not load, and a tool whose name is already taken are left out. The
agent, `invokr exec` (on stderr) and piped prompts say so once per start, with
the reason: `skipped MCP server "files": …`.

## Dynamic toolbox tools

Toolbox tools are auto-discovered from `toolbox/*` using HAMR-style specs.
Use the native `shell` tool for simple Unix commands, and toolbox tools for
multi-step behavior that needs Python, Node, or Go.

- metadata: `tool.json` with `name`, `description`, `example`
- runtime entrypoint: `main.go`, `main.js`, or `main.py`
- request/response over stdin/stdout JSON

See `toolbox/README.md` for the contract and
[docs/security-model.md](docs/security-model.md) for the sandbox and
supply-chain controls.

## Custom subagents

The `delegate_task` tool runs bounded child agents in isolated sessions. A task
may target a custom agent defined in `~/.invokr/agents/<name>.md`:

```markdown
---
name: reviewer
description: Read-only reviewer.
model: qwen3-coder      # optional; inherits parent model if omitted
max_turns: 4            # optional
tools:                  # optional allowlist; omit for the full tool set
  - read_file
  - file_search
---
You are a code reviewer. Only read files; never modify them.
```

The frontmatter `name`/`description`/body are required. An explicit `tools:` list
filters the subagent's tool set; an unknown agent name is rejected with the list
of available definitions. Point elsewhere with `agents.dir` in config.

## Docker sandbox

Invokr can re-exec itself inside a container before it starts, isolating the
whole agent (distinct from the per-toolbox-tool sandbox).

```json
{ "sandbox": { "enabled": true, "engine": "docker", "image": "" } }
```

- `INVOKR_SANDBOX=true` enables it; `INVOKR_SANDBOX_ENGINE=podman` selects the
  container CLI; `INVOKR_SANDBOX_IMAGE=<tag>` pins a prebuilt image (skips the
  auto-build). `INVOKR_IN_SANDBOX` is set inside the container to stop recursion.
- Whole-agent Docker mode and the per-toolbox `unshare` namespace sandbox are
  **alternatives, not layers**: enabling Docker mode disables the per-toolbox sandbox
  inside the container (`INVOKR_TOOLBOX_ALLOW_UNSANDBOXED=1`), since nested `unshare`
  fails in unprivileged containers. See ADR 0005 for details.

## ACP agent and chat relays

`invokr acp` speaks Agent Client Protocol over stdio: prompts come in as messages,
answers and tool calls go back as updates, and permission requests ask the client
(deny is the default: a failed or unanswered request grants nothing). Sessions live
only as long as the process, in the workspace invokr was started in.

Context is metered while a prompt runs, not only when it ends: after every model
call invokr sends an ACP `usage_update` (`used` = prompt+completion in context,
`size` = the provider's window). No `cost` is carried — invokr's `provider.pricing`
is currency-free while ACP cost requires a currency or unit. The prompt response
that ends the turn is unchanged by these updates.

Model, reasoning effort and approval mode are ACP config options; the mode is also
sent as a session mode for clients that only read those. When invokr titles a session,
the client gets the title in a `session_info_update`.

Telegram, Signal and Matrix are handled by [agent-relay](https://github.com/invokr-agent/agent-relay)
(v0.4.0), a separate repository that drives this command:

```sh
agent-relay setup --apply telegram
```

which writes, per transport, `"agent": ["invokr", "acp"]` — invokr carries no chat
transport, no allowlist and no messaging config of its own.

`invokr relay start|stop|status` drives that process from the shell, in the
current directory. `/relay` in the TUI reports the same status — running or not,
which directory it serves, and whether this session shares itself.

`/relay open` makes a running TUI session the one chat reaches, and `/relay close`
(with the same effect on TUI quit) undoes it:

- the TUI listens on `$XDG_RUNTIME_DIR/invokr/relay.sock` (dir `0700`, socket
  `0600`; `~/.invokr/run/relay.sock` when `XDG_RUNTIME_DIR` is unset);
- agent-relay's `agent_socket` is set to that path, or cleared with an empty
  value, and the relay is restarted for this directory (`-replace`) because it
  checks the socket at start and on reconnect only;
- connections are accepted only from a peer running as this uid, on a socket file
  and directory that deny group and other writes and belong to this uid.

A shared session is not a second one: `session/new` and `session/load` resolve to
the TUI's own session, chat turns are serialised with the human's, and a chat contact
cannot switch cwd or mode. A turn started from chat is *pinned*: only that turn's
approvals travel to the chat — nothing a turn the human at the terminal started is
offered there, so chat never sees an approval it did not raise. A call the execution
owner classified as a read (the shell's read-only tier, the code interpreter's
read-workspace tier, a native call that marks itself read-only) runs unasked; anything
that writes, execs opaquely, publishes or reaches the network is asked in the chat as
allow-once or reject-once, is also visible in the TUI's approval queue, and the first
answer wins; unanswered denies. Plan's block, standing denials and outside reads still
refuse. `relay.chat_follows_mode` (default false, `INVOKR_RELAY_CHAT_FOLLOWS_MODE`)
makes a chat turn use the session's mode, standing grants and the Auto publishing/network
toggles, exactly like a TUI turn — opt-in because it drops the boundary a hijacked
chat message is held to. See `docs/onboarding/14-relay.md` for the trust boundary in
full.

## Memory forgetting and the recall gate

Two opt-in memory extensions (both default-off, see `docs/memory.md`):

- **Forgetting** (`memory.forgetting.enabled`) — runtime memory records decay on
  an Ebbinghaus curve, are strengthened each time they are recalled, and are
  archived when retention drops below threshold. The `recall_archive` tool is
  the only way to search/restore archived records and always asks for approval.
- **Recall gate** (`memory.recall_gate.enabled`) — a cheap probe completion on
  the first message of a session decides whether long-term memory would help
  and, if so, injects a "Relevant Memory" block into the system prompt.

## Built-in memory models (Zerfoo)

Invokr embeds memories with an in-process Go model runtime
([github.com/zerfoo/zerfoo](https://github.com/zerfoo/zerfoo)) — **no
llama-server, no CGo, and no Python** — models are GGUF files loaded in-process.
**Summarization** runs on the main chat model (the provider you already
configure), not in-process, because Zerfoo's CPU decode is too slow. See
[docs/memory.md](docs/memory.md) for the full reference, model selection
rationale, and migration notes from the old `memory.llama.*` config.

Run setup and answer `yes` to "Enable built-in memory recall":

```bash
./invokr setup
```

Models are **not** downloaded at setup time; they download lazily from
HuggingFace on first use (cached under `~/.cache/zerfoo/models`). For offline
use, point at local GGUF files with the `*_path` fields/env vars.

Config:

```json
{
  "memory": {
    "zerfoo": {
      "enabled": true,
      "embedding_model": "Qwen/Qwen2.5-0.5B-Instruct-GGUF/Q8_0",
      "summarization_model": "Qwen/Qwen2.5-1.5B-Instruct-GGUF/Q4_K_M",
      "embedding_dimensions": 896
    }
  }
}
```

Environment overrides:

- `INVOKR_MEMORY_ZERFOO_ENABLED=true`
- `INVOKR_MEMORY_ZERFOO_EMBEDDING_MODEL=Qwen/Qwen2.5-0.5B-Instruct-GGUF/Q8_0`
- `INVOKR_MEMORY_ZERFOO_SUMMARIZATION_MODEL=Qwen/Qwen2.5-1.5B-Instruct-GGUF/Q4_K_M` (integration tests only; runtime summarizes via the chat model)
- `INVOKR_MEMORY_ZERFOO_EMBEDDING_PATH=/path/to/embed.gguf` (offline override)
- `INVOKR_MEMORY_ZERFOO_SUMMARIZATION_PATH=/path/to/sum.gguf` (offline override)
- `INVOKR_MEMORY_ZERFOO_EMBEDDING_DIMENSIONS=896`
- `INVOKR_MEMORY_ZERFOO_MAX_SUMMARY_TOKENS=512`
- `INVOKR_MEMORY_ZERFOO_MAX_RAW_EVENTS_BEFORE_SUMMARY=12`
- `INVOKR_MEMORY_ZERFOO_MIN_IMPORTANCE_TO_STORE=0.35`
- `INVOKR_MEMORY_ZERFOO_REQUEST_TIMEOUT_MS=120000`

When `memory.zerfoo.enabled=true`, Invokr uses vector recall automatically;
queries are embedded with query semantics and documents as passages, then ranked
by cosine similarity over Zerfoo's L2-normalized embeddings. When it is false (or
a model fails to load), recall falls back to SQLite FTS. Recall tier policy,
markdown memory filenames/limits, and result limits are internal constants.

Migrating from the old runtime: replace `memory.llama.*` config and
`INVOKR_MEMORY_LLAMA_*` env vars with the `memory.zerfoo.*` equivalents above.
There is nothing to install or build, and no `llama.cpp` checkout is needed.

## Tool result filtering (tokf)

Invokr can filter model-visible tool results through tokf when tokf is
installed and filtering is enabled. Without tokf, Invokr continues with
unfiltered tool results; it logs a warning only when `INVOKR_TOKF_BIN` names a
binary that is not there.

```bash
brew install mpecan/tokf/tokf
cargo install tokf
```

- `INVOKR_TOKF_DISABLED=true` disables tokf filtering.
- `INVOKR_TOKF_ENABLED=false` disables tokf filtering.
- `INVOKR_TOKF_BIN=/path/to/tokf` uses a specific tokf binary.
- `INVOKR_TOKF_HOME=/tmp/invokr-tokf` relocates tokf state/cache files.

## Logging

```bash
./invokr --log-level=debug                    # debug logging
./invokr --log-level=debug --log-format=json  # JSON logs
./invokr --log-level=info --log-output=invokr.log
```

`--log-filter` overrides the level for named components, in either syntax:

```bash
./invokr --log-level=warn --log-filter=agent.session=info,clients=debug
./invokr --log-level=warn --log-filter=info:agent.session,debug:clients
```

## Development

Full detail in [CONTRIBUTING.md](CONTRIBUTING.md).

```bash
make verify        # test + lint — run this before committing
make test          # go test ./...
make lint          # ./custom-golangci-lint if present, else golangci-lint run ./...
make lint-ci       # build the custom linter from .custom-gcl.yml, then run it
make analyze       # code-size/complexity report (writes ./size-report.html)
gofmt -w . && go mod tidy
```

CI is Woodpecker (`.woodpecker/{lint,test,e2e,pr-metrics}.yml`), gated on
PRs/pushes to `main`: `lint` runs the custom linter (`make lint-ci`), `test`
runs `make test`, `e2e` runs `make e2e`, and `pr-metrics` posts a code-size/
complexity diff as a PR comment; `loc-budget` checks `.loc-budgets.json` on PRs and
resyncs it on `main`. Lint enforces complexity budgets (gocyclo
≤12, gocognit ≤15, funlen 80/50, dupl). The hard implementation-LOC budget lives in
`.loc-budgets.json` — large features can fail CI on size alone. `_test.go` files
are exempt from the complexity linters.

The live e2e tier drives the real agent against a running model server:

```bash
./e2e-live.sh                       # whole live tier
./e2e-live.sh -run TestLiveD12 -v   # one case
```

The README demo GIF is reproducible with `make record` — see
[docs/assets/record/](docs/assets/record/README.md).

## File editing

The native `edit` tool accepts `path`, an `edits` list, and optional `dry_run`
and `delete` flags. Use the list even for one replacement:

```json
{"path":"config.go","edits":[{"old":"timeout = 10","new":"timeout = 30"}]}
```

Put several changes to the same file in one list. Each entry contains `old`,
`new`, and optional `replace_all`. Replacements apply in order against the
updated content; a failed entry prevents the entire call from being written.
Keep each `old` small but unique, and merge overlapping changes.

A single entry with empty `old` creates or overwrites the whole file, including
an empty file. `dry_run: true` validates without writing. To delete a file,
use `{"path":"config.go","delete":true}` without edits.

This replaces `edit_file`; explicit tool allowlists must use `edit`. Top-level
`old`, `new`, `replace_all`, and their former aliases are rejected. Existing
saved conversations can still contain the old calls, but new calls must use
the current name and argument shape.
