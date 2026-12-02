# Issue coverage

Every issue since #940 with CLI-observable behavior maps to a Tier A scenario
(`A:`, ids in `tier_a.py`) or a Tier B task (`B:`, ids in `tasks.py`). Tier A
also runs every Tier B reference step as `task:<task>:<step>`.

| Issue | Coverage |
| --- | --- |
| 940 | excluded: TUI only |
| 941 | excluded: internal cleanup, no new CLI behavior |
| 944 | A:tampered-snapshot |
| 955 | excluded: release notes |
| 957 | excluded: CI-internal (ciproof) |
| 960 | A:show-surface, A:search |
| 961 | A:search |
| 964 | excluded: release notes |
| 966 | A:install, A:activate, A:dry-run-with-yes, B:install-claude-only |
| 967 | A:get-skill |
| 970 | excluded: release notes |
| 972 | A:uninstall-both-surfaces, A:uninstall-one-surface, B:remove-everywhere, B:install-both-then-trim |
| 973 | A:install-one-resource, A:update-reselect, B:install-one-skill, B:reselect, B:add-skill |
| 974 | A:deactivate, A:deactivate-not-active, A:drift-global-deactivate, B:remove-everywhere, B:global-off |
| 975 | A:drift-verify, A:drift-install, A:drift-uninstall, B:restore-edited, B:drifted-uninstall |
| 976 | A:unknown-command, A:unknown-pack-*, A:unknown-surface, A:missing-surface-*, A:outside-git, A:unknown-resource, A:bad-identity |
| 977 | A:check-dry-run, A:check-result-no-tty |
| 978 | A:status-pack, A:install, A:activate (text and JSON bytes), B:install-claude-only |
| 979 | A:list, A:show, A:catalog-list (trust disclosure is in their output; no third-party catalog is reachable offline) |
| 980 | A:export, A:export-nonempty, B:export-plugin |
| 981 | A:version, A:verify-no-contract, A:uninstall-not-installed, B:install-claude-only |
| 984 | A:unknown-pack-install, A:unknown-pack-activate, every blocker scenario (failure JSON) |
| 985 | A:catalog-list, A:catalog-add-malformed, A:catalog-remove-official |
| 987 | A:drift-verify, B:restore-edited, B:global-restore |
| 989 | excluded: TUI only |
| 990 | A:collision-project, A:collision-global, B:collision, B:global-collision |
| 991 | excluded: needs a lifecycle command killed mid-apply; not deterministic |
| 992 | excluded: needs a project install killed before the lock is written; not deterministic |
| 993 | A:uninstall-with-personal, B:remove-everywhere |
| 994 | A:catalog-refresh, A:tampered-snapshot |
| 1001 | A:get-skill |
| 1007 | A:status-require-unmet |
| 1008 | A:catalog-refresh, A:catalog-add-malformed, A:catalog-refresh-malformed |
| 1011 | A:unknown-resource (and every failure: json_error_unclassified) |
| 1012 | A:check-dry-run |
| 1013 | excluded: ADR wording only |
| 1014 | A:check-dry-run |
| 1015 | excluded: test-only |
| 1016 | A:outside-git-status |
| 1017 | A:check-result-no-tty |
| 1018 | A:show; lifecycle previews in every success scenario |
| 1020 | A:drift-global-activate, A:drift-global-deactivate, A:collision-global, B:global-restore, B:global-collision |
| 1021 | A:version, A:verify-no-contract, A:uninstall-not-installed (papercuts from #981) |
| 1022 | A:status and every read scenario (median ms) |
| 1024 | A:export, B:export-plugin |
| 1031 | A:install and every lifecycle scenario with --json (json_not_json) |
| 1038 | A:collision-between-packs |
| 1042 | A:status (ms), A:tampered-snapshot |
| 1044 | A:deactivate, A:drift-global-deactivate, B:global-off |
| 1048 | A:status (ms) |
| 1052 | A:status, A:status-project |
| 1053 | A:status, A:status-project |
| 1054 | A:status |
| 1055 | A:status-pack-project |
| 1056 | A:status |
| 1057 | A:status (JSON bytes) |
| 1061 | excluded: test flake |
| 1063 | excluded: test clock injection, no user-visible behavior |
| 1065 | excluded: test clock injection, no user-visible behavior |
| 1068 | A:status (JSON bytes) |
| 1071 | excluded: test flake |
| 1072 | excluded: test flake |
