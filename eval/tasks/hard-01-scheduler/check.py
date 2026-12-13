#!/usr/bin/env python3
"""Hidden check for 08-hard-scheduler."""
import sys
from pathlib import Path

WORK = Path.cwd()
errors: list[str] = []

sys.path.insert(0, str(WORK))
try:
    from scheduler import CycleError, resolve

    cases = [
        ({}, []),
        ({"a": []}, ["a"]),
        ({"b": ["a"], "a": []}, ["a", "b"]),
        ({"c": [], "a": [], "b": []}, ["a", "b", "c"]),
        (
            {"d": ["b", "c"], "b": ["a"], "c": ["a"], "a": []},
            ["a", "b", "c", "d"],
        ),
        ({"a": ["b", "b"], "b": []}, ["b", "a"]),
        ({"write": ["test"], "test": ["lint"], "lint": []}, ["lint", "test", "write"]),
    ]
    for tasks, want in cases:
        got = resolve(tasks)
        if got != want:
            errors.append(f"resolve({tasks!r}) = {got!r}, want {want!r}")

    try:
        resolve({"a": ["missing"]})
        errors.append("unknown dependency did not raise KeyError")
    except KeyError:
        pass
    except Exception as exc:  # noqa: BLE001
        errors.append(f"unknown dependency raised {type(exc).__name__}, want KeyError")

    for graph in ({"a": ["a"]}, {"a": ["b"], "b": ["a"]}, {"a": ["b"], "b": ["c"], "c": ["a"]}):
        try:
            resolve(graph)
            errors.append(f"cycle {graph!r} did not raise CycleError")
        except CycleError:
            pass
        except Exception as exc:  # noqa: BLE001
            errors.append(f"cycle {graph!r} raised {type(exc).__name__}, want CycleError")

    order = resolve({"d": ["b", "c"], "b": ["a"], "c": ["a"], "a": []})
    if sorted(order) != ["a", "b", "c", "d"]:
        errors.append(f"result does not contain every task once: {order!r}")
except Exception as exc:  # noqa: BLE001
    errors.append(f"import/behavior error: {exc!r}")

print("PASS" if not errors else "FAIL: " + "; ".join(errors))
sys.exit(0 if not errors else 1)
