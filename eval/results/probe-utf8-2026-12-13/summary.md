# Agent evaluation summary

Generated: 2026-12-13T15:10:15.648440+00:00

## Versions

- **goru**: `goru 2.0.0`
- **niya**: `niya 0.8.6`
- **pi**: `1.8.0`

## Per-task results

| Task | Agent | Pass | Wall (s) | Turns | Tools | Input tok | Output tok | Cost (USD) | Check |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | --- |
| 07b-encoding-robustness | goru | ❌ | 4.8 | 5 | 5 | 22148 | 546 | 0.0062 | FAIL: answer does not mention the 15-byte length; answer does not mention UTF-8; answer does not identify the bytes as invalid UTF-8 |
| 07b-encoding-robustness | goru | ❌ | 2.1 | 2 | 4 | 8535 | 251 | 0.0026 | FAIL: answer does not mention the 15-byte length; answer does not mention UTF-8; answer does not identify the bytes as invalid UTF-8 |
| 07b-encoding-robustness | goru | ❌ | 1.5 | 2 | 3 | 8481 | 232 | 0.0026 | FAIL: answer does not mention the 15-byte length; answer does not mention UTF-8; answer does not identify the bytes as invalid UTF-8 |
| 07b-encoding-robustness | niya | ✅ | 3.1 | 3 | 3 | 2486 | 501 | 0.0014 | PASS |
| 07b-encoding-robustness | niya | ✅ | 4.0 | 3 | 3 | 2562 | 689 | 0.0016 | PASS |
| 07b-encoding-robustness | niya | ✅ | 2.2 | 2 | 1 | 2354 | 319 | 0.0011 | PASS |
| 07b-encoding-robustness | pi | ✅ | 1.9 | 2 | 2 | 1434 | 355 | 0.0009 | PASS |
| 07b-encoding-robustness | pi | ✅ | 1.8 | 2 | 1 | 1418 | 271 | 0.0008 | PASS |
| 07b-encoding-robustness | pi | ✅ | 2.1 | 2 | 2 | 1505 | 318 | 0.0008 | PASS |

## Aggregate

| Agent | Pass rate | Avg wall (s) | Avg turns | Avg tools | Avg cost (USD) |
| --- | ---: | ---: | ---: | ---: | ---: |
| goru | 0/3 | 2.8 | 3.0 | 4.0 | 0.0038 |
| niya | 3/3 | 3.1 | 2.7 | 2.3 | 0.0014 |
| pi | 3/3 | 1.9 | 2.0 | 1.7 | 0.0008 |

Success requires: agent exit 0, structured output parsed, and the hidden check passed.
Costs are self-reported by each CLI; compare within a run, not as billing truth.
