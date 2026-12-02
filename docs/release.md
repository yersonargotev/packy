# Publish a Packy release

Packy uses one immutable, version-tag publication flow. A version tag on the
current `main` commit builds Darwin and Linux binaries for amd64 and arm64,
`SHA256SUMS`, one GitHub Release, and a matching Homebrew formula.

If a published release is faulty, fix the cause on `main` and publish a newer version.
Published tags and assets never change.

## User install and upgrade

Homebrew users install or upgrade Packy, then prepare the packaged content:

```sh
brew install yersonargotev/tap/packy
packy init
```

Direct-download users choose the archive matching their OS and architecture,
verify it with `SHA256SUMS`, extract `packy` onto `PATH`, and run `packy init`.

`packy init` acquires the latest immutable Catalog Snapshot published by
`yersonargotev/packy-catalog`, verifies its release metadata, checksums,
build-provenance attestation, complete file index, and every Pack manifest,
then selects it under
`~/.local/share/packy/catalog/v2/yersonargotev/packy-catalog`. Once a selected
official Catalog Snapshot passes its integrity check, `packy init` contacts no
network and prints `Packy is ready: official Catalog Snapshot <id>; no changes (run
packy catalog refresh to update)`; a missing or damaged selection is acquired again.
Later network acquisition is explicit with `packy catalog refresh`. Inspection, status, and
lifecycle commands consume retained snapshots offline; existing receipts keep
their snapshot identity until that Pack is explicitly updated. The packaged CLI
has no environment-variable or repository-ancestor source override and no
longer maintains a release-coupled Git checkout.

Users moving from `v0.1.x` first follow the
[one-time v0.2 reset](reset-v0.2.md).

## Maintainer flow

1. Resolve the latest published stable GitHub Release. Use a supplied version,
   or default to its next patch version, and prove the candidate is unused.
2. Compare that release with the candidate commit. Finalize
   `docs/release-notes/next.md` on `main` so it accounts for every user-visible
   change, retains exactly one `{{TAG}}` placeholder, and keeps factual version
   claims consistent with their repository authorities.
3. Run focused checks with sandboxed user paths. Acquire exact-commit main CI
   proof with `go run ./internal/tools/ciproof --sha <frozen-commit>`. Build and
   validate disposable selected-version archives and generate their formula.
   The full `./scripts/validate-packy.sh` runs in trusted main CI.

4. Present the exact version, commit, validation, release-note evidence as a
   summary or diff, and publication effects for approval.
5. Create the version tag on the current `main` commit and push that tag.
6. Wait for the Release workflow to build and validate the artifacts, execute
   the complete Catalog contract on all four staged binaries, create
   the GitHub Release, update `yersonargotev/homebrew-tap`, and test the
   installed Homebrew binary. The publication approval covers protected
   `release` and `homebrew` deployments only for the same workflow run,
   version, and commit.
7. Confirm that the tag, GitHub Release, checksums, formula, and installed
   binary all name the same version.

If a correction is needed, follow the
[repository-change exception](../workflows/packy-release.md#repository-change-exception).
It uses the [normal development flow](agents/development.md) and pauses
publication at the correction PR. A release request grants bounded pre-tag
release-note scope, but merge requires human action or a separate explicit
integration request. On resumption, retain an unmerged PR without duplicate
work. After observing its integration into fetched `origin/main`, establish a
fresh candidate and obtain exact-version/commit publication approval again.

## Artifact contract

`scripts/build-release-artifacts.sh --version <tag> --out-dir <dir>` builds:

```text
packy_<tag>_darwin_amd64.tar.gz
packy_<tag>_darwin_arm64.tar.gz
packy_<tag>_linux_amd64.tar.gz
packy_<tag>_linux_arm64.tar.gz
SHA256SUMS
```

Each archive contains one executable named `packy`. `SHA256SUMS` contains one
digest for each archive.

`scripts/validate-release-artifacts.sh` verifies the artifact names, archive
contents, checksums, and the native binary's version and source identity.
`scripts/test-release-contracts.sh --version <tag> --dist <dir> --platform
<os_arch> --evidence <dir>` then extracts that target's staged binary and runs
the same functional cases for identity, validation, construction, publication,
candidate lifecycle/transition acceptance, and on-demand discovery/retrieval
for Agents and Claude. Access cases verify versioned output, complete
host-effective resources and dependencies, retained references across refresh,
offline/non-Git use without content runtimes, and failure/state-preservation
contracts. Both executable entry points invoke the same cases; the supplied
release binary is never rebuilt and its bytes/mode remain unchanged.
It requires a matching native runtime. The four jobs
use Darwin amd64/arm64 and Linux amd64/arm64 runners; compilation and version
smoke checks do not replace these cases. Ordinary CI exercises the same gate
with unpublished `v0.0.0` artifacts.

Contract cases use controlled origin/publication transports, disposable user
paths and candidate workspaces, and PTYs for interactive destructive consent.
They neither publish real Catalog content nor require live host/model services.
Existing deterministic snapshot tests remain; cross-platform archive-byte
identity is not required. Each job retains `identity.json`, `SHA256SUMS`,
artifact-validation output, and Go's `contracts.jsonl` test events as workflow
artifacts. A target or contract failure prevents GitHub Release publication.
The Release workflow publishes the same retained archives that these jobs test,
without rebuilding them.

`scripts/generate-homebrew-formula.sh` generates `Formula/packy.rb` from the
same version and checksum manifest. The release workflow then tests the
published Homebrew installation.

## Publication boundaries

The workflow starts only on a version-tag push and requires that the tagged
commit is the current `main` commit. Preparation has `contents: read` and
`actions: read`. GitHub publication alone has `contents: write`. The tap
credential is available only to the protected Homebrew job. External actions
are pinned to immutable commits.

The workflow creates each version once. The final package smoke runs only after
the GitHub Release and Homebrew formula are published and verified.

## Executable source identity

Release construction requires a clean source checkout and builds an archive of
its exact Git HEAD, with Go workspace and ambient build flags disabled. Every
platform binary embeds that commit and the selected version. `packy version
--json` exposes both using the versioned executable-identity schema. Release
artifact validation checks each native binary's identity against the build source,
and the published release notes identify that same source commit. The four
archive names and checksum manifest remain unchanged.

Source proof follows the [release proof contract](../workflows/packy-release.md#prove).
Every operator decision and tag preparation acquires fresh evidence. The release
bundle retains the accepted record without publishing it as an asset.
The [historical evidence](research/evidence/ci-release-proof-reuse-2026-10-30.md)
records the earlier validation work.
