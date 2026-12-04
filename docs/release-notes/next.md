# {{TAG}} Use-case slices inside, the same Packy outside

## Changes since the previous release

The previous stable release is `v0.2.42`.

This release has no user-visible changes. Packy's internals are reorganized
into one use-case slice per operation, behind one composition root shared by
the CLI and the TUI, as recorded in
[ADR 0053](https://github.com/yersonargotev/packy/blob/main/docs/adr/0053-organize-packy-by-use-case-slices.md).
Text output, exit codes, every `--json` document and schema version,
`packy.json`, `packy.lock.json`, Packy Home state, and the Catalog Store are
unchanged.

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

Upgrades from `v0.2.42` need no catalog store or receipt adoption. Upgrades
from `v0.2.41` need none either; clients that pin global lifecycle
`schema_version` 16 must accept 17, as described in the
[v0.2.42 release notes](https://github.com/yersonargotev/packy/releases/tag/v0.2.42).
Upgrades from `v0.2.38`, `v0.2.39`, or `v0.2.40` need no catalog store or
receipt adoption either; follow the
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
