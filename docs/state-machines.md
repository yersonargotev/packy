# Packy state machines

This document maps the lifecycle state machines in the Packy CLI and the
invalid states that the code can reach. It covers five subsystems: workstation
activation, project installation, local projection and surfaces, the catalog
store, and the TUI. Some machines are explicit, with an enum or a typed field.
Others are implicit, spread across files on disk and the order of writes. Both
kinds are listed.

Code references were checked at commit `53c41862` on `main`, and the `cli/pack.go` references again at `10f50c0c`. The repros ran
at `825e38b0`. Between the two commits, only project reselection changed
lifecycle code, in `capabilitypack/project_install.go` and `cli/pack.go`. Fix
PRs #997 to #1002 merged later, at `23a8e28b`. The text describes `main` with
those fixes, and names functions for the code they changed, because line numbers
move. Other line references can be a few lines off. Paths are relative to
`internal/` unless they start with `cmd/`. A reference is `path:line`,
`path:first-last`, or a path and a function name.

## How to read the tables

Each machine has the same parts:

- **States.** Invalid states end in "(invalid)".
- **Invariants.** A rule the code relies on. A violated invariant names the
  finding that breaks it.
- **Transitions.** One row per transition, with these columns: From, Trigger,
  Guard, To, and Code. A dash in Guard means that the transition has no guard.
- **Persisted.** The file or files that hold the state, or "in memory".

Finding IDs such as ACT-1 point to the [known invalid states](#known-invalid-states)
table at the end. That table gives the impact, the evidence, the issue, and the
status of each finding. Evidence has three levels:

- **Confirmed by test.** A Go test drove the real command tree or package and
  showed the state. These repros ran in a scratch worktree and are not in the
  repository. Each fix PR adds its own regression test.
- **Real binary.** A `packy` binary built from the repro commit showed the state in a
  sandboxed `HOME` and `XDG_CONFIG_HOME`. Crash windows were widened with an
  instrumented build, and every command after the crash ran the plain binary.
- **Code reading.** The path follows from the code but was not driven.

## SIGKILL and power loss skip cleanup

`cmd/packy/main.go:25` creates the command context with
`signal.NotifyContext(..., os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)`.
Ctrl-C, SIGTERM, and SIGHUP cancel the context, and every deferred cleanup and
rollback runs. SIGTERM is what `timeout`, CI cancellation, IDE task stop, and
agent tool timeouts send. SIGHUP is what a closed terminal sends. SIGKILL and
power loss end the process with no deferred function, so a crash finding is
fixed only when the next run recovers or names a repair (ACT-8).

## Workstation activation

Workstation activation projects a Pack into the global surface directories and
records an installed receipt in `$PACKY_HOME/packs.json`.

### Global activation plan

Persisted: in memory. A `ReconciliationPlan` is sealed by a digest
(`capabilitypack/activation.go:1706-1767`).

States (`Disposition()`, `capabilitypack/activation.go:494-515`):
`blocked`, `mixed` (blockers and actions), `applicable`, `pending-human`,
and `converged`. A separate flag, `noOp`, says whether Apply has anything to
do (`capabilitypack/activation.go:1019`).

Invariants:

- A plan is applied only if it is sealed and every approval-required phase has
  a matching approval receipt (`capabilitypack/activation.go:1161-1185`).
- `converged` never adopts a file. `adoptionBlocker` blocks a byte-identical
  projection that no receipt owns, or that another Pack's receipt owns, so that
  plan is `blocked`.
- Preflight re-observes every sealed fact: document revision, Pack digest,
  aliases, selection, composition, ownership, executable resolutions, intent
  revision, and surface observation (`capabilitypack/activation.go:1522-1651`).
  The observation digest excludes runtime-evidence timestamps
  (`capabilitypack/activation.go:1946-1959`).

| From | Trigger | Guard | To | Code |
|---|---|---|---|---|
| none | `packactivation.Preview`, `PreviewUpdate`, `PreviewDeactivate` | inputs valid | one of the five dispositions | `capabilitypack/activation.go:662-1095` |
| any | projection exists, differs from desired, not owned, no `--force` | - | `blocked` or `mixed` | `capabilitypack/activation.go:991-993` |
| any | projection exists and equals desired, this Pack's receipt owns it | - | no action, no blocker | `capabilitypack/activation.go:977-978` |
| any | projection equals desired, no receipt or another Pack's receipt owns it | - | `blocked` with an `ownership` blocker that names the path to remove | `adoptionBlocker` |
| `converged`, `noOp` | CLI apply | - | exit, no Apply | `cli/pack.go:777-779`, `cli/pack.go:1401-1403` |
| `converged`, not `noOp` | CLI apply | no approval-required phase, so no prompt | Apply runs and saves the receipt, with no projection write | `cli/pack.go:785-802` |
| `applicable` | approve each phase | `packactivation.Approve` names exactly the approval-required phases, and receipts match phase digests | Global Apply | `packactivation.Apply`, `capabilitypack/activation.go:1157-1394` |
| any | Apply after a concurrent change | preflight mismatch | `StalePlanError`, nothing written | `capabilitypack/activation.go:1522-1651` |

### Global Apply phases

Persisted: projections under the global surface directories, and
`$PACKY_HOME/packs.json`. No transaction spans both stores. The whole Apply
runs inside `withCatalogObservation` (`capabilitypack/observation.go:7-19`),
which holds an exclusive flock on every selected catalog snapshot root
(`capabilitypack/catalog.go:661-692`).

| Step | From | Trigger | Guard | To | Code |
|---|---|---|---|---|---|
| P0 | planned | preflight | sealed facts unchanged | preflighted | `capabilitypack/activation.go:1186-1189` |
| P0a | preflighted | read every local, external, and destructive target into memory | - | captured | `captureMutationRollback` |
| P1 | preflighted | local actions, one projection batch | batch succeeds | local-written | `capabilitypack/activation.go:1255-1259` |
| P2 | local-written | verify | observed equals desired | verified | `capabilitypack/activation.go:1262-1288` |
| P3 | verified | external commands, such as `brew install`, one at a time | each succeeds | external-done | `capabilitypack/activation.go:1289-1300` |
| P4 | external-done | destructive cleanup, one at a time | each succeeds | cleaned | `capabilitypack/activation.go:1301-1305` |
| P5 | cleaned | re-verify | matches | reverified | `capabilitypack/activation.go:1306-1334` |
| P6 | reverified | rebuild ownership from every observed projection | - | ownership-built | `capabilitypack/activation.go:1335-1379` |
| P7 | ownership-built | `SaveSnapshot` under `packs.json.lock` | document revision unchanged | committed | `capabilitypack/activation.go:1380`, `capabilitypack/state_store.go:85-147` |
| P1-P7 | any step | error, Ctrl-C, SIGTERM, or SIGHUP | - | each target restored through the adapter if it still holds what Packy wrote, error ends "local changes were rolled back" | `mutationRollback.restore` |
| P1-P7 | any step | SIGKILL or power loss | - | files without a receipt, next activation blocked as unmanaged (ACT-8) | no rollback |

Invariants:

- After a failure in P1 to P7, disk matches the last committed receipts,
  except after SIGKILL or power loss (ACT-8). A target another writer changed
  is skipped and reported. Targets in
  `ProjectionActionError.RestoredFromInterruptedBatch` keep the recovered copy.
  External commands that already succeeded in P3 are not undone.
- A receipt-owned path belongs to one Pack and changes owner only with consent.
  `adoptionBlocker` blocks the plan before P6 can rebuild ownership for a path
  that another Pack's receipt owns.
- Two invocations cannot both commit from the same base. This holds for one
  catalog. The snapshot-root flock serializes Apply, and P7 compares the
  revision under its own flock (`capabilitypack/state_store.go:107`). ACT-7
  covers disjoint snapshot roots.

### Installed receipt per Pack and surface

Persisted: `$PACKY_HOME/packs.json`, `{schema_version: 2, revision, receipts[]}`
(`capabilitypack/state_store.go:58-62`). Only active intents are written
(`capabilitypack/state_store.go:199-203`), so "inactive" is the absence of a
receipt. Ownership is serialized only inside an active receipt. Writes use a
temp file, fsync, and rename (`capabilitypack/state_store.go:358-384`).

States (`lifecycleStateForStatus`, `capabilitypack/status.go:683-688`):
`active` and `inactive-clean`, decided only by whether a receipt exists. A
Pack without a receipt owns nothing on that surface. A deactivation that would
preserve a Packy-owned projection is blocked, so the receipt keeps it.

| From | Trigger | Guard | To | Code |
|---|---|---|---|---|
| `inactive-clean` | activate commits | plan applicable, approvals match | `active` | `capabilitypack/activation.go:1209`, `:1380` |
| `active` at v | update commits | destructive approval if resources retire | `active` at v' | `capabilitypack/activation.go:1203-1209` |
| `active` | deactivate commits | ownership matches observation | `inactive-clean` | `capabilitypack/activation.go:1203`, `:1231-1240` |
| A `active`, owns path X | activate B with byte-identical X | - | blocked, A keeps X | `adoptionBlocker` |
| `inactive-clean` | activate fails after P1 | - | `inactive-clean`, files rolled back | `mutationRollback.restore` |
| `active` at v | update fails after P1 | - | `active` at v, v bytes restored | same |
| `inactive-clean` | SIGKILL or power loss after P1 | - | `inactive-clean` with unmanaged files (invalid, ACT-8) | no rollback |

In the ACT-8 state, `status` reports `inactive-clean` because it reads only
receipts, and the next activation blocks the files as unmanaged and
names the path to remove.

### Projection health

Persisted: none. Status derives health from receipt ownership and the adapter
observation (`capabilitypack/status.go:758-804`). An inactive Pack expects no
projections, so status derives health only for projections present on the
surface and never reports `missing` for it.

| Exists | Externally managed | Observed equals desired | Owned | Owner matches Pack, surface, and fingerprint | Health |
|---|---|---|---|---|---|
| no | - | - | - | - | `missing` |
| yes | yes | yes | - | - | `verified` |
| yes | yes | no | - | - | `drifted` |
| yes | no | no | yes | - | `drifted` |
| yes | no | no or yes | no | - | `unmanaged` |
| yes | no | yes | yes | no | `ambiguous` |
| yes | no | yes | yes | yes | `verified` |

### Readiness and controlled-check evidence

Readiness is three dimensions, `configured`, `authorized`, and `usable`,
each `true`, `false`, or `unknown`. Any `false` makes the dimension false,
and otherwise any `unknown` makes it unknown (`capabilitypack/readiness.go:237-255`).
It is not persisted. Current positive controlled-check evidence sets an
unobserved `authorized` to `true` with reason `authorization-inferred`; an
observed denial stays `false`.

Controlled-check evidence is persisted in `$PACKY_HOME/controlled-checks.json`
(mode 0600), one entry per slot of scope, project digest, Pack, and surface
(`capabilitypack/controlled_check.go:405-407`). Writes take a flock and use an
atomic rename (`capabilitypack/controlled_check.go:409-454`).

| From | Trigger | Guard | To | Code |
|---|---|---|---|---|
| `unknown` | `packy check --result positive` or `negative` | fresh preview identity equals the previewed one | `current` | `capabilitypack/controlled_check.go:154-169` |
| `current` | Pack version, selection, projection revision, adapter, host, or project digest changes | - | `stale` | `capabilitypack/controlled_check.go:379-403` |
| `stale` | record again | - | `current` | `capabilitypack/controlled_check.go:432-442` |
| `current` | another Pack or an unrelated user entry changes the same surface | the checked Pack's own projections and same-name skill discovery are unchanged | `current` | `capabilitypack/controlled_check.go:298-347` |

One Pack, surface, and state should give the same readiness in every report.
ACT-4 violates this invariant. Preview and Apply call `evaluateReadiness` with no
controlled check (`capabilitypack/activation.go:1031-1035`, `:1384-1388`),
while status passes it (`capabilitypack/status.go:648-662`).

### Personal project activation

Persisted: `$PACKY_HOME/projects/<sha256(realpath(root))>/state-<pack>-<surface>.json`,
written with a temp file and rename. The writer refuses a symlink or a file
that is not regular (`capabilitypack/project_activation.go:595-602`). No lock
guards it, and activation does not take the project guard. A concurrent project
update can leave a stale lock identity (ACT-5), and a concurrent uninstall can
leave an orphaned activation (PRJ-6).

States (`ProjectRuntimeState`, `capabilitypack/project_status.go:34-44`):
`not-required`, `pending`, `active`, `inherited-global`, `stale`,
`orphaned`, and `blocked`. The activation preview has its own disposition:
`previewable`, `not-required`, `converged`, `inherited-global`, or
`blocked` (`capabilitypack/project_activation.go:31-35`).

| From | Trigger | Guard | To | Code |
|---|---|---|---|---|
| `pending` | `activate --project` | fresh preview digest equals previewed digest, one approval per sensitive category | `active` | `capabilitypack/project_activation.go:230-288` |
| `active` | project update changes the lock's sensitive identity or version | - | `stale` | `capabilitypack/project_status.go:849-851` |
| `active` | approved receipts differ from current effects | - | `stale` | `capabilitypack/project_status.go:866-868` |
| `pending` or `active` | a global activation covers every effect | catalog available | `inherited-global` | `capabilitypack/project_status.go:701-726` |
| any | personal document unreadable or invalid | - | `blocked` | `capabilitypack/project_status.go:841-844` |
| `active` | project uninstall removes the contract | - | `orphaned` | `capabilitypack/project_status.go:279-323` |
| `orphaned` | install the same Pack | - | install blocked with `orphaned_personal_activation` | `capabilitypack/project_install.go:904`, `:952` |
| `active` or `orphaned` | `deactivate --project` | digest fresh | `pending`, document removed | `capabilitypack/project_deactivation.go:111-136` |
| `active` | CLI `uninstall` | every preview unblocked, every approval given | uninstall first, then `orphaned` re-previewed and deactivated to `pending`; a decline or blocker changes nothing | `ApplyProjectDeactivationAfterUninstall` |
| `active` | CLI `uninstall`, deactivation fails after the verified uninstall | - | `orphaned`, exit non-zero naming the pending deactivation; `deactivate --project` recovers | `cli/pack.go` `uninstallProjectPack`, `capabilitypack.ApplyProjectDeactivationAfterUninstall` |
| `active` | TUI uninstall | - | uninstall first, then deactivate, `partial` on failure | `projectinstall.ApplySurfaceUninstall`, `ApplyProjectDeactivationAfterUninstall` |

`--require usable` should mean the same online and offline. ACT-6 violates
this invariant. The package-level pass never yields `inherited-global`
(`capabilitypack/project_status.go:463`), and `capabilitypack.ProjectStatus` skips its second pass
when the catalog cannot resolve the Pack (`capabilitypack/project_status.go:638-643`).

### Checked and safe

- Four parallel `packy activate` runs of one Pack give one Apply, three
  converged reports, and one receipt at revision 1 (confirmed by test).
- `packs.json` and `controlled-checks.json` readers never see a torn file.
  Writers hold a flock and use temp file, fsync, and rename.
- A slow approval prompt does not stale a plan, because runtime timestamps are
  excluded from the observation digest.
- `packy check` re-derives the identity and refuses a stale preview
  (`capabilitypack/controlled_check.go:161-167`).
- Runtime modes and runtime fitness are pure derivations with no reachable
  invalid transition.

## Project installation

Project installation writes reviewed files into a Git project and records them
in a contract that the project shares through Git.

### Project installation contract

Persisted in the project root:

- `packy.json` (M), the direct Packs and their surface intents. Each surface
  intent records the version, selection, and aliases
  (`capabilitypack/project_install.go:69-81`).
- `packy.lock.json` (L), one receipt per Pack and surface, with projections
  and digests.
- `PACKY-NOTICES.md` (N), one marked block per Pack and surface.
- The projections (P): `.agents/skills/<x>`, `.claude/skills/<x>`, and marked
  blocks in `AGENTS.md` or `CLAUDE.md`.

Persisted beneath Packy Home: the undo journal (J) of an unfinished project
Apply, `<PackyHome>/projects/<digest>/apply-journal/journal.json`
(`capabilitypack/project_apply_journal.go`, ADR 0051). M and L are the durable
intent; J is the durable rollback of one Apply.

| State | M | L | N and P | J | Reachable by |
|---|---|---|---|---|---|
| Absent | no | no | none Packy-owned | no | initial, complete uninstall |
| Installed | yes | yes, covers M exactly | match receipt digests | no | install, update, uninstall of one surface |
| Drifted | yes | yes | some differ | no | user edits |
| Interrupted | any | any | mixed | yes | SIGKILL or power loss during a project Apply |
| Lockless residue (invalid) | yes | no | written | no | crash in the first install before this journal existed (PRJ-1) |
| Skewed M and L (invalid) | yes | yes, not matching M | mixed | no | crash in a later install, update, or uninstall before this journal existed (PRJ-2) |
| Manifestless lock (invalid) | no | yes | removed | no | crash in the last-Pack uninstall before this journal existed (PRJ-3) |

Status reports `absent`, `installed`, `drifted`, or `blocked`
(`capabilitypack/project_status.go:21-24`). With a pending journal it reports
`interrupted` as a `project_apply_interrupted` failure whose remediation is
"run a project install, update, or uninstall to restore it", and changes
nothing. While a live Apply holds the project guard, its journal is not
reported. It errors on the invalid states.

```mermaid
stateDiagram-v2
	[*] --> Absent
	Absent --> Installed: install
	Installed --> Installed: install, update, uninstall one Pack
	Installed --> Absent: uninstall last Pack
	Installed --> Drifted: user edit
	Drifted --> Installed: update --project --force
	Absent --> Interrupted: SIGKILL or power loss during Apply
	Installed --> Interrupted: SIGKILL or power loss during Apply
	Interrupted --> Absent: mutating command restores the prior state
	Interrupted --> Installed: mutating command restores the prior state, or the lock had committed
	Interrupted --> Interrupted: a journaled target changed, project_recovery_conflict
```

Invariants, checked on read and never repaired:

- M and L both exist or are both absent. `InspectProjectStatus` errors
  otherwise (`capabilitypack/project_status.go:333-335`).
- L receipts cover M intents exactly: Pack, surface, version, selection, and
  aliases (`validateProjectInstallation`, `capabilitypack/project_status.go:959-1010`).
- Every Packy-owned P and N block has a receipt with a matching digest. A
  target with no receipt is foreign (`capabilitypack/project_install.go:648-669`,
  `inspectProjectContract`).
- M and L are canonical encodings at mode 0644
  (`inspectProjectContract`).
- The selection copies in M, in L, and in the `packs.json` intent stay
  digest-equal after `canonicalSelection` (`capabilitypack/selection.go:49`).
  Only PRJ-2 breaks this.

| From | Trigger | Guard | To | Code |
|---|---|---|---|---|
| Absent | `packy install P --surface S` | no blockers, no foreign target | Installed | `capabilitypack/project_install.go:512-838`, `projectinstall.Apply` |
| Installed | install another Pack | no collision, contract intact | Installed, M and L extended | `capabilitypack/project_install.go:592-601`, `:754-761` |
| Installed | install P on a new surface | `allowRefresh` | Installed | `capabilitypack/project_install.go:815` |
| Installed | install P with the same intent | contract and projections intact | Installed, no-op with no approval | `inspectProjectContract`, `renderProjectNoOp` |
| Installed | install P with another selection | surface intact | blocked with `installed_selection_differs` | `installedSelectionBlocker`, `capabilitypack/project_install.go:843` |
| Installed | `packy update P --surface S --project` | destructive approval if resources retire | Installed at the new version | `capabilitypack/project_install.go:226-363` |
| Drifted | `update --project --force` | drift is on owned targets | Installed | `capabilitypack/project_install.go:657-663` |
| Installed | uninstall one surface of P | no drift, or `--force` | Installed | `capabilitypack/project_uninstall.go:252-283` |
| Installed | uninstall P, other Packs remain | no drift | Installed | `capabilitypack/project_uninstall.go:293-312` |
| Installed | uninstall the last Pack | no drift | Absent | `capabilitypack/project_uninstall.go:313-318` |
| Interrupted | install, update, or uninstall with project scope, CLI or TUI | journal parses and every target is safe | the state before the Apply, or the committed state when L matches its journaled fingerprint, then the command continues | `projectinstall.Recover`, `RecoverProjectApply` |
| Interrupted | the same command | a target matches neither its `before` nor its `written` fingerprint | unchanged, journal kept, `project_recovery_conflict` with the paths and the journal | `ProjectRecoveryConflictError` |
| Interrupted | `status --project`, TUI dashboard, `--dry-run` | the project guard is free; while a live Apply holds it, they report as without a journal | unchanged, `project_apply_interrupted` | `CheckInterruptedProjectApply` |
| Lockless residue | any command | - | unchanged, install blocked with `foreign_target`, uninstall fails with "project lock is missing" | PRJ-1, residue from before the journal |
| Skewed M and L | any command | - | unchanged, every Pack in the project blocked | PRJ-2, residue from before the journal |
| Manifestless lock | any command | - | unchanged, blocked | PRJ-3, residue from before the journal |

A crash now leaves Interrupted, which every mutating command leaves. The three
invalid states remain only for residue that a binary before the journal left,
and the user still edits those files by hand.

### Project apply transaction

Persisted: the project files and the undo journal. The rollback copy is the
`mutationRollback` that global Apply uses; a project Apply also plans each
target's `written` fingerprint and writes the rollback to the journal before
its first project write.
`projectinstall.Apply` handles install and update, and
`projectinstall.ApplyUninstall` handles uninstall, through the
`capabilitypack.ProjectApply` transaction. Uninstall takes the guard with
`BeginProjectUninstall` and revalidates with `confirmUninstallUnchanged`.
`ProjectApply.WriteUninstall` verifies the non-lock removals before it writes
or removes the lock, and `VerifyProjectUninstall` checks the lock in place of
the reverifying preview.

| From | Trigger | Guard | To | Code |
|---|---|---|---|---|
| Previewed | user approval | preview actionable or converged | GuardWait | `newPackInstallCommand`, `runProjectPackUpdate`, `tuiBackend.applyProject` |
| GuardWait | flock on the project root, polled every 5 ms | context not done, and no pending journal, else `project_apply_interrupted` | Revalidating | `BeginProjectApply`, `acquireProjectInstallGuard`, `checkPendingProjectApply` |
| Revalidating | fresh preview, which takes the catalog lock | fresh observation equals previewed, else `StalePlanError` | Converged or Capturing | `projectinstall.confirmUnchanged`, `RepreviewProjectInstall` |
| Capturing | back up every forward target and plan its `written` fingerprint | - | Journaling | `captureMutationRollback`, `mutationRollback.plan` |
| Journaling | write J: synced temporary file, rename, synced directory | - | NonLockApplying | `beginProjectApplyJournal` |
| NonLockApplying | `ApplyProjections` of projections, then M and N through the `projectcontract.Store` | every target matches its planned fingerprint | Verifying | `mutationRollback.apply`, `mutationRollback.write` |
| Verifying | inspect surface, M bytes, N block | - | LockPublishing | `ProjectApply.WriteInstall` |
| LockPublishing | `projectcontract.Store` write or removal of L, the commit point | - | Reverifying | `ProjectApply.WriteInstall` |
| Reverifying | fresh preview is converged | - | Done, J removed and its directory synced | `projectinstall.verify`, `ProjectApply.Commit`, `removeProjectApplyJournal` |
| any of the above | error | - | rollback with a 30 s budget on an uncancellable context, L restored first in its own batch, J removed once the rollback verifies | `rollbackProjectMutation`, `mutationRollback.restore` |
| Journaling to Reverifying | SIGKILL or power loss | - | Interrupted | J pending |
| Interrupted | recovery under the guard | - | settle interrupted projection batches and discard a staged copy of M, N, or L, then committed (L matches `written`, J removed), conflict, or restore L first in its own batch, then every other changed target in one batch, and verify, then J removed | `RecoverProjectApply`, `mutationRollback.settle`, `.committed`, `.conflicts`, `.restore` |

Before the journal, an interrupted update left M at the new version and L at
the old one, which `validateProjectInstallation` rejects (PRJ-2). Now recovery
restores both. Staged files and trees are synced before they are renamed into
place, and every rename and removal syncs its parent directory
(`internal/platform/durablefs`), so power loss cannot truncate the lock (PRJ-4).
`TestInterruptedProjectApplyRecoversBeforeTheNextCommandConverges` covers
first install, second-Pack install, update, partial uninstall, and last-Pack
uninstall at four crash phases, and
`TestProjectInstallRestoresAnApplyKilledBySIGKILL` kills the real binary.

### Checked and safe

- Two `packy` processes installing in one project are serialized by the
  project flock, and the sealed observation turns the second install into
  "reconciliation plan is stale". A re-run succeeds (confirmed by test).
- Ctrl-C during a project apply runs the rollback on
  `context.WithoutCancel` (`mutationRollback.restore`),
  covered by `TestProjectMutationRollbackOutlivesCanceledRequest`.
- The project guard is always taken before the catalog lock. Global Apply
  takes the catalog lock and then the state flock, and never the project guard.
  There is no cycle.
- Re-running an identical install or update converges with no approval.

## Local projection and surfaces

### Filesystem change batch

`ApplyFilesystemChanges` (`localprojection/localprojection.go:441-625`) is the
staging, publish, and rollback machine. The Agents executor, the Claude project
executor, Claude global skills (`surface/claude/surface.go:485-531`), and
`ReplaceTrees` use it.

Persisted: the filesystem only. For target T, `StagePaths(T)` derives the
stage `S = dir(T)/.packy-stage-<sha256(base(T))[:12]>` and the backup
`B = S + ".backup"` from the target name alone
(`localprojection/localprojection.go:600-604`), so every action and executor
that writes T uses the same S and B.

| State | T | S | B |
|---|---|---|---|
| P0 Pristine | old or absent | absent | absent |
| P1 Staged | old or absent | new | absent |
| P2 Backed up | absent | new | old |
| P3 Published | new | absent | old or absent |
| P4 Clean success | new | absent | absent |
| P5 Rolled back | old or absent | absent | absent |
| X1 Orphan stage (invalid) | any | present | any |
| X2 Orphan backup (invalid) | new or absent | any | old |

```mermaid
stateDiagram-v2
	[*] --> Pristine
	Pristine --> Staged: stage and verify payload
	Staged --> BackedUp: rename T to B
	Staged --> Published: rename S to T, no old target
	BackedUp --> Published: rename S to T
	Published --> CleanSuccess: batch succeeded, remove S and B
	Staged --> RolledBack: later item failed
	Published --> BackedUp: later item failed, rollback renames T to S
	BackedUp --> RolledBack: rollback renames B to T
	Staged --> OrphanStage: SIGKILL, power loss
	Published --> OrphanBackup: SIGKILL, power loss before cleanup
	RolledBack --> OrphanBackup: rollback error
	OrphanStage --> Pristine: next batch for T removes S
	OrphanBackup --> Pristine: next batch for T removes B
	BackedUp --> Pristine: next batch for T restores B
```

| From | Trigger | Guard | To | Code |
|---|---|---|---|---|
| start | validate each change | unique id and target, one payload kind | validating | `localprojection/localprojection.go:459-474` |
| validating | remove S, Lstat T | sets `hadTarget` | P0 | `localprojection/localprojection.go:494-503` |
| validating | remove S, B present | - | B removed if T exists, else renamed to T and the item marked restored, then P0 | `recoverInterruptedBatch` |
| P1 | precondition re-check on a restored item | fingerprint differs | roll back, fail with "restored the copy ... preview the change again", target in `RestoredFromInterruptedBatch` | `ApplyFilesystemChanges` |
| P0 | stage symlink, file, or tree | payload fingerprint equals the sealed one | P1 | `localprojection/localprojection.go:504-541` |
| P1 | staging error | - | fail, all S removed, no target touched | `localprojection/localprojection.go:446-458` |
| P1 | precondition re-check | observed fingerprint differs from expected | roll back earlier items, fail | `localprojection/localprojection.go:546-557` |
| P1 | rename T to B | `hadTarget` | P2 | `localprojection/localprojection.go:562-569` |
| P1 or P2 | rename S to T | - | P3 | `localprojection/localprojection.go:574-588` |
| all P3 | loop ends | - | P4, deferred removal of S and B | `localprojection/localprojection.go:446-452`, `:590` |
| fail | roll back items in reverse: rename T to S, then B to T | - | P2 for a moment, then P5, every item is tried and errors are joined | `rollbackFilesystemChanges`, `moveAside` |
| any | a settle change for T | - | `recoverInterruptedBatch` only, nothing else changes | `ApplyFilesystemChanges`, `Settle` |
| fail | deferred cleanup | not succeeded | S removed, B kept | `localprojection/localprojection.go:446-452` |
| any | SIGKILL, power loss | - | X1 or X2 | no deferred function runs |

Invariants:

- When the batch returns an error and the rollback succeeds, every target holds
  its old content. The model in `.agents/skills/verify-projection-batches`
  checks this, but it excludes crashes, rollback errors, and concurrency.
- After success, no S or B remains.
- No S or B persists in a host discovery root after the process exits, except
  after SIGKILL or power loss (X1, X2). Skill discovery skips the stage and
  backup residue of desired targets, so that residue does not block the next
  batch. LP-7 covers residue beside targets that are no longer desired.
- B is absent before T is renamed to B. `recoverInterruptedBatch` removes a
  leftover B, or restores it to an absent T, during validation.

X1 and X2 heal on the next batch for T. A rollback renames T to its stage
path before it restores B, so a crash during rollback leaves P2 (T absent, B
intact), which the next batch restores, rather than a partial T beside B
(LP-11). Project recovery sends a settle change for every journaled target to
reach the same state before it classifies the targets. Staged files and trees
are synced before publication, and every rename and removal syncs its parent
directory. LP-6, LP-7, and LP-8 remain.

### Host-effect locks

Persisted: none. `filelock.Hold` flocks the `claude-host-effect` or
`agents-host-effect` directory under the state root
(`surface/claude/surface.go:1032`, `surface/agents/surface.go:378`), and the kernel
releases the lock when the holder dies. The state root is the directory of the
state file (`cli/pack.go:1173-1175`). An old `claude-host-effect.lock` file is
ignored and left in place.

| From | Trigger | Guard | To | Code |
|---|---|---|---|---|
| Unlocked | `ApplyProjections` | - | Locked | `filelock.Hold` |
| Locked | another `ApplyProjections` | - | waits until release or context end | `filelock.Acquire` |
| Locked | `ApplyProjections` returns, or the holder dies | - | Unlocked | `filelock.Hold` |

### Claude global ApplyProjections

Persisted: global Claude skills, agent files, and `CLAUDE.md`.

| Phase | Action | On failure | Code |
|---|---|---|---|
| 0 | take the host-effect lock, for every batch, so global restores are serialized too | - | `surface/claude/surface.go:454-458` |
| 1 | project actions and rollback restores go to the executor, under the caller's project flock | filesystem batch rollback | `surface/claude/surface.go:459-472` |
| 2 | validate actions | nothing written | `surface/claude/surface.go:473-475` |
| 3 | observe ownership fresh | nothing written | `surface/claude/surface.go:476-482` |
| 4 | preflight ownership and shared-document revision | nothing written | `surface/claude/surface.go:483-485` |
| 5 | one filesystem batch for skill links and trees | batch rollback | `surface/claude/surface.go:486-532` |
| 6 | write agent files and `CLAUDE.md` one at a time with `atomicWrite` | global Apply rollback restores phases 5 and 6 | `surface/claude/surface.go:533-548` |

One `ApplyProjections` call should be all or nothing. The Agents adapter uses
one batch (`surface/agents/surface.go:340-360`) and keeps this invariant. Claude global
does not between phases 5 and 6, so the global Apply rollback restores both.

LP-5 is latent. For agent, instruction, and skill-link records, the Claude
ownership translation sets `Fingerprint` to the current on-disk value, not the
recorded one (`surface/claude/capabilitypack_ownership.go:105-125`). The adapter
drift guards cannot fire for those kinds. Plan-time ownership, preflight
re-inspection, and the whole-document `Command` fingerprint still protect
them. The gap is the time between preflight and the write.

### Checked and safe

- Concurrent global Applies, from two processes or from the TUI and the CLI,
  are serialized by the catalog-root flock. The deterministic stage names are
  never raced. The host-effect locks also serialize Applies from different
  snapshots.
- Concurrent project installs in one root are serialized by the project flock,
  which the kernel releases when a process dies.
- A crash during staging leaves an orphan stage. The retry removes it and
  converges (real binary).
- Ctrl-C, SIGTERM, or SIGHUP at any point runs the batch rollback and the
  project rollback.
- Time-of-check races between plan and apply are caught by preflight, the
  per-item precondition, and the Claude `Command` fingerprint.
- Desired and observed fingerprints for one projection use the same contract
  at every inspect site. `ObserveSkillTarget` picks the contract by the current
  representation (`localprojection/localprojection.go:340-352`).
- Shared `AGENTS.md` and `CLAUDE.md` contributions are guarded by a
  whole-document fingerprint (`surface/claude/surface.go:666-668` for Claude global,
  the batch precondition for projects). `Executor.Apply` keeps only the last
  action for a repeated target (`localprojection/localprojection.go:107-111`),
  and every such action carries the same composed document.
- `skillaccess.Prepare` stages into a unique `.preparing-*` directory under a
  flock, verifies it, and renames it into place
  (`skillaccess/skillaccess.go:289-340`). A crash leaves only an orphan stage
  outside every discovery root.

## Catalog store

The catalog store keeps registrations, selections, and retained snapshots
under `$HOME/.local/share/packy/catalog/v2/`:

```text
catalog/v2/                              flock target for every mutation
	<owner>/<repo>/registration.json     absent for the official catalog
	<owner>/<repo>/selected.json         {schema_version: 2, repository, snapshot_id}
	<owner>/<repo>/snapshots/<commit>/   retained, checked on every read
	<owner>/<repo>/integrity/<commit>.json  integrity record (ADR 0052)
	<owner>/<repo>/snapshots/.staging-*  transient extraction directory
	<owner>/<repo>/snapshots/.discarded-*  transient swap directory
	<owner>/<repo>/snapshots/<commit>.registration.json  trust record
```

Every JSON document is written with a temp file, fsync, and rename
(`catalog/store/store.go:894-922`). Every mutation holds the `catalog/v2` flock
(`catalog/store/store.go:421-430`). Readers take no store lock, so `Selected`
and `Resolve` can race a byte replacement in `restoreSnapshot` (CAT-9).
Under the lock, the store removes `snapshots/` and `integrity/` residue, but
not temp files in the catalog directory (CAT-8).

### Catalog registration

Persisted: R (`registration.json` present and valid), S (`selected.json`
present and valid), and V (the selected snapshot validates).

| State | R | S | V | Reachable by |
|---|---|---|---|---|
| U0 Unregistered, clean | no | no | - | initial, failed fresh `add` |
| U1 Unregistered, retained | no | no | snapshots kept | `catalog remove` |
| U2 Orphan selection | no | yes | any | crash between the S and R writes in `Register` |
| N Registered, unselected | yes | no | - | crash or failure between the two removes in `Unregister` |
| A Registered | yes | yes | yes | `add`, `refresh` |
| D Dangling (invalid) | yes | yes | no | external delete, or a crash between the two renames in `restoreSnapshot` |

The official catalog always has R (`catalog/store/store.go:433-434`).
`Register` writes S before R, and `Unregister` removes S before R. Every Pack
command in N names `catalog refresh` and `remove`.

```mermaid
stateDiagram-v2
	[*] --> Unregistered
	Unregistered --> Registered: catalog add
	Registered --> Registered: catalog refresh
	Registered --> UnregisteredRetained: catalog remove, not in use
	UnregisteredRetained --> Registered: catalog add
	Registered --> Dangling: snapshot directory lost
	Dangling --> Registered: catalog refresh or restore
	Unregistered --> OrphanSelection: crash between S and R
	OrphanSelection --> Registered: catalog add
	Registered --> RegisteredUnselected: remove fails after S
	RegisteredUnselected --> Registered: catalog refresh
```

Invariants:

- R implies S, except in N.
- A registered non-official catalog implies a selected official catalog
  (`catalog/store/store.go:193-199`).
- Pack IDs are unique across the selected snapshots of registered catalogs
  (`catalog/store/store.go:564-600`, re-checked on read at
  `capabilitypack/catalog.go:597-600`).
- Every Pack command needs every registered catalog in state A
  (`cli/root.go:524-545`). One D catalog blocks all Pack commands, as ADR 0046
  requires.
- A catalog named by an installed receipt, a personal project activation, or
  the current project lock is not removed
  (`catalogregistration/catalogregistration.go:113-161`).
  Violated by CAT-1.
- The trust policy of a registration changes only by remove and add. A
  non-official snapshot serves only the registration in its trust record. A
  missing record reads as unverified (CAT-7).

| From | Trigger | Guard | To | Code |
|---|---|---|---|---|
| U0, U1, U2 | `catalog add` | not official, R absent, latest release valid under the trust policy, Pack IDs free | A | `catalog/store/store.go:175-222` |
| U0 | `catalog add` fails | - | U0, directory removed | `catalog/store/store.go:209-212` |
| U1, U2 | `catalog add` fails | - | U1, selection removed | `catalog/store/store.go:213-217` |
| A, D | `catalog add` | R present | unchanged, "already registered" | `catalog/store/store.go:188-189` |
| A, D | `catalog remove` | not official, `inUse` passes | U1 | `catalog/store/store.go:248-271` |
| A, D | `catalog remove` | `inUse` refuses | unchanged | `catalog/store/store.go:260-262` |
| A | `catalog remove`, then removing R fails | - | N, command exits non-zero and the catalog is still registered | `Unregister` |
| A, D | `catalog refresh` | latest valid, Pack IDs free | A | `catalog/store/store.go:109-131` |
| D | `catalog refresh` or `catalog restore <commit>` | release valid | A | `catalog/store/store.go:228-243`, `:522-538` |
| official, unselected | `packy init`, `catalog refresh`, first `catalog add` | official release valid | official, selected | `cli/root.go:initializeCatalog`, `catalog/store/store.go:193-196` |
| official, selected | `packy init` | selection passes its integrity check | unchanged, no network | `cli/root.go:initializeCatalog` |

In `SelectedID`, only an absent `selected.json` means no selection, so
`catalog list` fails for a D catalog with a restore hint.

### Retained snapshot

States per commit: Absent, Staging, Retained-valid, Retained-tampered,
Swapping, and Leaked (invalid). Packy never deletes a retained snapshot
(ADR 0046).

| From | Trigger | Guard | To | Code |
|---|---|---|---|---|
| Absent | retain | release valid | Staging | `catalog/store/store.go:501-512` |
| Staging | validated, destination absent | - | Retained-valid | `catalog/store/store.go:535-538` |
| Staging | validated, destination valid | - | Retained-valid, stage removed | `catalog/store/store.go:523-525` |
| Staging | validated, destination invalid | - | Swapping, then Retained-valid | `catalog/store/store.go:526-531`, `:550-560` |
| Staging | error or Ctrl-C | - | Absent | `catalog/store/store.go:509` |
| Staging or Swapping | SIGKILL, power loss | - | Leaked, and the destination is absent if Swapping | `catalog/store/store.go:509`, `:555` |
| Leaked | any store mutation takes the lock | - | residue removed | `removeResidue` |
| Retained-tampered | refresh or restore of that commit | release valid | Swapping, then Retained-valid | `catalog/store/store.go:526-531` |
| Retained-valid | retain, catalog SHA-256 differs from the release just verified | - | Swapping, then Retained-valid | `place` |
| Retained-valid | bytes kept, swapped, or created, non-official catalog | record write succeeds | Retained-valid with the current registration as its trust record; a failure keeps the earlier record | `retain` |
| Retained-valid, no record or another registration's | `Selected`, `Resolve`, `Providing` | - | refused, names `packy catalog restore` | `validateRetained` |
| Retained-valid | failed `Register` that created it | - | Absent, record removed | `Register` |

`AcquireLatest` moves the selection pointer only after retain succeeds
(`catalog/store/store.go:123-128`). `Restore` never moves it.

### Trust policy

`TrustPolicy` is a sum type with two variants
(`catalog/store/registration.go:37-56`): `Attested{Workflow}` and
`AccessControlled`. Decoding rejects an attested policy with no workflow and an
access-controlled policy with one (`catalog/store/registration.go:123-140`).

Each acquisition checks the policy (`catalog/store/github_source.go:87-183`).
Attested releases must pass the attestation verifier. Access-controlled
repositories must report `private: true` (`catalog/store/github_source.go:196-214`).
Both check the publisher, tag, assets, digests, and index, and the token never
leaves `https://api.github.com`. Reads (`Selected`, `Resolve`, `Providing`)
do not re-check the policy. They compare the snapshot's trust record with the
current registration.

### Store and observation locks

The store lock (`filelock.Guard`) polls `flock(LOCK_NB)` every 5 ms and dies
with the process, so no stale state exists (`platform/filelock/filelock.go:19-47`).
Mutations take the store lock on
`catalog/v2`. Pack lifecycle commands take the observation locks on each
snapshot root (`capabilitypack/catalog.go:661-692`). Neither takes the other
domain's lock. CAT-1 follows from this.

`RefreshCatalogs` refreshes each catalog in its own locked transaction, and
re-reads the registration under the lock (`catalog/store/store.go:119-167`).

### Origin download cache

Persisted: `$XDG_CACHE_HOME/packy/catalog-origins-v1/<sha256(repo, commit)>/`
with `seal.json` and `checkout/`. Lookup, fetch, verified copy, and rename run
under a flock on the cache root (`tools/catalogorigin/cache.go:57-111`). An
entry whose seal or digest does not match fails closed until the user removes
it (`tools/catalogorigin/cache.go:91-96`). Prune removes stages and entries
older than 7 days or past the 8 most recent
(`tools/catalogorigin/cache.go:211-257`). A process that dies inside
`os.RemoveAll` during prune can leave a fresh-looking invalid entry (CAT-5).

### Checked and safe

- Concurrent `add`, `refresh`, `restore`, `remove`, and `init` hold the
  store flock through the release fetch, so a stale "latest" is never selected
  (`TestConcurrentAcquisitionFetchesLatestReleaseInsideStoreLock`).
- An interrupted download becomes visible only through an atomic rename after
  full validation.
- A failed `add` rolls back to U0 or U1. A crash between S and R leaves U2,
  and a re-run of `add` succeeds.
- `restore` skips the Pack-ID check and never selects, as ADR 0046 says. An
  unlocked reader can see two catalogs mid-refresh and fail with "Pack is in
  both catalogs". The error is transient and persists nothing.
- Redirects that carry the token must stay on `https://api.github.com`
  (`catalog/store/github_source.go:71-79`, `:248-305`).

## TUI

The TUI is a Bubble Tea model (`tui/model.go`, `tui/resource_list.go`) over a
backend (`cli/tui_backend.go`). Persisted: in memory. State reaches disk only
through `Backend.Apply`, `Initialize`, and `RefreshCatalogs`.

### Screen machine

There is no screen enum. Booleans and pointers on `Model` define the screen, and two different precedence
orders read them:

- Render (`View`): undersized, not loaded, applying, apply
  result, error, catalog operation running, catalog operation result,
  previewing, action menu, preview error, preview, selection, detail, and then
  the dashboard. The action menu comes before the preview.
- Key routing (`Update`): applying, apply-result reload, catalog operation
  running, undersized, selection, paging, apply result, catalog result,
  preview or preview error, filter, action menu, and then the dashboard. A
  preview load drops every key except `q` and Esc.

`previewLoad *previewLoad` identifies the in-flight preview request.
`requestPreview` clears preview and consent and stores the request.

```mermaid
stateDiagram-v2
	[*] --> Loading
	Loading --> Dashboard: loadResult
	Dashboard --> ActionMenu: Enter, several actions
	Dashboard --> Selection: Enter, install or activate
	Dashboard --> Previewing: Enter, single action
	ActionMenu --> Previewing: Enter
	Selection --> Previewing: apply changes
	Previewing --> Preview: previewResult
	Previewing --> PreviewError: previewResult error
	Preview --> Consent: Enter
	Consent --> Consent: approve phase i
	Consent --> Applying: approve last phase
	Applying --> ApplyResult: applyFinished
	ApplyResult --> Previewing: Enter, retry or follow-up
```

Invariants:

- One foreground screen at a time. No key reaches `choosingAction` during a
  load, so a loaded preview never shares the screen with the action menu.
- The rendered screen is the screen that receives keys. Holds for the same
  reason.
- `consentIndex` is in range for the current preview, and `approvedPhases` is
  a prefix of its required phases. Holds, because `requestPreview` clears
  consent and a result for an older request is dropped.
- At most one preview request is in flight, and a result belongs to the
  current request. Holds through the `previewLoad` pointer.
- Retry and regenerate target the Pack, surface, scope, operation, and
  selection that were previewed. Holds through the stored `PreviewRequest`.
- The post-apply reload is the load that finished after Apply. Violated,
  because `loadResult` carries no generation token (TUI-6).
- Apply cannot be interrupted, and quit waits for Apply and its reload. Holds
  (`tui/model.go:423-428`, `:490-501`, `:2153`).

| From | Trigger | Guard | To | Code |
|---|---|---|---|---|
| any | `loadResult` | - | Dashboard, and finishes an apply reload or a deferred quit | `tui/model.go:405-422` |
| Dashboard | Enter | project, more than one action or an orphan | ActionMenu | `tui/model.go:807-810` |
| Dashboard | Enter | project, only `install` | Selection | `tui/model.go:811-812` |
| Dashboard | Enter | project, one other action | Previewing | `tui/model.go:813-814` |
| Dashboard | Enter | global, active or checkable | ActionMenu | `tui/model.go:816-820` |
| Dashboard | Enter | global, inactive | Selection | `tui/model.go:821-823` |
| Dashboard | Esc | no sub-state | `project=false` | `tui/model.go:743-745` |
| ActionMenu | Enter | update, deactivate, check, uninstall, or project activate | Previewing | `tui/model.go:983-988` |
| Selection | Tab or Enter on the button | at least one root | Previewing | `tui/resource_list.go:193-201` |
| Previewing | any key except `q` and Esc | - | dropped | `Update` |
| Previewing | Esc | - | request canceled, the screen it came from, project scope kept | `Update` |
| any | `previewResult` | - | Preview or PreviewError if its `previewLoad` is current, else dropped | `Update` |
| Preview | Enter | can apply, operation is `check` | CheckResult | `tui/model.go:657-661` |
| Preview | Enter | can apply | Consent(0), default Approve unless destructive cleanup | `tui/model.go:663-666` |
| Preview | `r` | - | Previewing for the stored request | `Update` |
| Consent(i) | Enter on Approve | i+1 below the phase count | Consent(i+1) | `tui/model.go:637-643` |
| Consent(n-1) | Enter on Approve | - | Applying | `tui/model.go:644-646` |
| Consent | Esc or Cancel | project scope | Loading | `tui/model.go:618-636` |
| Applying | `applyFinished` | - | ApplyResult, reload with an uncancellable parent | `tui/model.go:462-470` |
| ApplyResult | Enter | Apply failed | Previewing for the stored request | `Update` |
| ApplyResult | Enter | follow-up operation | Previewing for the stored request with the follow-up operation | `Update` |
| CatalogOpRunning | `q` or Esc | - | quit, cancels the operation (TUI-7) | `tui/model.go:502-506` |

### Preview to Apply contract

The backend re-previews before every Apply and rejects a request whose plan ID
or digest changed (`cli/tui_backend.go:424-430` and the matching checks for
each operation). It requires the approved phase kinds to equal the required
kinds in order (`packactivation.Approve` for a global operation,
`validateTUIApprovals` for a project one). A
project Apply refuses a root that is not the current Git project
(`cli/tui_backend.go:664-683`). The check compares only kinds, so the TUI keeps
approvals tied to their preview: a result for another request is dropped, and
`requestPreview` clears consent (TUI-2).

### Checked and safe

- A double Enter at the final consent lands in the `applying` branch and is
  dropped.
- Quit, SIGINT, or Esc during Apply or its reload is deferred until the reload
  finishes.
- Apply survives request cancellation through `context.WithoutCancel`
  (`tui/model.go:2153`).
- Each apply or catalog operation gets its own channel, and its wait command
  re-arms on that channel (`tui/model.go:836-884`, `:2148-2181`). Events never
  cross operations.
- A preview made stale by a concurrent CLI change is rejected by the backend.
- The hard-coded `DestructiveCleanupApproved: true` for project deactivate and
  uninstall (`cli/tui_backend.go:610`, `:628`) runs only after
  `validateTUIApprovals` passes.

## Known invalid states

Rows are ordered by impact. #992 chose an undo journal over adopting identical
output (ADR 0051). "Open, not filed" has no issue. ACT-8,
LP-6 to LP-8, and CAT-7 to CAT-9 are residual states found in fix PR reviews.

| ID | Finding | Impact | Evidence | Issue | Fix | Status |
|---|---|---|---|---|---|---|
| SIG-1 | SIGTERM and SIGHUP end Packy with no rollback or cleanup, because the context listens only for `os.Interrupt` (`cmd/packy/main.go:13`). | high | real binary | #991 | #1000 | fixed in #1000 |
| ACT-1 | A `converged` activation of Pack B takes ownership of Pack A's byte-identical files, or of a user's lookalike, with no approval, and deactivating B deletes them. | high | confirmed by test | #990 | #1002 | fixed in #1002 |
| PRJ-1 | A crash between the non-lock writes and the lock write of a first project install leaves projections, `packy.json`, and notices with no lock, and install and uninstall both refuse to proceed. | high | confirmed by test, real binary | #992 | — | fixed for #992 (ADR 0051) |
| PRJ-2 | A crash before the lock write of a second-Pack install, an update, or a partial uninstall leaves `packy.json` and the lock out of step, which blocks every Pack in the project. | high | confirmed by test (install), code reading (update, uninstall) | #992 | — | fixed for #992 (ADR 0051) |
| LP-1 | A killed Claude global Apply leaves `claude-host-effect.lock`, and every later Claude global Apply fails until the user deletes the file. After #1000 the lock is a directory flock; an old `claude-host-effect.lock` file is ignored and left in place. | high | real binary | #991 | #1000 | fixed in #1000 |
| TUI-1 | Keys pressed while a preview loads reopen the action menu over the arriving preview, so further Enter presses approve and apply a plan the user cannot see. | high | confirmed by test | #989 | #998 | fixed in #998 |
| TUI-2 | A second preview result replaces the preview during consent, which crashes the TUI or applies one Pack with approvals given on another Pack's screen. | high | confirmed by test | #989 | #998 | fixed in #998 |
| ACT-2 | A failure after the local projection writes and before the receipt save leaves files with no receipt, which status calls `inactive-clean` while deactivate is blocked. The #1002 rollback restores local files only; an external command that already succeeded, such as a tool install, is not undone. | medium | confirmed by test | #990 | #1002 | fixed in #1002 |
| LP-3 | Claude global Apply commits skills before it writes agent files and `CLAUDE.md`, and a failure in the second step leaves live skills with no receipt. | medium | real binary | #990 | #1002 | fixed in #1002 |
| LP-2 | A crash after a tree replacement and before cleanup leaves `.packy-stage-*.backup` in a skills directory, which blocks later installs and the documented drift repair with `host_discovery_conflict` and makes the next tree replacement fail. | medium | real binary, confirmed by test | #991 | #1000 | fixed in #1000 |
| PRJ-3 | A crash during the last-Pack uninstall leaves only `packy.lock.json`, which blocks install, uninstall, and status. | medium | confirmed by test | #992 | — | fixed for #992 (ADR 0051) |
| CAT-2 | Snapshots retained under one trust policy resolve under a different policy after `catalog remove` and `catalog add`. | medium | confirmed by test | #994 | #999 | fixed in #999 |
| TUI-3 | Esc during a preview load leaves project scope instead of canceling, and a later retry targets a global Pack. | medium | confirmed by test | #989 | #998 | fixed in #998 |
| TUI-4 | Retry and follow-up after Apply target the row index of the reloaded dashboard, which can be another Pack. | medium | confirmed by test (model), code reading (real backend) | #989 | #998 | fixed in #998 |
| CAT-1 | `catalog remove` can pass its in-use check while an activation or install from that catalog is still applying, which leaves a receipt naming an unregistered catalog. | medium | code reading | none | — | open, not filed |
| ACT-3 | Controlled-check evidence turns stale when any unrelated skill directory changes, so `status --require usable` fails. The projection revision now covers only the checked Pack's own projections. | medium | confirmed by test | #1012 | #1037 | fixed in #1037 |
| CAT-3 | `SelectedID` reports a selected but missing snapshot as no selection, so `catalog list` prints `none` and exits 0 while every Pack command fails. | low | real binary | #994 | #999 | fixed in #999 |
| CAT-4 | A killed snapshot acquisition leaves `.staging-*` or `.discarded-*` directories, which nothing removes. | low | confirmed by test (SIGTERM) | #994 | #999 | fixed in #999 |
| CAT-6 | `Unregister` removes the registration before the selection, so a failed second remove reports failure for a catalog that is already gone. | low | code reading | #994 | #999 | fixed in #999 |
| LP-4 | `rollbackFilesystemChanges` returns at the first error and leaves the rest of the batch and its backups in place. | low | code reading | #991 | #1000 | fixed in #1000 |
| PRJ-4 | Project files are written with no fsync, so power loss can leave a truncated `packy.lock.json` that wedges the project like PRJ-2. | low | code reading | #992 | — | fixed for #992 (ADR 0051) |
| PRJ-5 | CLI `uninstall` applies the personal deactivation before it previews or approves the project uninstall, and the TUI uses the opposite order. | low | confirmed by test | #993 | #997 | fixed in #997 |
| TUI-5 | Keys pressed during a preview load move the hidden cursor, so `r` regenerates the preview for another Pack or a reset selection. | low | confirmed by test | #989 | #998 | fixed in #998 |
| ACT-4 | `activate` and its JSON result report readiness without controlled-check evidence, so they disagree with `status`. | low | confirmed by test | none | — | open, not filed |
| ACT-5 | A personal project activation can record the old lock identity when `update --project` lands between its preview and its write, and status then reports `stale`. | low | code reading | none | — | open, not filed |
| ACT-6 | Offline project status reports `pending` for effects that a global activation covers, so `--require usable` fails. | low | code reading | none | — | open, not filed |
| ACT-7 | Two processes that hold disjoint catalog snapshot roots can both write projections, and the second receipt save fails after its files are on disk, which gives the ACT-2 state. After #1002 the failed save rolls back those files. | low | code reading | none | — | open, not filed |
| PRJ-6 | A personal project activation that races an uninstall can leave an orphaned activation, which status and install already handle. | low | code reading | none | — | open, not filed |
| CAT-5 | A process that dies during origin cache pruning can leave a fresh-looking invalid entry that fails every resolve until the user removes it. | low | code reading | none | — | open, not filed |
| TUI-6 | A `loadResult` from before Apply can arrive first and be shown as the post-apply reload. | low | code reading | none | — | open, not filed |
| TUI-7 | Esc during a catalog refresh or initialization quits Packy and cancels the operation, though the screen says Packy will return when it finishes. | low | code reading | none | — | open, not filed |
| LP-5 | Claude ownership records for agent, instruction, and skill-link projections carry the current on-disk fingerprint, so adapter drift guards cannot fire for them. Latent only. | low | code reading | none | — | open, not filed |
| ACT-8 | After SIGKILL or power loss between the local writes and the receipt save, the files have no receipt, and the next activation blocks as unmanaged and names the path to remove. The #1002 rollback does not cover it. | low | code reading, #1002 scope | none | — | open, not filed |
| LP-6 | Stage and backup residue left by a binary before #1000 uses the old ID-keyed names, which recovery does not recognize, so the user deletes it by hand as the release notes say. | low | code reading, #1000 release notes | none | — | open, not filed |
| LP-7 | Stage or backup residue beside a skill that is no longer desired still reports `host_discovery_conflict`, because discovery skips only the residue of desired targets. | low | code reading, #1000 spec review | none | — | open, not filed |
| CAT-7 | Third-party snapshots retained before #999 have no trust record and fail until `catalog refresh` or `catalog restore`, and a dangling selected one also fails `catalog list`. Expected under the no-compatibility policy. | low | code reading, #999 | none | — | open, not filed |
| LP-8 | A Claude global skill link change has no precondition, so it can replace a copy that batch recovery just restored, as before #1002. | low | code reading, #1000 tradeoff | none | — | open, not filed |
| LP-9 | With #1002 and #1000 combined, a refused batch whose recovery restored the only copy of a target was rolled back to the pre-Apply "missing" state, deleting that copy. Found by the combined test run before either PR merged. | high | confirmed by test (combined branches) | none | #1000 | fixed in #1000 |
| LP-10 | A Claude global rollback restore ran on the executor path without the host-effect lock, so it could recover another process's in-flight backup. Found in review before #1000 merged. | medium | code reading | none | #1000 | fixed in #1000 |
| LP-11 | A crash during a rollback `RemoveAll(target)` can leave a partial target beside the good `.packy-stage-*.backup`, and the next batch treats the partial target as current and removes the backup. Found in the #991 review. | medium | code reading | #992 | — | fixed for #992 |
| CAT-8 | `writeDocument` temp files `.selected.json-*` and `.registration.json-*` in the catalog directory are not removed after a crash. | low | code reading, #999 review | none | — | open, not filed |
| CAT-9 | `Selected` and `Resolve` read without the store lock and can race a byte replacement in `restoreSnapshot`. | low | code reading, #999 review | none | — | open, not filed |
