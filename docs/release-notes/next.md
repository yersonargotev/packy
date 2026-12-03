# {{TAG}} Alias-aware status, audited interrupted Applies, and quieter inactive Packs

## Changes since the previous release

The previous stable release is `v0.2.41`.

- Global `packy status` and `packy check` now observe the skills a Pack was
  activated with under `--alias skill:<id>=<name>`. Previously status looked
  for the original name, so it reported the aliased skill as missing, or a
  user skill with the original name as an unmanaged blocker, and
  `status --require usable` could never pass. Status now lists the aliased
  projection, such as `skill:matty-retro`, and leaves the user skill
  untouched.
- `packy audit` now reports a project whose `install`, `update`, or
  `uninstall` was interrupted as a failure with the code
  `project_apply_interrupted` and the same remediation as
  `packy status --project`, and exits non-zero. It changes nothing.
  Previously audit reported the project as absent or relayed only portable
  verification. A pending Apply journal that cannot be inspected fails closed
  as `project-apply-journal-inspection-failed`. `packy verify` is unchanged.
  See
  [ADR 0051](https://github.com/yersonargotev/packy/blob/main/docs/adr/0051-recover-interrupted-project-applies-with-an-undo-journal.md).
- An inactive Pack expects no projections. `packy status` no longer prints a
  `health=missing` line for each of its resources, and its
  `projection_summary` and `projection_details` count only projections still
  present on the surface; leftover content still reports `unmanaged` or
  `drifted`.
- A global `deactivate --json` that changes nothing now writes a short
  `pack-lifecycle-apply` report with `status` `no-op` that names the
  `operation`, `pack`, `pack_version`, `surface`, and `plan_id` and embeds
  no plan, instead of the complete preview. `--dry-run`, `activate`, and
  `update` no-ops still write their preview. Global lifecycle JSON moves to
  `pack-lifecycle` v17; v16 stays immutable.
- A complete deactivation no longer lists pending human actions; a partial
  one still does. Global `deactivate`, `update`, and rollback remove the
  directories their removals leave empty, such as `~/.claude/skills`, but
  never `~/.claude` or `~/.agents` themselves.
- `packy status --project` without a Pack prints the Lifecycle summary for
  each Pack and surface: its header, a `Projection:` line only for a
  projection that is not verified, and a `Readiness condition:` line only for
  a condition that is `false`. `status --project --verbose` without a Pack
  prints the previous complete output; `--verbose` with `--json` is a
  `usage_error`. The JSON is unchanged. Scripts that read
  `Readiness condition:` lines from the default output must pass `--verbose`
  or use `--json`. See
  [ADR 0050](https://github.com/yersonargotev/packy/blob/main/docs/adr/0050-print-a-lifecycle-summary-by-default.md).
- `packy check` now refuses a Pack that is not active on the surface, or
  with `--project` has no Installed Pack receipt for it in the current
  project. `--dry-run`, and `--result` in a terminal, fail with `not_installed` before
  the preview or approval prompt, record nothing, and name
  `packy activate PACK --surface HOST` or `packy install PACK --surface HOST`.
  A `--resource` outside the active selection is rejected as well. Previously
  check previewed and recorded evidence for a closure with no projections.
- Lifecycle wording is consistent. A result line counts `1 projection` or
  `N projections` and says `removed` after `deactivate` and `uninstall`
  instead of `verified`. `update --project` previews are titled
  `Project update preview` or `Project update dry-run`, and every preview
  header uses Sentence case, such as `Complete project Pack uninstall
  dry-run`. A hand-edited project projection previewed by
  `update --project --force` reads `observed=drifted`, and its JSON
  `observed_state` is `drifted` instead of `outdated`; `outdated` now
  only means a projection current with its receipt but different from the
  selected Catalog Snapshot. The global ownership blocker names an unmanaged target,
  a drifted projection the Pack's receipt owns, or a target another Pack
  owns, each with its own remediation, instead of `unmanaged or drifted`.
- The `installed_selection_differs` remediation of a project `install` now
  names the `packy update ... --project` command that selects the installed
  and requested resources together, so following it never removes an
  installed resource, and the blocker carries that command in JSON as
  `remediation_command`. When the installed selection already includes every
  requested resource, the remediation says no change is needed and names no
  command.
- `packy show PACK --verbose --json` is now a `usage_error`, as for the
  lifecycle commands.
- A command that names a catalog that is not registered, such as
  `packy catalog remove`, `packy catalog refresh`, or `packy catalog restore`,
  reports the new code `unknown_catalog` instead of
  `catalog_registration_failed`, which now means an unreadable or invalid
  registration or a failed `catalog add`. The Failure Report schemas add
  `unknown_catalog` to their `error.code` enum in place. See
  [Failure Reports](https://github.com/yersonargotev/packy/blob/main/docs/structured-output.md#failure-reports).
- `packy catalog add` of a repository that does not exist or that GitHub
  hides without a token now says
  ``repository OWNER/REPO was not found or is not accessible; if it is private, set GH_TOKEN or GITHUB_TOKEN, or sign in with `gh auth login` ``,
  followed by a link to the private catalog guide.
  A failing `gh auth token` no longer adds its exit status to any message.
- `packy export` without `--surface` or `--output` is a missing required
  flag: with `--json` it writes `command-failure` with `usage_error` instead
  of `plugin-export` with `invalid_arguments`. An unknown `--surface` value
  still reports `invalid_arguments`.
- `packy export` into a directory that is not empty names the directory and
  says to choose a new or empty directory or remove its contents.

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

Upgrades from `v0.2.41` need no catalog store or receipt adoption. Clients
that pin global lifecycle `schema_version` 16 must accept 17. Upgrades from
`v0.2.38`, `v0.2.39`, or `v0.2.40` need no catalog store or receipt
adoption either; follow the
[v0.2.41 release notes](https://github.com/yersonargotev/packy/releases/tag/v0.2.41)
for Claude instructions, recorded checks, third-party snapshots, and staging
residue. Upgrades from `v0.2.37` or earlier change the catalog store and
receipt formats; follow the
[clean adoption procedure](https://github.com/yersonargotev/packy/blob/main/docs/catalog-adoption.md)
before replacing the binary.
Claude Code **2.1.203 or newer** remains the supported floor. Plugin generation
proves package content, not client installation, authorization, or runtime execution.

## Release verification

The immutable release workflow validates and tests the same staged archives on
Darwin and Linux for amd64 and arm64 before publication. The release includes
four archives, `SHA256SUMS`, source identity via `packy version --json`, and a
matching Homebrew formula. See the [release guidance](https://github.com/yersonargotev/packy/blob/main/docs/release.md).
