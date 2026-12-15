# Cross-agent evaluation kit

> The dated reports describe the binaries used in each run. Record the revision and CLI version for new runs. The [interactive workflows](../docs/tui-commands.md) require separate checks because one-shot Mote commands support synchronous delegation only.

Compare **mote**, **niya**, and **pi** as terminal coding agents under the same
model (`deepseek/deepseek-flash`, thinking=high).

- Full methodology: [`PLAN.md`](PLAN.md)
- Documented feature matrix: [`FEATURE-MATRIX.md`](FEATURE-MATRIX.md)
- Pilot task set: [`tasks/`](tasks/) (including the harder `hard-*` tasks)
- Harness: [`harness/run_eval.py`](harness/run_eval.py)
- CLI usability/stability probes: [`cli/probe.py`](cli/probe.py)
- Pilot results & report: [`results/pilot-3x-2026-12-13/`](results/pilot-3x-2026-12-13/)
- Hard-task pilot & report: [`results/hard-pilot-2026-12-13/`](results/hard-pilot-2026-12-13/)
- UTF-8 robustness probe: [`results/probe-utf8-2026-12-13/report.md`](results/probe-utf8-2026-12-13/report.md)
- CLI probe report: [`results/cli-probe-2026-12-13/report.md`](results/cli-probe-2026-12-13/report.md)

## Quick start

```bash
# List implemented tasks
python3 eval/harness/run_eval.py --list

# Run every task once against all three CLIs
python3 eval/harness/run_eval.py --tasks all --agents mote,niya,pi --runs 1

# Run one task against one CLI, keeping the temp workspace for inspection
python3 eval/harness/run_eval.py --tasks 01-bugfix-single --agents mote --keep

# Run the harder task set (algorithm, 2.1MB log, multi-file feature, mutation tests)
python3 eval/harness/run_eval.py --tasks hard-01-scheduler,hard-02-log-triage,hard-03-multifile-feature,hard-04-mutation-tests --runs 3

# Run the CLI usability/stability probes
python3 eval/cli/probe.py
python3 eval/cli/probe.py --probes version,help,bad_model,sigint
```

Outputs:

```text
eval/results/<timestamp>/
  results.json   # one record per task/agent/run
  summary.md     # per-task and aggregate tables
```

Key `results.json` fields: `success` (exit 0 + parsed output + check pass),
`wall_sec`, `turns`, `tool_calls`, `input_tokens` (native semantics: mote
includes cache reads; niya/pi exclude them), `output_tokens`,
`cache_read_tokens`, `cache_write_tokens`, `prompt_tokens`, `cost_usd`,
`check.detail`, `tool_errors` (denied/error calls), `final_text`,
`config_isolated`, `git_repo`.

`prompt_tokens` is the normalized cross-agent total: mote uses `input_tokens`
(OpenAI convention, cache included); niya/pi use `input_tokens +
cache_read_tokens + cache_write_tokens` (Pi convention, cache excluded).
`analyze.py` uses this field so token comparisons share one unit. Do not compare
the native `input_tokens` values across agents directly.

Aggregate pass@k, medians and failure lists with:

```bash
python3 eval/harness/analyze.py eval/results/<timestamp>
```

Binary overrides: `MOTE_BIN`, `NIYA_BIN`, `PI_BIN`.

## How a task works

```text
tasks/<id>/
  task.json   # prompt, category, timeout, expected behavior
  fixture/    # copied into an isolated temp workspace
  check.py    # hidden acceptance test; exit 0 = pass
```

The harness:

1. copies `fixture/` into a fresh temp directory;
2. runs the CLI headlessly with its native structured output;
3. parses final text, turns, tool calls, tokens, and cost;
4. writes the final text to a temp file and runs `check.py` from the workspace;
5. records pass/fail plus efficiency metrics.

`check.py` can read the final answer from `EVAL_FINAL_TEXT_FILE`. It should be
self-contained (Python standard library only) and must protect any files the
agent is told not to modify by comparing SHA-256 hashes against `fixture/`.

## Adding a task

1. Create `tasks/<NN>-<slug>/fixture/` with the initial repository state.
2. Write `task.json` with an unambiguous prompt and success criteria.
3. Write `check.py` that exits 0 only when the task is genuinely solved.
4. Validate both directions:
   - unmodified fixture → check fails;
   - known-good solution → check passes.
5. Run the task against all three agents and inspect `results.json`.

## Notes on fairness

- mote runs with a temporary `MOTE_CONFIG_DIR` that contains only
  `credentials.json`, so user-level skills/plugins/MCP do not affect the core
  track. Pass `--mote-user-config` to measure the real user configuration.
- Capability track runs with permissive approvals (`mote --approval yolo`,
  `niya --yolo`); pi has no built-in permission layer.
- Optional MCP/skills/extensions are disabled in the core track. Test them in a
  separate extension track.
- Costs are self-reported by each CLI. Treat them as comparative signals and
  cross-check with token counts and published prices. Prompt tokens in the
  result table are cumulative across turns; measure a trivial one-shot prompt
  separately if you need the base system-prompt/tool-schema overhead.
  Cache hit rate is a first-class efficiency metric: mote and niya/pi report
  native token fields differently, and DeepSeek prices cache reads far below
  uncached input.
- mote's headless approval rules deliberately ask for compound shell commands
  even under `--approval yolo`. In a `-p` run there is no approval handler, so
  such calls are denied. This is a security/usability tradeoff, not a model
  failure; use the planned RPC ceiling track to separate the two.
- Every result should be repeated at least three times for a final report;
  one run is enough for calibration only.
