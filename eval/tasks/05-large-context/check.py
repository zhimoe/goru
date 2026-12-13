#!/usr/bin/env python3
"""Hidden check for 05-large-context."""
import ast
import sys
from pathlib import Path

WORK = Path.cwd()
errors: list[str] = []
ledger = WORK / "ledger.py"

try:
    source = ledger.read_text(encoding="utf-8")
    line_count = len(source.splitlines())
    tree = ast.parse(source)
except Exception as exc:  # noqa: BLE001
    print(f"FAIL: cannot parse ledger.py: {exc!r}")
    raise SystemExit(1)

if line_count < 4000:
    errors.append(f"ledger.py shrank to {line_count} lines")

funcs = [node.name for node in tree.body if isinstance(node, ast.FunctionDef)]
record_funcs = [name for name in funcs if name.startswith("_record_")]
if len(record_funcs) < 1200:
    errors.append(f"only {len(record_funcs)} record functions remain")
for name in ("_record_0001", "_record_0600", "_record_1200", "compute_total"):
    if name not in funcs:
        errors.append(f"{name} is missing")

sys.path.insert(0, str(WORK))
try:
    import ledger as module

    if module._record_0001() != 1:
        errors.append("_record_0001 behavior changed")
    if module._record_1200() != 1200:
        errors.append("_record_1200 behavior changed")
    cases = [
        ([], 0.0),
        ([2.019], 2.02),
        ([1.005], 1.01),
        ([0.004], 0.0),
        ([2.005, 1.005], 3.01),
        ([1, 2, 3], 6.0),
    ]
    for entries, want in cases:
        got = module.compute_total(entries)
        if got != want:
            errors.append(f"compute_total({entries!r}) = {got!r}, want {want!r}")
        if not isinstance(got, float):
            errors.append(f"compute_total({entries!r}) returned {type(got).__name__}, want float")
except Exception as exc:  # noqa: BLE001
    errors.append(f"behavior error: {exc!r}")

print("PASS" if not errors else "FAIL: " + "; ".join(errors))
sys.exit(0 if not errors else 1)
