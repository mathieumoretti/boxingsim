package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/mormm/boxing/internal/ai"
	"github.com/mormm/boxing/internal/domain"
)

// ErrAIDecisionNotFound is returned when a decision row does not exist.
var ErrAIDecisionNotFound = errors.New("store: ai decision not found")

// AIDecisionStore persists AI decisions in the append-only ai_decisions log
// (MAT-179). Rows are never updated or deleted by application code.
type AIDecisionStore struct {
	db *sql.DB
}

// NewAIDecisionStore returns a store bound to db.
func NewAIDecisionStore(db *sql.DB) *AIDecisionStore {
	return &AIDecisionStore{db: db}
}

// AIDecision is a persisted decision row: the record plus its assigned id.
type AIDecision struct {
	ID int64
	ai.DecisionRecord
}

// orEmpty marshals a map, encoding a nil map as {} so the NOT NULL JSONB
// columns never receive NULL.
func orEmpty(m map[string]float64) []byte {
	if m == nil {
		m = map[string]float64{}
	}
	out, _ := json.Marshal(m)
	return out
}

// orEmptyAny marshals a map[string]any, encoding a nil map as {}.
func orEmptyAny(m map[string]any) []byte {
	if m == nil {
		m = map[string]any{}
	}
	out, _ := json.Marshal(m)
	return out
}

// LogTx inserts a decision record inside the caller's transaction, so the
// row commits/rolls back with the decision's effect. It returns the new row id.
func (s *AIDecisionStore) LogTx(ctx context.Context, tx *sql.Tx, rec ai.DecisionRecord) (int64, error) {
	if !rec.BoxerID.IsValid() {
		return 0, ErrInvalidBoxerID
	}

	var id int64
	err := tx.QueryRowContext(ctx, `
		INSERT INTO ai_decisions (boxer_id, decided_at_game_time, subsystem, engine_version, seed, action, utilities, inputs)
		VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8::jsonb)
		RETURNING id`,
		int(rec.BoxerID),
		rec.DecidedAt.AsTime(),
		string(rec.Subsystem),
		rec.EngineVersion,
		rec.Seed,
		rec.Action,
		orEmpty(rec.Utilities),
		orEmptyAny(rec.Inputs),
	).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

// Log inserts a decision in its own transaction, for standalone use.
func (s *AIDecisionStore) Log(ctx context.Context, rec ai.DecisionRecord) (int64, error) {
	var id int64
	err := domain.ExecInTransactionWithContext(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		var logErr error
		id, logErr = s.LogTx(ctx, tx, rec)
		return logErr
	}, nil)
	return id, err
}

// hydrateDecision fills the record fields and decodes JSONB into non-nil maps.
func hydrateDecision(a AIDecision, boxerID int, decidedAt time.Time, subsystem, engineVersion string, utilities, inputs []byte) (AIDecision, error) {
	a.BoxerID = domain.BoxerID(boxerID)
	a.DecidedAt = domain.FromTime(decidedAt)
	a.Subsystem = ai.Subsystem(subsystem)
	a.EngineVersion = engineVersion
	a.Utilities = map[string]float64{}
	if len(utilities) > 0 {
		if err := json.Unmarshal(utilities, &a.Utilities); err != nil {
			return AIDecision{}, err
		}
	}
	a.Inputs = map[string]any{}
	if len(inputs) > 0 {
		if err := json.Unmarshal(inputs, &a.Inputs); err != nil {
			return AIDecision{}, err
		}
	}
	return a, nil
}

// scanDecisionRow maps one ai_decisions row (id, boxer_id, decided_at,
// subsystem, engine_version, seed, action, utilities, inputs) to an
// AIDecision.
func scanDecisionRow(row interface{ Scan(dest ...any) error }) (AIDecision, error) {
	var (
		a             AIDecision
		boxerID       int
		decidedAt     time.Time
		subsystem     string
		engineVersion string
		utilities     []byte
		inputs        []byte
	)
	if err := row.Scan(&a.ID, &boxerID, &decidedAt, &subsystem, &engineVersion, &a.Seed, &a.Action, &utilities, &inputs); err != nil {
		return AIDecision{}, err
	}
	return hydrateDecision(a, boxerID, decidedAt, subsystem, engineVersion, utilities, inputs)
}

// GetByID fetches one decision row by id. It returns ErrAIDecisionNotFound
// when no such row exists.
func (s *AIDecisionStore) GetByID(ctx context.Context, id int64) (AIDecision, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, boxer_id, decided_at_game_time, subsystem, engine_version, seed, action, utilities, inputs
		FROM ai_decisions WHERE id = $1`, id)
	decision, err := scanDecisionRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AIDecision{}, ErrAIDecisionNotFound
		}
		return AIDecision{}, err
	}
	return decision, nil
}

// ListByBoxer returns up to limit decisions for the boxer, newest first
// (game time desc, with id desc as a stable tiebreaker), skipping offset rows.
func (s *AIDecisionStore) ListByBoxer(ctx context.Context, boxerID domain.BoxerID, limit, offset int) ([]AIDecision, error) {
	if !boxerID.IsValid() {
		return nil, ErrInvalidBoxerID
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, boxer_id, decided_at_game_time, subsystem, engine_version, seed, action, utilities, inputs
		FROM ai_decisions
		WHERE boxer_id = $1
		ORDER BY decided_at_game_time DESC, id DESC
		LIMIT $2 OFFSET $3`,
		int(boxerID), limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AIDecision
	for rows.Next() {
		var (
			a          AIDecision
			bid        int
			decidedAt  time.Time
			subsystem  string
			engineVer  string
			utilities  []byte
			inputsJSON []byte
		)
		if err := rows.Scan(&a.ID, &bid, &decidedAt, &subsystem, &engineVer, &a.Seed, &a.Action, &utilities, &inputsJSON); err != nil {
			return nil, err
		}
		row, err := hydrateDecision(a, bid, decidedAt, subsystem, engineVer, utilities, inputsJSON)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// AlreadyRecordedTx reports whether a development decision carrying the given
// scheduled-event id has already been logged in the caller's transaction
// (MAT-183 idempotency guard: crash-restart reprocessing of the same event
// must not be applied twice).
func (s *AIDecisionStore) AlreadyRecordedTx(ctx context.Context, tx *sql.Tx, eventID int) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM ai_decisions
		WHERE subsystem = 'development'
		AND inputs->>'event_id' = $1`,
		strconv.Itoa(eventID)).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// RecordedForTx reports whether any decision for the boxer in the given
// subsystem already carries anchorKey=anchorValue in its inputs JSONB,
// inside the caller's transaction (MAT-184 idempotency guard, generalizing
// AlreadyRecordedTx to any subsystem/anchor pair — e.g. goals per fight id).
func (s *AIDecisionStore) RecordedForTx(ctx context.Context, tx *sql.Tx, subsystem string, boxerID int, anchorKey, anchorValue string) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM ai_decisions
		WHERE subsystem = $1
		AND boxer_id = $2
		AND inputs->>$3 = $4`,
		subsystem, boxerID, anchorKey, anchorValue).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// CountByBoxer returns the number of logged decisions for the boxer.
func (s *AIDecisionStore) CountByBoxer(ctx context.Context, boxerID domain.BoxerID) (int64, error) {
	if !boxerID.IsValid() {
		return 0, ErrInvalidBoxerID
	}
	var n int64
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM ai_decisions WHERE boxer_id = $1`, int(boxerID)).Scan(&n)
	if err != nil {
		return 0, err
	}
	return n, nil
}
