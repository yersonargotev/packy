# Plugin export

Users export one reviewed Pack as a standalone Agent Plugins package (`--surface agents`) or Claude plugin (`--surface claude`). Export reads a retained Catalog Snapshot and never installs or enables the plugin.

## Sub-features

- Default selection exports every skill whose complete native dependency closure is reviewed for the format. Each other skill is reported once with `no_surface_binding`, `not_reviewed_for_format`, or `blocked_dependency` and, for `blocked_dependency`, the blocking identity nearest to it.
- A default selection with no exportable skill fails with `export_failed` before creating output and lists the exclusions.
- `--skill <id>` exports the named skills and their closure, computes no exclusions, and fails the whole export when the closure is not exportable.
- Text output prints selected skills, excluded skills, and declared prerequisites one item per line, or `none`. `--json` reports the same lists as `selected_skills`, `excluded_skills`, and `prerequisites` under `schemas/cli/v1/plugin-export.schema.json`.

## How to get to it (user POV)

Run `packy init` in a Git repository, then `packy export <pack> --surface agents --output <new-dir>`. Read the report and the files under `<new-dir>`.

## Driving it with CLI

Preconditions: Doctor passed. Official Catalog journeys need network access for `packy init`; record a GitHub rate limit or blocked network as incomplete.

- In a fresh `git init` project under scratch, run `packy init`.
- Run `packy export matty --surface agents --output <dir>` and the same with `--json`. Confirm exit 0, one item per line, and that the JSON `selected_skills` and `excluded_skills` match the text lists. Confirm `<dir>/skills` holds only the selected skills.
- Repeat for `pstack` on both surfaces. Confirm `interrogate` and the other skills that need a non-exportable dependency appear as `blocked_dependency`, not as an export failure.
- Run `packy export <pack> --surface agents --skill <blocked-root> --output <dir>`. Confirm exit 1, the specific `required skill … is not reviewed` error, and no `<dir>`.
- For synthetic Packs, use the [local candidate seam](../../../../docs/catalog-project.md#exercise-local-candidates) with a fixture that has `plugin_exports` contracts.

## Gotchas

- Catalog validation does not check that a reviewed `plugin_exports` skill's frontmatter is valid for the format. A reviewed skill with unsupported frontmatter still fails the whole export at packaging time; it is not an exclusion.
