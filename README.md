# Goru v2 — Unified Go Agent Kernel & Terminal Coding CLI

Goru is a single-repo, pure-Go (`CGO_ENABLED=0`) Agent platform that powers two first-class scenarios from one shared core runtime:

1. **Terminal Coding CLI (`goru`)** — Interactive Bubble Tea v2 TUI, headless scripting (`-p`), ACP editor server (`goru acp`), and Web Terminal Chat (`goru serve`).
2. **Business Agent Kernel (`goru-server` / `goru serve` / `goru rpc` / `pkg/goru` / `sdk/python`)** — Multi-session HTTP + SSE + WebSocket server, embedded Web Terminal UI, bidirectional JSON-RPC 2.0 over stdio, Go SDK, and zero-dependency Python glue SDK.

## Capabilities

- **Providers & Easy Login**: First-class native streaming SSE adapters for **DeepSeek**, **OpenAI**, and **Anthropic** (plus any OpenAI-compatible endpoint) with classified exponential-backoff retry & `Retry-After` support. Run `goru login` or type `/login` in the TUI to pick DeepSeek, OpenAI, or a custom OpenAI-compatible endpoint; the wizard chooses a model and, for reasoning models, a thinking level. Credentials are saved atomically with `0600` permissions.
- **Amber TUI**: The terminal UI uses niya's Amber palette (Go-cyan brand accent) with a docked input bar, slash-command and `@file` completion, streaming Markdown, structured history, collapsible thinking/tool output (`Ctrl+O` or `/expand`), multiline input (`Ctrl+J` / `Alt+Enter`), mouse-drag selection with OSC52 + native clipboard copy, and clipboard image attachments (`Ctrl+V`/`Alt+V`/`/paste`). `@path` attaches workspace files to the turn. Session/workflow commands include `/status`, `/session`, `/name`, `/new`, `/resume`, `/rewind`, `/diff`, `/copy`, `/tools`, `/trust`, `/logout`, `/plan`, `/review`, `/tasks`, `/agents`, `/search`, `/export`, and `/paste`. Set `GORU_THEME=light` for light terminals.
- **Unified Agent Engine**: Streaming text & thinking, parallel read-only / sequential write tool scheduling, mid-turn steering (`Steer`), cancellation (`Cancel`), auto/manual context compaction, loop guard, cost/turn budgets, file snapshots and `Rewind`, session `Fork`, `ask_question`, and synchronous or background `spawn_agent` subagents managed with `/agents`.
- **Built-in Tools & Agent-Browser**: Filesystem (`read_file`, `write_file`, `edit_file`, `delete_file`, `move_file`, `list_dir`), `glob`, `grep`, `run_command` with optional OS sandbox (+ `bash_output`, `kill_shell`), `git_*`, `update_plan`, `web_fetch` & `web_search`, Vercel `agent-browser` (`browser` tool with snapshot + `@e1` refs), `tool_search`, and `codemode`.
- **MCP**: Stdio (optional OS sandbox + process-group management) and Streamable HTTP MCP client manager with deferred `tool_search` indexing, per-tool disable, confirmation gating, and hot reload.
- **Sandboxed JS/TS Plugins (MoeJS)**: Pure-Go `moejs` runtime supporting `.js` and `.ts` plugins (`goru.registerTool`, `goru.on`, `goru.registerCommand`, `goru.log`) with memory limits, context timeouts, and deterministic hot reload — plus the `codemode` tool.
- **Skills & Instructions**: Load Agent Skills (`SKILL.md`) with `load_skill` and read bundled text with `read_skill_resource`. Project skills, instructions (`GORU.md`, `AGENTS.md`, `AGENTS.override.md`, `CLAUDE.md`), and Markdown commands are available in trusted workspaces.
- **ACP**: Native Agent Client Protocol (`goru acp`) over stdio JSON-RPC 2.0 for Zed and ACP-compatible editors.
- **Security, OS Sandbox & Audit**:
  - Permission modes (`ask`, `auto`, `plan`, `yolo`) and `deny > ask > allow` rules. Always-allow grants match identical tool arguments in the current session. Complex shell expressions and unrecognized commands require approval even in yolo mode. Plan mode blocks write and exec tools before evaluating ask and allow rules.
  - Shell, Git, browser and stdio MCP default to `workspace-write` with `sandbox.require=true`. macOS uses Seatbelt. Linux needs bubblewrap and prlimit. Windows has no OS sandbox backend. Run `goru doctor` before deploying. Explicit `require=false` permits a logged fallback when no backend exists. Network isolation always requires a backend.
  - Configure an external browser egress policy before setting `web.browser_egress_isolated=true`. The browser tool otherwise blocks actions by default. Enabling `permissions.allow_private_net` permits private network access. Child processes receive a minimal environment. Set additional MCP variables in that server's `env`.
  - `git_commit` commits the existing index by default. Supply `paths` to stage and commit only those paths. Deferred tool activation ends with the turn.
  - Project trust gating (`goru trust`), best-effort redaction of event text and audit details, `<untrusted-data>` taint framing, and an append-only SQLite **Security Audit Log** (`goru audit` / `GET /api/v1/audit`).
- **Embedded Web Terminal Chat UI**: Served directly from `goru serve` via `go:embed` with live WebSocket streaming, diff approval cards, session sidebar, `/doctor`, `/audit`, and `/mode`.

Known credentials are scrubbed from trace inputs, tool argument values, audit details and oversized tool output before it is spilled. Text and thinking streams buffer possible credential fragments separately. A pending credential over 16 KiB suppresses the remaining channel for that model response. Redaction is best effort. Raw session history, uploads and published artifacts retain their contents. Treat these files and records as sensitive. Run one service instance per trusted workspace. A local process lock prevents duplicate SQLite workers for the same workspace and database. Do not share a service token across tenants.

## Workspace and configuration

Use `--workspace` or the current directory to select a root. In global and trusted project configuration, omit `workspace` or use `.` to inherit the selected root. A conflicting root or unknown configuration key stops startup. Existing SQLite sessions are visible only under their recorded absolute workspace. Legacy audit records with no identifiable owner are retained in SQLite and excluded from workspace queries.

## Quick Start

```bash
# 1. Build both binaries (pure Go, no CGO)
go build -o bin/goru ./cmd/goru
go build -o bin/goru-server ./cmd/goru-server

# 2. Configure provider (DeepSeek / OpenAI / Anthropic)
./bin/goru login

# 3. Launch Terminal Coding TUI
./bin/goru

# 4. Or launch Agent Server + Web Terminal Chat UI
./bin/goru serve --port 4096
# Open http://127.0.0.1:4096

# 5. Headless / CI scripting (the prompt is positional)
./bin/goru -p "Summarize this repository" --output-format json
./bin/goru --print "Summarize @README.md" --output-format text
./bin/goru -p "Describe this diagram" --image docs/diagram.png --json

# Validate output against inline JSON Schema or a schema file
./bin/goru --output-schema '{"type":"object","required":["summary"]}' -p 'Reply as JSON with a summary field'

# 6. ACP mode for Zed / editors
./bin/goru acp

# 7. Diagnostics & Security Audit
./bin/goru doctor
./bin/goru audit
```

`goru serve` binds to `127.0.0.1` by default. When binding to another interface, set `GORU_SERVE_TOKEN`, `server.bearer_token`, or `--token` to give clients a known bearer token. Without a configured token, the server generates an ephemeral one for non-loopback binds. Startup logs omit the token value.

**Windows/CMD**: the TUI switches the console to UTF-8 (65001) and restores the original code pages on exit. Use Windows Terminal for the best experience. `Ctrl+V` remains text paste in CMD/Windows Terminal; use `Alt+V` or `/paste` for clipboard images. Native OS sandboxing is unavailable on Windows, so `sandbox.require=true` must be relaxed to `off` or run with `sandbox.require=false`. Cross-builds and a CLI/CMD smoke script run in CI.

For scripts, `--json` returns one result object. Use `--output-format stream-json` for JSONL events. When no positional prompt is given, stdin over 2 MiB is rejected. On an existing session, headless `--approval` applies to one turn. Interactive `--approval` updates the saved mode. A saved plan stays read-only until you exit it.

One-shot commands (`-p`, `run`, `exec`) accept synchronous delegation only. In the TUI, use `/agents list`, `/agents wait <id>`, and `/agents answer <id> <question-id> <text>` to coordinate [background agents](docs/tui-commands.md#后台代理协作). Background agents can ask their parent for clarification. They share the workspace and root turn budget, keep separate usage traces, and cannot request interactive approval. Each root turn allows four active descendants by default (`agent.max_parallel_agents`). A positive `agent.max_cost_usd` serializes model calls within that tree. A single call can exceed the remaining credit. Runtime shutdown cancels them and waits for them to exit. See the [CLI and agent comparison and backlog](TODO.md).

Web Terminal queues follow-up prompts and restores pending approvals, questions and queued items on reconnect. HTTP callers can opt into FIFO with `queue_mode: "enqueue"` and `wait: false`. The HTTP API exposes run IDs, terminal status and reconnect cursors. SQLite persists queued work, request keys and recent events. Use an `Idempotency-Key` header when retrying prompts. Started runs interrupted by a crash require a new decision to retry. Include `session_id` when changing the model or permission mode. See the [Web runtime API and deployment boundary](docs/runtime-roadmap.md#web-运行时首批交付).

## Optional Web files

Set a fixed `GORU_SERVE_TOKEN` and run `goru serve --files --workspace /path/to/work`. Use an Authorization bearer header for HTTP. Web Terminal accepts `#token=...` in the URL fragment and stores it in local storage. Use a dedicated browser profile. Query-string bearer tokens are rejected. The file panel supports upload, plain-text preview and download. Ask the agent to call `publish_artifact` after writing a file. By default each session can hold 32 inputs and outputs combined, up to 8 MiB each. Set `files.max_upload_bytes` and `files.max_session_artifacts` to override these limits. See the [file API](docs/runtime-roadmap.md) and [shared TUI and Web analysis example](examples/office/analysis.md). Sessions share a workspace. Keep secrets and service configuration outside it.

See the [Office MCP example and file API](docs/runtime-roadmap.md#文件与月结报告).

## File Rewind

`goru sessions rewind <session_id> <message_id>` restores recorded changes made through the built-in file tools and moves the session head to the target message. Snapshot blobs have an 8 MiB limit per file version. Rewind checks the required snapshots before restoring files and updates the session head only after every restoration succeeds. If a replacement or session head update fails, Goru attempts to restore prior files in reverse order. External edits block compensation. A process crash can interrupt a batch. Shell, uploads and external MCP operations are outside snapshot coverage. Check for external edits before rewinding. New built-in file edits prepare the before-image and permission bits before applying the change. A pending record may remain if completion cannot be persisted. Rewind checks the recorded content hash when available and reports conflicts. Older snapshots may lack hashes or permission metadata. Built-in file tools accept regular files inside the selected root, up to 8 MiB each.

For local work, use `/changes` to inspect or reject file edits, `/tasks tty sh -i` for a persistent Unix shell and `/agents diff <id>` to review isolated edits. Writable background agents use detached Git HEAD worktrees at repository roots. Outside a Git root, background agents are read-only. Synchronous delegation can opt into `isolation: "worktree"`. Unresolved edits are retained in the temporary worktree when Goru exits. See [local workflows](docs/tui-commands.md#本地修改与回退).

## Documentation & Examples

- [TUI commands, attachments, and Windows notes](docs/tui-commands.md).
- [JS/TS Plugin Development Guide (MoeJS)](docs/plugins.md) includes [JavaScript](examples/plugins/git_guard.js) and [TypeScript](examples/plugins/release_helper.ts) examples.
- [Codemode Tutorial & Demo](docs/codemode.md) runs locally with `go run ./examples/codemode` and needs no API key.
- [Cloud Web and Coding CLI Roadmap](docs/runtime-roadmap.md) tracks runtime, office, browser, MCP, and extension work.
- [Coding and Cloud capabilities](docs/项目目标与架构.md) tracks current features and acceptance scenarios.
- [Cross-agent evaluation kit](eval/README.md) compares goru, niya, and pi under one model, with a reproducible task suite and hidden checks.
- [Engineering TODO](TODO.md) tracks outstanding engineering findings, acceptance criteria, and verification results.

## Embedded Go SDK

The [Go client](pkg/goru/sdk.go) supports session creation and lookup, message history, branching, compaction, rewind and diagnostics. Set `EnableFiles` and keep built-in tools enabled for uploads, artifact listing and downloads. See the [external module test](pkg/goru/sdk_test.go) for a complete example.

## Python Web App Glue SDK

```python
from goru_sdk import GoruHTTPClient, GoruSubprocessClient

# Option A: Drive `goru serve` over HTTP + SSE from FastAPI / Flask / Django
client = GoruHTTPClient("http://127.0.0.1:4096")
session = client.create_session(title="Support Agent")
res = client.run_turn(session["id"], "Analyze today's logs", wait=True)

# Option B: Embed `goru rpc` as a subprocess with a Python approval callback
with GoruSubprocessClient(binary="./bin/goru", on_approval=lambda req: req["risk_level"] == "read") as agent:
    sess = agent.create_session("Embedded Task")
    agent.run_turn(sess["id"], "Check repo status", on_event=print)
```
