---
status: accepted
---

# Remember passed Catalog Snapshot integrity checks

## Context

Every command that reads a catalog runs the full Catalog Snapshot integrity
check of each selected snapshot: it hashes every file against the index and
validates every Pack. #1022 kept that rule and declined a persistent record,
expecting it to save only 60 to 75 ms. After #1047 and #1050 the check is most
of what remains: on the official catalog (14 Packs, about 1,200 files) warm
`list`, `show`, and `search` take 160 to 180 ms, and the check is about
150 ms of that. Agents issue dozens of these reads, so each one pays for it
again. This decision replaces the per-invocation rule of #1022, including its
"no stat/mtime shortcut".

## Decision

A passed check leaves an **integrity record** for the snapshot at
`catalog/v2/<owner>/<repo>/integrity/<snapshot-id>.json`. The record lists
every directory and file of the snapshot and holds one SHA-256 over the
identity of the Packy executable that ran the check, the snapshot root, and
the lstat facts (mode, size, mtime, ctime, inode, device) of every listed path.
Packy takes those facts before the check reads the files.

A later check lstats the listed paths. When the digest still matches, the
check passes without hashing or validating content. Any mismatch, or a missing
or unreadable record, runs the full check, which replaces the record when it
passes on settled files and removes it when it fails.

- Writing, replacing, renaming, or changing the mode of a file changes its
  ctime or inode. Adding, removing, or renaming an entry changes the ctime of
  its directory. On local macOS and Linux filesystems a matching record is
  therefore strong evidence that the files are the ones the full check passed.
- The executable identity (build information, path, and lstat facts) binds
  the record to the Packy that validated the content. A new or rebuilt Packy
  checks again.
- The record is not bound to the registration. Trust policy verification is
  checked separately on every read, whether or not the record matches.
- Packy writes a record only when every path last changed at least two seconds
  before the check. A file that changes twice within one filesystem timestamp
  tick keeps its facts, so facts taken right after a change cannot prove that
  no later change follows.
- Read-only commands may write records. Records are a cache that Packy can
  always rebuild, so a failed write is ignored. They live outside the
  snapshots directory, so writing one changes no snapshot.
- Within one invocation, the Store still runs at most one check per snapshot,
  and checks again after it locks the store for a change.

## Consequences

- A warm `packy list` on the official catalog lstats about 1,800 paths instead
  of hashing 10 MB and validating 14 Packs.
- The check still detects ordinary edits, deletions, additions, and mode
  changes. Like the full check, it does not defend against a user who can
  write the data directory: that user can rewrite the index as well.
- A filesystem that keeps timestamps but changes content without updating
  ctime would defeat the record. Packy targets local macOS and Linux
  filesystems, which update ctime.
