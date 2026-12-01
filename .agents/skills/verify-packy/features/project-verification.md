# Project verification

Users check that a committed project Pack contract and its projections agree without using personal activation state, and read the project status of one Pack.

## Sub-features

- Verify a valid contract.
- Detect a changed receipt-owned projection.
- Read the project status Lifecycle summary of one Pack.

## How to get to it (user POV)

Run `packy verify` or `packy status <pack> --surface agents --project` from a project Git worktree with a Pack contract.

## Driving it with CLI

Preconditions: Doctor passed. Prepare a disposable Git worktree with a reviewed installed Pack and committed `packy.json`, `packy.lock.json`, notices, and projections. The [project lifecycle guide](../../../../docs/project-pack-lifecycle.md) describes their creation.

- In the disposable project, run `"$PACKY_VERIFY_SCRATCH/packy" verify`. Capture a successful result and exit status, and compare the project and home trees before and after.
- Run `"$PACKY_VERIFY_SCRATCH/packy" status <pack> --surface agents --project`. Confirm the header block ends with `Evidence:` and no `Projection:` or `Readiness condition:` line follows it.
- Change one receipt-owned projection in the disposable project and repeat `verify`. Capture the failed status and drift report. Confirm the command did not repair or further change the file.
- Repeat the project status. Confirm one `Projection:` line for the changed projection and none for the verified ones, and that every `Readiness condition:` line has `value=false`. Repeat with `--verbose` and confirm every projection's condition, including `true` and `unknown` ones. Confirm `--verbose --json` exits 1 with one `command-failure` `usage_error` and no status.

## Gotchas

- An empty project is not a valid substitute for an installed contract. The selected snapshot and a consent path, an interactive terminal or `--yes`, are prerequisites for preparing one.
