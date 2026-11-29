# Catalog registration

Users register more GitHub catalogs next to the official one, refresh them, list them, and remove them. Each registration fixes a trust policy and lives at `~/.local/share/packy/catalog/v2/<owner>/<repo>/registration.json`.

## Sub-features

- `packy catalog add <owner/repo> [--trust attested] [--workflow <path>] [--json]` downloads, validates, collision-checks, and selects the first snapshot before it writes the registration. When the official catalog has no selection, it selects the official catalog first and fails the add if it cannot. A refused add leaves no registration or snapshot directory of the new catalog, and its error starts with `packy catalog add:` and the cause. When no attestation of the new catalog verifies, the error has three lines: the refused catalog and its publication workflow, the `--workflow` hint, and the verifier's cause. An official catalog attestation failure, a transport error, or a Sigstore failure names no `--workflow`.
- `packy catalog add <owner/repo> --trust access-controlled` reads `GH_TOKEN`, then `GITHUB_TOKEN`, then `gh auth token`, and accepts only a repository that the API reports as private. A missing, rejected, or insufficient token fails with an explanation that names `docs/private-catalogs.md`. `catalog refresh` reads the token again. Packy sends the token only to `api.github.com` and never stores it.
- An `attested` catalog reads its latest release without a token. Only a 404 makes it read the token the same way and repeat the request, and the asset and attestation requests then carry the token. A public attested catalog with a published release never reads a token; a missing repository or release also answers 404 and reads one. A private attested catalog without a token fails with the same explanation and leaves no registration. The production verifier checks attestations from the public Sigstore instance or from GitHub's instance, by the issuer of the leaf certificate, with the same publisher identity.
- `packy catalog list` and `packy list` mark `access-controlled` as the weaker trust level.
- `packy catalog list [--json]` shows repository, trust policy, workflow, and selected snapshot. A selection whose snapshot is missing fails the command and names `packy catalog restore <owner/repo> <commit>`.
- `packy catalog refresh [<owner/repo>] [--json]` refreshes every catalog or one. Each catalog refreshes on its own. The command prints every result and exits 1 when any failed. A failed catalog keeps its previous selection. A catalog whose latest snapshot was already selected prints `<owner/repo> unchanged at Catalog Snapshot <id>` and reports `result` `unchanged` in `catalog-refresh` `schema_version` 3; a newly selected one prints `selected Catalog Snapshot <id> of <owner/repo>` and reports `selected`. The TUI refresh view makes the same distinction.
- `packy catalog remove <owner/repo> [--json]` refuses the official catalog and any catalog that an installed Pack receipt in `~/.packy/packs.json` or an active personal project activation under `~/.packy/projects` names, and any catalog that the `packy.lock.json` of the Git project it runs in names. Locks of other projects are not tracked; such a project fails later with an error that names `packy catalog add`. Removal keeps the retained snapshots. When the catalog is added again with another trust policy or workflow, a retained snapshot that the new policy has not verified fails through `--snapshot`, a receipt, or a lock and names `packy catalog restore`, which verifies it under the new policy.
- `packy list` and `packy status` name each Pack's catalog. New activations find Packs in every selected snapshot. Updates look only in the catalog that the receipt names.
- `packy status --project`, `packy install`, `packy update --project`, and `packy activate --project` fail and name a catalog that the project lock uses but this workstation has not registered.

## How to get to it (user POV)

Run `packy catalog add acme/packs`, then `packy catalog list` and `packy list`.

## Driving it with CLI

Preconditions: Doctor passed and the controlled transport from [Catalog refresh](catalog-refresh.md) runs with a new fixture directory. A new fixture directory also serves `acme/packs` with Pack `acme` and `evil/packs`, whose Pack `fixture` collides with the official catalog.

- Run `catalog refresh`, then `catalog add acme/packs`. Confirm `catalog list --json` validates against `schemas/cli/v1/catalog-list.schema.json` and shows both catalogs as `attested` with their snapshots. Confirm `list --json` shows `acme` with `catalog_repository` `acme/packs`. In a fresh sandbox, run `catalog add acme/packs --json` instead. Confirm one document that validates against `schemas/cli/v1/catalog-add.schema.json` and whose `catalog` equals the `acme/packs` entry of `catalog list --json`.
- Run `catalog add evil/packs`. Confirm exit 1, a message that names Pack `fixture` and `yersonargotev/packy-catalog`, and an unchanged `find "$HOME/.local/share/packy" -type f`.
- Activate `acme` in a private PTY, then run `catalog remove acme/packs`. Confirm exit 1. Repeat with `--json` and confirm one `command-failure` document with `error.code` `catalog_in_use`. Run `catalog remove yersonargotev/packy-catalog --json` and confirm `invalid_arguments`. Deactivate it.
- In a new Git project, install `acme --surface agents` in a private PTY, then run `catalog remove acme/packs` from the project. Confirm exit 1, a message that names `acme on agents in this project's lock`, and an unchanged `find "$HOME/.local/share/packy" -type f`.
- Run `catalog remove acme/packs --json` from a directory outside the project. Confirm exit 0, one document that validates against `schemas/cli/v1/catalog-remove.schema.json`, and that `catalog/v2/acme/packs/snapshots` still exists.
- Run `catalog refresh` twice. Confirm that the second run prints `unchanged at Catalog Snapshot` for each catalog and that `catalog refresh --json` validates against `schemas/cli/v3/catalog-refresh.schema.json` with `result` `unchanged`.
- Set `release_status` to 500 in `fixtures/acme/packs/repository.json` and publish a newer official snapshot. Run `catalog refresh`. Confirm exit 1, a result line for each catalog, an advanced official selection, and the previous `acme/packs` selection.

## Driving private catalogs with CLI

Preconditions: the same transport, started with `-request-log "$PACKY_VERIFY_SCRATCH/requests.jsonl"` in a new fixture directory. The seeded `team/private-packs` serves Pack `team`, and the seeded `team/attested-packs` serves Pack `vault` with an attestation. Both answer only `GH_TOKEN=packy-fixture-token`. Without the token they answer 404, and with another token they answer 401.

- Run `catalog refresh`, then `GH_TOKEN=packy-fixture-token packy catalog add team/private-packs --trust access-controlled`. Confirm exit 0, `access-controlled` in `catalog list --json`, and `team/private-packs (access-controlled)` in `packy list`.
- With `GH_TOKEN` unset and no `gh` on `PATH`, add it in a fresh sandbox. Confirm exit 1, a message that names `GH_TOKEN` and `gh auth login`, and no files below `catalog/v2/team`. Repeat with `GH_TOKEN=wrong`, and add `acme/packs --trust access-controlled` with the fixture token. Confirm exit 1 each time.
- Run `GH_TOKEN=packy-fixture-token packy catalog add team/attested-packs`, then `catalog refresh team/attested-packs` with the token. Confirm exit 0 each time and `attested` with `.github/workflows/publish.yml` in `catalog list --json`. Without the token in a fresh sandbox, confirm exit 1, a message that names `needs a GitHub token` and `gh auth login`, and no files below `catalog/v2/team`.
- Grep the sandbox root, which holds `$HOME` and every `XDG_*` directory, and the project for `packy-fixture-token`, and confirm no match. Confirm that only lines of `requests.jsonl` with host `api.github.com` list `Authorization`, that the first `releases/latest` line of `team/attested-packs` does not, and that its `attestations` lines do.

## Gotchas

- The controlled transport replaces the Sigstore verifier with a fixture verifier. The GitHub Sigstore instance path is covered by an offline test of a real GitHub-instance bundle in `internal/catalogstore`, and a real private repository on GitHub Enterprise Cloud remains a manual smoke test.
- Registration happens per workstation. A project lock that names a catalog fails `status --project` in a home that never registered it.
- Pack IDs are global. Refresh of any catalog, the official one included, refuses a snapshot that introduces a Pack ID another registered catalog provides.
