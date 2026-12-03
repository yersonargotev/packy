# Project Pack lifecycle

Project installation and personal runtime activation are separate. Installation
writes reviewed project files; activation records only the current user's
consent and applicable external prerequisites. Cloning a project never grants
trust, authenticates an account, runs a hook, or mutates personal configuration.

## Install

From a Git worktree, preview and install one Pack for one surface:

```sh
packy install matty --surface agents --dry-run
packy install matty --surface agents
```

The project root receives:

- `packy.json`, the human-authored direct Pack and resource intent;
- `packy.lock.json`, one generated installed Pack receipt per Pack and surface;
- `PACKY-NOTICES.md`, reviewed notices required by installed resources; and
- the selected host-native projections.

For Agents, skills are complete trees under `.agents/skills` and instruction
contributions are merged into project `AGENTS.md`. There is no global Agents
instruction destination. Required Codex custom roles currently support only
global scope; every project client selection and any project closure requiring
a Codex role fails before mutation.
Ordinary Agents project installation does not write Codex settings or register a
runtime.

For Claude, complete skills use `.claude/skills`, instructions contribute to
project `CLAUDE.md`, and native custom-agent documents use `.claude/agents`.
Each required agent must declare client `claude` and include `project` in its
reviewed scopes; unsupported required scopes fail before mutation. Agent and
skill support/legal content remains in the selected closure. Direct MCP,
hooks, commands, and their runtime setup projections are rejected.

Packy never stages or commits these files. Review and commit them with the
project change.

The preview names the catalog that provides the Pack and its trust policy,
such as `Catalog: yersonargotev/packy-catalog (attested)`. A Pack from an
[`access-controlled` catalog](private-catalogs.md#know-what-access-controlled-trusts)
also prints that this is a weaker trust level.

Omitting `--resource` installs the complete Pack. Repeat `--resource` to select
roots plus their intra-Pack dependencies. Install another Pack with another
command; it receives an independent manifest entry and receipt.

## Activate personal prerequisites

When an installed Pack requires personal trust or external prerequisites,
preview and activate that personal state separately:

```sh
packy activate matty --surface agents --project --dry-run
packy activate matty --surface agents --project
```

Installation without a terminal establishes no personal trust unless the
invocation passes `--yes`, which also accepts the personal activation that
`install` offers. Global and project activations remain explicit and
independently inspectable.

## Update and status

Update one project Pack to the version in the selected Catalog Snapshot:

```sh
packy update matty --surface agents --project --dry-run
packy update matty --surface agents --project
```

Each installed surface keeps its own exact Pack version. Updating one surface
leaves every other surface unchanged and still eligible for its own previewed
update.

Without selection flags, an update keeps the surface's resource selection. To
change it, list the complete new set of roots, or select the whole Pack:

```sh
packy update matty --surface agents --project --resource skill:grilling --resource skill:code-review
packy update matty --surface agents --project --resource skill:code-review
packy update matty --surface agents --project --all-resources
```

`--resource` replaces the selection with exactly the listed roots and their
intra-Pack dependencies. Omit a root to retire it, and list it beside the
current roots to add it. `--all-resources` selects the whole Pack, including
resources that later versions add. The two flags are mutually exclusive and
both require `--project`. To remove every resource, uninstall the surface.

A reselection also moves the surface to the selected Catalog Snapshot's
version. One preview shows the added and retired projections, notice changes,
and any version change, and the same `--dry-run`, `--yes`, `--json`, and
`--force` rules apply. Repeating the current selection at the current version
is a verified no-op. When the new closure requires personal project
activation, the update offers it as `install` does.

`packy install` does not change an installed surface's selection. When the
project contract is intact and the requested selection differs, install
reports one `installed_selection_differs` blocker whose remediation names the
`packy update ... --project` command that selects the union of the installed
and requested resources, so following it never retires an installed resource;
JSON carries it as `remediation_command`. When the installed selection already
includes every requested resource, the remediation says no change is needed
and names no command. A matching selection is a
verified no-op. `owned_drift` is reserved for a lock, notice, or projection
whose content differs from its receipt.

Inspect shared installation and personal activation independently:

```sh
packy status --project
packy status matty --surface agents --project --json
```

For each Pack and surface, the text is a Lifecycle summary: the status header, a
`Projection:` line for each projection that is not verified, and a
`Readiness condition:` line for each condition whose value is `false`. Add
`--verbose` for every runtime effect and Readiness condition.

In a Git project without a Pack contract, `packy status --project` prints the
same `project_contract_absent` finding and remediation as `packy verify` and
exits 0; its `--json` report lists no Packs.

For runtime behavior Packy cannot observe, preview and record a personal check
against the exact installed project closure:

```sh
packy check <pack> --surface claude --project --dry-run
packy check <pack> --surface claude --project --result positive
```

The result remains beneath Packy Home and is never written to `packy.json` or
`packy.lock.json`; another workstation or clone therefore starts unknown.
Without an Installed Pack receipt for the Pack and surface in the current
project, `check --project` fails with `not_installed` before the preview and
names `packy install PACK --surface HOST`.

Every update preflights all receipt-owned projections. Drift or a target
collision stops the operation before any write. `--force` remains limited to
paths in the targeted receipt.

When a projection, `packy.json`, or the bytes of `packy.lock.json` drift from
the receipt, `packy verify`, `packy audit`, `packy status --project`, and a
blocked `packy install` or `packy uninstall` name the one repair command:

```sh
packy update matty --surface agents --project --force --yes
```

## Interrupted Apply

A project `install`, `update`, or `uninstall` writes an undo journal beneath
Packy Home before it changes the project, and removes it after
`packy.lock.json` is published or removed and verified. When SIGKILL or power
loss stops the Apply in between, the project is `interrupted`:

```sh
packy status --project
```

reports `Installation: interrupted`, the code `project_apply_interrupted`,
and the remediation "run a project install, update, or uninstall to restore
it", and changes nothing. `packy audit` reports the same code and
remediation as a failure of the current project. The next `packy install`,
`packy update ... --project`, or `packy uninstall` in the project, or the
same action in the TUI, restores the project to its state
before the interrupted Apply, prints one line such as
`Restored an interrupted install of matty in project`, and then continues. If
the lock had already been published, it only removes the journal. A
`--dry-run` reports the interruption and changes nothing.

When a file the journal covers was edited after the crash, recovery changes no
file beyond Packy's own staging residue and fails with `project_recovery_conflict`, the changed paths, and the
journal path. Return each path to its content before or after the interrupted
Apply, then re-run the command. There is no `--force` override.

## Deactivate and uninstall

Personal deactivation clears the selected personal activation state without
removing the shared project installation:

```sh
packy deactivate matty --surface agents --project --dry-run
packy deactivate matty --surface agents --project
```

Uninstall changes shared project intent:

```sh
packy uninstall matty --surface agents --dry-run
packy uninstall matty --surface agents
```

When the Pack is personally active, uninstall previews the personal
deactivation with the project removal and asks for both approvals before it
changes anything. It removes the project installation first, then the personal
activation.

Omitting `--surface` removes the complete Pack declaration. Removing one Pack
does not alter another Pack's files or receipt. Changed or unrelated files are
preserved. Uninstalling a Pack or surface the project does not declare changes
nothing and exits 0, so a repeated uninstall prints
`matty is not installed on agents in the project; no changes`.

A drifted projection blocks uninstall. Repair it first, or pass `--force` to
remove a drifted skill, agent, or file whose whole target the receipt owns, and
to drop the receipt of a target that is already missing:

```sh
packy uninstall matty --surface agents --force --dry-run
packy uninstall matty --surface agents --force
```

The preview lists each such path as `Remove drifted projection` (or `Forget
missing projection`) and in the JSON `forced_removals`. Apply deletes only the
exact bytes the preview observed. `--force` still refuses a drifted
contribution inside a shared file such as `AGENTS.md`, a link or other unsafe
path, and drifted notices or contract files; repair those first.

## Automation

Lifecycle Apply asks for consent at an interactive terminal. In automation,
pass `--yes` (or `-y`) to approve every phase of the fresh plan without a
prompt. Packy still prints the preview. Without a terminal and without
`--yes`, Apply fails before any change. `--dry-run` wins over `--yes`: it
previews and applies nothing. JSON output, piped input, and environment
variables are not consent:

```sh
packy install matty --surface agents --dry-run
packy install matty --surface agents --yes
packy activate matty --surface agents --project --yes
```

`packy check --result` takes no `--yes`. A person records controlled runtime
evidence interactively on the workstation; automation can only read it with
`packy status <pack> --surface <surface> --project --require usable`.

The preview and the Apply result print a Lifecycle summary: the decision, the
exact actions, the blockers, and what you approve. A list of more than five
projections or retirements prints as counts, such as `Remove projections: 29
skills from .agents/skills (--verbose for the list)`. A verified Apply ends with
one result line, such as `Installed matty 1.2.0 on agents in project: 12
projections verified` or `Uninstalled matty 1.2.0 in project: 12 projections
removed`, and an operation that changes nothing prints one line.
Add `--verbose` for the complete evidence, including definitions, readiness
conditions, and graphs. `--verbose` is rejected with `--json`, which already
carries that evidence.

Project JSON reports use the checked-in `schemas/project/` suites; see
[structured output](structured-output.md) for the generation of each report. CI can
verify the committed contract without using personal state, PATH, runtime
evidence, or the selected catalog:

```sh
packy verify --json
```

For a shareable view that also includes workstation and active global Pack
health, run `packy audit` or `packy audit --json`. Audit treats a missing
project contract as informational and an interrupted project Apply as a
failure; otherwise, when a contract exists, its project section
uses the same portable verification boundary as `packy verify`.

Verification checks `packy.json`, `packy.lock.json`, required notices, and all
locked project projections, including their filesystem modes. It emits one
deterministic `project-verification` report and exits successfully only when
every installed Pack surface is intact. A failed report carries `error.code`
`project_contract_absent` or `verification_failed`. `packy status --project` remains the
richer workstation view when personal trust, prerequisites, and readiness matter.

Tests and manual checks that resolve project or workstation paths must sandbox
`HOME` and `XDG_CONFIG_HOME`.
