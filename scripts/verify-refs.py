#!/usr/bin/env python3
"""Validate local file:line references in markdown review/audit documents."""

import os
import re
import sys

REF_RE = re.compile(
    r"(?<![A-Za-z0-9_./-])([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+\.[A-Za-z0-9]+):(\d+)"
)


def check_text(text: str, root: str) -> list[str]:
    errors: list[str] = []
    line_counts: dict[str, int] = {}
    for m in REF_RE.finditer(text):
        rel_path, line_str = m.group(1), m.group(2)
        line_no = int(line_str)
        full_path = os.path.join(root, rel_path)
        if not os.path.isfile(full_path):
            errors.append(f"missing file: {rel_path}:{line_no}")
            continue
        if rel_path not in line_counts:
            with open(full_path, "r", encoding="utf-8", errors="replace") as f:
                line_counts[rel_path] = sum(1 for _ in f)
        total = line_counts[rel_path]
        if line_no < 1 or line_no > total:
            errors.append(f"out-of-range line: {rel_path}:{line_no} (file has {total} lines)")
    return errors


def main(argv: list[str]) -> int:
    if len(argv) < 2:
        print("usage: verify-refs.py <markdown-file> [workspace-root]", file=sys.stderr)
        return 2
    md_path = argv[1]
    root = argv[2] if len(argv) > 2 else os.getcwd()
    with open(md_path, "r", encoding="utf-8") as f:
        text = f.read()
    errors = check_text(text, root)
    if errors:
        for e in errors:
            print(e, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
