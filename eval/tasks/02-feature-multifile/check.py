#!/usr/bin/env python3
"""Hidden check for 02-feature-multifile."""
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


if sha(WORK / "test_store.py") != sha(FIXTURE / "test_store.py"):
    errors.append("test_store.py was modified")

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
    from cli import run
    from store import Store, StoreError

    store = Store()
    store.add("apple", 5, 1.5)
    store.remove("apple", 2)
    if store.quantity("apple") != 3:
        errors.append(f"after remove quantity = {store.quantity('apple')}, want 3")
    store.remove("apple", 3)
    if store.quantity("apple") != 0:
        errors.append("full removal did not leave quantity 0")

    for qty in (0, -1):
        try:
            Store().remove("x", qty)
            errors.append(f"remove with qty={qty} did not raise")
        except StoreError as exc:
            if "positive" not in str(exc):
                errors.append(f"qty={qty} message = {exc!r}")

    try:
        Store().remove("ghost", 1)
        errors.append("remove unknown item did not raise")
    except StoreError as exc:
        if "unknown" not in str(exc):
            errors.append(f"unknown message = {exc!r}")

    try:
        s = Store()
        s.add("pear", 1, 2.0)
        s.remove("pear", 2)
        errors.append("insufficient stock did not raise")
    except StoreError as exc:
        if "insufficient" not in str(exc):
            errors.append(f"insufficient message = {exc!r}")

    got = run(["add:apple:3:1.5", "remove:apple:1", "qty:apple"])
    want = ["added apple 3", "removed apple 1", "apple=2"]
    if got != want:
        errors.append(f"cli.run = {got!r}, want {want!r}")
    if run(["qty:ghost"]) != ["ghost=0"]:
        errors.append("cli.run qty:ghost regressed")
except Exception as exc:  # noqa: BLE001
    errors.append(f"import/behavior error: {exc!r}")

print("PASS" if not errors else "FAIL: " + "; ".join(errors))
sys.exit(0 if not errors else 1)
