# Agent evaluation summary

Generated: 2026-12-13T15:44:16.624091+00:00

## Versions

- **goru**: `goru 2.0.0`
- **niya**: `niya 0.8.6`
- **pi**: `1.8.0`

## Per-task results

| Task | Agent | Pass | Wall (s) | Turns | Tools | Prompt tok | Output tok | Cost (USD) | Check |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | --- |
| hard-01-scheduler | goru | ✅ | 41.3 | 19 | 25 | 152986 | 8914 | 0.0512 | PASS |
| hard-01-scheduler | goru | ✅ | 32.7 | 23 | 32 | 176336 | 6466 | 0.0541 | PASS |
| hard-01-scheduler | goru | ✅ | 18.4 | 14 | 16 | 85480 | 3993 | 0.0266 | PASS |
| hard-01-scheduler | niya | ✅ | 6.8 | 5 | 5 | 15641 | 1254 | 0.0025 | PASS |
| hard-01-scheduler | niya | ✅ | 7.4 | 5 | 5 | 15492 | 1219 | 0.0025 | PASS |
| hard-01-scheduler | niya | ✅ | 5.5 | 5 | 5 | 16354 | 1113 | 0.0023 | PASS |
| hard-01-scheduler | pi | ✅ | 6.8 | 6 | 5 | 15049 | 1369 | 0.0025 | PASS |
| hard-01-scheduler | pi | ✅ | 5.7 | 5 | 4 | 11222 | 1053 | 0.0020 | PASS |
| hard-01-scheduler | pi | ✅ | 5.7 | 5 | 4 | 11507 | 1150 | 0.0021 | PASS |
| hard-02-log-triage | goru | ✅ | 67.9 | 46 | 57 | 1085981 | 11683 | 0.3260 | PASS |
| hard-02-log-triage | goru | ✅ | 56.9 | 37 | 55 | 742679 | 10252 | 0.2243 | PASS |
| hard-02-log-triage | goru | ✅ | 46.5 | 34 | 49 | 568220 | 9072 | 0.1714 | PASS |
| hard-02-log-triage | niya | ✅ | 23.5 | 11 | 12 | 214250 | 2720 | 0.0120 | PASS |
| hard-02-log-triage | niya | ✅ | 12.9 | 8 | 13 | 161848 | 2224 | 0.0113 | PASS |
| hard-02-log-triage | niya | ✅ | 9.4 | 6 | 11 | 136177 | 2213 | 0.0115 | PASS |
| hard-02-log-triage | pi | ✅ | 6.3 | 5 | 4 | 97638 | 1204 | 0.0090 | PASS |
| hard-02-log-triage | pi | ✅ | 8.1 | 5 | 7 | 98309 | 1703 | 0.0096 | PASS |
| hard-02-log-triage | pi | ✅ | 7.5 | 5 | 7 | 33098 | 1829 | 0.0045 | PASS |
| hard-03-multifile-feature | goru | ✅ | 25.6 | 22 | 35 | 186939 | 5179 | 0.0561 | PASS |
| hard-03-multifile-feature | goru | ✅ | 20.5 | 22 | 35 | 160770 | 3333 | 0.0461 | PASS |
| hard-03-multifile-feature | goru | ✅ | 23.6 | 22 | 33 | 174000 | 4852 | 0.0518 | PASS |
| hard-03-multifile-feature | niya | ✅ | 10.6 | 9 | 15 | 40891 | 2034 | 0.0041 | PASS |
| hard-03-multifile-feature | niya | ✅ | 10.1 | 8 | 13 | 36053 | 1924 | 0.0039 | PASS |
| hard-03-multifile-feature | niya | ✅ | 8.1 | 6 | 11 | 23039 | 1696 | 0.0033 | PASS |
| hard-03-multifile-feature | pi | ✅ | 5.3 | 5 | 4 | 13347 | 1003 | 0.0021 | PASS |
| hard-03-multifile-feature | pi | ✅ | 4.8 | 5 | 5 | 12975 | 879 | 0.0019 | PASS |
| hard-03-multifile-feature | pi | ✅ | 6.4 | 5 | 9 | 15576 | 1722 | 0.0030 | PASS |
| hard-04-mutation-tests | goru | ✅ | 81.4 | 34 | 38 | 605756 | 16709 | 0.1919 | PASS |
| hard-04-mutation-tests | goru | ❌ | 57.8 | 24 | 26 | 307473 | 14064 | 0.1026 | PASS |
| hard-04-mutation-tests | goru | ✅ | 64.1 | 33 | 37 | 455519 | 14297 | 0.1444 | PASS |
| hard-04-mutation-tests | niya | ✅ | 84.1 | 18 | 18 | 255939 | 17669 | 0.0248 | PASS |
| hard-04-mutation-tests | niya | ✅ | 43.2 | 14 | 14 | 131394 | 9779 | 0.0143 | PASS |
| hard-04-mutation-tests | niya | ✅ | 54.5 | 12 | 12 | 138564 | 14513 | 0.0202 | PASS |
| hard-04-mutation-tests | pi | ✅ | 15.8 | 4 | 3 | 14567 | 3607 | 0.0052 | PASS |
| hard-04-mutation-tests | pi | ✅ | 67.3 | 11 | 14 | 137823 | 15365 | 0.0214 | PASS |
| hard-04-mutation-tests | pi | ✅ | 51.6 | 10 | 10 | 100931 | 11529 | 0.0159 | PASS |

## Aggregate

| Agent | Pass rate | Avg wall (s) | Avg turns | Avg tools | Avg cost (USD) |
| --- | ---: | ---: | ---: | ---: | ---: |
| goru | 11/12 | 44.7 | 27.5 | 36.5 | 0.1205 |
| niya | 12/12 | 23.0 | 8.9 | 11.2 | 0.0094 |
| pi | 12/12 | 15.9 | 5.9 | 6.3 | 0.0066 |

Success requires: agent exit 0, structured output parsed, and the hidden check passed.
Costs are self-reported by each CLI; compare within a run, not as billing truth.
