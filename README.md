# Packy

Packy is a lightweight installer and configurator for reviewed capability
Packs. It installs selected Pack resources for Agents and Claude
without becoming an agent runtime. Agents supplies shared global/project skills
and project-only `AGENTS.md` contributions. It does not choose a runtime client
or write Codex settings. Required Codex roles need an explicitly reviewed global
projection and `--client codex`; see [custom agents](docs/capability-packs.md#explicit-custom-agent-projections).
Claude retains global/project instructions, complete skills, and reviewed native
custom agents with explicit scope support. Direct MCP, hooks, and command
resources are rejected on both surfaces.

The public [`yersonargotev/packy-catalog`](https://github.com/yersonargotev/packy-catalog)
Catalog Project is the canonical authoring source for reviewed Packs. The
Packy engine downloads and verifies immutable releases from that project:
run `packy list` and `packy show <pack>` to inspect the locally selected
snapshot, or read the [Catalog Project guide](docs/catalog-project.md) for its
authoring and publication contract.

## Quickstart

Claude users need stable Claude Code **2.1.203 or newer**. Packy does not install
or upgrade Claude Code; see the [Claude Code guide](docs/claude-code.md).

Install Packy, prepare its package content, inspect the catalog, then preview
and activate one Pack:

```sh
brew install yersonargotev/tap/packy
packy init
packy list
packy show packy
packy activate packy --surface agents --resource skill:packy-cli --dry-run
packy activate packy --surface agents --resource skill:packy-cli
packy status packy --surface agents
```

This global Agents example selects only the `packy-cli` skill and its legal
notice. It requires no concrete `--client` and includes no project-only
instructions. Activation configures the skill; it does not prove that a runtime
client has loaded, authorized, or executed it.

Running `packy` without arguments opens the full-screen interactive interface
when both standard input and standard output are terminals. Redirected,
pipelined, and other non-interactive no-argument runs print the same root help
as `packy --help`, without terminal control sequences: common tasks as exact
commands, the project and global scopes, and the other commands. Explicit commands such as `packy
list`, `packy version`, and every `--help` or `--json` invocation always retain
their command behavior.

The interactive interface starts with workstation health and keeps global and
current-project Pack state visibly separate. Use the arrow keys or optional
`j`/`k` aliases to navigate, `Tab` and `Shift+Tab` to move between areas,
`Enter` to activate the focused control, `Esc` to go back, `?` for contextual
help, `r` to reload observed state, and `q` or `Ctrl+C` to quit. Mutations are
available only through focused controls and immutable previews; no global
single-key shortcut applies a change. During Apply, ordinary exit is deferred
until Packy finishes and reloads observed state.

To edit an active Pack, open its actions and choose **Configure resources**.
For a project, choose **Configure project resources**; **Activate for me** and
**Deactivate for me** control personal activation separately. Activations and
installations open the resource checklist directly. Use Space or Enter to toggle
skills and other resources, `/` to search, and PgUp/PgDn to change pages. Search
preserves selections outside the results; `a` selects all resources and `n`
clears them. Tab focuses the fixed **Apply changes** control to preview the
result. Green marks enabled resources, yellow marks pending changes, and a blue
row marks keyboard focus; labels and checkboxes preserve the same information
without color. Deselecting a required resource also deselects its
consumers; supporting files and legal notices follow their resources. Clearing
the selection deactivates the global Pack or uninstalls the project's selected
surface, after preview and consent.

The interface uses a one-column layout on narrow terminals and shows a minimum
size message when it cannot safely display review details. Text and structure
carry the meaning of every status and control, so color, icons, animation, and
mouse input are never required. The explicit command interface remains the
accessible alternative in terminals that cannot run the full-screen view.

Before replacing a `v0.1.x` installation, follow the warning-first
[one-time v0.2 reset](docs/reset-v0.2.md). Packy intentionally provides no
automatic migration or cleanup command.

If your installations use the retired `codex` or `opencode` surfaces, or the
release-coupled Installed Source model, follow the [clean Catalog adoption procedure](docs/catalog-adoption.md): use
the previous Packy to inventory, preview, deactivate, and uninstall its
receipts before replacing the binary, then initialize and explicitly reinstall
with the current Catalog Snapshot model.

## Project installation

From a Git worktree, preview and install a Pack into the project:

```sh
packy install <pack> --surface <surface> --dry-run
packy install <pack> --surface <surface>
```

Project installation writes reviewed project intent and one receipt per Pack
and surface. Where a Pack requires personal trust or external prerequisites,
personal activation remains separate from those shared files:

```sh
packy activate <pack> --surface <surface> --project --dry-run
packy activate <pack> --surface <surface> --project
```

See the [project Pack lifecycle](docs/project-pack-lifecycle.md) for update,
status, activation, deactivation, and removal. [Packy state machines](docs/state-machines.md)
maps the lifecycle states, their invariants, and known invalid states.

## Resource selection

Omitting `--resource` selects the complete Pack. Repeat `--resource` to select
specific resource roots plus their intra-Pack dependencies:

```sh
packy activate <pack> --surface agents \
  --resource <kind>:<id> --dry-run
packy activate <pack> --surface agents \
  --resource <kind>:<id>
```

To change the selection of an installed project surface, run
`packy update <pack> --surface <surface> --project` with the complete new set
of `--resource` roots, or with `--all-resources`.

## Commands

```text
packy init
packy catalog add <owner/repo> [--trust attested|access-controlled] [--workflow <path>]
packy catalog list
packy catalog refresh [<owner/repo>]
packy catalog restore <owner/repo> <snapshot>
packy catalog remove <owner/repo>
packy doctor
packy audit
packy list
packy show <pack>
packy export <pack> --surface agents --output <new-or-empty-directory>
packy verify
packy activate <pack> --surface <surface>
packy install <pack> --surface <surface>
packy update <pack> --surface <surface>
packy status [<pack>] [--surface <surface>]
packy deactivate <pack> --surface <surface>
packy uninstall <pack> [--surface <surface>]
```

Inspection and `--dry-run` do not mutate Pack state or CLI surfaces. Lifecycle
commands operate on one Pack and receipt at a time. Their previews, results,
`packy status <pack>`, global or `--project`, and `packy status --project`
print a short Lifecycle summary; add `--verbose` for the complete evidence or
`--json` for the versioned report.
Without `--surface`, `packy status <pack>` prints one overview row for each
surface and scope where the Pack is active, or says it is not installed or
active on any surface. `packy search <query>...` searches every surface unless
`--surface` filters it.
`packy catalog add`
registers another GitHub catalog next to the official one and selects its first
snapshot. A private repository needs a GitHub token. It registers as `attested`
when its releases carry GitHub artifact attestations, and as
`--trust access-controlled` otherwise; see
[private catalogs](docs/private-catalogs.md). When the official
catalog has no selected snapshot yet, it selects the official catalog first and
fails if it cannot, so every new catalog is checked against the official Pack
IDs. `packy catalog refresh` explicitly downloads and selects the newest
compatible immutable snapshot of every registered catalog, or of one; ordinary
inspection and lifecycle commands stay offline.
`packy catalog restore <owner/repo> <snapshot>` downloads one exact snapshot
again and restores its retained files when they changed on disk or are missing.
It keeps the selection. A command that needs a changed retained snapshot, such
as one that `--snapshot`, a receipt, or a project lock names, fails and names
this command.
`packy catalog remove` refuses while a workstation receipt in
`~/.packy/packs.json`, an active personal project activation, or the lock of
the Git project it runs in names the catalog, and keeps its retained snapshots.
Locks of other projects are not tracked. Such a project fails later with an
error that names the catalog and `packy catalog add`. Update targets the
selected snapshot's Pack version in the catalog that the receipt names;
arbitrary versions and downgrades are unsupported.

From a Git worktree, `packy verify` is the portable CI gate for the committed
project Pack contract. It checks `packy.json`, `packy.lock.json`, required
notices, and every locked projection without reading personal activation,
runtime evidence, credentials, or executable availability. Use `--json` for
the versioned `project-verification` report; exit status is zero only when the
complete shared installation is intact.

`packy audit` is the read-only trust report for humans, support, and
automation. It combines workstation health, active global Pack health, and
portable verification of the current project's Pack contract in one redacted,
deterministically ordered result. A missing Git project or an ordinary project
without a Pack contract is informational; a project whose install, update, or
uninstall was interrupted is a `project_apply_interrupted` failure.
Warnings—including unobservable runtime readiness—remain successful; confirmed
inspection or project-integrity failures return a non-zero status. Use
`packy audit --json` for the versioned shareable report.

## State and safety

Packy keeps workstation state in two directories. `~/.packy` holds the
installed Pack receipts in `packs.json`, controlled-check evidence, and their
locks. `~/.local/share/packy` holds catalog data: catalog registrations and
retained Catalog Snapshots under `catalog/`, and the skill trees that
`packy get skill` prepares under `skill-access/`. A successful global
activation or project installation records an installed Pack receipt with the
Pack identity and version, surface, selected resource closure, projected paths,
content digests, and project projection file modes.

Before mutation, Packy checks receipt-owned paths for drift and checks proposed
paths for collisions. Ordinary update, deactivation, and removal stop without
writing when owned content changed. An explicit force option can affect only
paths already owned by the targeted receipt. Distinct Pack resources never
share ownership of one projected path.

Packy preserves unrelated files, credentials, Engram memory, and host-owned
configuration. Tests and manual verification must sandbox `HOME` and
`XDG_CONFIG_HOME`.

Use [local plugin export](docs/plugin-export.md) to generate a standalone
Agent Plugins or Claude plugin package from one reviewed Pack or selected skills. Export stays separate
from installation and requires explicit per-format reviewed compatibility.

## Pack authoring

Use [On-demand Skill Access](docs/on-demand-skills.md) to obtain a reviewed skill
with `packy get skill <pack>:<skill> --surface agents` (or `claude`) without
installation or workflow execution.

Add and update Packs in the public [Catalog Project](docs/catalog-project.md).
It canonically owns all seven current manifests and reviewed resources while
independent upstream products keep their repositories. Whole-catalog
validation checks typed vocabulary, deterministic closures, safe paths,
exact-copy provenance, notices, runtime fitness, and independent Pack version
changes without executing catalog content. Full lifecycle details are in
[Capability Packs](docs/capability-packs.md).

## Verification

Run focused tests for touched behavior while iterating. Validate a Catalog
Project checkout with:

```sh
packy catalog validate --project <catalog-project-root>
```

Build validated candidate assets with the executing release identity:

```sh
packy catalog build --project <catalog-project-root> \
  --source-repository <owner/repository> --source-commit <full-commit> \
  --out-dir <new-output-directory>
```

See [Catalog Snapshots](docs/catalog-project.md#catalog-snapshots) for local
source-label semantics, JSON output, and publication provenance.

Run the sandboxed general repository check with:

```sh
./scripts/validate-packy.sh
```

Run the focused dead-code and ineffectual-assignment check directly with:

```sh
./scripts/validate-static-analysis.sh
```

The general repository check includes this focused static analysis.

For real CLI and TUI journeys with isolated state and retained evidence, use
the project-local [verify-packy skill](.agents/skills/verify-packy/SKILL.md).
Its feature map records the routes and prerequisites to exercise.

`./scripts/validate-changed.sh [base]` selects focused Go packages when safe
and falls back to the general validation path for cross-cutting changes.

Maintainer publication uses the [immutable release flow](docs/release.md).
