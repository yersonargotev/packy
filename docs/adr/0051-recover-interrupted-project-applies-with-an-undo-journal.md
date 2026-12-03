---
status: accepted
---

# Recover interrupted project applies with an undo journal

## Context

A project install, update, or uninstall writes projections, `packy.json`, and
`PACKY-NOTICES.md`, verifies them, and publishes or removes
`packy.lock.json` last. Its rollback lived only in memory, so SIGKILL or power
loss between those writes left a contract state that no command could leave:
projections with no lock (PRJ-1), a manifest and lock out of step (PRJ-2), or a
lock with no manifest (PRJ-3). The files were also written with no fsync
(PRJ-4), and a crash while `localprojection` deleted a target during rollback
could leave a partial target beside its good backup, which the next batch then
removed. SIGTERM and SIGHUP already cancel the command and run the rollback;
only SIGKILL and power loss reach these states.

## Decision

Every project Apply writes an **undo journal** before its first project write.
The journal is the durable form of the in-memory `mutationRollback`: for each
planned target it holds the restore action with a full copy of the prior
content (file, tree, link, or missing) and the `before` and `written`
fingerprints. Apply predicts `written` from its actions and fails before it
continues when a batch writes anything else. The journal lives at
`<PackyHome>/projects/<digest>/apply-journal/journal.json`, beside personal
project activation state and never in the project tree, and the project guard
allows one journal per project.

- **Commit point.** Publishing or removing `packy.lock.json` commits the
  Apply. The journal is deleted after the lock change is durable and the
  verifying preview converges. A pending journal whose lock already matches
  its `written` fingerprint committed, so recovery only deletes it. An
  in-process rollback restores the lock first, in its own batch, so an
  interrupted rollback is either still committed or still recoverable.
- **Recovery is rollback only.** Recovery first lets `localprojection` settle
  any batch the crash interrupted, so every target holds its last committed
  content. It then restores every changed target to its `before` image with
  the restore semantics of `mutationRollback` and verifies the result:
  `packy.lock.json` first, in its own batch, then every other changed target,
  in one atomic batch per surface. Restoring the lock first means a lock that still holds
  its `written` content always has every other target at its own, so a crash
  during the restore leaves a state that the next recovery reads correctly as
  committed or as still to restore.
- **Mutating commands recover first.** CLI and TUI install, update, and
  uninstall with project scope recover a pending journal under the project
  guard before they preview. Recovery needs no consent, because it undoes
  only Packy's own unfinished, fingerprint-verified writes. The Lifecycle
  summary reports it in one line, such as
  `Restored an interrupted install of matty in project`, and the command
  continues. A `--dry-run` changes nothing and reports the interruption.
  An Apply that finds a pending journal under its guard refuses with
  `project_apply_interrupted`.
- **Read-only commands report and never repair.** `status --project`, human
  and `--json`, and the TUI dashboard report the `interrupted` state with
  the failure code `project_apply_interrupted` and the remediation
  "run a project install, update, or uninstall to restore it". `audit`
  reports a failed project with a `project_apply_interrupted` finding that
  carries the same remediation. `status`, `audit`, and `activate` never
  recover. They and `--dry-run` try the
  project guard without waiting. A journal whose guard another process holds
  belongs to a live Apply, so they report the project as they would without it.
- **Conflicts are all-or-nothing.** When a target matches neither its
  `before` nor its `written` fingerprint, recovery changes no target beyond
  settling interrupted batches, keeps the journal, and fails with `project_recovery_conflict`, the conflicting
  paths, and the journal path. There is no `--force` override.
- **Durability.** Project contract, projection, and journal writes use a
  synced temporary file or tree, a rename, and a sync of the parent
  directory. Removals sync the parent directory.
- **Rollback residue.** `localprojection` rolls a target back by renaming it
  to its stage path before it restores the backup. A crash in between leaves
  the target missing beside its intact backup, and the next batch restores
  the backup. Global Apply gets the same protection.

## Rejected alternatives

- A roll-forward journal would finish the interrupted Apply from the journal.
  It needs the complete forward payload and a fresh approval story for an
  Apply whose preview may no longer hold, and a half-applied update could
  commit content the user never saw verified.
- Adopting byte-identical output would treat matching files as Packy's own.
  It breaks "`converged` never adopts a file" (#990, #1002) and would take
  ownership of a user's lookalike file.
- A repair command or `--force` recovery would make the user diagnose a state
  Packy can classify itself, and would let a conflicting user edit be
  overwritten.

## Consequences

SIGKILL or power loss during a project Apply now leaves an `interrupted`
project that the next mutating command restores and then converges. Residue
created before this change has no journal and stays a documented manual fix.
Each project write now waits for the disk, which makes Apply slower on
filesystems with expensive flushes, such as APFS with `F_FULLFSYNC`. A user
who edits a journaled file after a crash must return it to its content before
or after that Apply before Packy can recover; the journal holds the prior
content.
