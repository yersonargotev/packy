---
status: accepted
---

# Organize Packy by use-case slices over one composition root

## Context

Packy's lifecycle behavior lives in one `capabilitypack` package behind a
single `Facade`. The CLI and the TUI each assemble that facade by hand (seven
call sites) and each rebuilds the same Preview, consent, Apply, and
verification sequence, so interface parity depends on discipline. Project Pack
contract files are read and written through scattered filesystem calls, the
Agents surface adapter writes the contract, and preview types double as the
`--json` schema. Hexagonal, vertical-slice, and screaming-architecture
styles were all considered.

## Decision

- Each glossary use case is one slice package that owns its Preview, consent,
  Apply, and verification and returns a domain plan: `packactivation`,
  `projectinstall`, `projectactivation`, `packstatus`, `controlledcheck`,
  and `catalogregistration`. Existing use-case packages such as
  `skillaccess`, `skilldiscovery`, `catalogauthor`, and `catalogpublish`
  already have this shape.
- One composition root, `internal/app`, builds the catalog, state, tools,
  clock, and surface adapters once from `Options`. Cobra commands and the TUI
  backend are thin adapters over the same `App`. `capabilitypack.Facade` is
  removed once its last caller migrates.
- The Project Pack contract has one owning module with a file adapter and an
  in-memory adapter. It owns Git worktree detection, the manifest, the lock,
  and derived notices. Surface adapters write only projections. The undo
  journal stays with the project installation slice.
- The CLI owns report rendering: `--json` documents and the Lifecycle summary
  are produced from domain plans by the CLI adapter.
- Packages are named after domain concepts (`pack`, `receipt`, `readiness`,
  `surface/agents`, `surface/claude`, `catalog/...`, `platform/...`), and
  `capabilitypack` disappears. "Receipt" names only the Installed Pack receipt.
- Production code takes time only from the injected clock.

## Considered Options

Classic hexagonal architecture with a port for every external effect was
rejected. Most existing seams have one production adapter, and Packy adds a
boundary only for a concrete separation benefit. A port is added only when a
second real adapter exists, such as the in-memory Project Pack contract.

## Consequences

- The restructure changes no output byte, schema, or persisted data. The
  structured-output and project-contract golden fixtures guard this.
- Use-case behavior is tested at the slice API without disk or wall clock.
  CLI tests cover adapter mapping and golden output only.
