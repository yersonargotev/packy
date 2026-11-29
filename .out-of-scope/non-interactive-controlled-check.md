# Non-interactive controlled runtime checks

Packy does not record controlled runtime evidence without a person at an
interactive terminal. `packy check <pack> --surface S --result positive|negative`
accepts no `--yes`, environment variable, piped answer, or any other
non-interactive way to record a result.

## Why this is out of scope

A controlled runtime check records a human observation of host behavior that
Packy cannot observe itself. [ADR 0048](../docs/adr/0048-accept-explicit-yes-as-lifecycle-consent.md)
accepts `--yes` as consent for lifecycle plans, and states that
`check --result` takes no `--yes` and keeps requiring an interactive terminal.

`status <pack> --surface S --require usable` passes only when the surface is
observed configured, authorized, and usable, and usable needs current positive
evidence. If an agent or script could record `positive` for its own work,
*usable* would no longer mean that someone observed the behavior; it would mean
only that automation said so.

Non-interactive recording would not help CI either. A CI job starts with a fresh
Packy Home, and evidence is personal workstation state bound to the exact Pack,
surface, resource closure, projection, adapter, and host identity. Evidence
recorded there never applies to another workstation.

Automation can read the gate and can inspect the check without recording it:

```sh
packy check thermos --surface agents --client codex --dry-run --json
packy status thermos --surface agents --require usable --json
```

## Prior requests

- #977: "Clarify that --require usable evidence is human-recorded and add --json to packy check" (the `--yes` part was rejected)
