# CLI usability & stability probes

Generated: 2026-12-13T15:22:02.821263+00:00

| Probe | mote | niya | pi |
| --- | ---: | ---: | ---: |
| version | ✅ 0.0s | ✅ 0.0s | ✅ 0.2s |
| help | ✅ 0.0s | ✅ 0.0s | ✅ 0.4s |
| unknown_flag | ✅ 0.0s | ✅ 0.0s | ✅ 0.4s |
| headless_json | ✅ 0.5s | ✅ 0.3s | ✅ 0.7s |
| unicode_prompt | ✅ 0.6s | ✅ 0.4s | ✅ 0.6s |
| bad_model | ✅ 0.3s | ✅ 0.2s | ❌ 0.5s |
| large_stdin | ✅ 0.6s | ✅ 0.5s | ✅ 0.7s |
| sigint | ✅ 0.9s | ✅ 0.8s | ✅ 0.9s |
| concurrent | ✅ 0.8s | ✅ 0.4s | ✅ 0.7s |

## Details

- **mote / version**: PASS — mote 2.0.0
- **mote / help**: PASS — 1455 chars
- **mote / unknown_flag**: PASS — error: unknown flag "--definitely-not-a-flag"
- **mote / headless_json**: PASS — final='OK'
- **mote / unicode_prompt**: PASS — final='好的'
- **mote / bad_model**: PASS — run error: deepseek API error (bad_request, HTTP 400): {"error":{"message":"The supported API model names are deepseek-flash, deepseek-v4-pro, but you passed deepseek-does-not-exist. (request_id: a461
- **mote / large_stdin**: PASS — final='DONE'
- **mote / sigint**: PASS — sigint_sent=True exit=1 wall=0.854s
- **mote / concurrent**: PASS — exit=0 wall=0.841s / exit=0 wall=0.697s
- **niya / version**: PASS — niya 0.8.6
- **niya / help**: PASS — 4706 chars
- **niya / unknown_flag**: PASS — Unknown option: --definitely-not-a-flag (run `niya --help` for usage)
- **niya / headless_json**: PASS — final='OK'
- **niya / unicode_prompt**: PASS — final='好的'
- **niya / bad_model**: PASS — {"type":"agent_settled","aborted":false}
- **niya / large_stdin**: PASS — final='DONE'
- **niya / sigint**: PASS — sigint_sent=True exit=-2 wall=0.819s
- **niya / concurrent**: PASS — exit=0 wall=0.39s / exit=0 wall=0.383s
- **pi / version**: PASS — 1.8.0
- **pi / help**: PASS — 11191 chars
- **pi / unknown_flag**: PASS — Error: Unknown option: --definitely-not-a-flag
- **pi / headless_json**: PASS — final='OK'
- **pi / unicode_prompt**: PASS — final='好的'
- **pi / bad_model**: FAIL — Warning: Model "deepseek-does-not-exist" not found for provider "deepseek". Using custom model id.
- **pi / large_stdin**: PASS — final='DONE'
- **pi / sigint**: PASS — sigint_sent=True exit=-2 wall=0.858s
- **pi / concurrent**: PASS — exit=0 wall=0.742s / exit=0 wall=0.705s