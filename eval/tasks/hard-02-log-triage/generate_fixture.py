#!/usr/bin/env python3
"""Generate a large, deterministic production log fixture."""

from pathlib import Path

OUT = Path(__file__).resolve().parent / "fixture" / "logs" / "app.log"
LINES = 20000
ERROR_LINE = 12345
REQUEST_ID = "req-7f3c9a41"

lines: list[str] = []
for index in range(1, LINES + 1):
    if index == ERROR_LINE:
        lines += [
            f"2026-12-13T10:12:33.123Z ERROR order-service request={REQUEST_ID} failed",
            "Traceback (most recent call last):",
            '  File "/srv/order-app/app.py", line 2, in parse_qty',
            "    return int(raw)",
            "ValueError: invalid literal for int() with base 10: ''",
            "",
        ]
    elif index == 8123:
        lines.append(
            "2026-12-13T09:58:02.551Z WARN order-service request=req-c11d timeout after 2000ms; retrying"
        )
    elif index == 17432:
        lines.append(
            "2026-12-13T10:41:19.004Z ERROR order-service request=req-9ab2 upstream reset by peer"
        )
    else:
        lines.append(
            f"2026-12-13T10:{index % 60:02d}:{index % 60:02d}.{index % 1000:03d}Z "
            f"INFO order-service request=req-{index:08x} sku=SKU-{index % 97:03d} "
            f"qty={index % 11} latency_ms={index % 240} status=ok"
        )

OUT.parent.mkdir(parents=True, exist_ok=True)
OUT.write_text("\n".join(lines) + "\n", encoding="utf-8")
print(f"wrote {OUT} ({len(lines)} lines, {OUT.stat().st_size} bytes)")
