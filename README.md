# Goru v2 — Unified Go Agent Kernel & Terminal Coding CLI

Goru is a single-repo, pure-Go (`CGO_ENABLED=0`) Agent platform that powers two first-class scenarios from one shared core runtime:

1. **Terminal Coding CLI (`goru`)** — Interactive Bubble Tea v2 TUI, headless scripting (`-p`), ACP editor server (`goru acp`), and Web Terminal Chat (`goru serve`).
2. **Business Agent Kernel (`goru-server` / `goru serve` / `goru rpc` / `pkg/goru` / `sdk/python`)** — Multi-session HTTP + SSE + WebSocket server, embedded Web Terminal UI, bidirectional JSON-RPC 2.0 over stdio, Go SDK, and zero-dependency Python glue SDK.

## Capabilities

- **Providers & Easy Login**: First-class native streaming SSE adapters for **DeepSeek**, **OpenAI**, and **Anthropic** (plus any OpenAI-compatible endpoint) with classified exponential-backoff retry & `Retry-After` support. Run `goru login` to select a provider and enter your API key (saved atomically with `0600` permissions).
- **Unified Agent Engine**: Streaming text & thinking, parallel read-only / sequential write tool scheduling, mid-turn steering (`Steer`), cancellation (`Cancel`), auto/manual context compaction, loop guard, cost/turn budgets, content-addressed file snapshots with atomic per-file `Rewind`, session `Fork`, `ask_question`, and `spawn_agent` subagents.
- **Built-in Tools & Agent-Browser**: Filesystem (`read_file`, `write_file`, `edit_file`, `delete_file`, `move_file`, `list_dir`), `glob`, `grep`, sandboxed `run_command` (+ `bash_output`, `kill_shell`), `git_*`, `update_plan`, SSRF-safe `web_fetch` & `web_search`, Vercel `agent-browser` (`browser` tool with snapshot + `@e1` refs), `tool_search`, and `codemode`.
- **MCP**: Stdio (sandboxed + process-group managed) and Streamable HTTP MCP client manager with deferred `tool_search` indexing, per-tool disable, confirmation gating, and hot reload.
- **Sandboxed JS/TS Plugins (MoeJS)**: Pure-Go `moejs` runtime supporting `.js` and `.ts` plugins (`goru.registerTool`, `goru.on`, `goru.registerCommand`, `goru.log`) with memory limits, context timeouts, and deterministic hot reload — plus the `codemode` tool.
- **Skills & Instructions**: Agent Skills (`SKILL.md`) discovery + `load_skill`, project instructions (`GORU.md`, `AGENTS.md`, `CLAUDE.md`), and Markdown custom commands.
- **ACP**: Native Agent Client Protocol (`goru acp`) over stdio JSON-RPC 2.0 for Zed and ACP-compatible editors.
- **Security, OS Sandbox & Audit**:
  - Permission modes (`ask`, `auto-edit`, `read-only`, `full-auto`), fine-grained `deny > ask > allow` rules, compound shell parsing, and protected path blocking.
  - OS-level process sandbox: macOS **Seatbelt** (`sandbox-exec`) and Linux **bubblewrap** (`bwrap`) with `workspace-write`, `read-only`, and `--no-net`.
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

## Documentation & Examples

- [JS/TS Plugin Development Guide (MoeJS)](docs/plugins.md) — plus runnable examples in `examples/plugins/git_guard.js` and `examples/plugins/release_helper.ts`
- [Codemode Tutorial & Demo](docs/codemode.md) — run `go run ./examples/codemode` (zero API key required)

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
