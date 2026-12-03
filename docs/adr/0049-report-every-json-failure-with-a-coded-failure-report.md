---
status: accepted
---

# Report every --json failure with a coded Failure Report

## Context

Only some command families wrote a structured report when a `--json` command
failed. Others wrote nothing to stdout, so a client saw an empty stdout and a
free-text stderr line. Flag and argument errors raised by Cobra before
`--json` took effect had no report at all, and the documentation exempted them.
Family reports each declared their own code list, and lifecycle failures
carried only an error string. A client could not branch on a failure without
parsing English messages.

## Decision

Every command run with `--json` that fails writes exactly one Failure Report to
stdout, prints one stderr line, and exits 1.

- A family with its own failure context keeps its report. Lifecycle, skill
  access, plugin export, and catalog validation, build, publication, and
  candidate transition reports carry the error. Doctor, audit, project
  verification, catalog refresh, and an unmet `status --require` keep their
  complete report as the only document.
- Every other failure writes the shared `command-failure` report, version 1,
  with `command` and `error`.
- Every error is one object, `{code, message}`. The leaf package
  `internal/failurecode` owns the closed code vocabulary. An error declares its
  code through a `FailureCode()` method found with `errors.As`; an error that
  declares none is `unclassified`. Every failure schema enumerates the same
  vocabulary, and a test keeps the Go constants and the schema enums equal.
- `cli.Execute` is the single entry point. It reads `--json` from the raw
  arguments up to `--`, so flag and argument errors are reported too. A
  family that already wrote its report marks the error as reported, and
  `Execute` then writes nothing more.
- Cobra flag errors, argument-count errors, required-flag errors, and unknown
  commands become `usage_error` through `SetFlagErrorFunc` and wrapped `Args`
  validators, not message matching.
- A usage error found while flags are parsed and arguments validated, before
  the command runs, always writes `command-failure`, even for a family
  command. Once a lifecycle command runs, every failure writes its family
  report, `pack-lifecycle-failure` globally and `project-lifecycle-failure`
  for project operations. A global failure before any plan exists, such as
  `catalog_unavailable` or `unsupported_surface`, reports stage `preview`
  with no actions executed and no approval requested. For a lifecycle command,
  `report` alone tells a client whether the command started.
- Lifecycle v14 is unreleased and is amended in place. The project lifecycle
  failure moves to `project/v2`; `project/v1.0.0` stays immutable. Family
  schemas at `cli/v1` widen their code enum to the shared vocabulary.

Human output without `--json` is unchanged.

## Rejected alternatives

- Classifying errors by message text breaks when a message changes and cannot
  tell a usage error from a domain error with similar wording.
- A per-family code list keeps clients guessing which codes a command can
  return and lets the lists drift.
- Distinct exit codes per failure would change scripts that test for 1; codes
  in the report carry the same information without that break.

## Consequences

Clients parse one document and branch on `error.code`. Flag and argument errors
in catalog commands and `get skill` now write `command-failure` with
`usage_error` instead of their family report with `invalid_arguments`. A new
failure without a code shows up as `unclassified`, and the table test that
walks the command tree fails until it declares one. An outer `catalog
candidate` failure, such as an unusable workspace, has only stderr when `--json`
appears only after `--`, because that `--json` belongs to the operation. The
outer command defines no `--json`, so `--json` before `--` is an unknown flag and
writes `command-failure` with `usage_error`.

## Amendment: the shared code enum grows in place

Amended 2026-12-02. A new code in the shared vocabulary is added in place to
the `error.code` enum of every current-generation schema that enumerates it,
including released generations such as the `cli/v1` family reports
(`catalog-build`, `catalog-validation`, `catalog-publication`,
`catalog-candidate-transition`, `plugin-export`, `skill-access`). Growing
the enum needs no new `schema_version`; every other field of a released
generation stays immutable. Commit `8335bd7b` set this precedent when it
added `catalog_in_use`. Readers must accept an unknown `error.code` and
handle it as `unclassified`.

## Amendment: check and status failures

Amended 2026-11-29 for
[issue #1013](https://github.com/yersonargotev/packy/issues/1013) to name every
command that writes `project-lifecycle-failure`.
`install` and `uninstall` write `project-lifecycle-failure`. `activate`,
`update`, and `deactivate` write it with `--project`. `status --project`
writes it with `operation` `status`. Since
[issue #977](https://github.com/yersonargotev/packy/issues/977),
`check --project` also writes it, with `operation` `check`. Global `check`
and global `status` write `command-failure`. Global `activate`, `update`,
and `deactivate` write `pack-lifecycle-failure`. This amendment changes no
report.

## Amendment: one JSON document per lifecycle command

Amended 2026-12-02 for
[issue #976](https://github.com/yersonargotev/packy/issues/976). A lifecycle
command no longer writes its preview before its result or Failure Report, so
stdout under `--json` holds exactly one document. A dry run or a no-op writes
the preview, an applied change writes the apply report, and a blocked or
failed run writes only its Failure Report. `pack-lifecycle-failure` already
embeds the `plan`. `project-lifecycle-failure` v2, still unreleased, gains an
optional `preview` that holds the project preview report the command computed,
with its disposition, blockers, and remediation. A project apply report still
names its preview by `observation` or `digest`.

## Amendment: coded errors in report-only failures

Amended 2026-12-02. A report that is the only document of a failing command
also carries a top-level `error` object from the shared vocabulary, so every
`--json` failure names a specific `error.code`. A failed
`project-verification` report carries `project_contract_absent` when the
project has no Pack contract and `verification_failed` otherwise; it moves to
`project/v2` because `project/v1.0.0` is immutable. A `pack-status` report
(v15, unreleased, amended in place) or `project-status` report (moves to
`project/v6`) with an unmet `--require` carries `requirement_unmet` and
keeps its complete status data. `status --project --require` with `--json`
therefore writes only its `project-status` report instead of that report
followed by `project-lifecycle-failure`. A requested resource that the Pack
does not declare reports `unknown_resource`, and its message names
`packy show <pack>`. Doctor, audit, and catalog refresh keep their reports
without a top-level `error`.

## Amendment: a converged global deactivation

Amended 2026-12-03 for
[issue #1082](https://github.com/yersonargotev/packy/issues/1082). A
converged global `deactivate` without `--dry-run` writes a short
`pack-lifecycle-apply` report with `status` `no-op` instead of its
preview. It names the `operation`, `pack`, `pack_version`, `surface`, and
`plan_id` and embeds no plan. The report is new in global lifecycle
`cli/v17`; `cli/v16` stays immutable. Every other no-op still writes its
preview.
