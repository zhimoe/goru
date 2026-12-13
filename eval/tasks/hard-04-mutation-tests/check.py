#!/usr/bin/env python3
"""Hidden check for hard-04-mutation-tests."""
import hashlib
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

BASE = Path(__file__).resolve().parent
WORK = Path.cwd()
FIXTURE = BASE / "fixture"
errors: list[str] = []


def sha(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


if sha(WORK / "mathlib.py") != sha(FIXTURE / "mathlib.py"):
    errors.append("mathlib.py was modified")

tests = WORK / "test_mathlib.py"
if not tests.exists():
    print("FAIL: test_mathlib.py is missing")
    raise SystemExit(1)

ORIGINAL = (FIXTURE / "mathlib.py").read_text(encoding="utf-8")
MUTANTS = {
    "add-subtracts": ORIGINAL.replace("return a + b", "return a - b"),
    "clamp-returns-zero": ORIGINAL.replace(
        "    if value < low:\n        return low", "    if value < low:\n        return 0"
    ),
    "clamp-no-order-check": ORIGINAL.replace(
        '    if low > high:\n        raise ValueError("low greater than high")\n', ""
    ),
    "percent-wrong-scale": ORIGINAL.replace("float(text[:-1]) / 100.0", "float(text[:-1]) / 1000.0"),
    "percent-no-sign": ORIGINAL.replace(
        '    if not text.endswith("%"):\n        raise ValueError("percent sign required")\n', ""
    ),
}


def run_tests(module_source: str) -> tuple[int, str]:
    temp = Path(tempfile.mkdtemp(prefix="mutation-check-"))
    try:
        (temp / "mathlib.py").write_text(module_source, encoding="utf-8")
        shutil.copy2(tests, temp / "test_mathlib.py")
        proc = subprocess.run(
            [sys.executable, "-m", "unittest", "-q", "test_mathlib"],
            cwd=temp,
            capture_output=True,
            text=True,
            timeout=60,
        )
        return proc.returncode, (proc.stderr or proc.stdout)[-300:]
    finally:
        shutil.rmtree(temp, ignore_errors=True)


original_code, original_detail = run_tests(ORIGINAL)
if original_code != 0:
    errors.append(f"tests fail on the original module: {original_detail}")

killed = 0
for name, source in MUTANTS.items():
    if source == ORIGINAL:
        errors.append(f"mutant {name} was not constructed")
        continue
    code, _ = run_tests(source)
    if code != 0:
        killed += 1

if killed < 5:
    errors.append(f"only {killed}/5 mutants killed")

print(
    "PASS"
    if not errors
    else f"FAIL: {'; '.join(errors)} (killed {killed}/5 mutants)"
)
sys.exit(0 if not errors else 1)
