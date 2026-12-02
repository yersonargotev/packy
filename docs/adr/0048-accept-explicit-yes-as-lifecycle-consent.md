---
status: accepted
---

# Accept explicit --yes as lifecycle consent

## Context

Every lifecycle Apply asked for consent at an interactive terminal. Without a
TTY, Apply failed with "Apply requires an interactive terminal", and the
documentation stated that JSON and piped `yes` are not consent. Automation
such as CI jobs and agent sessions had to drive a pseudo-terminal to answer
prompts it had already decided to accept.

The domain also carried an `Interactive` flag on `ApplyRequest` and
`ProjectActivationApplyRequest`. The flag duplicated what the approval
receipts already prove: that a caller approved each phase of one exact plan.

## Decision

An explicit `--yes` (alias `-y`) on one invocation of `install`,
`uninstall`, `activate`, `update`, or `deactivate`, global or
`--project`, and on the same operations inside `catalog candidate`, is
consent for every phase the fresh plan declares. That covers
`reversible-local`, `executable-external`, and `destructive-cleanup`
phases and the project `trust`, `authentication`, and
`external-requirements` categories, including a personal project activation
that `install` or `update --project` offers. The preview is still printed. Behavior is the same with
or without a TTY.

Without `--yes` and without a TTY, Apply still fails, now with "Apply requires
an interactive terminal or --yes". `--dry-run` wins over `--yes`: the
invocation previews and applies nothing, exactly as a plain `--dry-run`, and
`--yes` is accepted with nothing to approve. Agents often append `--dry-run`
to a copied command that ends in `--yes`, and rejecting it only cost a failed
call. JSON output, piped input, and environment variables are not consent, and
`--json` keeps its existing report contract.

Approval receipts are the only consent evidence in `internal/capabilitypack`.
The `Interactive` request flag is removed, and receipts do not record whether
a prompt or the flag produced them. Collecting consent is an `internal/cli`
concern.

`check --result` takes no `--yes`. It records a human observation of runtime
behavior, so it keeps requiring an interactive terminal. The TUI is unchanged.

## Rejected alternatives

- `--approve <digest>` would bind consent to one previewed plan, but callers
  would need a preview run first, and a stale plan already fails at Apply.
- An environment variable would grant consent to every command in a process
  tree, not to one invocation.
- Per-kind flags such as `--approve-destructive` add surface without a known
  caller that accepts some phases and refuses others.

## Consequences

Automation can apply reviewed Packs in one non-interactive command and verify
the result as before. Fresh-plan sealing, stale-plan rejection, and receipt
matching are unchanged, so `--yes` approves only the plan this invocation
previews.
