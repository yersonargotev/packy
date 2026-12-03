# Structured CLI output

Packy emits versioned JSON when `--json` is present. Current offline schemas
remain checked in beside the producers that use them:

These are CLI report schema versions, not Pack manifest generations. A global
lifecycle report describes one freshly computed in-memory preview; Packy
persists the resulting installed Pack receipt, not the preview.

| Command family | Schema |
| --- | --- |
| `packy catalog validate --json` | `schemas/cli/v1/catalog-validation.schema.json` |
| `packy catalog publish --json` | `schemas/cli/v1/catalog-publication.schema.json` |
| `packy version --json` | `schemas/cli/v1/packy-version.schema.json` |
| `packy audit --json` | `schemas/cli/v1/pack-audit.schema.json` |
| `packy show PACK --surface HOST --json` | `schemas/cli/v1/skill-discovery.schema.json` |
| `packy search QUERY... [--surface HOST] --json` | `schemas/cli/v2/skill-search.schema.json` |
| `packy catalog add OWNER/REPO --json` | `schemas/cli/v1/catalog-add.schema.json` |
| `packy catalog list --json` | `schemas/cli/v1/catalog-list.schema.json` |
| `packy catalog refresh --json` | `schemas/cli/v3/catalog-refresh.schema.json` |
| `packy catalog remove OWNER/REPO --json` | `schemas/cli/v1/catalog-remove.schema.json` |
| `packy init --json` | `schemas/cli/v1/packy-init.schema.json` |
| `packy check PACK --surface HOST --dry-run --json` | `schemas/cli/v1/controlled-check-preview.schema.json` |
| `packy check PACK --surface HOST --result positive\|negative --json` | `schemas/cli/v1/controlled-check-record.schema.json` |
| `packy list --json` | `schemas/cli/v2/pack-list.schema.json` |
| `packy get skill PACK:SKILL --surface HOST --json` | `schemas/cli/v1/skill-access.schema.json` |
| `packy export PACK --surface agents|claude --output DIR --json` | `schemas/cli/v1/plugin-export.schema.json` |
| `packy doctor --json` | `schemas/cli/v3/doctor.schema.json` |
| `packy show PACK --json` | `schemas/cli/v8/pack-show.schema.json` |
| global Pack status | `schemas/cli/v15/pack-status.schema.json` |
| global Pack lifecycle | `schemas/cli/v17/pack-lifecycle.schema.json` |
| any other failing command | `schemas/cli/v1/command-failure.schema.json` |
| project installation/update preview | `schemas/project/v6/project-preview.schema.json` |
| project lock `packy.lock.json` | `schemas/project/v2/project-lock.schema.json` |
| project Pack lifecycle failure | `schemas/project/v2/project-failure.schema.json` |
| `packy verify --json` | `schemas/project/v2/project-verification.schema.json` |
| `packy status --project --json` | `schemas/project/v6/project-status.schema.json` |
| other project Pack lifecycle | `schemas/project/v1.0.0/` |

Canonical fixtures live under `internal/cli/testdata/`. Repository tests compile
the schema selected by each document's `schema_version`, validate fixtures and
live producer examples, and reject the checked-in negative project fixtures.

## Reports

| Command | `report` |
| --- | --- |
| `packy catalog validate --json` | `catalog-validation` |
| `packy catalog publish --json` | `catalog-publication` |
| `packy version --json` | `packy-version` |
| `packy audit --json` | `packy-audit` |
| `packy catalog add OWNER/REPO --json` | `catalog-add` |
| `packy catalog list --json` | `catalog-list` |
| `packy catalog refresh --json` | `catalog-refresh` |
| `packy catalog remove OWNER/REPO --json` | `catalog-remove` |
| `packy init --json` | `packy-init` |
| `packy check PACK --surface HOST --dry-run --json` | `controlled-check-preview` |
| `packy check PACK --surface HOST --result positive\|negative --json` | `controlled-check-record` |
| `packy list --json` | `pack-list` |
| `packy show PACK --surface HOST --json` | `skill-discovery` |
| `packy search QUERY... [--surface HOST] --json` | `skill-search` |
| `packy get skill PACK:SKILL --surface HOST --json` | `skill-access` |
| `packy export PACK --surface agents|claude --output DIR --json` | `plugin-export` |
| `packy doctor --json` | `doctor` |
| `packy show PACK --json` | `pack-show` |
| global Pack preview | `pack-lifecycle-preview` |
| successful global Pack apply | `pack-lifecycle-apply` |
| global Pack failure | `pack-lifecycle-failure` |
| `packy status [--surface HOST] --json`, or `packy status PACK --json` | `pack-status-overview` |
| targeted global status | `pack-status` |
| any other failing command | `command-failure` |

Every lifecycle command, `install`, `uninstall`, `activate`, `update`, and
`deactivate`, global or `--project`, writes exactly one JSON document to
stdout under `--json`:

- A dry run, or an operation that changes nothing and needs no result, writes
  its preview: `pack-lifecycle-preview` or the project preview report. Since
  global lifecycle v17, a converged global `deactivate` without `--dry-run`
  instead writes a `pack-lifecycle-apply` report with `status` `no-op`. It
  names the `operation`, `pack`, `pack_version`, `surface`, and
  `plan_id` and embeds no plan.
- An applied change writes its apply report. `pack-lifecycle-apply` embeds the
  plan it applied; a project apply report names its preview by `observation`
  or `digest`. A project `uninstall` that also removes personal project
  activation writes only `project-uninstall-apply`.
- A blocked, declined, or failed run writes its Failure Report.
  `pack-lifecycle-failure` embeds the `plan` once one exists, and
  `project-lifecycle-failure` embeds the project `preview` the command
  computed, so the blockers and their remediation travel with the error.

Installation reports shared project state;
activation reports personal runtime state. `uninstall` of a Pack, or a
`--surface` of it, that the project does not declare, including a project
without `packy.json`, changes nothing: it writes one `project-uninstall-apply` report with `status` `no-op`
and exits 0, with or without `--dry-run`. A converged
`project-deactivation-preview` names the installed `pack.version`, and its
`runtime` is `not-required` when the installed Pack needs no personal runtime
activation on that surface.

The Pack audit report is a deterministic, read-only composition of existing
health meanings. Its checks retain their owning severity: informational
unknown readiness does not become a warning, warnings do not fail automation,
and confirmed failures produce a complete report before the command exits
non-zero. Project verification remains portable and never includes personal
activation or controlled-check evidence. Projects outside a Git worktree and
Git projects without a Pack contract are reported as informational states. A
project with an interrupted Apply is a `project_apply_interrupted` failure,
read from Packy Home and never repaired.

## Failure Reports

Every command run with `--json` that fails writes exactly one Failure Report to
stdout, exits 1, and prints one readable diagnostic to stderr. Without `--json`,
the human output is unchanged: a failing command with a human report, such as
doctor or audit, still prints it on stdout, and a failure without one leaves
stdout empty. A lifecycle command writes no preview before its Failure
Report; the report embeds the plan or preview instead. Under `--json`, a
lifecycle command writes its interactive approval prompts to stderr, so stdout
holds only its one JSON document; `--yes` writes no prompt text.

A command family with its own failure context keeps its own report:
`pack-lifecycle-failure`, `project-lifecycle-failure`, `skill-access`,
`plugin-export`, `catalog-validation`, `catalog-build`,
`catalog-publication`, and `catalog-candidate-transition`. Doctor, audit,
project verification, catalog refresh, and status with an unmet `--require`
write their complete report and exit nonzero; that report is the only stdout
document. A failed `project-verification` report adds a top-level `error`:
`project_contract_absent` when the project has no Pack contract, otherwise
`verification_failed`. A `pack-status` or `project-status` report whose
`--require` is unmet adds a top-level `error` with `requirement_unmet`. The
`error` is absent when the command succeeds. Every other failure writes the shared version 1 `command-failure`
report.

A usage error found while Packy parses flags and validates arguments, before
the command runs, always writes `command-failure`, whatever the command's
family: an unknown command or flag, a wrong argument count, a missing required
flag, or `--verbose` with `--json`. Once a lifecycle command runs, every
failure writes its family report, including a flag combination the command
rejects as `usage_error`. Each lifecycle command writes the Failure Report
in this table:

| Command | Failure Report | `project-lifecycle-failure` `operation` |
| --- | --- | --- |
| `install` or `uninstall` | `project-lifecycle-failure` | `install`, `uninstall` |
| `activate`, `update`, or `deactivate` with `--project` | `project-lifecycle-failure` | `activate`, `update`, `deactivate` |
| `status --project` or `check --project` | `project-lifecycle-failure` | `status`, `check` |
| Global `activate`, `update`, or `deactivate` | `pack-lifecycle-failure` | |
| Global `status` or `check` | `command-failure` | |

A `pack-lifecycle-failure` written before any plan exists, such as for
`catalog_unavailable` or `unsupported_surface`, has `stage` `preview`,
`actions_executed` 0, `approval_requested` false, and no `plan`. A global
`status` failure writes, for example:

```json
{"schema_version":1,"report":"command-failure","command":"status","error":{"code":"unknown_pack","message":"unknown capability pack \"nonexistent\" in the current catalog; run `packy list` to see available packs"}}
```

`command` is the command path without `packy`, such as `catalog list`; it is
empty for a failure of the root command. Packy reads `--json` from the raw
arguments up to `--`, so a parsing error that Cobra raises before the flag
takes effect is still reported. Inside `catalog candidate`, the operation after
`--` reports its own failures. An outer `catalog candidate` failure, such as an
unusable workspace, has only stderr when `--json` appears only after `--`. The
outer command defines no `--json`, so `--json` before `--` is an unknown flag and
writes `command-failure` with `usage_error`.

Each `error` is `{"code": "...", "message": "..."}`. Every failure schema
enumerates the same closed vocabulary, and a client can branch on the code
without parsing the message:

| Code | Meaning |
| --- | --- |
| `usage_error` | An unknown command or flag, a wrong argument count, a missing required flag, or a disallowed flag combination. |
| `invalid_arguments` | A well-formed command whose argument value is invalid, such as an empty query, an empty `--surface` for `show PACK --surface`, or a malformed `--alias`. |
| `invalid_identity` | A qualified skill identity that is not lowercase kebab-case `<pack>:<skill>`. |
| `unsupported_surface` | A surface the command does not support. |
| `unknown_pack` | No Pack with that identity in the selected Catalog Snapshots. |
| `ambiguous_pack` | Several registered catalogs provide the Pack. |
| `not_installed` | The Pack is not active or installed where the command needs it. |
| `requirement_unmet` | `status --require` found a Pack or resource that is not installed or not usable; the status report carries the evidence. |
| `unknown_skill` | The Pack has no such skill. |
| `unknown_resource` | The Pack declares no resource with that `<kind>:<id>`; `packy show PACK` lists its resources. |
| `incompatible_resource` | The selected resources cannot be used as requested: a skill has no reviewed standalone on-demand tree for the surface, a role or instruction does not support the scope or client, or an installed receipt is retired or inconsistent. |
| `unknown_catalog` | No registered catalog with that repository; `packy catalog list` lists them. |
| `catalog_unavailable` | No usable Catalog Snapshot; run `packy init` or `packy catalog refresh`. |
| `snapshot_unavailable` | A named or retained snapshot is missing or unverified; run the restore command the message names. |
| `catalog_registration_failed` | A catalog registration is unreadable or invalid, or a catalog could not be registered. |
| `catalog_acquisition_failed` | The latest Catalog Snapshot of a registered catalog could not be fetched or verified; its previous selection stays. |
| `github_rate_limited` | GitHub's unauthenticated API rate limit is exhausted; retry after the time the message names. The previous selection stays. |
| `catalog_in_use` | A receipt, personal project activation, or the current project's lock still names the catalog; deactivate or uninstall those Packs first. |
| `project_unavailable` | The current directory is outside a Git worktree, or the worktree cannot be inspected. |
| `project_apply_interrupted` | A project install, update, or uninstall stopped before it finished; the next project install, update, or uninstall restores it first. |
| `project_recovery_conflict` | An interrupted project Apply cannot be restored because the listed paths changed after the interruption. |
| `project_contract_absent` | `packy verify` found no `packy.json` or `packy.lock.json`; install a Pack in the project first. |
| `verification_failed` | `packy verify` found drift or an invalid project contract; each finding names its remediation. |
| `plan_blocked` | The fresh plan has blockers and is not actionable. |
| `plan_stale` | The previewed plan no longer matches current state; preview again. |
| `approval_declined` | A person declined an approval prompt, so the step it guarded did not run. A refusal without a terminal is a `usage_error`. |
| `preparation_failed` | A skill tree could not be prepared. |
| `export_failed` | A plugin export could not be written. |
| `origin_setup_failed` | A catalog baseline origin could not be prepared. |
| `validation_failed` | The Catalog Project is invalid. |
| `build_failed` | The Catalog Snapshot could not be built. |
| `transition_failed` | A local candidate snapshot transition was rejected. |
| `assets_invalid` | Publication assets are missing or inconsistent. |
| `transport_failed` | A publication request failed in transit. |
| `publication_conflict` | A concurrent or conflicting release exists. |
| `publication_failed` | An unexpected publication error. |
| `unclassified` | A failure no code describes yet; report it as a defect. |

Global lifecycle v17, project lifecycle v2, pack status v15, project status
v6, project verification v2, and each failed entry of catalog refresh v3 carry
this error object. The earlier generations
`project/v1.0.0` and `cli/v1` and `cli/v2` catalog refresh stay immutable.
Distinct exit codes per failure are not part of this contract.

The shared `error.code` vocabulary is the one exception to schema generation
immutability. A new code is added in place to the `error.code` enum of every
current-generation schema that enumerates the shared vocabulary, including
released generations such as the `cli/v1` family reports, without a new
`schema_version`. Superseded generations keep the codes they shipped with. Commit `8335bd7b` set this precedent when it added
`catalog_in_use`. Readers must accept an unknown `error.code` and handle it
as `unclassified`; strict schema validation of an older copy can reject a
newer code.

## Current-state contract

Pack reports describe the requested Pack, surface, selected resource closure,
planned actions, blockers, installed receipt, projection health, and readiness
needed for the current operation. Project reports keep direct intent separate
from generated receipts.

Controlled check preview v1 reports what `packy check --dry-run` would
record: the Pack and version, surface, scope, `project_digest` for project
scope, the selected resource closure, projection revision, adapter and host
versions, instructions, validity identity, and `current_evidence`.
Controlled check record v1 carries the same facts and adds
`recorded_evidence`: the result a person approved, its observation time, and
its validity identity. Both `schema_version`s are independent of the personal
evidence file. Recording is an interactive human observation: `--result` with
`--json` still needs a terminal and explicit approval, the human preview and
the approval prompt go to stderr, and stdout holds only the record report.
Without a terminal it fails with `usage_error` and records nothing. Neither
report includes raw host output, credentials, or secret material.

Status reports expose controlled runtime evidence as `unknown`, `current`, or
`stale`. Current evidence carries only its positive or negative result,
observation time, and validity identity; raw host output, credentials, and
secret material are never recorded or emitted.

Arrays representing sets use their schema-defined deterministic order. Arrays
representing work preserve execution order.

Global lifecycle v17 serializes each `blockers` entry as `kind`, `subject`,
`detail`, and `remediation`. `detail` states why the plan is blocked;
`remediation` is a non-empty action that resolves it, such as
``run `packy deactivate pstack --surface agents --force` to remove it``. The
Lifecycle summary prints it as `  Remediation:` under each `Blocker:` line.
A collision blocker, global or in a project install preview, also carries
`remediation_command`: the exact `packy` command that resolves every
collision of the plan while keeping the colliding content, such as
`packy install matty --surface claude --alias skill:tdd=matty-tdd`.
An `installed_selection_differs` blocker carries `remediation_command` when
the union of the installed and requested resources adds a resource: the
`packy update ... --project` command that selects that union.
A `pack-lifecycle-failure` plan reports the `dry_run` the command received.
An ownership blocker's `detail` names what holds the target: an unmanaged
target, a projection drifted from the Pack's installed receipt, or a target
another Pack owns.

Each `projections` entry of a project install or update preview carries
`observed_state`: `missing` when the target is absent, `owned` when it
matches the lock receipt and the selected content, `drifted` when its content
differs from the lock receipt, `outdated` when it matches the receipt but the
selected Catalog Snapshot carries different content, and `foreign` when no
receipt owns it. `update --project --force` repairs a `drifted` projection;
earlier releases reported it as `outdated`.

Pack show v8 exposes `catalog_state` as `current` when describing a Pack in the
selected Catalog Snapshot, or `retained` when an installed Pack is resolved
from its retained snapshot after withdrawal from the selected catalog. Its
`catalog_identity` identifies the representative Pack metadata within an
applicable snapshot, while every `surface_contracts` entry carries the exact
Pack identity for that surface's current or retained receipt. This keeps
surface contracts truthful when retained surfaces reference different versions.
The
`resource_inventory` is the domain-owned descriptive list of every Pack
resource. Each entry includes its identity, purpose, role, direct dependencies,
and relevant notices; entries and relationships use canonical resource-identity
order. Lifecycle and status resource graphs retain their operational selection
semantics.

## Redaction

On-demand Skill Access intentionally returns absolute `entry_document` and
`resource_root` paths so consumers can read the prepared files. Its prerequisites
are unverified declarations. See [the access contract](on-demand-skills.md).

Reports never include action payload contents, credentials, authentication
material, or MCP environment values. Environment-bearing command arguments keep
the key and replace the value with `<redacted>`. Identifiers the user passed,
such as a Pack ID, resource, surface, or version, are reported as given. Paths
that would disclose a real home or project root use their documented
placeholders.

The global status overview, `packy status [--surface HOST] --json`
(`pack-status-overview`), has one summary entry per Pack and surface.
`packy status PACK --json` without `--surface` writes the same overview,
limited to the surfaces where that Pack is active. Since
v14 its entries omit `contract`, `resource_selections`, and
`projection_details`. Since v15 they also omit `evidence`, and their
`conditions`, on the entry and on each of its `resources`, omit every
`projection-integrity` condition; conditions of other types remain.
`projection_summary`, `readiness`, and `blockers` still summarize projection
health. An inactive Pack expects no projections, so its `projection_summary`
and `projection_details` count only projections present on the surface.
Read a Pack's surface contracts with `packy show PACK --json`, and the
contract, resource selections, projection detail, evidence, and complete
conditions of one installation with `packy status PACK --surface HOST --json`
(`pack-status`).

Global status v15 preserves the applied identity and selected resource identities
in `intent`, separately from catalog-current `pack_version`. When the installed
manifest is no longer available, `historical_evidence.available` is false and
its message explains the unavailable resource, dependency, and contract facts.
Projection health still compares fresh surface observations with the exact
receipt digests. Read-only inspection never advances the receipt version.
Active receipted surfaces remain inspectable even when the current catalog no
longer supports them. A newer catalog version is distinct from an applicable
update: human output, Doctor, and the TUI do not recommend an update on a
surface the current catalog has retired.

Global lifecycle v17 exposes `contract_diff.baseline_available`. When the applied
Pack version's contract cannot be reconstructed, it is false and
`unavailable_reason` is `historical_contract_unavailable`. All four classification
arrays are empty because added, changed, removed, and retained classifications
are unavailable; those empty arrays do not assert that the contract is unchanged.
Human and TUI previews explain the same limitation. The update's target resources,
planned actions, and readiness remain available independently of the comparison.
When the installed version matches the current catalog, Packy reconstructs the
baseline using the receipt's selected resources. Available comparisons set
`baseline_available` to true and omit `unavailable_reason`. An activation of
an already active Pack compares against its active contract, so resources and
notices that are already active are `retained` and `added` lists only new
ones.

## Selected resource definitions

Show v8, targeted global status v15, and global lifecycle v17 expose `resource_definitions` in the
surface lifecycle contract. Project installation/update preview v6 exposes the
same domain facts at the top level. Each entry preserves the logical resource
identity and identifies its `surface`, `definition` (`common` or
`surface_variant`), effective Pack-relative `source` when applicable, imported
`origin` when present, and selected legal `notices`. CLI and TUI explanations
use those same facts. Excluded resources do not appear as selected definitions.
Preview definitions follow the selected closure; receipts continue to seal
canonical identities and actual projected bytes without persisting provenance.
Historical schema generations remain immutable documentation, except for the
shared `error.code` enum described in [Failure Reports](#failure-reports);
producers emit only their current generation.

## Catalog-bound receipts

Each installed Pack receipt names its catalog. The receipt's `pack` object
carries `catalog_repository`, the catalog's GitHub `owner/repo`, next to
`catalog_snapshot`, the Catalog Snapshot commit. Global receipts in
`~/.packy/packs.json` use `schema_version` 2. The project lock
`packy.lock.json` uses `schema_version` 2 and keeps the manifest
`packy.json` at `schema_version` 1. Personal project activation state uses
`schema_version` 2. Project installation/update preview v6 embeds the v2
lock. Packy rejects each earlier version with an error that names
[catalog adoption](catalog-adoption.md) and leaves the file unchanged. An
earlier `packs.json` with no receipts loads as empty.

## Catalog registrations

Catalog list v1 reports every registered catalog, the official catalog first
and the others in repository order. Each entry has `repository`, `official`,
`trust` (`attested` or `access-controlled`), `workflow` for an `attested`
catalog, and `snapshot_id`, which is `null` before the first selection.

Catalog add v1 reports the registered catalog as `catalog`, the same entry
that catalog list v1 then shows for it. Catalog remove v1 reports the removed
`repository`. Removing a catalog that a receipt, personal project activation,
or the current project's lock still names fails with `catalog_in_use`;
removing the official catalog fails with `invalid_arguments`, and removing
a catalog that is not registered fails with `unknown_catalog`.

Catalog refresh v3 reports one entry for each refreshed catalog. `result` is
`selected` when the refresh selected another Catalog Snapshot or the first
one, `unchanged` when the latest Catalog Snapshot was already selected, or
`failed`. `snapshot_id` is the snapshot that the catalog has selected after
the refresh, so a failed refresh reports the previous selection and an
`error`. `snapshot_id` is `null` when the catalog has no readable
selection, and the `error` then says why. When any catalog fails, the command
exits non-zero after it reports every catalog.

Packy init v1 reports the official `repository` and its selected
`snapshot_id`. `result` is `unchanged` when a selected Catalog Snapshot passed
its integrity check, so init contacted no network, or `selected` when init
acquired and selected the latest one. A failed init writes `command-failure`.

Pack list v2 adds `catalog_repository` to each Pack, which names the catalog
whose selected Catalog Snapshot provides it. The field is absent only when
Packy reads a catalog root in place instead of a downloaded snapshot. Pack list
v1 forbids additional properties, so the field needs a new generation. Pack
list v1 remains historical documentation.

## Catalog disclosure

Global lifecycle v17 previews, project installation/update preview v6, and
Pack show v8 carry `catalog`: the `repository` of the catalog that provides
the Pack and the `trust` policy of its registration, `attested` or
`access-controlled`. The official catalog is `attested`. `catalog` is
absent when Packy reads a catalog root in place, and from a deactivation
preview. The catalog and its trust policy are facts of the previewed plan:
the lifecycle `digest` and the project preview `observation` seal them, so a
plan whose catalog trust policy changed before Apply is stale.

The human `activate`, `install`, and `update` previews and `packy show`
print `Catalog: <owner/repo> (<trust>)`. For an `access-controlled` catalog,
the weaker-trust note that `packy catalog list` prints follows it.
`packy list` and `packy search` mark such a catalog as
`<owner/repo> (access-controlled)`. Trust is disclosed, not approved: it is
no consent kind, and `--yes` approves the same consents as before.

## Catalog validation and executable identity

Catalog validation v1 reports the complete inert candidate and optional baseline
check. A valid result contains the ordered Pack identities, versions, manifest
and closure digests, file counts, and fitness row count. An invalid result
contains `error.code` (`validation_failed` or `origin_setup_failed`) and an
actionable message; it never claims partial success. Flag and argument errors
write a `command-failure` report with code `usage_error`.
Validation messages may include the explicitly supplied Catalog Project paths.
Both validation and output failures exit nonzero. A failure writing stdout may
provide only stderr.

Executable identity v1 reports the embedded `version` and `source_commit`.
Unstamped development builds use `dev` and `unknown`; the release builder derives
the commit from Git and compiles its immutable tree with both values embedded.
