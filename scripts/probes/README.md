# Opt-in skill-template acceptance

These probes exercise real reviewed Catalog content and installed host binaries.
They are not part of ordinary Go tests or CI. They never publish a Catalog,
execute a skill helper, use user credentials, or modify user installation state.
The complete Catalog build resolves exact upstream sources over the network.

Build the implementation under review with its local source identity:

```sh
go build -ldflags "-X github.com/yersonargotev/packy/internal/platform/version.Value=v0.0.0-skill-template-probe -X github.com/yersonargotev/packy/internal/platform/version.SourceCommit=$(git rev-parse HEAD)" \
  -o /tmp/packy-skill-template-probe ./cmd/packy
python3 -B scripts/probes/skill-template-catalog.py \
  --catalog /path/to/reviewed/packy-catalog \
  --packy /tmp/packy-skill-template-probe \
  --out-dir /tmp/new-packy-skill-template-evidence
```

The supplied Catalog checkout must contain reviewed, compatible Agents/Claude
Matty and pstack definitions and its existing bounded `content-probes.py`
candidate runner. Retired surface declarations are rejected
by the executing engine; this probe does not convert an older catalog.
The output directory must be new. Add `--focus-pair` to build only the complete
Matty and pstack closures for a focused acceptance run; the default includes all
Packs from the supplied checkout. The probe preserves the checkout, copies its
complete Pack set, and authors one isolated pstack candidate adaptation at
the next major version:
name them `pstack-tdd` and `pstack-teach` on every surface without user aliases,
render the Agents help's three files,
and declare its direct TDD/teaching dependencies. This version is a local
candidate label, not a published Pack release or release request.

It builds the original and adapted Catalog Snapshots and, on both supported
surfaces in project and global scope, verifies original complete-Pack collisions, failure
of directory aliases, read-only availability transition, full adapted coexistence,
correct native frontmatter, pstack-local help routes, and preservation of Matty.
Successful workspaces remain under the owned output directory for inspection;
project installations additionally pass portable `verify`. Ordinary CLI tests
cover both installation orders, lifecycle update/removal, drift, stale plans,
explicit aliases, and adoption of generated naming by an already installed Pack.
The short-name matrix also covers both surfaces, both orders, all global/project
combinations, and identical/divergent trees within each surface's discovery roots.

To check the installed real hosts against those workspaces:

```sh
python3 -B scripts/probes/skill-template-hosts.py \
  --catalog-evidence /tmp/new-packy-skill-template-evidence/evidence.json \
  --agents-client codex
```

The concrete Codex client is selected explicitly with `--agents-client codex`;
`agents` catalog selection alone never chooses a runtime. The probe rejects old
`codex` surface evidence and expects reviewed help at
`packs/pstack/skills/agents/poteto-help`, without probing legacy paths.

Codex uses `initialize`, `initialized`, and `skills/list` through the installed
app-server to verify all four native identities without a thread or model turn,
following the [official protocol](https://learn.chatgpt.com/docs/app-server).
Claude requests both original Matty commands and both namespaced pstack commands against a localhost recorder
that returns HTTP 400 after observing pre-inference skill expansion. A nonzero
Claude exit is expected after that recorded expansion. Each recorded request
is checked against the complete expected installed body, rather than a shared
heading or marker. Neither probe performs model inference.

The host probe uses HOME/config/data/state/cache/temp directories beneath each
owned candidate workspace, with an explicit minimal environment and localhost
fixture credentials. It records actual versions, identities, and body-loading
results in `host-evidence.json`. This validates native discovery/tool loading,
not the semantic success of an arbitrary model-driven engineering workflow.
