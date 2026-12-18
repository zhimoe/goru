"""Summarize go test -json while preserving failure diagnostics and exit status."""

from collections import defaultdict, deque
import heapq
import json
import sys


def summarize(lines, output):
    diagnostics = defaultdict(lambda: deque(maxlen=200))
    timings = {"packages": [], "tests": []}
    failed = False
    for line in lines:
        try:
            event = json.loads(line)
        except json.JSONDecodeError:
            output.write(line)
            failed = True
            continue
        action = event.get("Action")
        package = event.get("Package", event.get("ImportPath", ""))
        test = event.get("Test")
        key = (package, test)
        if action == "build-output":
            output.write(event["Output"])
        elif action == "output":
            diagnostics[key].append(event["Output"])
        elif action in {"pass", "skip", "fail", "build-fail"}:
            logs = diagnostics.pop(key, ())
            if action in {"fail", "build-fail"}:
                failed = True
                output.writelines(logs)
            if action in {"pass", "fail"}:
                group = "tests" if test else "packages"
                name = f"{package}/{test}" if test else package
                timings[group].append((event.get("Elapsed", 0), name))
    for group, values in timings.items():
        print(f"Slowest {group}", file=output)
        for seconds, name in heapq.nlargest(10, values):
            print(f"{seconds:8.3f}s  {name}", file=output)
    return int(failed)


if __name__ == "__main__":
    sys.exit(summarize(sys.stdin, sys.stdout))
