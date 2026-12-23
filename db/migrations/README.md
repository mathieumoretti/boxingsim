# Database migrations

Goose migrations, applied through the goose **library** (`internal/db/migrate.go`) and
the `cmd/migrate` CLI. Every migration is a single numbered `.up.sql` file holding an
inline `-- +goose Up` and an inline `-- +goose Down` section.

## Rules

- **Every migration MUST include a `-- +goose Down`** that is the exact inverse of its
  Up, so any version can be rolled back (`down-one`, `down`, `reset`). A migration
  without a Down can be applied but never cleanly reversed.
- Scaffold new migrations with `go run ./cmd/migrate create <name>` — it writes both
  the Up and Down markers so the Down is not forgotten.
- Number migrations in dependency order. Do **not** reorder, renumber, or rewrite a
  migration that has already been applied to a database (see "Fixing a broken
  migration" below).

## Applying / rolling back

```
go run ./cmd/migrate up        # apply all pending migrations
go run ./cmd/migrate up-one    # apply the next pending migration only
go run ./cmd/migrate down-one  # roll back the most recently applied migration
go run ./cmd/migrate down      # roll back all migrations to zero
go run ./cmd/migrate reset     # roll back to zero, then re-apply everything
go run ./cmd/migrate status    # show applied vs pending
```

`make migrate` is the standard entry point. To target a specific database, override
config via env (see `internal/platform/config/viper.go`):
`BOXING_DATABASE_HOST`, `BOXING_DATABASE_PORT`, `BOXING_DATABASE_USER`,
`BOXING_DATABASE_PASSWORD`, `BOXING_DATABASE_NAME`, `BOXING_ENV`.

## Fixing a broken migration

Goose records applied migrations by **version number** in the `goose_db_version` table
and does **not** store a checksum of the SQL. So what you may safely change on a
migration that databases have *already* applied depends on which half you touch:

| Situation | How to fix |
|-----------|-----------|
| Not applied anywhere yet (feature branch, pre-merge) | Edit the file in place — both Up and Down. It is only source until someone applies it. |
| Already applied, but the **Down** is missing or wrong | Add / correct the `Down` section on the same file. Safe: goose will not re-run an applied Up, and the new Down only takes effect on a future `downgrade`. No DB reset required. |
| Already applied, and the **Up** was wrong (bad column, missing index, wrong type, …) | Do **not** rewrite the old Up — it is already baked into every database that has it. Instead write a **new** migration (next number) whose Up corrects the schema, and give that new migration a Down that undoes the correction. Then reset dev/test databases (`reset`, or recreate) so they replay the corrected chain; production is fixed purely by the new migration rolling forward. |
| Column rename / type change / drop | Treat as "wrong Up": forward-fix with a new migration. Never mutate history. |

Short version: **a missing/wrong Down can be fixed in place; a wrong Up on an applied
migration must be fixed forward with a new migration.**

## Before committing a migration

Prove the Down actually reverts, on a scratch database (not the dev one):

```
# 1. point cmd/migrate at a throwaway database and apply everything
BOXING_DATABASE_NAME=scratch_mig BOXING_JWT_SECRET=dev go run ./cmd/migrate up
# 2. roll the newest migration back and confirm its schema reverted
BOXING_DATABASE_NAME=scratch_mig BOXING_JWT_SECRET=dev go run ./cmd/migrate down-one
# 3. drop the scratch database
```

`BOXING_JWT_SECRET` is only needed to satisfy config loading — migrations do not use it.
