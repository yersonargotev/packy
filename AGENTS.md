# Agent guidance

- Read the relevant accepted ADR under `docs/adr/` before changing architecture; keep architectural decisions there rather than duplicating them here.
- Keep Packy domain behavior in its owning package under `internal/`; `internal/cli` should adapt that behavior to commands and state.
- Sandbox `HOME` and `XDG_CONFIG_HOME` for tests or manual checks that resolve or write user paths.
- Give every real child process owned by test code an explicit environment from `internal/platform/testprocess`; keep a literal minimal or production environment only when that exact environment is the contract under test.
- Prefer focused tests for the touched package while iterating. Use
  `./scripts/validate-packy.sh` for cross-cutting changes and keep `go test ./...`
  green while the repository has no vendored upstream Go content.
- Keep tests deterministic. Take time from the injected clock (`Options.Clock`
  in `internal/app`, fixed by the CLI `TestMain` through `app.DefaultClock`),
  never from `time.Now()` or
  wall-clock seconds. Assert on exact fields, not on substrings that can also
  appear in hashes, temp paths, or timestamps.
- Before opening a PR, run every new or changed test with
  `go test -count=20 -run '<names>' ./<package>`. A single failure blocks the
  PR; fix its root cause instead of retrying. Independent verifiers repeat this
  check on the candidate HEAD.

## Engineering principles

- Do not preserve backward compatibility. Optimize for the current
  requirements and remove obsolete paths instead of adding compatibility
  layers, fallbacks, or migrations.
- Choose the simplest implementation that fully meets the current
  requirements. Avoid speculative abstractions, configuration, and
  indirection.
- Build in small, end-to-end increments. Keep the product working after each
  meaningful change.
- Give each component clear ownership of a cohesive concern. Introduce a new
  boundary or module only when it provides a concrete separation benefit.
- Before implementing common functionality, inspect the project's existing
  dependencies, documentation, and types. Use an existing capability when it
  fits; otherwise prefer an established, well-maintained library when it
  reduces total complexity or materially improves reliability.
- Design for every known requirement without planning a later replacement.
  When requirements are uncertain, prefer simple and reversible decisions.

## Agent skills

### Issue tracker

Issues are tracked in GitHub through the `gh` CLI; external pull requests are not a triage surface. See `docs/agents/issue-tracker.md`.

Development uses the existing poteto-mode playbooks. Read
`docs/agents/development.md` for repository verification, independent review,
and integration authority. The default endpoint is a PR for human merge.
Before completing development, use `.agents/skills/verify-packy/SKILL.md`.

### Triage labels

Canonical triage roles map to the repository's existing status vocabulary. See `docs/agents/triage-labels.md`.

### Domain docs

Packy uses a single-context domain layout. See `docs/agents/domain.md`.
