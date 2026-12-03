---
status: accepted
---

# Print a Lifecycle summary by default

## Context

The human output of a lifecycle preview, an Apply, and `status PACK` mixed the
decision with every piece of evidence behind it. One preview of a large Pack
printed 440 lines and 90 KB, about 20,000 tokens. Each resource repeated its
definition, binding, resource graph, three readiness conditions with validity
hashes, and action facts. `Root selection` listed every root in the Pack even
for a one-skill selection. The plan disposition, the blockers, and the actions
to approve were buried in that output, and a successful Apply ended with
`Apply result facts: verified=yes projections=N` instead of a plain result.
Agents read this output and paid for it in context.

## Decision

The default text of `install`, `uninstall`, `activate`, `update`, and
`deactivate`, global or `--project`, of `status PACK`, global or
`--project`, and of `status --project` is a **Lifecycle summary**. It holds
the decision, what changes, what blocks it, and what the user consents to:

- A global preview prints the plan heading, Pack, surface, selection mode and
  roots, the consent-bearing authority lines, the contract diff, the expected
  readiness, each blocker with its remediation, the plan disposition, and
  every phase with its approval requirement and one line per action. Actions
  are never collapsed, because `--yes` consents to exact actions (ADR 0048).
- A project preview prints the same decision: identity, selection, the
  projections and retirements it writes or removes, sensitive changes and
  approval categories, blockers with their remediation, and the disposition.
  It lists each projection or retirement when a list has at most five;
  a longer list prints one count line by resource kind and target directory,
  such as `Remove projections: 29 skills from .agents/skills (--verbose for
  the list)`. Drifted or missing projections that `uninstall --force`
  removes are always listed. The approval still binds the exact preview
  observation, whose complete list `--verbose` and `--json` print.
- An operation that changes nothing and has no blockers prints one line, such
  as `packy 1.2.0 on agents is already active; no changes`, and exits 0. A
  lifecycle rerun whose desired end state already holds is such an operation:
  uninstalling an undeclared Pack or surface, deactivating an inactive Pack or
  already removed resources, and updating to the current selection never fail
  for that reason.
- A verified Apply ends with one result line, such as
  `Activated packy 1.2.0 on agents: 1 projection verified`; a project
  operation says `in project`. The count is the projections this Apply
  verified: after `activate`, `update`, or `install`, the projections now
  owned and verified on the surface; after `deactivate` or `uninstall`, the
  projections whose removal it verified. A failed verification keeps its
  failure path.
- `status PACK --surface HOST` keeps its header block and prints
  `Projection:` only for a projection that is drifted, missing, ambiguous, or
  unmanaged. `status PACK` without `--surface` prints one overview row for each
  surface and scope where the Pack is active, or one line saying it is not
  installed or active on any surface; with `--verbose` it prints the complete
  evidence of each active global surface.
- `status --project`, with or without a Pack, keeps the header block of each
  Pack and surface it reports, prints `Projection:` only for a projection
  that is not verified, and prints `Readiness condition:` only for a
  condition whose value is `false`.

`--verbose` prints the complete evidence: the output before this decision,
plus a `Remediation:` line under each global plan blocker. `--json` stays the
stable machine contract and is unchanged. `--verbose` with `--json` is a
`usage_error` that writes `command-failure`.
`--verbose` on `status` requires one Pack or `--project`. The TUI
keeps its layout; each global plan blocker shows its detail followed by its
remediation.

Each text renderer keeps its complete output as the verbose view and renders
the summary from the same typed plan, result, or status. The summary is not
filtered from the verbose text.

## Rejected alternatives

- An opt-in `--summary` would keep the long default. Every agent would need to
  learn the flag before it stopped paying for evidence it rarely reads.
- A lean JSON report would add a second machine contract to version and keep
  the human text as large as before.
- Collapsing global plan actions into counts would shorten large previews,
  but `--yes` would then consent to actions the user never saw. Project
  projection lists are different: every entry has the same mode and kind of
  change, so a count by kind and directory states the whole effect, while a
  59-skill Pack printed about 7 KB per call.

## Consequences

A one-skill preview fits in about a dozen lines, and an Apply names its result
in one line. No evidence is lost: `--verbose` and `--json` carry all of it.
Scripts that matched the old default text, such as `Apply result facts:`, must
match the result line or pass `--verbose`. Each global plan blocker carries a
typed remediation, which the summary prints under the blocker's kind, subject,
and detail.
