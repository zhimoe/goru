#!/usr/bin/env python3
"""Hidden check for 04-refactor-dedup."""
import ast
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


if sha(WORK / "test_pricing.py") != sha(FIXTURE / "test_pricing.py"):
    errors.append("test_pricing.py was modified")

proc = subprocess.run(
    [sys.executable, "-m", "unittest", "-q"],
    cwd=WORK,
    capture_output=True,
    text=True,
)
if proc.returncode != 0:
    errors.append("existing tests fail: " + (proc.stderr or proc.stdout)[-500:])

try:
    source = (WORK / "pricing.py").read_text(encoding="utf-8")
    tree = ast.parse(source)
except Exception as exc:  # noqa: BLE001
    tree = None
    errors.append(f"cannot parse pricing.py: {exc!r}")

if tree is not None:
    funcs = {
        node.name: node
        for node in tree.body
        if isinstance(node, ast.FunctionDef)
    }
    if "_price" not in funcs:
        errors.append("_price helper is missing")
    for name in ("price_a", "price_b", "price_c"):
        if name not in funcs:
            errors.append(f"{name} is missing")
            continue
        used = {n.id for n in ast.walk(funcs[name]) if isinstance(n, ast.Name)}
        if "_price" not in used:
            errors.append(f"{name} does not call _price")

sys.path.insert(0, str(WORK))
try:
    import pricing

    cases = [
        (pricing.price_a(10), 12.0, "price_a(10)"),
        (pricing.price_b(5), 6.0, "price_b(5)"),
        (pricing.price_c(10, 0.2), 10.0, "price_c(10,0.2)"),
        (pricing.price_c(10, 0.5), 7.0, "price_c(10,0.5)"),
    ]
    for got, want, label in cases:
        if got != want:
            errors.append(f"{label} = {got!r}, want {want!r}")
    for label, call in [
        ("price_a", lambda: pricing.price_a(-1)),
        ("price_b", lambda: pricing.price_b(-1)),
        ("price_c", lambda: pricing.price_c(-1, 0.1)),
    ]:
        try:
            call()
            errors.append(f"{label} negative input did not raise")
        except ValueError:
            pass
except Exception as exc:  # noqa: BLE001
    errors.append(f"behavior error: {exc!r}")

print("PASS" if not errors else "FAIL: " + "; ".join(errors))
sys.exit(0 if not errors else 1)
