#!/usr/bin/env python3
"""Aggregate one or more evaluation result directories into a Markdown report.

Usage:
    python3 eval/harness/analyze.py eval/results/pilot-3x-2026-12-13
    python3 eval/harness/analyze.py results/a results/b --out report-data.md
"""

from __future__ import annotations

import argparse
import json
import statistics
from collections import Counter, defaultdict
from pathlib import Path


def load_records(paths: list[Path]) -> list[dict]:
    records: list[dict] = []
    for path in paths:
        result_file = path / "results.json" if path.is_dir() else path
        records.extend(json.loads(result_file.read_text(encoding="utf-8")))
    return records


def median(values: list[float]) -> float:
    return statistics.median(values) if values else 0.0


def p95(values: list[float]) -> float:
    if not values:
        return 0.0
    ordered = sorted(values)
    index = min(len(ordered) - 1, int(round(0.95 * (len(ordered) - 1))))
    return ordered[index]


def fmt(value: float, digits: int = 2) -> str:
    return f"{value:.{digits}f}"


def prompt_tokens(record: dict) -> int:
    """Total prompt tokens under one cross-agent definition.

    mote reports the OpenAI convention: input_tokens already includes cache
    reads. Pi-compatible agents (niya/pi) report uncached input only and put
    cached tokens in cache_read/cache_write. Newer records carry a normalized
    prompt_tokens field; the fallback handles results written before it existed.
    """
    if "prompt_tokens" in record:
        return int(record["prompt_tokens"])
    if record.get("agent") == "mote":
        return int(record["input_tokens"])
    return (
        int(record["input_tokens"])
        + int(record.get("cache_read_tokens", 0))
        + int(record.get("cache_write_tokens", 0))
    )


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("paths", nargs="+", type=Path)
    parser.add_argument("--out", type=Path, default=None)
    args = parser.parse_args()

    records = load_records(args.paths)
    if not records:
        raise SystemExit("no records")

    agents = sorted({r["agent"] for r in records})
    tasks = sorted({r["task_id"] for r in records})
    lines: list[str] = ["# Evaluation analysis", ""]

    versions: dict[str, str] = {}
    for record in records:
        versions.setdefault(record["agent"], record.get("agent_version", "unknown"))
    lines += ["## Versions", ""]
    for agent in agents:
        lines.append(f"- {agent}: `{versions[agent]}`")
    lines.append("")

    lines += [
        "## Overall",
        "",
        "| Agent | Runs | Passes | TSR | pass@1 | pass@3 | Median wall (s) | P95 wall (s) | Median turns | Median tools | Median prompt tok | Total prompt tok | Prompt tok/pass | Median cost | Total cost | Cost/pass |",
        "| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |",
    ]
    per_agent: dict[str, dict] = {}
    for agent in agents:
        recs = [r for r in records if r["agent"] == agent]
        passes = sum(1 for r in recs if r["success"])
        task_groups: dict[str, list[dict]] = defaultdict(list)
        for record in recs:
            task_groups[record["task_id"]].append(record)
        pass_at_3 = sum(
            1 for group in task_groups.values() if any(r["success"] for r in group)
        ) / len(task_groups)
        walls = [r["wall_sec"] for r in recs]
        costs = [r["cost_usd"] for r in recs]
        per_agent[agent] = {
            "recs": recs,
            "tsr": passes / len(recs),
            "pass@3": pass_at_3,
            "passes": passes,
        }
        prompt_values = [prompt_tokens(r) for r in recs]
        total_prompt = sum(prompt_values)
        lines.append(
            f"| {agent} | {len(recs)} | {passes} | {fmt(passes / len(recs) * 100, 1)}% | "
            f"{fmt(passes / len(recs) * 100, 1)}% | {fmt(pass_at_3 * 100, 1)}% | "
            f"{fmt(median(walls), 1)} | {fmt(p95(walls), 1)} | "
            f"{fmt(median([r['turns'] for r in recs]), 1)} | "
            f"{fmt(median([r['tool_calls'] for r in recs]), 1)} | "
            f"{fmt(median(prompt_values), 0)} | "
            f"{total_prompt} | "
            f"{fmt(total_prompt / passes, 0) if passes else 'n/a'} | "
            f"${fmt(median(costs), 4)} | "
            f"${fmt(sum(costs), 4)} | "
            f"${fmt(sum(costs) / passes, 4) if passes else 'n/a'} |"
        )

    lines += [
        "",
        "## Per-task pass rate",
        "",
        "| Task | " + " | ".join(agents) + " |",
        "| --- | " + " | ".join("---:" for _ in agents) + " |",
    ]
    for task in tasks:
        cells = []
        for agent in agents:
            group = [
                r for r in records if r["agent"] == agent and r["task_id"] == task
            ]
            passed = sum(1 for r in group if r["success"])
            cells.append(f"{passed}/{len(group)}")
        lines.append(f"| {task} | " + " | ".join(cells) + " |")

    lines += [
        "",
        "## Task variance",
        "",
        "| Task | Agent | Pass | Turns min/med/max | Wall min/med/max (s) | Prompt tok min/med/max | Cost min/med/max (USD) |",
        "| --- | --- | ---: | --- | --- | --- | --- |",
    ]
    for task in tasks:
        for agent in agents:
            group = [
                r for r in records if r["agent"] == agent and r["task_id"] == task
            ]
            if not group:
                continue

            def triplet(values: list[float], digits: int = 1) -> str:
                return (
                    f"{fmt(min(values), digits)}/"
                    f"{fmt(median(values), digits)}/"
                    f"{fmt(max(values), digits)}"
                )

            passed = sum(1 for r in group if r["success"])
            lines.append(
                f"| {task} | {agent} | {passed}/{len(group)} | "
                f"{triplet([r['turns'] for r in group], 0)} | "
                f"{triplet([r['wall_sec'] for r in group])} | "
                f"{triplet([prompt_tokens(r) for r in group], 0)} | "
                f"{triplet([r['cost_usd'] for r in group], 4)} |"
            )

    lines += [
        "",
        "## Success within wall budget",
        "",
        "Completion rate counts only successful runs whose wall time is at or below the budget.",
        "",
        "| Budget | Agent | Passed within budget | Rate |",
        "| ---: | --- | ---: | ---: |",
    ]
    for budget in (30, 60, 120, 300):
        for agent in agents:
            recs = [r for r in records if r["agent"] == agent]
            within = sum(1 for r in recs if r["success"] and r["wall_sec"] <= budget)
            lines.append(
                f"| {budget}s | {agent} | {within}/{len(recs)} | "
                f"{fmt(within / len(recs) * 100, 1)}% |"
            )

    lines += ["", "## Tool failures by status", ""]
    for agent in agents:
        counter = Counter()
        for record in per_agent[agent]["recs"]:
            for error in record.get("tool_errors") or []:
                counter[f"{error.get('tool')}:{error.get('status')}"] += 1
        if counter:
            lines.append(f"**{agent}**")
            lines.append("")
            for key, count in counter.most_common():
                lines.append(f"- `{key}` × {count}")
            lines.append("")

    lines += ["## Failures", ""]
    failures = [r for r in records if not r["success"]]
    if not failures:
        lines.append("None.")
    for record in failures:
        check = record.get("check") or {}
        detail = (check.get("detail") or "").replace("\n", " ")[:300]
        errors = [
            f"{e.get('tool')}:{e.get('status')}"
            for e in (record.get("tool_errors") or [])
        ]
        lines += [
            f"### {record['task_id']} × {record['agent']} (run {record['run']})",
            "",
            f"- exit={record['exit_code']} timeout={record['timed_out']} "
            f"check={check.get('passed')} stop={record.get('stop_reason')}",
            f"- check detail: {detail or '(none)'}",
            f"- tool errors: {', '.join(errors) or '(none)'}",
            f"- stderr: `{(record.get('stderr_tail') or '').strip()[-240:]}`",
            "",
        ]

    output = "\n".join(lines)
    if args.out:
        args.out.write_text(output, encoding="utf-8")
        print(f"wrote {args.out}")
    else:
        print(output)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
