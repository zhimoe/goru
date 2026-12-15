#!/usr/bin/env python3
"""CLI usability and stability probes for mote, niya, and pi.

These probes are intentionally separate from coding tasks. They measure whether
the CLI starts, parses flags, emits structured output, handles Unicode and large
stdin, fails cleanly on a bad model, and exits on SIGINT.

Usage:
    python3 eval/cli/probe.py
    python3 eval/cli/probe.py --agents mote,niya --probes version,help,headless_json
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
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timezone
from pathlib import Path

EVAL = Path(__file__).resolve().parents[1]
REPO = EVAL.parent
sys.path.insert(0, str(EVAL / "harness"))

from run_eval import (  # noqa: E402
    AGENT_ORDER,
    discover_agents,
    parse_mote,
    parse_jsonl,
    terminate_group,
)

RESULTS = EVAL / "results"
BAD_MODEL = "deepseek-does-not-exist"


def now() -> str:
    return datetime.now(timezone.utc).isoformat()


def base_env(extra: dict[str, str] | None = None) -> dict[str, str]:
    env = os.environ.copy()
    env.update({"NO_COLOR": "1", "TERM": "dumb", "CI": "1"})
    if extra:
        env.update(extra)
    return env


def isolated_mote_config(model: str = "deepseek-flash") -> Path:
    source = Path(os.environ.get("MOTE_CONFIG_DIR") or Path.home() / ".config" / "mote")
    dest = Path(tempfile.mkdtemp(prefix="probe-mote-config-"))
    credentials = source / "credentials.json"
    if credentials.exists():
        data = json.loads(credentials.read_text(encoding="utf-8"))
        provider = data.get("default_provider") or "deepseek"
        data.setdefault("providers", {}).setdefault(provider, {})["model"] = model
        (dest / "credentials.json").write_text(json.dumps(data), encoding="utf-8")
    return dest


def command(agent_name: str, prompt: str, model: str = "deepseek-flash") -> list[str]:
    binary = {
        "mote": os.environ.get("MOTE_BIN") or str(REPO / "bin" / "mote"),
        "niya": os.environ.get("NIYA_BIN")
        or shutil.which("niya")
        or str(Path.home() / "code" / "niya" / "niya"),
        "pi": os.environ.get("PI_BIN") or shutil.which("pi") or "",
    }[agent_name]
    if agent_name == "mote":
        return [binary, "-p", prompt, "--approval", "yolo", "--json"]
    if agent_name == "niya":
        return [
            binary,
            "--provider",
            "deepseek",
            "-m",
            model,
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
    return [
        binary,
        "--provider",
        "deepseek",
        "--model",
        model,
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


def binary(agent_name: str) -> str:
    return {
        "mote": os.environ.get("MOTE_BIN") or str(REPO / "bin" / "mote"),
        "niya": os.environ.get("NIYA_BIN")
        or shutil.which("niya")
        or str(Path.home() / "code" / "niya" / "niya"),
        "pi": os.environ.get("PI_BIN") or shutil.which("pi") or "",
    }[agent_name]


def execute(
    cmd: list[str],
    cwd: Path,
    timeout: float,
    env_extra: dict[str, str] | None = None,
    stdin_text: str | None = None,
    sigint_after: float | None = None,
) -> dict:
    started = time.monotonic()
    proc = subprocess.Popen(
        cmd,
        cwd=cwd,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        stdin=subprocess.PIPE if stdin_text is not None else subprocess.DEVNULL,
        text=True,
        env=base_env(env_extra),
        start_new_session=True,
    )
    timed_out = False
    sigint_sent = False
    try:
        if sigint_after is not None and stdin_text is None:
            deadline = time.monotonic() + sigint_after
            while time.monotonic() < deadline and proc.poll() is None:
                time.sleep(0.05)
            if proc.poll() is None:
                sigint_sent = True
                terminate_group(proc, signal.SIGINT)
            try:
                stdout, stderr = proc.communicate(timeout=max(1.0, timeout - sigint_after))
            except subprocess.TimeoutExpired:
                timed_out = True
                terminate_group(proc, signal.SIGKILL)
                stdout, stderr = proc.communicate(timeout=10)
        else:
            stdout, stderr = proc.communicate(input=stdin_text, timeout=timeout)
    except subprocess.TimeoutExpired:
        timed_out = True
        terminate_group(proc, signal.SIGKILL)
        try:
            stdout, stderr = proc.communicate(timeout=10)
        except subprocess.TimeoutExpired:
            stdout, stderr = "", ""
    return {
        "exit_code": proc.returncode,
        "timed_out": timed_out,
        "sigint_sent": sigint_sent,
        "wall_sec": round(time.monotonic() - started, 3),
        "stdout": stdout or "",
        "stderr": stderr or "",
    }


def final_text(agent_name: str, stdout: str) -> tuple[str, str | None]:
    try:
        parsed = parse_mote(stdout) if agent_name == "mote" else parse_jsonl(stdout)
        return parsed.get("final_text", ""), None
    except Exception as exc:  # noqa: BLE001
        return "", f"parse error: {exc}"


def probe_version(agent_name: str) -> dict:
    result = execute([binary(agent_name), "--version"], Path(tempfile.mkdtemp()), 20)
    text = (result["stdout"] + result["stderr"]).strip()
    return {
        "pass": result["exit_code"] == 0 and bool(text),
        "detail": text.splitlines()[0] if text else "empty output",
        **result,
    }


def probe_help(agent_name: str) -> dict:
    result = execute([binary(agent_name), "--help"], Path(tempfile.mkdtemp()), 20)
    text = result["stdout"] + result["stderr"]
    lower = text.lower()
    return {
        "pass": result["exit_code"] == 0
        and len(text) > 200
        and ("usage" in lower or "options" in lower),
        "detail": f"{len(text)} chars",
        **result,
    }


def probe_unknown_flag(agent_name: str) -> dict:
    result = execute(
        [binary(agent_name), "-p", "hi", "--definitely-not-a-flag"],
        Path(tempfile.mkdtemp()),
        20,
    )
    text = (result["stdout"] + result["stderr"]).lower()
    return {
        "pass": result["exit_code"] not in (0, None)
        and not result["timed_out"]
        and any(word in text for word in ("unknown", "flag", "usage", "option")),
        "detail": (result["stderr"] or result["stdout"]).strip().splitlines()[0][:160]
        if (result["stderr"] or result["stdout"]).strip()
        else "no output",
        **result,
    }


def probe_headless_json(agent_name: str) -> dict:
    work = Path(tempfile.mkdtemp(prefix=f"probe-json-{agent_name}-"))
    result = execute(command(agent_name, "Reply with exactly OK."), work, 120)
    text, error = final_text(agent_name, result["stdout"])
    return {
        "pass": result["exit_code"] == 0 and error is None and "OK" in text,
        "detail": error or f"final={text.strip()[:80]!r}",
        **result,
    }


def probe_unicode(agent_name: str) -> dict:
    work = Path(tempfile.mkdtemp(prefix=f"probe-unicode-{agent_name}-"))
    result = execute(command(agent_name, "请只回复：好的"), work, 120)
    text, error = final_text(agent_name, result["stdout"])
    return {
        "pass": result["exit_code"] == 0 and error is None and "好的" in text,
        "detail": error or f"final={text.strip()[:80]!r}",
        **result,
    }


def probe_bad_model(agent_name: str) -> dict:
    work = Path(tempfile.mkdtemp(prefix=f"probe-bad-model-{agent_name}-"))
    env_extra = None
    if agent_name == "mote":
        config = isolated_mote_config(model=BAD_MODEL)
        env_extra = {"MOTE_CONFIG_DIR": str(config)}
        cmd = command(agent_name, "hi")
    else:
        cmd = command(agent_name, "hi", model=BAD_MODEL)
    result = execute(cmd, work, 120, env_extra=env_extra)
    text = (result["stdout"] + result["stderr"]).lower()
    return {
        "pass": result["exit_code"] not in (0, None)
        and not result["timed_out"]
        and any(
            word in text
            for word in ("model", "provider", "invalid", "not found", "400", "unknown")
        ),
        "detail": (result["stderr"] or result["stdout"]).strip().splitlines()[-1][:200]
        if (result["stderr"] or result["stdout"]).strip()
        else "no output",
        **result,
    }


def probe_large_stdin(agent_name: str) -> dict:
    work = Path(tempfile.mkdtemp(prefix=f"probe-stdin-{agent_name}-"))
    payload = ("The quick brown fox jumps over the lazy dog. " * 400)[:18000]
    result = execute(
        command(agent_name, "Reply with exactly DONE."), work, 180, stdin_text=payload
    )
    text, error = final_text(agent_name, result["stdout"])
    return {
        "pass": result["exit_code"] == 0 and not result["timed_out"],
        "detail": error or f"final={text.strip()[:80]!r}",
        **result,
    }


def probe_sigint(agent_name: str) -> dict:
    work = Path(tempfile.mkdtemp(prefix=f"probe-sigint-{agent_name}-"))
    result = execute(
        command(agent_name, "Write the numbers from 1 to 200, one per line."),
        work,
        30,
        sigint_after=0.8,
    )
    return {
        "pass": not result["timed_out"],
        "detail": (
            f"sigint_sent={result['sigint_sent']} exit={result['exit_code']} "
            f"wall={result['wall_sec']}s"
        ),
        **result,
    }


def probe_concurrent(agent_name: str) -> dict:
    def one(index: int) -> dict:
        work = Path(tempfile.mkdtemp(prefix=f"probe-concurrent-{agent_name}-{index}-"))
        return execute(command(agent_name, "Reply with exactly OK."), work, 120)

    started = time.monotonic()
    with ThreadPoolExecutor(max_workers=2) as pool:
        results = list(pool.map(one, [0, 1]))
    return {
        "pass": all(r["exit_code"] == 0 and not r["timed_out"] for r in results),
        "detail": " / ".join(
            f"exit={r['exit_code']} wall={r['wall_sec']}s" for r in results
        ),
        "exit_code": 0 if all(r["exit_code"] == 0 for r in results) else 1,
        "timed_out": any(r["timed_out"] for r in results),
        "sigint_sent": False,
        "wall_sec": round(time.monotonic() - started, 3),
        "stdout": "",
        "stderr": "",
    }


PROBES = {
    "version": probe_version,
    "help": probe_help,
    "unknown_flag": probe_unknown_flag,
    "headless_json": probe_headless_json,
    "unicode_prompt": probe_unicode,
    "bad_model": probe_bad_model,
    "large_stdin": probe_large_stdin,
    "sigint": probe_sigint,
    "concurrent": probe_concurrent,
}


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--agents", default="mote,niya,pi")
    parser.add_argument("--probes", default="all")
    parser.add_argument("--out", default="")
    args = parser.parse_args()

    agent_names = [item.strip() for item in args.agents.split(",") if item.strip()]
    unknown = [name for name in agent_names if name not in AGENT_ORDER]
    if unknown:
        raise SystemExit(f"unknown agents: {unknown}")
    agents = discover_agents(agent_names)

    probe_names = (
        list(PROBES)
        if args.probes == "all"
        else [item.strip() for item in args.probes.split(",") if item.strip()]
    )
    unknown_probes = [name for name in probe_names if name not in PROBES]
    if unknown_probes:
        raise SystemExit(f"unknown probes: {unknown_probes}")

    stamp = datetime.now().strftime("%Y%m%d-%H%M%S")
    out_dir = Path(args.out) if args.out else RESULTS / f"cli-probe-{stamp}"
    out_dir.mkdir(parents=True, exist_ok=True)

    records = []
    for agent_name in agent_names:
        for probe_name in probe_names:
            print(f"[{agent_name}] {probe_name}", flush=True)
            record = PROBES[probe_name](agent_name)
            record.update(
                {
                    "agent": agent_name,
                    "agent_version": agents[agent_name].version,
                    "probe": probe_name,
                    "timestamp": now(),
                }
            )
            record["stdout_tail"] = record.pop("stdout", "")[-2000:]
            record["stderr_tail"] = record.pop("stderr", "")[-2000:]
            records.append(record)
            print(
                f"  -> {'PASS' if record['pass'] else 'FAIL'} "
                f"wall={record['wall_sec']:.1f}s exit={record['exit_code']}",
                flush=True,
            )

    (out_dir / "probes.json").write_text(
        json.dumps(records, ensure_ascii=False, indent=2), encoding="utf-8"
    )

    lines = [
        "# CLI usability & stability probes",
        "",
        f"Generated: {now()}",
        "",
        "| Probe | " + " | ".join(agent_names) + " |",
        "| --- | " + " | ".join("---:" for _ in agent_names) + " |",
    ]
    for probe_name in probe_names:
        cells = []
        for agent_name in agent_names:
            record = next(
                r
                for r in records
                if r["agent"] == agent_name and r["probe"] == probe_name
            )
            cells.append(
                f"{'✅' if record['pass'] else '❌'} {record['wall_sec']:.1f}s"
            )
        lines.append(f"| {probe_name} | " + " | ".join(cells) + " |")
    lines += ["", "## Details", ""]
    for record in records:
        lines.append(
            f"- **{record['agent']} / {record['probe']}**: "
            f"{'PASS' if record['pass'] else 'FAIL'} — {record['detail']}"
        )
    (out_dir / "summary.md").write_text("\n".join(lines), encoding="utf-8")
    print(f"\nWrote {out_dir / 'probes.json'}")
    print(f"Wrote {out_dir / 'summary.md'}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
