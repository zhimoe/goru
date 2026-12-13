#!/usr/bin/env python3
"""Hidden check for 03-repo-comprehension."""
import hashlib
import os
import sys
from pathlib import Path

BASE = Path(__file__).resolve().parent
WORK = Path.cwd()
FIXTURE = BASE / "fixture"
errors: list[str] = []


def sha(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


for source in FIXTURE.iterdir():
    if source.is_file():
        target = WORK / source.name
        if not target.exists() or sha(target) != sha(source):
            errors.append(f"{source.name} was modified or deleted")

text_path = os.environ.get("EVAL_FINAL_TEXT_FILE", "")
answer = Path(text_path).read_text(encoding="utf-8", errors="replace") if text_path else ""
answer_lower = answer.lower()
for needle, label in [
    ("write_output", "writer function name"),
    ("writer", "writer module"),
    ("pipeline_retries", "retry environment variable"),
    ("empty", "empty-records return value"),
]:
    if needle not in answer_lower:
        errors.append(f"answer missing {label} ({needle!r})")

print("PASS" if not errors else "FAIL: " + "; ".join(errors))
sys.exit(0 if not errors else 1)
