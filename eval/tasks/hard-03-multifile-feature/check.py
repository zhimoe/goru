#!/usr/bin/env python3
"""Hidden check for 10-hard-multifile-feature."""
import hashlib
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


if sha(WORK / "test_service.py") != sha(FIXTURE / "test_service.py"):
    errors.append("test_service.py was modified")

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
    from service import IssueService

    with tempfile.TemporaryDirectory() as tmp:
        path = Path(tmp) / "issues.json"
        service = IssueService(path)
        service.add("First")
        service.add("Second")
        closed = service.close(1)
        if closed.status != "closed":
            errors.append(f"close returned status {closed.status!r}")
        if IssueService(path).list()[0].status != "closed":
            errors.append("close did not persist across service instances")
        if [item.id for item in service.list("closed")] != [1]:
            errors.append(f"list('closed') = {[i.id for i in service.list('closed')]!r}")
        if [item.id for item in service.list("open")] != [2]:
            errors.append(f"list('open') = {[i.id for i in service.list('open')]!r}")
        if [item.id for item in service.list()] != [1, 2]:
            errors.append("list() did not return all issues")
        try:
            service.close(99)
            errors.append("close unknown issue did not raise")
        except KeyError as exc:
            if "issue not found" not in str(exc):
                errors.append(f"close unknown message = {exc!r}")

        run_path = Path(tmp) / "cli.json"
        first = run(run_path, ["add:First", "add:Second", "close:1", "list:open"])
        want = ["added 1 First", "added 2 Second", "closed 1 closed", "2 open Second"]
        if first != want:
            errors.append(f"cli sequence = {first!r}, want {want!r}")
        if run(run_path, ["list:closed"]) != ["1 closed First"]:
            errors.append(f"cli list:closed = {run(run_path, ['list:closed'])!r}")
        if run(run_path, ["list:all"]) != ["1 closed First", "2 open Second"]:
            errors.append(f"cli list:all = {run(run_path, ['list:all'])!r}")
        if run(run_path, ["list"]) != ["1 closed First", "2 open Second"]:
            errors.append("cli bare list regressed")
except Exception as exc:  # noqa: BLE001
    errors.append(f"import/behavior error: {exc!r}")

print("PASS" if not errors else "FAIL: " + "; ".join(errors))
sys.exit(0 if not errors else 1)
