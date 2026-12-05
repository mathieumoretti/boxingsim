package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
)

// ErrPersonaNotFound is returned when no persona row exists for a boxer
// (i.e. the boxer is not an AI boxer).
var ErrPersonaNotFound = errors.New("store: persona not found")

// PersonaStore persists the 1:1 personas table (MAT-180).
type PersonaStore struct {
	db *sql.DB
}

// NewPersonaStore returns a store bound to db.
func NewPersonaStore(db *sql.DB) *PersonaStore {
	return &PersonaStore{db: db}
}

// UpsertTx writes the persona inside the caller's transaction, creating or
// refreshing it (idempotent + reproducible re-seed), keyed 1:1 on boxer_id.
func (s *PersonaStore) UpsertTx(ctx context.Context, tx *sql.Tx, p *model.Persona) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO personas (boxer_id, archetype, aggression, discipline, ambition, caution, potential, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now())
		ON CONFLICT (boxer_id) DO UPDATE SET
			archetype  = EXCLUDED.archetype,
			aggression = EXCLUDED.aggression,
			discipline = EXCLUDED.discipline,
			ambition   = EXCLUDED.ambition,
			caution    = EXCLUDED.caution,
			potential  = EXCLUDED.potential,
			updated_at = now()`,
		p.BoxerID, p.Archetype, p.Aggression, p.Discipline, p.Ambition, p.Caution, p.Potential)
	return err
}

// Upsert writes the persona in its own transaction, for standalone use.
func (s *PersonaStore) Upsert(ctx context.Context, p *model.Persona) error {
	return domain.ExecInTransactionWithContext(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		return s.UpsertTx(ctx, tx, p)
	}, nil)
}

// GetByBoxerID returns the persona, or ErrPersonaNotFound for a boxer with
// no persona row (player boxer).
func (s *PersonaStore) GetByBoxerID(ctx context.Context, boxerID int) (model.Persona, error) {
	var p model.Persona
	err := s.db.QueryRowContext(ctx, `
		SELECT boxer_id, archetype, aggression, discipline, ambition, caution, potential, created_at, updated_at
		FROM personas WHERE boxer_id = $1`, boxerID).
		Scan(&p.BoxerID, &p.Archetype, &p.Aggression, &p.Discipline, &p.Ambition, &p.Caution, &p.Potential, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.Persona{}, ErrPersonaNotFound
		}
		return model.Persona{}, err
	}
	return p, nil
}

// Count returns the total number of persona rows.
func (s *PersonaStore) Count(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM personas`).Scan(&n)
	if err != nil {
		return 0, err
	}
	return n, nil
}
