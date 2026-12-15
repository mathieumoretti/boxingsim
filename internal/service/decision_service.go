package service

import (
	"context"
	"database/sql"

	"github.com/mormm/boxing/internal/ai"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/store"
)

// DecisionService applies an AI decision's effect and appends its log entry
// in the same database transaction (MAT-179, ADR-010): the decision either
// fully takes effect with its log row, or neither does.
type DecisionService struct {
	db    *sql.DB
	store *store.AIDecisionStore
}

// NewDecisionService returns a DecisionService over db.
func NewDecisionService(db *sql.DB) *DecisionService {
	return &DecisionService{db: db, store: store.NewAIDecisionStore(db)}
}

// Record runs effect in a transaction and, only if effect succeeds, appends
// rec to the ai_decisions log within the same transaction. A non-nil effect
// error aborts the whole unit — effect's writes and the log row roll back
// together.
func (s *DecisionService) Record(ctx context.Context, rec ai.DecisionRecord, effect func(ctx context.Context, tx *sql.Tx) error) error {
	return domain.ExecInTransactionWithContext(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		if err := effect(ctx, tx); err != nil {
			return err
		}
		_, err := s.store.LogTx(ctx, tx, rec)
		return err
	}, nil)
}

// RecordDecision logs a decision with no side effect (pure bookkeeping).
func (s *DecisionService) RecordDecision(ctx context.Context, rec ai.DecisionRecord) error {
	return s.Record(ctx, rec, func(ctx context.Context, tx *sql.Tx) error { return nil })
}

// AlreadyRecordedTx reports whether a development decision carrying the given
// scheduled-event id was already logged, inside the caller's transaction
// (MAT-183 idempotency guard).
func (s *DecisionService) AlreadyRecordedTx(ctx context.Context, tx *sql.Tx, eventID int) (bool, error) {
	return s.store.AlreadyRecordedTx(ctx, tx, eventID)
}

// RecordedForTx reports whether a decision for the boxer in the given
// subsystem already carries anchorKey=anchorValue in its inputs, inside the
// caller's transaction (MAT-184 idempotency guard, any subsystem/anchor).
func (s *DecisionService) RecordedForTx(ctx context.Context, tx *sql.Tx, subsystem string, boxerID int, anchorKey, anchorValue string) (bool, error) {
	return s.store.RecordedForTx(ctx, tx, subsystem, boxerID, anchorKey, anchorValue)
}
