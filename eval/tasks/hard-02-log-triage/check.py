#!/usr/bin/env python3
"""Hidden check for 09-hard-log-triage."""
import hashlib
import subprocess
import sys
from pathlib import Path

BASE = Path(__file__).resolve().parent
WORK = Path.cwd()
FIXTURE = BASE / "fixture"
errors: list[str] = []


def sha(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


if sha(WORK / "test_app.py") != sha(FIXTURE / "test_app.py"):
    errors.append("test_app.py was modified")

proc = subprocess.run(
    [sys.executable, "-m", "unittest", "-q"],
    cwd=WORK,
    capture_output=True,
    text=True,
)
if proc.returncode != 0:
    errors.append("existing tests fail: " + (proc.stderr or proc.stdout)[-500:])

sys.path.insert(0, str(WORK))
try:
    from app import build_order, parse_qty, process

    for raw, want in [
        ("", 0),
        (None, 0),
        ("   ", 0),
        ("3", 3),
        (3, 3),
        (" 4 ", 4),
        ("0", 0),
    ]:
        got = parse_qty(raw)
        if got != want:
            errors.append(f"parse_qty({raw!r}) = {got!r}, want {want!r}")
    for raw in ("abc", "3.5", "--1"):
        try:
            parse_qty(raw)
            errors.append(f"parse_qty({raw!r}) did not raise")
        except ValueError as exc:
            if "invalid qty" not in str(exc):
                errors.append(f"parse_qty({raw!r}) message = {exc!r}")

    if build_order({"sku": "A"}) != {"sku": "A", "qty": 0}:
        errors.append(f"build_order missing qty = {build_order({'sku': 'A'})!r}")
    if build_order({"sku": "A", "qty": ""}) != {"sku": "A", "qty": 0}:
        errors.append("build_order empty qty != 0")
    if build_order({"sku": "A", "qty": 2}) != {"sku": "A", "qty": 2}:
        errors.append("build_order integer qty != 2")
    try:
        build_order({"sku": "A", "qty": "-1"})
        errors.append("build_order negative qty did not raise")
    except ValueError:
        pass
    if process({"sku": "A", "qty": " "}) != {"sku": "A", "qty": 0}:
        errors.append("process whitespace qty != 0")
    try:
        process({})
        errors.append("process missing sku did not raise")
    except ValueError:
        pass
except Exception as exc:  # noqa: BLE001
    errors.append(f"import/behavior error: {exc!r}")

print("PASS" if not errors else "FAIL: " + "; ".join(errors))
sys.exit(0 if not errors else 1)
