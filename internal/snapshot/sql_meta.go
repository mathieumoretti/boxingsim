package snapshot

import (
	"context"
	"database/sql"
	"strings"
)

// SQLMetaProvider is the production MetaProvider, backed by a *sql.DB. It
// imports database/sql only (no driver) so the snapshot package stays
// driver-agnostic (MAT-45).
type SQLMetaProvider struct {
	db *sql.DB
}

// NewSQLMetaProvider returns a MetaProvider over db.
func NewSQLMetaProvider(db *sql.DB) *SQLMetaProvider {
	return &SQLMetaProvider{db: db}
}

// ServerVersion returns the first whitespace-delimited token of
// `SELECT version()`.
func (p *SQLMetaProvider) ServerVersion(ctx context.Context) (string, error) {
	var v string
	if err := p.db.QueryRowContext(ctx, "SELECT version()").Scan(&v); err != nil {
		return "", err
	}
	fields := strings.Fields(v)
	if len(fields) == 0 {
		return "", nil
	}
	return fields[0], nil
}

// GooseVersion returns the highest applied goose migration version, or 0 if
// none have been applied. Uses the goose v3 `goose_db_version` layout
// (version_id + is_applied).
func (p *SQLMetaProvider) GooseVersion(ctx context.Context) (int64, error) {
	var v int64
	if err := p.db.QueryRowContext(ctx,
		"SELECT COALESCE(max(version_id), 0) FROM goose_db_version WHERE is_applied = true").Scan(&v); err != nil {
		return 0, err
	}
	return v, nil
}

// RowCounts returns per-table row counts for all base tables in the public
// schema. Table names are double-quoted identifiers.
func (p *SQLMetaProvider) RowCounts(ctx context.Context) (map[string]int64, error) {
	rows, err := p.db.QueryContext(ctx, `
		SELECT table_name
		FROM information_schema.tables
		WHERE table_schema = 'public' AND table_type = 'BASE TABLE'
		ORDER BY table_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	counts := make(map[string]int64, len(tables))
	for _, tbl := range tables {
		var n int64
		if err := p.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+`"`+tbl+`"`).Scan(&n); err != nil {
			return nil, err
		}
		counts[tbl] = n
	}
	return counts, nil
}

// ActiveBackends returns the number of non-idle client connections to the
// current database, excluding this provider's own backend.
func (p *SQLMetaProvider) ActiveBackends(ctx context.Context) (int, error) {
	var n int
	query := `
		SELECT count(*)
		FROM pg_stat_activity
		WHERE datname = current_database()
		  AND pid <> pg_backend_pid()
		  AND state IS DISTINCT FROM 'idle'`
	if err := p.db.QueryRowContext(ctx, query).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}
