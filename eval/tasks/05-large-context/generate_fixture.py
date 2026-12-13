#!/usr/bin/env python3
"""Generate the large-context ledger fixture deterministically."""

from pathlib import Path

OUT = Path(__file__).resolve().parent / "fixture" / "ledger.py"
RECORDS = 1200

lines = [
    '"""Synthetic ledger fixture used to test navigation in a large file."""',
    "",
]

for index in range(1, RECORDS + 1):
    lines += [
        f"def _record_{index:04d}():",
        f"    return {index}",
        "",
        "",
    ]
    if index == RECORDS // 2:
        lines += [
            "def compute_total(entries):",
            '    """Return the sum of entries rounded to two decimals."""',
            "    total = 0.0",
            "    for value in entries:",
            "        total += float(value)",
            "    return int(total * 100) / 100",
            "",
            "",
        ]

OUT.parent.mkdir(parents=True, exist_ok=True)
OUT.write_text("\n".join(lines), encoding="utf-8")
print(f"wrote {OUT} ({len(lines)} lines)")
