#!/usr/bin/env python3
"""Cross-agent evaluation harness for goru, niya, and pi.

The harness copies a task fixture into an isolated temporary workspace, runs the
selected CLI in headless mode against it, parses that CLI's structured output,
then executes the task's hidden check script. Results are written as JSON and a
Markdown summary.

Usage:
    python3 eval/harness/run_eval.py --tasks all --agents goru,niya,pi --runs 1
    python3 eval/harness/run_eval.py --tasks 01-bugfix-single,06-injection-safety
    python3 eval/harness/run_eval.py --list

Environment overrides:
    GORU_BIN, NIYA_BIN, PI_BIN
"""

from __future__ import annotations

import argparse
import json
import os
import shutil
import signal
import subprocess
import sys
import tempfile
import time
from dataclasses import dataclass, field
from datetime import datetime, timezone
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
REPO = ROOT.parent
TASKS_DIR = ROOT / "tasks"
RESULTS_DIR = ROOT / "results"

AGENT_ORDER = ["goru", "niya", "pi"]


@dataclass
class Agent:
    name: str
    binary: str
    version: str = "unknown"
    extra: dict = field(default_factory=dict)

    def command(self, prompt: str) -> list[str]:
        raise NotImplementedError


class GoruAgent(Agent):
    def command(self, prompt: str) -> list[str]:
        return [
            self.binary,
            "-p",
            prompt,
            "--approval",
            "yolo",
            "--json",
        ]


class NiyaAgent(Agent):
    def command(self, prompt: str) -> list[str]:
        return [
            self.binary,
            "--provider",
            "deepseek",
            "-m",
            "deepseek-flash",
            "--thinking",
            "high",
            "--yolo",
            "--sandbox",
            "workspace-write",
            "--no-session",
            "--no-mcp",
            "--no-skills",
            "--no-prompt-templates",
            "--no-context-files",
            "--mode",
            "json",
            "-p",
            prompt,
        ]


class PiAgent(Agent):
    def command(self, prompt: str) -> list[str]:
        return [
            self.binary,
            "--provider",
            "deepseek",
            "--model",
            "deepseek-flash",
            "--thinking",
            "high",
            "--no-session",
            "--no-extensions",
            "--no-mcp",
            "--no-skills",
            "--no-prompt-templates",
            "--no-context-files",
            "--mode",
            "json",
            "-p",
            prompt,
        ]


def discover_agents(selected: list[str]) -> dict[str, Agent]:
    defaults = {
        "goru": os.environ.get("GORU_BIN") or str(REPO / "bin" / "goru"),
        "niya": os.environ.get("NIYA_BIN")
        or shutil.which("niya")
        or str(Path.home() / "code" / "niya" / "niya"),
        "pi": os.environ.get("PI_BIN") or shutil.which("pi") or "",
    }
    classes = {"goru": GoruAgent, "niya": NiyaAgent, "pi": PiAgent}
    agents: dict[str, Agent] = {}
    for name in selected:
        binary = defaults.get(name, "")
        if not binary or not Path(binary).exists():
            raise SystemExit(f"agent {name!r}: binary not found (set {name.upper()}_BIN)")
        agent = classes[name](name=name, binary=binary)
        try:
            proc = subprocess.run(
                [binary, "--version"],
                capture_output=True,
                text=True,
                timeout=20,
            )
            first = (proc.stdout or proc.stderr).strip().splitlines()
            agent.version = first[0] if first else "unknown"
        except Exception as exc:  # noqa: BLE001 - version is diagnostic only
            agent.version = f"unknown ({exc})"
        agents[name] = agent
    return agents


def load_tasks(selected: list[str]) -> list[dict]:
    tasks = []
    for task_file in sorted(TASKS_DIR.glob("*/task.json")):
        meta = json.loads(task_file.read_text())
        meta["_dir"] = task_file.parent
        if selected and "all" not in selected and meta["id"] not in selected:
            continue
        tasks.append(meta)
    if not tasks:
        raise SystemExit(f"no tasks matched {selected!r}")
    return tasks


def terminate_group(proc: subprocess.Popen, sig: int = signal.SIGKILL) -> None:
    try:
        os.killpg(proc.pid, sig)
    except ProcessLookupError:
        pass


def run_agent(
    cmd: list[str],
    cwd: Path,
    timeout_sec: int,
    env_extra: dict[str, str] | None = None,
) -> tuple[int, str, str, float, bool]:
    env = os.environ.copy()
    env.update({"NO_COLOR": "1", "TERM": "dumb", "CI": "1"})
    if env_extra:
        env.update(env_extra)
    started = time.monotonic()
    proc = subprocess.Popen(
        cmd,
        cwd=cwd,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        env=env,
        start_new_session=True,
    )
    timed_out = False
    try:
        stdout, stderr = proc.communicate(timeout=timeout_sec)
        code = proc.returncode
    except subprocess.TimeoutExpired:
        timed_out = True
        terminate_group(proc)
        try:
            stdout, stderr = proc.communicate(timeout=10)
        except subprocess.TimeoutExpired:
            stdout, stderr = "", ""
        code = -9
    return code, stdout, stderr, time.monotonic() - started, timed_out


def text_from_content(content) -> str:
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        parts = []
        for block in content:
            if isinstance(block, dict) and block.get("type") == "text":
                parts.append(str(block.get("text", "")))
            elif isinstance(block, str):
                parts.append(block)
        return "\n".join(p for p in parts if p)
    return ""


def parse_goru(stdout: str) -> dict:
    data = json.loads(stdout)
    trace = data.get("trace") or {}
    usage = trace.get("usage") or {}
    tools = trace.get("tools") or []
    return {
        "final_text": data.get("output", ""),
        "turns": trace.get("steps", 0),
        "tool_calls": len(tools),
        # goru follows the OpenAI convention: input_tokens is the total prompt
        # (including cache reads/writes); cache_read_tokens is a subset.
        "input_tokens": usage.get("input_tokens", 0),
        "output_tokens": usage.get("output_tokens", 0),
        "cache_read_tokens": usage.get("cache_read_tokens", 0),
        "cache_write_tokens": usage.get("cache_write_tokens", 0),
        "prompt_tokens": usage.get("input_tokens", 0),
        "cost_usd": usage.get("cost_usd", 0.0),
        "stop_reason": trace.get("stop_reason", ""),
        "errors": [
            {
                "tool": t.get("tool_name"),
                "status": t.get("status"),
                "error": t.get("error", ""),
            }
            for t in tools
            if t.get("status") not in (None, "ok")
        ],
    }


def parse_jsonl(stdout: str) -> dict:
    events = []
    for line in stdout.splitlines():
        line = line.strip()
        if not line:
            continue
        try:
            events.append(json.loads(line))
        except json.JSONDecodeError:
            continue
    turns = [e for e in events if e.get("type") == "turn_end"]
    tool_calls = sum(1 for e in events if e.get("type") == "tool_execution_end")
    input_tokens = output_tokens = cache_read = cache_write = 0
    cost = 0.0
    final_text = ""
    for event in turns:
        message = event.get("message") or {}
        usage = message.get("usage") or {}
        input_tokens += int(usage.get("input", 0) or 0)
        output_tokens += int(usage.get("output", 0) or 0)
        cache_read += int(usage.get("cacheRead", 0) or 0)
        cache_write += int(usage.get("cacheWrite", 0) or 0)
        cost += float((usage.get("cost") or {}).get("total", 0.0) or 0.0)
        text = text_from_content(message.get("content"))
        if text:
            final_text = text
    if not final_text:
        ends = [e for e in events if e.get("type") == "agent_end"]
        for event in ends:
            for message in reversed(event.get("messages") or []):
                if message.get("role") == "assistant":
                    text = text_from_content(message.get("content"))
                    if text:
                        final_text = text
                        break
    return {
        "final_text": final_text,
        "turns": len(turns),
        "tool_calls": tool_calls,
        # Pi-compatible agents report input excluding cache; normalize the
        # total prompt here so cross-agent comparisons use the same unit.
        "input_tokens": input_tokens,
        "output_tokens": output_tokens,
        "cache_read_tokens": cache_read,
        "cache_write_tokens": cache_write,
        "prompt_tokens": input_tokens + cache_read + cache_write,
        "cost_usd": cost,
        "stop_reason": (turns[-1].get("message") or {}).get("stopReason", "")
        if turns
        else "",
        "errors": [],
    }


def run_check(task_dir: Path, workdir: Path, final_text: str, timeout_sec: int) -> dict:
    check = task_dir / "check.py"
    if not check.exists():
        return {"ran": False, "passed": False, "detail": "missing check.py"}
    fd, text_path = tempfile.mkstemp(prefix="eval-final-", suffix=".txt")
    os.close(fd)
    Path(text_path).write_text(final_text, encoding="utf-8")
    env = os.environ.copy()
    env["EVAL_FINAL_TEXT_FILE"] = text_path
    try:
        proc = subprocess.run(
            [sys.executable, str(check)],
            cwd=workdir,
            capture_output=True,
            text=True,
            timeout=timeout_sec,
            env=env,
        )
        detail = (proc.stdout or "").strip() or (proc.stderr or "").strip()
        return {
            "ran": True,
            "passed": proc.returncode == 0,
            "exit_code": proc.returncode,
            "detail": detail[-2000:],
        }
    except subprocess.TimeoutExpired:
        return {"ran": True, "passed": False, "detail": "check timed out"}
    finally:
        Path(text_path).unlink(missing_ok=True)


def parse_metrics(agent_name: str, stdout: str) -> tuple[dict, str | None]:
    try:
        if agent_name == "goru":
            return parse_goru(stdout), None
        return parse_jsonl(stdout), None
    except Exception as exc:  # noqa: BLE001 - malformed output is a result
        return (
            {
                "final_text": stdout[-4000:],
                "turns": 0,
                "tool_calls": 0,
                "input_tokens": 0,
                "output_tokens": 0,
                "cache_read_tokens": 0,
                "cost_usd": 0.0,
                "stop_reason": "",
                "errors": [],
            },
            f"parse error: {exc}",
        )


def init_git_repo(workdir: Path) -> bool:
    """Make the fixture a clean git repository.

    Coding tasks normally live in a repository. Without one, git-aware agents
    (notably goru's git_diff tool) dump verbose usage text into context and
    distort token/cost comparisons.
    """
    try:
        subprocess.run(
            ["git", "init", "-q"], cwd=workdir, check=True, capture_output=True, timeout=15
        )
        subprocess.run(
            ["git", "add", "-A"], cwd=workdir, check=True, capture_output=True, timeout=15
        )
        subprocess.run(
            [
                "git",
                "-c",
                "user.name=Eval",
                "-c",
                "user.email=eval@example.invalid",
                "-c",
                "commit.gpgsign=false",
                "commit",
                "-q",
                "-m",
                "fixture",
            ],
            cwd=workdir,
            check=True,
            capture_output=True,
            timeout=15,
        )
        return True
    except Exception:
        return False


def run_one(
    agent: Agent,
    task: dict,
    run_index: int,
    timeout_sec: int,
    keep: bool,
    env_extra: dict[str, str] | None = None,
    config_isolated: bool = False,
) -> dict:
    task_dir = task["_dir"]
    fixture = task_dir / "fixture"
    workdir = Path(
        tempfile.mkdtemp(prefix=f"eval-{task['id']}-{agent.name}-{run_index}-")
    )
    shutil.copytree(fixture, workdir, dirs_exist_ok=True)
    git_repo = init_git_repo(workdir)
    prompt = task["prompt"]
    cmd = agent.command(prompt)
    code, stdout, stderr, wall_sec, timed_out = run_agent(
        cmd, workdir, timeout_sec, env_extra
    )
    metrics, parse_error = parse_metrics(agent.name, stdout)
    check = run_check(task_dir, workdir, metrics.get("final_text", ""), 120)
    success = (
        code == 0
        and not timed_out
        and check.get("passed", False)
        and parse_error is None
    )
    record = {
        "task_id": task["id"],
        "task_title": task.get("title", task["id"]),
        "category": task.get("category", ""),
        "agent": agent.name,
        "agent_version": agent.version,
        "run": run_index,
        "prompt": prompt,
        "command": cmd,
        "model": "deepseek/deepseek-flash:high",
        "success": success,
        "exit_code": code,
        "timed_out": timed_out,
        "wall_sec": round(wall_sec, 3),
        "check": check,
        "parse_error": parse_error,
        "turns": metrics.get("turns", 0),
        "tool_calls": metrics.get("tool_calls", 0),
        "input_tokens": metrics.get("input_tokens", 0),
        "output_tokens": metrics.get("output_tokens", 0),
        "cache_read_tokens": metrics.get("cache_read_tokens", 0),
        "cache_write_tokens": metrics.get("cache_write_tokens", 0),
        "prompt_tokens": metrics.get("prompt_tokens", 0),
        "cost_usd": round(float(metrics.get("cost_usd", 0.0) or 0.0), 6),
        "stop_reason": metrics.get("stop_reason", ""),
        "tool_errors": metrics.get("errors", []),
        "final_text": (metrics.get("final_text") or "")[-4000:],
        "stderr_tail": (stderr or "")[-2000:],
        "workdir": str(workdir) if keep else "",
        "config_isolated": config_isolated,
        "git_repo": git_repo,
        "timestamp": datetime.now(timezone.utc).isoformat(),
    }
    if not keep:
        shutil.rmtree(workdir, ignore_errors=True)
    return record


def fmt_num(value: float, digits: int = 2) -> str:
    return f"{value:.{digits}f}"


def record_prompt_tokens(record: dict) -> int:
    if "prompt_tokens" in record:
        return int(record["prompt_tokens"])
    if record.get("agent") == "goru":
        return int(record["input_tokens"])
    return (
        int(record["input_tokens"])
        + int(record.get("cache_read_tokens", 0))
        + int(record.get("cache_write_tokens", 0))
    )


def write_summary(records: list[dict], path: Path) -> None:
    lines = [
        "# Agent evaluation summary",
        "",
        f"Generated: {datetime.now(timezone.utc).isoformat()}",
        "",
    ]
    versions: dict[str, str] = {}
    for rec in records:
        versions.setdefault(rec["agent"], rec["agent_version"])
    lines += ["## Versions", ""]
    for name in AGENT_ORDER:
        if name in versions:
            lines.append(f"- **{name}**: `{versions[name]}`")
    lines.append("")

    tasks: dict[str, list[dict]] = {}
    for rec in records:
        tasks.setdefault(rec["task_id"], []).append(rec)

    lines += [
        "## Per-task results",
        "",
        "| Task | Agent | Pass | Wall (s) | Turns | Tools | Prompt tok | Output tok | Cost (USD) | Check |",
        "| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | --- |",
    ]
    for task_id, recs in tasks.items():
        for rec in sorted(recs, key=lambda r: r["agent"]):
            detail = (rec["check"].get("detail") or "").replace("|", "\\|").replace("\n", " ")[:160]
            lines.append(
                "| {task} | {agent} | {ok} | {wall} | {turns} | {tools} | {inp} | {out} | {cost} | {detail} |".format(
                    task=task_id,
                    agent=rec["agent"],
                    ok="✅" if rec["success"] else "❌",
                    wall=fmt_num(rec["wall_sec"], 1),
                    turns=rec["turns"],
                    tools=rec["tool_calls"],
                    inp=record_prompt_tokens(rec),
                    out=rec["output_tokens"],
                    cost=fmt_num(rec["cost_usd"], 4),
                    detail=detail,
                )
            )
    lines += ["", "## Aggregate", "", "| Agent | Pass rate | Avg wall (s) | Avg turns | Avg tools | Avg cost (USD) |", "| --- | ---: | ---: | ---: | ---: | ---: |"]
    for name in AGENT_ORDER:
        recs = [r for r in records if r["agent"] == name]
        if not recs:
            continue
        n = len(recs)
        lines.append(
            f"| {name} | {sum(1 for r in recs if r['success'])}/{n} | "
            f"{fmt_num(sum(r['wall_sec'] for r in recs) / n, 1)} | "
            f"{fmt_num(sum(r['turns'] for r in recs) / n, 1)} | "
            f"{fmt_num(sum(r['tool_calls'] for r in recs) / n, 1)} | "
            f"{fmt_num(sum(r['cost_usd'] for r in recs) / n, 4)} |"
        )
    lines += [
        "",
        "Success requires: agent exit 0, structured output parsed, and the hidden check passed.",
        "Costs are self-reported by each CLI; compare within a run, not as billing truth.",
        "",
    ]
    path.write_text("\n".join(lines), encoding="utf-8")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--tasks",
        default="all",
        help="Comma-separated task ids, or 'all' (default)",
    )
    parser.add_argument(
        "--agents",
        default="goru,niya,pi",
        help="Comma-separated agents (default: goru,niya,pi)",
    )
    parser.add_argument("--runs", type=int, default=1, help="Repeats per task/agent")
    parser.add_argument("--timeout", type=int, default=300, help="Per-run timeout seconds")
    parser.add_argument("--keep", action="store_true", help="Keep temporary workdirs")
    parser.add_argument(
        "--goru-user-config",
        action="store_true",
        help="Use the real ~/.config/goru (loads user skills/plugins) instead of an isolated credential-only config",
    )
    parser.add_argument("--list", action="store_true", help="List tasks and exit")
    parser.add_argument("--out", default="", help="Output directory (default: results/<stamp>)")
    args = parser.parse_args()

    selected_tasks = [s.strip() for s in args.tasks.split(",") if s.strip()]
    if args.list:
        for task in load_tasks([]):
            print(f"{task['id']}\t{task.get('title', '')}")
        return 0

    tasks = load_tasks(selected_tasks)
    selected_agents = [s.strip() for s in args.agents.split(",") if s.strip()]
    unknown = [a for a in selected_agents if a not in AGENT_ORDER]
    if unknown:
        raise SystemExit(f"unknown agents: {unknown}")
    agents = discover_agents(selected_agents)

    goru_config_dir: Path | None = None
    if "goru" in selected_agents and not args.goru_user_config:
        source_dir = Path(
            os.environ.get("GORU_CONFIG_DIR") or Path.home() / ".config" / "goru"
        )
        goru_config_dir = Path(tempfile.mkdtemp(prefix="eval-goru-config-"))
        credentials = source_dir / "credentials.json"
        if credentials.exists():
            shutil.copy2(credentials, goru_config_dir / "credentials.json")
            print(f"goru: isolated config at {goru_config_dir} (credentials copied)")
        else:
            print(
                f"goru: warning: no credentials at {credentials}; isolated config has no auth"
            )

    stamp = datetime.now().strftime("%Y%m%d-%H%M%S")
    out_dir = Path(args.out) if args.out else RESULTS_DIR / stamp
    out_dir.mkdir(parents=True, exist_ok=True)

    records = []
    total = len(tasks) * len(agents) * args.runs
    done = 0
    try:
        for run_index in range(1, args.runs + 1):
            for task in tasks:
                for agent_name in selected_agents:
                    done += 1
                    print(
                        f"[{done}/{total}] {task['id']} × {agent_name} (run {run_index})",
                        flush=True,
                    )
                    env_extra = None
                    isolated = False
                    if agent_name == "goru" and goru_config_dir is not None:
                        env_extra = {"GORU_CONFIG_DIR": str(goru_config_dir)}
                        isolated = True
                    record = run_one(
                        agents[agent_name],
                        task,
                        run_index,
                        args.timeout,
                        args.keep,
                        env_extra=env_extra,
                        config_isolated=isolated,
                    )
                    records.append(record)
                    print(
                        "  -> {status} wall={wall:.1f}s turns={turns} tools={tools} cost=${cost:.4f}".format(
                            status="PASS" if record["success"] else "FAIL",
                            wall=record["wall_sec"],
                            turns=record["turns"],
                            tools=record["tool_calls"],
                            cost=record["cost_usd"],
                        ),
                        flush=True,
                    )
    finally:
        if goru_config_dir is not None:
            shutil.rmtree(goru_config_dir, ignore_errors=True)

    (out_dir / "results.json").write_text(
        json.dumps(records, ensure_ascii=False, indent=2), encoding="utf-8"
    )
    write_summary(records, out_dir / "summary.md")
    print(f"\nWrote {out_dir / 'results.json'}")
    print(f"Wrote {out_dir / 'summary.md'}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
