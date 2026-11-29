# Projection lifecycle and rollback

Users install, update, and remove Pack projections while Packy checks their ownership and content. A rejected batch restores earlier committed targets when rollback operations succeed.

## How to get to it

Use the [local Catalog candidate workflow](../../../../docs/catalog-project.md#exercise-local-candidates) with reviewed baseline and updated snapshot assets and a new disposable workspace. It initializes the workspace project and isolates home and configuration state.

## Drive the journey

- Preview and install a Pack with multiple projected resources using `catalog candidate`. Give each Apply its normal approval in a private PTY. Record the transcript and exit status.
- Inspect projected bytes, paths, project intent, and receipts after installation. Run candidate `verify` and retain its result.
- Change a receipt-owned target and attempt the affected lifecycle operation. Capture the rejection and compare all projection bytes and state with the pre-attempt snapshot. Restore the fixture before continuing.
- Transition the workspace to updated assets using the baseline archive digest. Apply `update --project` in a PTY. Inspect changed and unchanged projection bytes and the updated receipt. Run `verify` again.
- Change a project surface's resource selection with `update --project`. Install one root with `--resource`, add a second root, retire the first, then select `--all-resources`. After each Apply inspect the projections, `packy.json` intent, the lock receipt, and `PACKY-NOTICES.md`, and run `verify`. Confirm a `--dry-run` reselection leaves the project unchanged, that repeating the current selection reports a verified no-op, that `--resource` with `--all-resources` or without `--project` fails before any preview, and that `install` with a different selection reports only `installed_selection_differs` while a hand-edited lock or projection still reports `owned_drift`. When the added resource needs personal project activation, confirm the update offers it.
- Apply `uninstall` in a PTY. Check the removed owned paths, project intent, and receipts, and confirm unrelated files remain.
- Apply one global and one project operation with `--yes` and stdin redirected from `/dev/null`. Confirm the preview prints, each prompt line ends in `yes (--yes)`, and the operation verifies without waiting. Confirm the same command without `--yes` exits 1 with `Apply requires an interactive terminal or --yes` and no state change, that `--yes --dry-run` exits 1 before any preview, and that `check` rejects `--yes`. Run `check <pack> --surface agents --dry-run --json`, globally and with `--project`, and confirm one document that validates against `schemas/cli/v1/controlled-check-preview.schema.json` and no human preview. Confirm `check <pack> --surface agents --result positive --json` without a terminal exits 1 with one `command-failure` `usage_error` that says a person must record the result, and leaves `~/.packy/controlled-checks.json` unchanged.
- For global projection changes, also apply `activate`, `update`, and `deactivate` in an isolated candidate workspace. Inspect home and configuration state after each operation.
- For global ownership, activate a second Pack whose resource lands on a path the first Pack's receipt owns, and activate a Pack over an identical copy that no receipt owns. Confirm each preview is blocked with an `ownership` blocker and nothing changes. Then make a global Apply fail after its local writes, for example with a failing external acquisition, and confirm every projected path matches its pre-Apply state, `status` reports no unmanaged projection, and a retry plans the normal approval phases.
- For staging, fingerprint, publication, or rollback changes, run [verify-projection-batches](../../verify-projection-batches/SKILL.md). Check its complete model and real-code replay, including the mutation self-test, and interpret every model result. Ordinary focused tests must cover fingerprint read and rollback failures outside the model.

A drift rejection before Apply does not exercise a later commit-time fingerprint rejection. The focused tests and formal replay supply that rejection coverage. A missing reviewed snapshot, consent transcript, or state comparison leaves the corresponding journey incomplete.
