# Goru v2 — Unified Go Agent Kernel & Terminal Coding CLI

Goru is a single-repo, pure-Go (`CGO_ENABLED=0`) Agent platform that powers two first-class scenarios from one shared core runtime:

1. **Terminal Coding CLI (`goru`)** — Interactive Bubble Tea v2 TUI, headless scripting (`-p`), ACP editor server (`goru acp`), and Web Terminal Chat (`goru serve`).
2. **Business Agent Kernel (`goru-server` / `goru serve` / `goru rpc` / `pkg/goru` / `sdk/python`)** — Multi-session HTTP + SSE + WebSocket server, embedded Web Terminal UI, bidirectional JSON-RPC 2.0 over stdio, Go SDK, and zero-dependency Python glue SDK.

## Capabilities

- **Providers & Easy Login**: First-class native streaming SSE adapters for **DeepSeek**, **OpenAI**, and **Anthropic** (plus any OpenAI-compatible endpoint) with classified exponential-backoff retry & `Retry-After` support. Run `goru login` to select a provider and enter your API key (saved atomically with `0600` permissions).
- **Unified Agent Engine**: Streaming text & thinking, parallel read-only / sequential write tool scheduling, mid-turn steering (`Steer`), cancellation (`Cancel`), auto/manual context compaction, loop guard, cost/turn budgets, file snapshots and `Rewind`, session `Fork`, `ask_question`, and `spawn_agent` subagents.
- **Built-in Tools & Agent-Browser**: Filesystem (`read_file`, `write_file`, `edit_file`, `delete_file`, `move_file`, `list_dir`), `glob`, `grep`, sandboxed `run_command` (+ `bash_output`, `kill_shell`), `git_*`, `update_plan`, SSRF-safe `web_fetch` & `web_search`, Vercel `agent-browser` (`browser` tool with snapshot + `@e1` refs), `tool_search`, and `codemode`.
- **MCP**: Stdio (sandboxed + process-group managed) and Streamable HTTP MCP client manager with deferred `tool_search` indexing, per-tool disable, confirmation gating, and hot reload.
- **Sandboxed JS/TS Plugins (MoeJS)**: Pure-Go `moejs` runtime supporting `.js` and `.ts` plugins (`goru.registerTool`, `goru.on`, `goru.registerCommand`, `goru.log`) with memory limits, context timeouts, and deterministic hot reload — plus the `codemode` tool.
- **Skills & Instructions**: Load Agent Skills (`SKILL.md`) with `load_skill` and read bundled text with `read_skill_resource`. Project skills, instructions (`GORU.md`, `AGENTS.md`, `AGENTS.override.md`, `CLAUDE.md`), and Markdown commands are available in trusted workspaces.
- **ACP**: Native Agent Client Protocol (`goru acp`) over stdio JSON-RPC 2.0 for Zed and ACP-compatible editors.
- **Security, OS Sandbox & Audit**:
  - Permission modes (`ask`, `auto-edit`, `read-only`, `full-auto`) and `deny > ask > allow` rules. Always-allow grants are scoped to the current session. Read-only mode blocks write and exec tools before evaluating ask and allow rules.
  - OS-level process sandbox on macOS with **Seatbelt** (`sandbox-exec`) and on Linux with **bubblewrap** (`bwrap`). Commands fail with a capability error when `--no-net` is requested and the sandbox is off or unavailable.
  - Project trust gating (`goru trust`), real-time secret redaction, `<untrusted-data>` taint framing, and an append-only SQLite **Security Audit Log** (`goru audit` / `GET /api/v1/audit`).
- **Embedded Web Terminal Chat UI**: Served directly from `goru serve` via `go:embed` with live WebSocket streaming, diff approval cards, session sidebar, `/doctor`, `/audit`, and `/mode`.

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

# 5. Headless / CI scripting
./bin/goru -p "Summarize this repository" --output-format json

# 6. ACP mode for Zed / editors
./bin/goru acp

# 7. Diagnostics & Security Audit
./bin/goru doctor
./bin/goru audit
```

`goru serve` binds to `127.0.0.1` by default. When binding to another interface, set `GORU_SERVE_TOKEN`, `server.bearer_token`, or `--token` to give clients a known bearer token. Without a configured token, the server generates an ephemeral one for non-loopback binds. Startup logs omit the token value.

Web Terminal reconnects to running turns and restores pending approvals and questions. The HTTP API exposes run IDs, terminal status and reconnect cursors. The default SQLite store keeps run records across restarts. See the [Web runtime API and deployment boundary](docs/runtime-roadmap.md#web-运行时首批交付).

## File Rewind

`goru sessions rewind <session_id> <message_id>` restores recorded changes made through the built-in file tools and moves the session head to the target message. Snapshot blobs have an 8 MiB limit per file version. Rewind checks the required snapshots before restoring files and updates the session head only after every restoration succeeds. If a later file fails, earlier file changes can already be on disk. Shell operations are outside snapshot coverage.

## Documentation & Examples

- [JS/TS Plugin Development Guide (MoeJS)](docs/plugins.md) includes [JavaScript](examples/plugins/git_guard.js) and [TypeScript](examples/plugins/release_helper.ts) examples.
- [Codemode Tutorial & Demo](docs/codemode.md) runs locally with `go run ./examples/codemode` and needs no API key.
- [Cloud Web and Coding CLI Roadmap](docs/runtime-roadmap.md) tracks runtime, office, browser, MCP, and extension work.
- [GUI Kernel Roadmap](docs/gui-kernel-plan.md) tracks desktop integration work.
- [Engineering Audit](工程审计.md) tracks outstanding acceptance criteria and verification results.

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
