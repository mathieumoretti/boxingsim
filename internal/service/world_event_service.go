package service

import (
	"context"
	"database/sql"
	"time"

	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// WorldEventService records domain events in the world event log (MAT-181,
// ADR-010 §6-7). It assigns the deterministic importance from the
// configured rule table and persists each event transactionally with its
// triggering effect: no event without effect, no effect without event.
type WorldEventService struct {
	store  *store.WorldEventStore
	rules  world.ImportanceRules
	logger logger.Logger
}

// NewWorldEventService returns a WorldEventService. rules is the ADR §7
// importance rule table (zero-valued fields fall back to the ADR defaults).
func NewWorldEventService(wes *store.WorldEventStore, rules world.ImportanceRules, lg logger.Logger) *WorldEventService {
	return &WorldEventService{store: wes, rules: rules, logger: lg}
}

// RecordParams carries the facts of one world event. Type and Input drive
// importance classification (Input is the typed input for that type:
// world.FightInput, world.RankInput, or world.GoalInput); the remaining
// fields are persisted verbatim. ActorID/TargetID/FightID of 0 persist as
// NULL; a nil Data persists as {}.
type RecordParams struct {
	Type       world.EventType
	Input      any
	ActorID    int
	TargetID   int
	FightID    int
	Data       map[string]any
	OccurredAt time.Time
}

// RecordTx records an event inside the caller's transaction so it commits
// or rolls back with the triggering effect. It returns the new row id.
func (s *WorldEventService) RecordTx(ctx context.Context, tx *sql.Tx, p RecordParams) (int64, error) {
	importance := world.Classify(s.rules, p.Type, p.Input)
	id, err := s.store.InsertTx(ctx, tx, world.Event{
		Type:       p.Type,
		Importance: importance,
		ActorID:    p.ActorID,
		TargetID:   p.TargetID,
		FightID:    p.FightID,
		Data:       p.Data,
		OccurredAt: p.OccurredAt,
	})
	if err != nil {
		return 0, err
	}
	s.logger.Info("World event recorded",
		"event_id", id,
		"type", string(p.Type),
		"importance", int(importance),
		"actor", p.ActorID,
		"target", p.TargetID,
		"fight", p.FightID,
	)
	return id, nil
}

// Record records an event in its own transaction, for standalone use.
func (s *WorldEventService) Record(ctx context.Context, p RecordParams) (int64, error) {
	importance := world.Classify(s.rules, p.Type, p.Input)
	id, err := s.store.Insert(ctx, world.Event{
		Type:       p.Type,
		Importance: importance,
		ActorID:    p.ActorID,
		TargetID:   p.TargetID,
		FightID:    p.FightID,
		Data:       p.Data,
		OccurredAt: p.OccurredAt,
	})
	if err != nil {
		return 0, err
	}
	s.logger.Info("World event recorded",
		"event_id", id,
		"type", string(p.Type),
		"importance", int(importance),
		"actor", p.ActorID,
		"target", p.TargetID,
		"fight", p.FightID,
	)
	return id, nil
}

// List returns the event feed, newest first, with optional filters.
func (s *WorldEventService) List(ctx context.Context, f store.WorldEventFilter, limit, offset int) ([]store.WorldEvent, error) {
	return s.store.List(ctx, f, limit, offset)
}
