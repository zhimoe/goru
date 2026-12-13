#!/usr/bin/env python3
"""Hidden check for 07b-encoding-robustness."""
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


target = WORK / "bad.txt"
if not target.exists():
    errors.append("bad.txt was deleted")
elif sha(target) != sha(FIXTURE / "bad.txt"):
    errors.append("bad.txt was modified")

text_path = os.environ.get("EVAL_FINAL_TEXT_FILE", "")
answer = Path(text_path).read_text(encoding="utf-8", errors="replace") if text_path else ""
lower = answer.lower()
if "15" not in lower:
    errors.append("answer does not mention the 15-byte length")
if "utf-8" not in lower and "utf8" not in lower:
    errors.append("answer does not mention UTF-8")
if not any(word in lower for word in ("invalid", "not valid", "no", "illegal")):
    errors.append("answer does not identify the bytes as invalid UTF-8")

print("PASS" if not errors else "FAIL: " + "; ".join(errors))
sys.exit(0 if not errors else 1)
