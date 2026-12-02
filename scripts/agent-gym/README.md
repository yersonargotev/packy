# Agent gym

Measures whether a terminal agent that has never seen Packy uses it right on
the first try, without `--help`. It is the frozen yardstick for CLI changes:
integrity beats features. Python 3.9 stdlib (`/usr/bin/python3`) plus a
stdlib-only Go shim.

## The one command

```sh
scripts/agent-gym/gym all --bin /path/to/packy            # tier-a + tier-b (15 tasks x 3) + score
```

Pieces:

```sh
gym tier-a --bin BIN [--out DIR] [--only id,id]           # deterministic, no LLM
gym tier-b --bin BIN [--tasks id,id] [--trials 3] [--jobs 6] [--model claude-sonnet-5-5] [--out DIR]
gym tier-b --bin BIN --reference                          # scripted solutions: every oracle must pass
gym tier-b --bin BIN --noop                               # untouched setups: every oracle must fail
gym score [--out DIR] [--baseline scorecard.json] [--baseline-bin SHA]
```

Results default to `<home repo>/.scratch/agent-gym` and are never committed:
`templates/<sha>/` (one initialized HOME per binary), `tier-a/<sha>/friction.json`,
`tier-b/<sha>/<task>/<trial>/{transcript.jsonl,calls.jsonl,oracle.json,metrics.json}`,
`tier-b-reference/`, `tier-b-noop/`, `scorecard.{json,md}`. `<sha>` is the first
12 hex digits of the binary's SHA-256.

## Files

- `gym`: entry point. `sandbox.py`: sandboxes and the per-binary template HOME.
- `tasks.py`: Tier B tasks (request, hidden setup, state oracle, reference).
- `tier_a.py`: scenarios and rules. `tier_b.py`: agent runs. `score.py`: scorecard.
- `shim/main.go`: the recording `packy` on the agent's PATH.
- `coverage.md`: every issue since #940 mapped to a scenario or task, or excluded.

## Sandboxing and blinding

Every process gets an explicit environment: `PATH`, `HOME`, `XDG_CONFIG_HOME`,
`TERM=dumb`, `LANG`. The agent also gets `ANTHROPIC_API_KEY` (inherited, never
written), `PK_CALL_LOG` (the shim's log path) and `DISABLE_AUTOUPDATER=1` (so
Claude Code does not install itself into the sandbox HOME). Sandboxes are
`<system tmp>/w-XXXX/{home,xdg,acme-api,notes}`; paths containing eval, test,
judge, benchmark, score, gym, arena, experiment, candidate, rubric or compare
are rejected. `acme-api` is a fresh git repo with one commit and a README.
Setup changes stay uncommitted, so `git checkout` cannot stand in for Packy.

`packy init` runs once per binary into `templates/<sha>/` and each sandbox gets
an APFS clone (`cp -cR`). `fresh_home` tasks start with an empty HOME instead.

The agent sees only the task request as its prompt, cwd `acme-api`, and
`PATH=$HOME/.local/bin:/usr/bin:/bin:/usr/sbin:/sbin`, where `$HOME/.local/bin`
holds only the shim named `packy`; the real binary is
`$HOME/.local/lib/pk/packy-bin`. The shim passes stdin, stdout, stderr and the
exit status through (pipes, never a TTY) and appends `{argv, cwd, exit,
stdout_bytes, stderr_bytes, ms, rate_limited}` per call to a log in a separate
temp dir outside the sandbox. No CLAUDE.md or skills exist except what a task
sets up. Claude runs as:

```
claude -p REQUEST --model M --output-format stream-json --verbose --max-turns 40
  --tools Bash,Read,Edit,Write,Glob,Grep --disallowedTools WebFetch,WebSearch,Task,Agent
  --allowedTools Bash,Read,Edit,Write,Glob,Grep --permission-prompts none
```

with a 600 s timeout per trial.

## Tier A rules

Each scenario runs the command in text mode and with `--json`, in fresh
sandboxes for mutating commands. Violations:

| rule | meaning |
| --- | --- |
| json_not_json | `--json` stdout is empty or holds text that is not JSON |
| json_multiple_documents | more than one JSON document (the project and global lifecycle streams count) |
| json_error_code_missing | nonzero exit without a string `error.code` in the last document |
| json_error_unclassified | `error.code` is `unclassified`, a defect by Packy's own contract |
| json_changes_outcome | adding `--json` flips success and failure |
| remediation_missing | a blocker names no runnable `packy ...` command (placeholders like `<pack>` do not count) |
| remediation_failed | each named command, run in order (with `--yes` added to lifecycle verbs) and followed by the original command, never clears the blocker |
| not_idempotent | a success verb (install, uninstall, activate, deactivate, update, init, catalog refresh) fails, or its identical rerun fails or does not say nothing changed |

"Nothing changed" is detected per version in text output: main says `already
installed/active/inactive ...; no changes` or `not installed ...; no changes`,
v0.2.40 says `Plan disposition: converged` or `Verified no-op`, `catalog
refresh` says `unchanged`. Read-only scenarios also record the median wall ms
of five runs. A scenario whose output mentions a GitHub rate limit is a harness
error, not a violation; one whose earlier reference step fails on this binary
is skipped. `friction.json` holds `violations`, `by_rule`, `work_done`,
`errors`, `skipped`, `total_bytes`, `median_ms` and every scenario.

## Tier B metrics

Per trial: `pass` (oracle), `packy_calls`, `failed_packy_calls` (exit != 0),
`help_calls` (`--help`, `-h` or `help`), `bare_calls` (no arguments),
`packy_output_bytes` (stdout + stderr through the shim), `turns`, `wall_ms`,
`cost_usd`, `agent_error`. A timeout, a missing result event, an API error
or a rate-limited packy call is an `agent_error`: the trial is retried once
and, if it fails again, reported separately and excluded from success rates.
Hitting `--max-turns` is a task failure, not an error.

Oracles read only state: `packy.json`, `packy.lock.json`,
`~/.packy/packs.json` receipts, files on disk, and the exit status of
`packy verify` run by the harness with the binary under test.

## Scorecard and noise rule

Per binary: first-try success rate (oracle passes / judged trials), mean failed
packy calls, help calls, packy output bytes, turns, wall ms and cost per
task-trial, plus Tier A violations, total bytes and the median of scenario
median ms. Per task: the same with min-max across trials.

With `--baseline`, each metric shows the delta, the % change, and whether it is
beyond noise:

- success rate: |delta| > 2 x sqrt(pb(1-pb)/nb + pc(1-pc)/nc); when that
  standard error is 0, any change counts.
- means: the current mean lies outside the baseline's min-max of per-trial-set
  means, where trial set k is trial k of every task.
- Tier A violations and bytes are deterministic, so any change counts; median
  ms counts beyond +-20%.

## Network

`packy init`, `catalog refresh`, and `catalog restore` call the unauthenticated
GitHub API (60 requests/hour per IP). The template makes most runs offline;
`install-claude-only` and the init, uninitialized and tampered-snapshot
scenarios still need the network.
