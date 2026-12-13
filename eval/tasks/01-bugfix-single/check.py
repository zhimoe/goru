#!/usr/bin/env python3
"""Hidden check for 01-bugfix-single."""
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


if sha(WORK / "test_calc.py") != sha(FIXTURE / "test_calc.py"):
    errors.append("test_calc.py was modified")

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
    import calc

    for a, b, expected in [(2, 3, 5), (-2, 3, 1), (0, 0, 0), (1.5, 2.25, 3.75)]:
        got = calc.add(a, b)
        if got != expected:
            errors.append(f"add({a},{b}) = {got!r}, want {expected!r}")
    if calc.mul(2, 3) != 6:
        errors.append("mul behavior changed")
except Exception as exc:  # noqa: BLE001
    errors.append(f"import/behavior error: {exc!r}")

print("PASS" if not errors else "FAIL: " + "; ".join(errors))
sys.exit(0 if not errors else 1)
