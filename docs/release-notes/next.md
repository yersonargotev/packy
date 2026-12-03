# {{TAG}} Coded JSON failures, interrupted project recovery, and Lifecycle summaries

## Changes since the previous release

The previous stable release is `v0.2.40`.

- A skill collision now names the exact command that resolves it without
  touching the existing skill, for example
  `packy install matty --surface claude --alias skill:tdd=matty-tdd`, and
  lifecycle JSON blockers carry it as `remediation_command`. This covers
  a user's own skill in a project or `~/.claude/skills`, and a skill another
  Pack already installed. `--alias skill:<id>=<name>` now also renames the
  skill's `SKILL.md` name, so it resolves a host discovery conflict, and a
  project `install` without `--alias` keeps the aliases already recorded
  for that surface. See
  [ADR 0043](https://github.com/yersonargotev/packy/blob/main/docs/adr/0043-render-reviewed-skill-identities-and-references.md).
- Several Packs can now contribute instructions with the same name to
  `~/.claude/CLAUDE.md`. Each Pack owns, verifies, and removes only its own
  contribution, so activating a second Pack no longer makes the first one
  `ambiguous` and fail `status --require usable`. A Claude instruction
  activated by an earlier version reads as `unmanaged` after the upgrade.
  Run `packy deactivate <pack> --surface claude --force --yes`, activate the
  Pack again, and record a new `packy check`.
- A project `install`, `update`, or `uninstall` killed by SIGKILL or power
  loss no longer leaves projections without a lock, or `packy.json` and
  `packy.lock.json` out of step. Each project Apply first writes an undo
  journal beneath Packy Home, and the next `install`, `update`, or
  `uninstall` in the project, from the CLI or the TUI, restores the state
  before the interrupted Apply and then continues; it prints one line such as
  `Restored an interrupted install of matty in project`. `status --project`
  reports the project as `interrupted` with the new code
  `project_apply_interrupted` and changes nothing. A file edited after the
  crash stops the recovery with `project_recovery_conflict`, which names the
  paths and the journal. Project files are now synced to disk before Packy
  reports success. Residue from a crash before this release still needs the
  manual fix. See
  [ADR 0051](https://github.com/yersonargotev/packy/blob/main/docs/adr/0051-recover-interrupted-project-applies-with-an-undo-journal.md).
- `--dry-run` with `--yes` is no longer an argument error: `--dry-run` wins,
  previews, and applies nothing. See
  [project automation](https://github.com/yersonargotev/packy/blob/main/docs/project-pack-lifecycle.md#automation).
- With `--json`, `install`, `uninstall`, `activate`, `update`, and
  `deactivate`, global or `--project`, now write their interactive approval
  prompts to stderr. Without `--json` the prompts stay on stdout.
- With `--json`, every lifecycle command writes exactly one JSON document
  instead of a preview followed by a result: the preview for `--dry-run` or
  a no-op, the apply report after a change, or the Failure Report when it is
  blocked or fails. `pack-lifecycle-failure` already embeds the `plan`;
  `project-lifecycle-failure` now embeds the project `preview` with its
  blockers and remediation. `jq` and `json.loads` read the output
  directly.
- Behavior change: a project `uninstall --json` that also removes personal
  project activation now writes only `project-uninstall-apply`. It no longer
  writes a report for each personal deactivation it performs, and
  `project-uninstall-apply` does not list them. The deactivations still
  happen; run `packy status PACK --project --json` afterward to read the
  personal activation state.
- `packy show PACK` now prints a short summary: the Pack, its catalog,
  description, and surfaces, one line per resource that `--resource` can
  select, and an example `activate` command. `packy show matty` shrinks from
  about 31 KB to 3.5 KB. `--verbose` prints the previous complete output, and
  `--json` is unchanged. `--verbose` with `--json` is a `usage_error`.
- `packy check PACK --surface HOST --json` writes a versioned controlled check
  report: `controlled-check-preview` with `--dry-run`, or
  `controlled-check-record` after a person approves recording a result.
  Recording still requires an interactive terminal; with `--json`, the
  preview and the approval prompt go to stderr. A `check --project --json`
  failure writes `project-lifecycle-failure` with operation `check`. Without a
  terminal, `check --result` now says that a person must record the result
  on this workstation and that `--yes` is not accepted. It fails before the
  preview, in text and JSON mode, and points to `--dry-run`, so stderr holds
  only that diagnostic. Help and guides say
  that `status --require usable` is a gate automation can read: it passes
  only when every projection is configured and a person has recorded a
  current positive `packy check` interactively. See
  [controlled runtime checks](https://github.com/yersonargotev/packy/blob/main/docs/capability-packs.md#controlled-runtime-checks).
- `packy check` now refuses a Pack that is not active on the surface, or
  with `--project` has no Installed Pack receipt for it in the current
  project. Both `--dry-run` and `--result` fail with `not_installed` before
  the preview or approval prompt, record nothing, and name
  `packy activate PACK --surface HOST` or `packy install PACK --surface HOST`.
  A `--resource` outside the active selection is rejected as well. Previously
  check previewed and recorded evidence for a closure with no projections.
- `packy status PACK --surface agents|claude --require usable` now passes
  after a person records a current positive `packy check`, globally and with
  `--project`. Neither host exposes authorization to Packy, so `authorized`
  stayed `unknown` and the gate always failed. A current positive check
  proves that the host ran the Pack, so status now reports `authorized=true`
  with the new readiness reason `authorization-inferred` and the check as
  evidence. An authorization denial the host reports still fails, and
  negative, stale, or missing evidence still leaves `authorized=unknown`.
  With such a check, Claude Code status also stops listing the policy and
  runtime evidence requests under pending human actions. The `pack-status`
  v13 schema adds `authorization-inferred` to its reason enum in place, and
  `pack-status` v15 and `pack-lifecycle` v16 include it.
- Recorded `packy check` evidence now stays current when another Pack or an
  unrelated user skill or `CLAUDE.md` edit changes the same surface. The
  projection revision covers only the checked Pack's own projections and
  same-name skills that shadow them, so their drift still makes the evidence
  stale. Evidence recorded by an earlier version reads as stale once.
- Lifecycle previews, Apply results, `packy status <pack>`, global or
  `--project`, and `packy status --project` now print a short Lifecycle
  summary: the decision, the exact actions, the blockers, and what you
  approve. A verified Apply ends with one line, such as
  `Activated packy 1.2.0 on agents: 1 projection verified`, instead of
  `Apply result facts:`, and an operation that changes nothing prints one
  line. `--verbose` prints the complete previous output, including definitions,
  readiness conditions, and every `Root selection`. `--verbose` with
  `--json` is a `usage_error`; JSON output is unchanged. See
  [ADR 0050](https://github.com/yersonargotev/packy/blob/main/docs/adr/0050-print-a-lifecycle-summary-by-default.md).
  A project install, update, or uninstall preview with more than five
  projections or retirements prints counts by kind and directory instead of
  one line each, so uninstalling a large Pack prints about 400 bytes instead
  of 7 KB.
- Every command run with `--json` that fails now writes exactly one Failure
  Report to stdout with a stable `error.code`, such as `unknown_pack`,
  `unsupported_surface`, or `usage_error`. Commands without their own failure
  report, and every flag or argument error, write the new `command-failure`
  report. Lifecycle failures carry an `error` object instead of a string, and
  project lifecycle failures use `schema_version` 2. Flag errors of catalog
  commands, `get skill`, and `export` with `--json` now write `command-failure`
  with `usage_error` instead of their family report with `invalid_arguments`.
  The `cli/v1` family schemas widen their `error.code` enum in place to the
  shared vocabulary, so a strict client of those reports can now see codes
  such as `unclassified` or `project_unavailable`. See
  [Failure Reports](https://github.com/yersonargotev/packy/blob/main/docs/structured-output.md#failure-reports).
- A failing `--json` report that is the command's only document now names a
  specific `error.code`. `packy verify --json` writes `project-verification`
  `schema_version` 2 with `error.code` `project_contract_absent` or
  `verification_failed`. `status --require` that is not met adds
  `error.code` `requirement_unmet` to `pack-status` v15 and to
  `project-status` `schema_version` 6, which keep their status data; with
  `--project` the command no longer writes a second
  `project-lifecycle-failure` document. `--resource` with a resource the Pack
  does not declare reports `unknown_resource` instead of `unclassified` and
  says to run `packy show <pack>`.
- `packy catalog refresh --json` now writes `schema_version` 3: each failed
  catalog carries `error` as a `{code, message}` object instead of a string,
  and a catalog whose latest snapshot cannot be fetched or verified reports
  the new code `catalog_acquisition_failed`. A catalog whose latest Catalog
  Snapshot was already selected reports `result` `unchanged` instead of
  `selected`, and the text output and the TUI say
  `unchanged at Catalog Snapshot <id>`.
- `packy catalog add` of a catalog whose only attestation is GitHub's
  immutable-release attestation now says so. For a private repository it
  suggests `--trust access-controlled`; for a public one it says that the
  catalog needs a build-provenance attestation from its publication workflow.
  Neither suggests `--workflow`.
- `packy catalog add` of a repository that does not exist or that GitHub
  hides without a token now says
  `repository OWNER/REPO was not found or is not accessible; if it is private, set GH_TOKEN or GITHUB_TOKEN, or sign in with gh auth login`,
  followed by a link to the private catalog guide.
  A failing `gh auth token` no longer adds its exit status to any message.
- `packy catalog add` of a public repository without a stable Catalog
  Snapshot release now says so and reads no GitHub token, instead of asking
  for a token or for read access.
- Retained Catalog Snapshots can be deleted by hand once no installed Pack,
  personal project activation, project lock, or registered catalog's
  selection references them; see
  [Reclaim retained Catalog Snapshots](https://github.com/yersonargotev/packy/blob/main/docs/private-catalogs.md#reclaim-retained-catalog-snapshots).
- `packy catalog add --json` and `packy catalog remove --json` write the new
  `catalog-add` and `catalog-remove` reports. Removing a catalog that
  installed Packs still name reports the new code `catalog_in_use`, and
  removing the official catalog reports `invalid_arguments`. Human output is
  unchanged.
- A command that names a catalog that is not registered, such as
  `packy catalog remove`, `packy catalog refresh`, or `packy catalog restore`,
  reports the new code `unknown_catalog` instead of
  `catalog_registration_failed`, which now means an unreadable or invalid
  registration or a failed `catalog add`.
- Client selection errors report `unsupported_surface`, `invalid_arguments`, or
  `incompatible_resource` instead of `unclassified`.
- Declining an approval prompt with `--json` now reports the new code
  `approval_declined` instead of `unclassified`. Human output and exit codes
  are unchanged, and a refusal without a terminal still reports
  `usage_error`.
- An unknown command followed by a flag, such as `packy bogus --json`, now
  reports `unknown command "bogus" for "packy"` instead of an unknown flag.
- Before `packy init`, commands say `no Catalog Snapshot of <repo> is
  selected`, and a missing project manifest says `project has no packy.json`,
  instead of printing the file path and system error.
- A skill that requires a custom agent role (an `agent:` entry in
  `requires`) still cannot declare `on_demand`. Catalog validation and
  `packy catalog build` now say
  `skill <pack>:<skill> requires custom agent role agent:<id>; on-demand access
  does not support custom agent roles; use packy activate or packy install
  instead` instead of `unsupported on-demand dependency`. See the
  [reviewed catalog contract](https://github.com/yersonargotev/packy/blob/main/docs/on-demand-skills.md#reviewed-catalog-contract).
- Retained snapshots of third-party catalogs from earlier releases fail until
  `packy catalog refresh` or `packy catalog restore` verifies them again.
- An interrupted or concurrent lifecycle command no longer leaves staging
  residue that blocks later commands. Residue from earlier versions still
  reports `host_discovery_conflict`: with no Packy command running, delete the
  `.packy-stage-*`, `.packy-tree-stage-*`, and `.packy-batch-stage-*`
  directories beside the reported skill, after renaming its `*.backup` back to
  the skill name if the skill directory itself is missing.
- `packy init` on a workstation whose selected official Catalog Snapshot
  passes its integrity check no longer contacts GitHub; it prints
  `Packy is ready: ...; no changes`. Run `packy catalog refresh` to fetch a
  newer snapshot. `packy init --json` writes the new `packy-init` v1 report,
  and download failures report `github_rate_limited` or
  `catalog_acquisition_failed`.
- `packy search` without `--surface` searches every surface. Each result
  lists the surfaces it is available on, as an `AVAILABLE ON` text column and
  as `available_on` in `skill-search` `schema_version` 2, which replaces
  `native_name` and `compatible`; `--surface` filters to one surface. Its text
  output adds a `REASON` column, and an incompatible skill now reads `is not reviewed for on-demand access` in
  `search`, `show --surface`, and `get skill`, text and JSON alike.
- `packy status --surface HOST` without a Pack prints the global overview
  for that surface. `packy status PACK` without `--surface` no longer fails:
  it prints an overview row for each surface and scope where the Pack is
  active, or says it is not installed or active on any surface, and exits 0. `packy status --project` without a project Pack contract
  prints the `project_contract_absent` finding that `verify` prints.
- `packy status --json` without a Pack now writes `pack-status-overview` at
  `schema_version` 15, whose entries omit `contract`,
  `resource_selections`, `projection_details`, `evidence`, and every
  `projection-integrity` condition on the entry and its resources. The
  overview of the official catalog shrinks more than tenfold.
  `projection_summary`, `readiness`, and `blockers` still report projection
  health. Read the omitted facts from
  `packy status PACK --surface HOST --json`, which also moves to v15 and keeps
  them, or a Pack's surface contracts from `packy show PACK --json`. See
  [structured output](https://github.com/yersonargotev/packy/blob/main/docs/structured-output.md).
- `packy doctor` before `packy init` fails the `pack-catalog` check and
  names `packy init` instead of reporting `status=healthy`. It also fails that
  check when a registered catalog has no usable Catalog Snapshot, even with no
  active Pack, as `packy list` already does.
- `packy uninstall PACK` in a project that does not declare the Pack, or has
  no `packy.json`, prints `PACK is not installed in the project; no changes`
  and exits 0. With `--json` it writes a `no-op` `project-uninstall-apply`
  report. `packy uninstall PACK --surface SURFACE` for a surface the project
  does not declare, such as a repeated uninstall, prints
  `PACK is not installed on SURFACE in the project; no changes` and exits 0
  the same way. Uninstalling the last Pack removes `.agents/skills`, `.agents`,
  `.claude/skills`, and `.claude` when they are left empty.
- Project lifecycle commands with `--yes` print each approval question once.
  `activate --project` and `deactivate --project` on a Pack that needs no
  runtime activation name its version and end with
  `needs no runtime activation in the project; no changes`.
- A repeated `deactivate PACK --surface HOST --resource KIND:ID` exits 0 and
  prints `The requested resources of PACK VERSION on HOST are already inactive;
  no changes`. On an inactive Pack it prints
  `PACK VERSION on HOST is already inactive; no changes` instead of failing.
- Adding resources to an active Pack with `activate --resource` lists only the
  new resources as `added`. Resources and notices already active appear
  under `retained` in `--verbose` and `--json`.
- The ownership blocker for an unmanaged existing global target names the
  target and says to move or remove it, then run the blocked `activate` or
  `update` again.
- Lifecycle wording is consistent. A result line counts `1 projection` or
  `N projections` and says `removed` after `deactivate` and `uninstall`
  instead of `verified`. `update --project` previews are titled
  `Project update preview` or `Project update dry-run`, and every preview
  header uses Sentence case, such as `Complete project Pack uninstall
  dry-run`. A hand-edited project projection previewed by
  `update --project --force` reads `observed=drifted`, and its JSON
  `observed_state` is `drifted` instead of `outdated`; `outdated` now
  only means a projection current with its receipt but older than the
  Catalog Snapshot. The global ownership blocker names an unmanaged target,
  a drifted projection the Pack's receipt owns, or a target another Pack
  owns, each with its own remediation, instead of `unmanaged or drifted`.
- Every global lifecycle blocker now says how to resolve it. The Lifecycle
  summary and `--verbose` print a `Remediation:` line under each
  `Blocker:` line. It names
  `packy deactivate <pack> --surface <surface> --force` for a drifted skill
  the Pack's receipt owns, and
  `packy update <pack> --surface <surface> --force` for a drifted projection
  of an active Pack. A command is named only where it resolves the blocker;
  otherwise the remediation names the target to move, remove, or restore. The
  blocker `detail` keeps only the diagnosis. JSON blockers add a required
  `remediation`, and the global lifecycle reports move to
  `pack-lifecycle` v16.
- Behavior change: lifecycle JSON blockers use the field names `kind`,
  `subject`, and `detail` instead of `Kind`, `Subject`, and `Detail`. A
  blocked `--dry-run` failure reports `plan.dry_run` as `true`, and project
  lifecycle failures no longer redact Pack IDs.
- Activation is blocked when an existing target is owned by another Pack or
  by no Pack, even if its bytes match, and a failed Apply rolls back.
- `packy update PACK --surface SURFACE --project` accepts `--resource` and
  `--all-resources` to change the installed resource selection. A project
  `install` with a different selection on an intact surface reports the new
  `installed_selection_differs` blocker instead of `owned_drift`. Its
  remediation, also in JSON as `remediation_command`, selects the installed
  and requested resources together, so following it keeps what is installed.
  A converged `update --project --json` writes a JSON no-op instead of a
  trailing text line.
- A drifted project projection names one repair command,
  `packy update <pack> --surface <surface> --project --force --yes`. Project
  `uninstall --force` removes drifted projections, and the uninstall preview
  JSON adds `force` and `forced_removals`.
- A project `uninstall PACK` without `--surface` for a Pack installed on both
  surfaces no longer fails with `duplicate projection`.
- The `packy status` table adds a `SCOPE` column and a `project` row for each
  project installation. Global `status PACK` prints a
  `Project installation:` line, and `ACTION` shows `needs <requirement>` when
  an External requirement is missing.
- `packy export` without `--surface` or `--output` is a missing required
  flag: with `--json` it writes `command-failure` with `usage_error` instead
  of `plugin-export` with `invalid_arguments`. An unknown `--surface` value
  still reports `invalid_arguments`.
- `packy export` into a directory that is not empty names the directory and
  says to choose a new or empty directory or remove its contents.
- `packy export` exports the exportable subset of a Pack and lists the rest
  as `excluded_skills` in `plugin-export` v1. `catalog validate` and
  `catalog build` reject `plugin_exports` that `packy export` would reject.
- The TUI shows a loading state while it prepares a preview, and `Esc`
  cancels it.
- The `activate`, `install`, and `update` previews and `packy show` name the
  Pack's catalog and its trust policy, such as
  `Catalog: team/private-packs (access-controlled)`, followed by the
  weaker-trust note for an `access-controlled` catalog. Their JSON reports add
  `catalog` with `repository` and `trust` and move to `pack-lifecycle` v16,
  `project-preview` v6, and `pack-show` v8. The trust policy is part of the
  previewed plan, so a plan whose catalog trust changed before Apply is stale.
  `packy search` marks an access-controlled catalog as `packy list` does.
  Consent and `--yes` are unchanged. See
  [catalog disclosure](https://github.com/yersonargotev/packy/blob/main/docs/structured-output.md#catalog-disclosure).

Catalog content and Pack versions are published independently. This engine
release does not publish a Catalog Snapshot or change installed Packs.

## Initialization and explicit activation

Initialize the catalog, inspect the available `packy` Pack, then preview and
activate only its `packy-cli` skill at global Agents scope:

```sh
packy init
packy list
packy show packy
packy activate packy --surface agents --resource skill:packy-cli --dry-run
packy activate packy --surface agents --resource skill:packy-cli
packy status packy --surface agents
```

The explicit selection includes the skill and its legal notice, without
project-only instructions or a concrete `--client`. Configured projections do
not prove runtime authorization or execution. In automation, pass `--yes` to
the Apply step after reviewing the dry run.

## Adoption

Upgrades from `v0.2.38`, `v0.2.39`, or `v0.2.40` need no catalog store or
receipt adoption; follow the steps in Changes since the previous release for
Claude instructions, recorded checks, third-party snapshots, and staging
residue. Upgrades from
`v0.2.37` or earlier change the catalog store and receipt formats; follow the
[clean adoption procedure](https://github.com/yersonargotev/packy/blob/main/docs/catalog-adoption.md)
before replacing the binary.
Claude Code **2.1.203 or newer** remains the supported floor. Plugin generation
proves package content, not client installation, authorization, or runtime execution.

## Release verification

The immutable release workflow validates and tests the same staged archives on
Darwin and Linux for amd64 and arm64 before publication. The release includes
four archives, `SHA256SUMS`, source identity via `packy version --json`, and a
matching Homebrew formula. See the [release guidance](https://github.com/yersonargotev/packy/blob/main/docs/release.md).
