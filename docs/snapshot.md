# Snapshot Save/Load (MAT-45)

A full-database save/restore of the "lived world" — the pre-reset safety net for
replaying or branching a simulation run. A snapshot is a `pg_dump` (custom format)
plus a `manifest.json` describing it and a SHA-256 checksum used to verify the dump
before any restore.

> **Not MAT-193.** MAT-193's "snapshot" is a JSON run-summary for logging. This
> feature is a binary database dump and is unrelated apart from the name.

## Commands

```bash
# Save the current database under a name (default: "snapshot")
make snapshot-save NAME=pre-reset

# Restore a saved snapshot (prompts for confirmation)
make snapshot-load NAME=pre-reset

# Restore non-interactively, overriding the goose-version gate
make snapshot-load NAME=pre-reset FORCE=1

# List saved snapshots
make snapshot-list
```

The same actions are available directly:

```bash
go run cmd/snapshot/main.go save [--name NAME]
go run cmd/snapshot/main.go load NAME [--force]
go run cmd/snapshot/main.go list
```

`list` does not connect to the database and works from any machine that can read
the snapshot directory.

## Where snapshots live

Snapshots are written to `snapshots/` by default (a per-snapshot directory named
`<UTC timestamp>-<name>`). This directory is **gitignored** and **must never be
committed**.

- Location: `BOXING_SNAPSHOT_DIR` (default `snapshots`)
- Engine container: `BOXING_SNAPSHOT_DOCKER_CONTAINER` (default `boxing-postgres`)

## Safety model

A restore is all-or-nothing and gated, in this order:

1. **Checksum first** — the dump's SHA-256 and byte size are verified against the
   manifest *before* any restore. A corrupted or truncated dump is rejected and the
   database is left untouched.
2. **Goose-version gate** — if the live schema's highest applied migration differs
   from the snapshot's, the load is refused unless `FORCE=1` is given.
3. **Newer-Postgres refusal** — a dump created by a newer Postgres major than the
   available tools is always refused (not overridable).
4. **Confirmation** — an interactive load prints any warnings (e.g. active
   connections on the target, a different database name) and requires an explicit
   `y`. A non-interactive load refuses unless `FORCE=1` is set.

The tool reports **aggregates only** (table count, row totals, size, checksum). It
never prints dump payload or row content.

## Engine selection

`pg_dump`/`pg_restore` are run inside the configured Postgres Docker container
(default `boxing-postgres`) when it is reachable, so the tool version always matches
the server. If the container is unavailable, the tool falls back to native
`pg_dump`/`pg_restore` on `PATH` — but a dump from a newer server major than those
tools will be refused on load.

## Confidentiality

A snapshot contains the **entire database**: users (with password hashes), player
boxers, fight history, and all world state. Treat it as sensitive data outside of
development:

- `snapshots/` is gitignored — never commit snapshot artifacts.
- Do not copy snapshots to shared or external locations.
- There is **no encryption** of the dump today; if snapshots must leave a
  development machine, add at-rest encryption before doing so.

## Troubleshooting

| Symptom | Likely cause / fix |
|---------|--------------------|
| `refusing load ... goose version` | Live schema moved past the snapshot. Pass `FORCE=1` to override, or re-save after migrating. |
| `newer Postgres major` | The dump needs a newer `pg_dump`/server. Run the engine against a matching container, or upgrade the tools. |
| `already exists ... refusing to overwrite` | A snapshot with that name/timestamp exists. Use a different `NAME` (save never overwrites). |
| `no snapshots found in ...` | `BOXING_SNAPSHOT_DIR` points elsewhere, or nothing has been saved yet. |
| Engine fallback to native | The `boxing-postgres` container is not running — `make docker-up` to use the version-matched engine. |
