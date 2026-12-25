package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
)

var (
	ErrEventNotFound    = errors.New("scheduled event not found")
	ErrAlreadyProcessed = errors.New("event already marked as processed")
	ErrFailedToInsert   = errors.New("failed to insert scheduled event")
	ErrInvalidEventID   = errors.New("invalid scheduled event ID")
)

// validateScheduledEventID validates a scheduled event ID.
func validateScheduledEventID(id domain.ScheduledEventID) error {
	if !id.IsValid() {
		return fmt.Errorf("%w: %d", ErrInvalidEventID, id)
	}
	return nil
}

// storeValidateBoxerIDForEvent validates a boxer ID for scheduled event operations.
func storeValidateBoxerIDForEvent(id domain.BoxerID) error {
	if !id.IsValid() {
		return fmt.Errorf("%w: %d", ErrInvalidBoxerID, id)
	}
	return nil
}

// validateFightIDForEvent validates a fight ID for scheduled event operations.
func validateFightIDForEvent(id domain.FightID) error {
	if !id.IsValid() {
		return fmt.Errorf("%w: %d", ErrInvalidFightID, id)
	}
	return nil
}

// ScheduledEventStore implements CRUD operations for scheduled events with idempotent processing support.
type ScheduledEventStore struct {
	db *sql.DB
}

// NewScheduledEventStore creates a new ScheduledEventStore instance.
func NewScheduledEventStore(db *sql.DB) *ScheduledEventStore {
	return &ScheduledEventStore{
		db: db,
	}
}

// Create inserts a new scheduled event and returns the generated ID.
func (s *ScheduledEventStore) Create(ctx context.Context, event *model.ScheduledEvent) error {
	if s.db == nil {
		return errors.New("database connection is nil")
	}

	query := `
						INSERT INTO scheduled_events (
							boxer_id, event_type, event_time, processed, status, event_data, created_at
						) VALUES ($1, $2, $3, $4, 'pending', NULLIF($5::jsonb, '{}'::jsonb), CURRENT_TIMESTAMP)
						RETURNING id`

	err := s.db.QueryRowContext(ctx, query,
		event.BoxerID, event.EventType, event.EventTime, event.Processed, event.EventData).Scan(&event.ID)
	if err != nil {
		return ErrFailedToInsert
	}
	return nil
}

// GetByID retrieves a scheduled event by its ID. Returns ErrEventNotFound if the event doesn't exist.
func (s *ScheduledEventStore) GetByID(ctx context.Context, id domain.ScheduledEventID) (*model.ScheduledEvent, error) {
	if s.db == nil {
		return nil, errors.New("database connection is nil")
	}

	if err := validateScheduledEventID(id); err != nil {
		return nil, err
	}

	query := `
						SELECT
							id, boxer_id, event_type, event_time, processed, status, event_data,
							error_message, processed_at, created_at
						FROM scheduled_events WHERE id = $1`

	event := &model.ScheduledEvent{}
	row := s.db.QueryRowContext(ctx, query, int(id))

	err := row.Scan(
		&event.ID, &event.BoxerID, &event.EventType, &event.EventTime,
		&event.Processed, &event.Status, &event.EventData, &event.ErrorMessage,
		&event.ProcessedAt, &event.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrEventNotFound
	}
	if err != nil {
		return nil, err
	}

	return event, nil
}

// GetByBoxerID retrieves all scheduled events for a specific boxer.
func (s *ScheduledEventStore) GetByBoxerID(ctx context.Context, boxerID domain.BoxerID) ([]*model.ScheduledEvent, error) {
	if s.db == nil {
		return nil, errors.New("database connection is nil")
	}

	if err := storeValidateBoxerIDForEvent(boxerID); err != nil {
		return nil, err
	}

	query := `
						SELECT
							id, boxer_id, event_type, event_time, processed, status, event_data,
							error_message, processed_at, created_at
						FROM scheduled_events WHERE boxer_id = $1 ORDER BY event_time ASC`

	rows, err := s.db.QueryContext(ctx, query, int(boxerID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var events []*model.ScheduledEvent
	for rows.Next() {
		event := &model.ScheduledEvent{}
		err := rows.Scan(
			&event.ID, &event.BoxerID, &event.EventType, &event.EventTime,
			&event.Processed, &event.Status, &event.EventData, &event.ErrorMessage,
			&event.ProcessedAt, &event.CreatedAt)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return events, nil
}

// GetPendingEventsBeforeGameTime retrieves all unprocessed scheduled events
// that should have occurred by the given game time (inclusive). This is the hot path for worker simulation.
func (s *ScheduledEventStore) GetPendingEventsBeforeGameTime(
	ctx context.Context,
	gameTime time.Time,
	limit int,
) ([]*model.ScheduledEvent, error) {
	if s.db == nil {
		return nil, errors.New("database connection is nil")
	}

	query := `
						SELECT
							id, boxer_id, event_type, event_time, processed, status, event_data,
							error_message, processed_at, created_at
						FROM scheduled_events
						WHERE event_time <= $1 AND processed = FALSE AND status IN ('pending', 'processing')
						ORDER BY event_time ASC LIMIT $2`

	rows, err := s.db.QueryContext(ctx, query, gameTime, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var events []*model.ScheduledEvent
	for rows.Next() {
		event := &model.ScheduledEvent{}
		err := rows.Scan(
			&event.ID, &event.BoxerID, &event.EventType, &event.EventTime,
			&event.Processed, &event.Status, &event.EventData, &event.ErrorMessage,
			&event.ProcessedAt, &event.CreatedAt)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return events, nil
}

// MarkAsProcessing marks an event as currently being processed (for crash recovery tracking).
// Returns ErrAlreadyProcessed if the event was already processed or failed.
func (s *ScheduledEventStore) MarkAsProcessing(ctx context.Context, eventId domain.ScheduledEventID) error {
	if s.db == nil {
		return errors.New("database connection is nil")
	}

	if err := validateScheduledEventID(eventId); err != nil {
		return err
	}

	query := `
						UPDATE scheduled_events
						SET status = 'processing', processed_at = NULL
						WHERE id = $1 AND status IN ('pending', 'processing')`

	result, err := s.db.ExecContext(ctx, query, int(eventId))
	if err != nil {
		return err
	}

	rowsAffected, _ := result.RowsAffected()
	if rowsAffected == 0 {
		return ErrAlreadyProcessed
	}

	return nil
}

// MarkAsCompleted marks a scheduled event as successfully processed atomically.
// Returns ErrAlreadyProcessed if the event was already processed or failed.
func (s *ScheduledEventStore) MarkAsCompleted(ctx context.Context, eventId domain.ScheduledEventID) error {
	if s.db == nil {
		return errors.New("database connection is nil")
	}

	if err := validateScheduledEventID(eventId); err != nil {
		return err
	}

	query := `
						UPDATE scheduled_events
						SET processed = TRUE, status = 'completed', processed_at = CURRENT_TIMESTAMP, error_message = NULL
						WHERE id = $1 AND status IN ('pending', 'processing')`

	result, err := s.db.ExecContext(ctx, query, int(eventId))
	if err != nil {
		return err
	}

	rowsAffected, _ := result.RowsAffected()
	if rowsAffected == 0 {
		return ErrAlreadyProcessed
	}

	return nil
}

// MarkAsFailed marks a scheduled event as failed with an error message.
// This allows for debugging and potential retry mechanisms.
func (s *ScheduledEventStore) MarkAsFailed(ctx context.Context, eventId domain.ScheduledEventID, errorMessage string) error {
	if s.db == nil {
		return errors.New("database connection is nil")
	}

	if err := validateScheduledEventID(eventId); err != nil {
		return err
	}

	query := `
						UPDATE scheduled_events
						SET status = 'failed', processed_at = CURRENT_TIMESTAMP, error_message = $2
						WHERE id = $1 AND status IN ('pending', 'processing')`

	result, err := s.db.ExecContext(ctx, query, int(eventId), errorMessage)
	if err != nil {
		return err
	}

	rowsAffected, _ := result.RowsAffected()
	if rowsAffected == 0 {
		return ErrAlreadyProcessed
	}

	return nil
}

// MarkAsProcessed marks a scheduled event as processed atomically using row-level locking.
// Returns ErrAlreadyProcessed if the event was already marked as processed (idempotent operation).
// Deprecated: Use MarkAsCompleted or MarkAsFailed instead for better visibility.
func (s *ScheduledEventStore) MarkAsProcessed(ctx context.Context, eventId domain.ScheduledEventID) error {
	return s.MarkAsCompleted(ctx, eventId)
}

// GetFailedEvents retrieves all events that have failed processing for debugging/monitoring.
func (s *ScheduledEventStore) GetFailedEvents(ctx context.Context, limit int) ([]*model.ScheduledEvent, error) {
	if s.db == nil {
		return nil, errors.New("database connection is nil")
	}

	query := `
						SELECT
							id, boxer_id, event_type, event_time, processed, status, event_data,
							error_message, processed_at, created_at
						FROM scheduled_events
						WHERE status = 'failed'
						ORDER BY processed_at DESC
						LIMIT $1`

	rows, err := s.db.QueryContext(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var events []*model.ScheduledEvent
	for rows.Next() {
		event := &model.ScheduledEvent{}
		err := rows.Scan(
			&event.ID, &event.BoxerID, &event.EventType, &event.EventTime,
			&event.Processed, &event.Status, &event.EventData, &event.ErrorMessage,
			&event.ProcessedAt, &event.CreatedAt)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return events, nil
}

// GetProcessingEvents retrieves all events currently in 'processing' state (for crash recovery).
func (s *ScheduledEventStore) GetProcessingEvents(ctx context.Context) ([]*model.ScheduledEvent, error) {
	if s.db == nil {
		return nil, errors.New("database connection is nil")
	}

	query := `
						SELECT
							id, boxer_id, event_type, event_time, processed, status, event_data,
							error_message, processed_at, created_at
						FROM scheduled_events
						WHERE status = 'processing'
						ORDER BY created_at ASC`

	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var events []*model.ScheduledEvent
	for rows.Next() {
		event := &model.ScheduledEvent{}
		err := rows.Scan(
			&event.ID, &event.BoxerID, &event.EventType, &event.EventTime,
			&event.Processed, &event.Status, &event.EventData, &event.ErrorMessage,
			&event.ProcessedAt, &event.CreatedAt)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return events, nil
}

// ResetToPending resets an event from 'processing' state back to 'pending' for crash recovery.
func (s *ScheduledEventStore) ResetToPending(ctx context.Context, eventId domain.ScheduledEventID) error {
	if s.db == nil {
		return errors.New("database connection is nil")
	}

	if err := validateScheduledEventID(eventId); err != nil {
		return err
	}

	query := "UPDATE scheduled_events SET status = 'pending', processed_at = NULL WHERE id = $1 AND status = 'processing'"

	result, err := s.db.ExecContext(ctx, query, int(eventId))
	if err != nil {
		return err
	}

	rowsAffected, _ := result.RowsAffected()
	if rowsAffected == 0 {
		return ErrEventNotFound
	}

	return nil
}

// CreateAndProcessIfPastTime creates a new scheduled event and immediately marks it as processed
// if the specified time is less than or equal to current game time (for instant completion testing scenarios).
func (s *ScheduledEventStore) CreateAndProcessIfPastTime(
	ctx context.Context,
	boxerID domain.BoxerID,
	eventType model.EventType,
	eventTime time.Time,
	data []byte, // JSONB data as raw bytes
) (*model.ScheduledEvent, error) {
	if s.db == nil {
		return nil, errors.New("database connection is nil")
	}

	if err := storeValidateBoxerIDForEvent(boxerID); err != nil {
		return nil, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }() // Will be ignored if committed

	insertQuery := `
						INSERT INTO scheduled_events (boxer_id, event_type, event_time, processed, status, event_data, created_at)
						VALUES ($1, $2, $3, FALSE, 'pending', COALESCE($4::bytea, 'null'::jsonb), CURRENT_TIMESTAMP)
						RETURNING id`

	var eventId int
	err = tx.QueryRowContext(ctx, insertQuery, int(boxerID), eventType, eventTime, data).Scan(&eventId)
	if err != nil {
		return nil, ErrFailedToInsert
	}

	event := &model.ScheduledEvent{
		ID:        eventId,
		BoxerID:   int(boxerID),
		EventType: eventType,
		EventTime: eventTime,
		Status:    model.EventStatusPending,
		CreatedAt: time.Now(),
	}

	err = tx.Commit()
	if err != nil {
		return nil, err
	}

	return event, nil
}

// DeleteByBoxerID deletes all scheduled events for a specific boxer. Used for cleanup when boxing is deleted.
func (s *ScheduledEventStore) DeleteByBoxerID(ctx context.Context, boxerID domain.BoxerID) error {
	if s.db == nil {
		return errors.New("database connection is nil")
	}

	if err := storeValidateBoxerIDForEvent(boxerID); err != nil {
		return err
	}

	query := "DELETE FROM scheduled_events WHERE boxer_id = $1"
	_, err := s.db.ExecContext(ctx, query, int(boxerID))
	return err
}

// GetPendingByBoxerIDAndType returns pending unprocessed events for a boxer filtered by event type.
// This is used to check if a boxer has active rest periods before allowing new training sessions.
func (s *ScheduledEventStore) GetPendingByBoxerIDAndType(ctx context.Context, boxerID domain.BoxerID, eventType model.EventType) ([]*model.ScheduledEvent, error) {
	if s.db == nil {
		return nil, errors.New("database connection is nil")
	}

	if err := storeValidateBoxerIDForEvent(boxerID); err != nil {
		return nil, err
	}

	query := `
							SELECT
								id, boxer_id, event_type, event_time, processed, status, event_data,
								error_message, processed_at, created_at
							FROM scheduled_events
							WHERE boxer_id = $1
							AND event_type = $2
							AND processed = FALSE
							AND status IN ('pending', 'processing')
							ORDER BY event_time ASC`

	rows, err := s.db.QueryContext(ctx, query, int(boxerID), eventType)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var events []*model.ScheduledEvent
	for rows.Next() {
		event := &model.ScheduledEvent{}
		err := rows.Scan(
			&event.ID, &event.BoxerID, &event.EventType, &event.EventTime,
			&event.Processed, &event.Status, &event.EventData, &event.ErrorMessage,
			&event.ProcessedAt, &event.CreatedAt)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return events, nil
}

// EnsureDevelopmentEvents is the idempotent top-up for the MAT-183
// development chain: every AI boxer (one with a persona) gets a pending
// development event if it has none pending/processing. First-fire times are
// staggered by boxer id across the period so the wave stays inside the
// worker's per-tick budget. Returns the number of events created.
func (s *ScheduledEventStore) EnsureDevelopmentEvents(ctx context.Context, now time.Time, period time.Duration) (int64, error) {
	if s.db == nil {
		return 0, errors.New("database connection is nil")
	}

	periodHours := int(period.Hours())
	if periodHours < 1 {
		periodHours = 1
	}

	result, err := s.db.ExecContext(ctx, `
		INSERT INTO scheduled_events (boxer_id, event_type, event_time, processed, status, created_at)
		SELECT b.id, 'development', $1::timestamp + make_interval(hours => mod(b.id, $2)), FALSE, 'pending', CURRENT_TIMESTAMP
		FROM personas p
		JOIN boxers b ON b.id = p.boxer_id
		WHERE b.retired_at IS NULL
		AND NOT EXISTS (
			SELECT 1 FROM scheduled_events e
			WHERE e.boxer_id = b.id
			AND e.event_type = 'development'
			AND e.status IN ('pending', 'processing')
		)`, now, periodHours)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// ScheduleDevelopmentNextTx chains the development cycle: inserts the next
// pending development event for a boxer inside the caller's transaction.
func (s *ScheduledEventStore) ScheduleDevelopmentNextTx(ctx context.Context, tx *sql.Tx, boxerID int, at time.Time) error {
	if !domain.BoxerID(boxerID).IsValid() {
		return ErrInvalidBoxerID
	}

	query := `
		INSERT INTO scheduled_events (boxer_id, event_type, event_time, processed, status, created_at)
		VALUES ($1, 'development', $2, FALSE, 'pending', CURRENT_TIMESTAMP)`

	_, err := tx.ExecContext(ctx, query, boxerID, at)
	return err
}

// EnsureConditionEvents is the idempotent top-up for the MAT-186 condition
// chain: every AI boxer (one with a persona) gets a pending condition event if
// it has none pending/processing. First-fire times are staggered by boxer id
// across the period so the wave stays inside the worker's per-tick budget.
// Returns the number of events created.
func (s *ScheduledEventStore) EnsureConditionEvents(ctx context.Context, now time.Time, interval time.Duration) (int64, error) {
	if s.db == nil {
		return 0, errors.New("database connection is nil")
	}

	intervalHours := int(interval.Hours())
	if intervalHours < 1 {
		intervalHours = 1
	}

	result, err := s.db.ExecContext(ctx, `
		INSERT INTO scheduled_events (boxer_id, event_type, event_time, processed, status, created_at)
		SELECT b.id, 'condition', $1::timestamp + make_interval(hours => mod(b.id, $2)), FALSE, 'pending', CURRENT_TIMESTAMP
		FROM personas p
		JOIN boxers b ON b.id = p.boxer_id
		WHERE NOT EXISTS (
			SELECT 1 FROM scheduled_events e
			WHERE e.boxer_id = b.id
			AND e.event_type = 'condition'
			AND e.status IN ('pending', 'processing')
		)`, now, intervalHours)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// ScheduleConditionNextTx chains the condition cycle: inserts the next pending
// condition event for a boxer inside the caller's transaction.
func (s *ScheduledEventStore) ScheduleConditionNextTx(ctx context.Context, tx *sql.Tx, boxerID int, at time.Time) error {
	if !domain.BoxerID(boxerID).IsValid() {
		return ErrInvalidBoxerID
	}

	query := `
		INSERT INTO scheduled_events (boxer_id, event_type, event_time, processed, status, created_at)
		VALUES ($1, 'condition', $2, FALSE, 'pending', CURRENT_TIMESTAMP)`

	_, err := tx.ExecContext(ctx, query, boxerID, at)
	return err
}

// CancelAIPendingTx abandons a boxer's pending AI-scheduling events (the MAT-183
// development and MAT-186 condition chains) inside the caller's transaction.
// It marks them failed — the scheduled_events status set has no 'cancelled',
// and 'failed' + an error message is the established way to stop a pending
// event — skipping the anchor event (excludeID) and any non-AI events, so a
// retirement stops future AI work without touching the fight the boxer is
// already committed to.
func (s *ScheduledEventStore) CancelAIPendingTx(ctx context.Context, tx *sql.Tx, boxerID int, excludeID int) error {
	if !domain.BoxerID(boxerID).IsValid() {
		return ErrInvalidBoxerID
	}

	query := `
		UPDATE scheduled_events
		SET status = 'failed', processed_at = CURRENT_TIMESTAMP, error_message = 'retired: boxer no longer active'
		WHERE boxer_id = $1
		AND event_type IN ('development', 'condition')
		AND status IN ('pending', 'processing')
		AND id <> $2`

	_, err := tx.ExecContext(ctx, query, boxerID, excludeID)
	return err
}

// CreateTx inserts a new scheduled event inside the caller's transaction and
// returns the generated ID on the event. It mirrors Create for use in multi-
// statement transactions (e.g. the MAT-186 condition decision effect).
func (s *ScheduledEventStore) CreateTx(ctx context.Context, tx *sql.Tx, event *model.ScheduledEvent) error {
	query := `
		INSERT INTO scheduled_events (
			boxer_id, event_type, event_time, processed, status, event_data, created_at
		) VALUES ($1, $2, $3, $4, 'pending', NULLIF($5::jsonb, '{}'::jsonb), CURRENT_TIMESTAMP)
		RETURNING id`

	err := tx.QueryRowContext(ctx, query,
		event.BoxerID, event.EventType, event.EventTime, event.Processed, event.EventData).Scan(&event.ID)
	if err != nil {
		return ErrFailedToInsert
	}
	return nil
}

// GetByFightID retrieves scheduled events for a specific fight (for cancellation cleanup).
func (s *ScheduledEventStore) GetByFightID(ctx context.Context, fightID domain.FightID) ([]*model.ScheduledEvent, error) {
	if s.db == nil {
		return nil, errors.New("database connection is nil")
	}

	if err := validateFightIDForEvent(fightID); err != nil {
		return nil, err
	}

	query := `
							SELECT
								id, boxer_id, event_type, event_time, processed, status, event_data,
								error_message, processed_at, created_at
							FROM scheduled_events
							WHERE (event_data->>'fight_id')::int = $1
							AND processed = FALSE
							AND status IN ('pending', 'processing')
							ORDER BY event_time ASC`

	rows, err := s.db.QueryContext(ctx, query, int(fightID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var events []*model.ScheduledEvent
	for rows.Next() {
		event := &model.ScheduledEvent{}
		err := rows.Scan(
			&event.ID, &event.BoxerID, &event.EventType, &event.EventTime,
			&event.Processed, &event.Status, &event.EventData, &event.ErrorMessage,
			&event.ProcessedAt, &event.CreatedAt)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return events, nil
}
