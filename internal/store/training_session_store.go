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
	ErrTrainingSessionNotFound   = errors.New("training session not found")
	ErrTrainingTypeNotFound      = errors.New("training type not found")
	ErrTrainingSessionNotPending = errors.New("training session is not in pending status")
	ErrInvalidTrainingSessionID  = errors.New("invalid training session ID")
)

func validateTrainingSessionID(id domain.TrainingSessionID) error {
	if !id.IsValid() {
		return fmt.Errorf("%w: %d", ErrInvalidTrainingSessionID, id)
	}
	return nil
}

// storeValidateBoxerID validates a boxer ID for use in training session operations
func storeValidateBoxerID(id domain.BoxerID) error {
	if !id.IsValid() {
		return fmt.Errorf("%w: %d", ErrInvalidBoxerID, id)
	}
	return nil
}

// TrainingSessionStore implements CRUD operations for training sessions
type TrainingSessionStore struct {
	db *sql.DB
}

// NewTrainingSessionStore creates a new TrainingSessionStore instance
func NewTrainingSessionStore(db *sql.DB) *TrainingSessionStore {
	return &TrainingSessionStore{db: db}
}

// TrainingTypeStore implements CRUD operations for training types (reference data)
type TrainingTypeStore struct {
	db *sql.DB
}

// NewTrainingTypeStore creates a new TrainingTypeStore instance
func NewTrainingTypeStore(db *sql.DB) *TrainingTypeStore {
	return &TrainingTypeStore{db: db}
}

// ==================== TrainingTypeStore Methods ====================

// GetAll retrieves all training types
func (s *TrainingTypeStore) GetAll(ctx context.Context) ([]*model.TrainingType, error) {
	if s.db == nil {
		return nil, errors.New("database connection is nil")
	}

	query := `
		SELECT id, name, description, strength_gain_factor, defense_gain_factor,
		       agility_gain_factor, energy_cost, created_at, updated_at
		FROM training_types
		ORDER BY name`

	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var types []*model.TrainingType
	for rows.Next() {
		t := &model.TrainingType{}
		err := rows.Scan(
			&t.ID, &t.Name, &t.Description, &t.StrengthGainFactor, &t.DefenseGainFactor,
			&t.AgilityGainFactor, &t.EnergyCost, &t.CreatedAt, &t.UpdatedAt)
		if err != nil {
			return nil, err
		}
		types = append(types, t)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return types, nil
}

// GetByID retrieves a training type by ID
func (s *TrainingTypeStore) GetByID(ctx context.Context, id domain.TrainingTypeID) (*model.TrainingType, error) {
	if s.db == nil {
		return nil, errors.New("database connection is nil")
	}

	query := `
		SELECT id, name, description, strength_gain_factor, defense_gain_factor,
		       agility_gain_factor, energy_cost, created_at, updated_at
		FROM training_types WHERE id = $1`

	t := &model.TrainingType{}
	err := s.db.QueryRowContext(ctx, query, int(id)).Scan(
		&t.ID, &t.Name, &t.Description, &t.StrengthGainFactor, &t.DefenseGainFactor,
		&t.AgilityGainFactor, &t.EnergyCost, &t.CreatedAt, &t.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrTrainingTypeNotFound
	}
	if err != nil {
		return nil, err
	}

	return t, nil
}

// GetName retrieves a training type by name
func (s *TrainingTypeStore) GetByName(ctx context.Context, name string) (*model.TrainingType, error) {
	if s.db == nil {
		return nil, errors.New("database connection is nil")
	}

	query := `
		SELECT id, name, description, strength_gain_factor, defense_gain_factor,
		       agility_gain_factor, energy_cost, created_at, updated_at
		FROM training_types WHERE name = $1`

	t := &model.TrainingType{}
	err := s.db.QueryRowContext(ctx, query, name).Scan(
		&t.ID, &t.Name, &t.Description, &t.StrengthGainFactor, &t.DefenseGainFactor,
		&t.AgilityGainFactor, &t.EnergyCost, &t.CreatedAt, &t.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrTrainingTypeNotFound
	}
	if err != nil {
		return nil, err
	}

	return t, nil
}

// ==================== TrainingSessionStore Methods ====================

// GetByID retrieves a training session by ID with optional joins
func (s *TrainingSessionStore) GetByID(ctx context.Context, id domain.TrainingSessionID) (*model.TrainingSession, error) {
	if s.db == nil {
		return nil, errors.New("database connection is nil")
	}

	if err := validateTrainingSessionID(id); err != nil {
		return nil, err
	}

	query := `
		SELECT ts.id, ts.boxer_id, ts.training_type_id, ts.scheduled_event_id,
		       ts.duration_hours, ts.planned_strength_gain, ts.planned_defense_gain,
		       ts.planned_agility_gain, ts.status, ts.scheduled_completion_time, ts.completed_at,
		       ts.created_at, ts.updated_at
		FROM training_sessions ts
		WHERE ts.id = $1`

	session := &model.TrainingSession{}
	err := s.db.QueryRowContext(ctx, query, int(id)).Scan(
		&session.ID, &session.BoxerID, &session.TrainingTypeID, &session.ScheduledEventID,
		&session.DurationHours, &session.PlannedStrengthGain, &session.PlannedDefenseGain,
		&session.PlannedAgilityGain, &session.Status, &session.ScheduledCompletionTime, &session.CompletedAt,
		&session.CreatedAt, &session.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrTrainingSessionNotFound
	}
	if err != nil {
		return nil, err
	}

	return session, nil
}

// GetByIDWithLock retrieves a training session by ID with an exclusive row lock (SELECT FOR UPDATE).
// Must be called within a transaction to properly hold the lock.
func (s *TrainingSessionStore) GetByIDWithLock(ctx context.Context, id domain.TrainingSessionID) (*model.TrainingSession, error) {
	if s.db == nil {
		return nil, errors.New("database connection is nil")
	}

	if err := validateTrainingSessionID(id); err != nil {
		return nil, err
	}

	query := `
		SELECT ts.id, ts.boxer_id, ts.training_type_id, ts.scheduled_event_id,
		       ts.duration_hours, ts.planned_strength_gain, ts.planned_defense_gain,
		       ts.planned_agility_gain, ts.status, ts.scheduled_completion_time, ts.completed_at,
		       ts.created_at, ts.updated_at
		FROM training_sessions ts
		WHERE ts.id = $1
		FOR UPDATE`

	session := &model.TrainingSession{}
	err := s.db.QueryRowContext(ctx, query, int(id)).Scan(
		&session.ID, &session.BoxerID, &session.TrainingTypeID, &session.ScheduledEventID,
		&session.DurationHours, &session.PlannedStrengthGain, &session.PlannedDefenseGain,
		&session.PlannedAgilityGain, &session.Status, &session.ScheduledCompletionTime, &session.CompletedAt,
		&session.CreatedAt, &session.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrTrainingSessionNotFound
	}
	if err != nil {
		return nil, err
	}

	return session, nil
}

// GetByIDWithLockTx retrieves a training session by ID with an exclusive row lock within a transaction.
func (s *TrainingSessionStore) GetByIDWithLockTx(ctx context.Context, tx *sql.Tx, id domain.TrainingSessionID) (*model.TrainingSession, error) {
	if tx == nil {
		return nil, errors.New("transaction is nil")
	}

	if err := validateTrainingSessionID(id); err != nil {
		return nil, err
	}

	query := `
		SELECT ts.id, ts.boxer_id, ts.training_type_id, ts.scheduled_event_id,
		       ts.duration_hours, ts.planned_strength_gain, ts.planned_defense_gain,
		       ts.planned_agility_gain, ts.status, ts.scheduled_completion_time, ts.completed_at,
		       ts.created_at, ts.updated_at
		FROM training_sessions ts
		WHERE ts.id = $1
		FOR UPDATE`

	session := &model.TrainingSession{}
	err := tx.QueryRowContext(ctx, query, int(id)).Scan(
		&session.ID, &session.BoxerID, &session.TrainingTypeID, &session.ScheduledEventID,
		&session.DurationHours, &session.PlannedStrengthGain, &session.PlannedDefenseGain,
		&session.PlannedAgilityGain, &session.Status, &session.ScheduledCompletionTime, &session.CompletedAt,
		&session.CreatedAt, &session.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrTrainingSessionNotFound
	}
	if err != nil {
		return nil, err
	}

	return session, nil
}

// GetByIDWithType retrieves a training session by ID with joined training type data
func (s *TrainingSessionStore) GetByIDWithType(ctx context.Context, id domain.TrainingSessionID) (*model.TrainingSession, error) {
	session, err := s.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	trainingType, err := (&TrainingTypeStore{db: s.db}).GetByID(ctx, domain.TrainingTypeID(session.TrainingTypeID))
	if err != nil {
		return nil, err
	}

	session.TrainingType = trainingType
	return session, nil
}

// GetPendingByBoxerID retrieves all pending training sessions for a boxer
func (s *TrainingSessionStore) GetPendingByBoxerID(ctx context.Context, boxerID domain.BoxerID) ([]*model.TrainingSession, error) {
	if s.db == nil {
		return nil, errors.New("database connection is nil")
	}

	if err := storeValidateBoxerID(boxerID); err != nil {
		return nil, err
	}

	query := `
		SELECT ts.id, ts.boxer_id, ts.training_type_id, ts.scheduled_event_id,
		       ts.duration_hours, ts.planned_strength_gain, ts.planned_defense_gain,
		       ts.planned_agility_gain, ts.status, ts.scheduled_completion_time, ts.completed_at,
		       ts.created_at, ts.updated_at
		FROM training_sessions ts
		WHERE ts.boxer_id = $1 AND ts.status = 'pending'
		ORDER BY ts.created_at ASC`

	rows, err := s.db.QueryContext(ctx, query, int(boxerID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var sessions []*model.TrainingSession
	for rows.Next() {
		session := &model.TrainingSession{}
		err := rows.Scan(
			&session.ID, &session.BoxerID, &session.TrainingTypeID, &session.ScheduledEventID,
			&session.DurationHours, &session.PlannedStrengthGain, &session.PlannedDefenseGain,
			&session.PlannedAgilityGain, &session.Status, &session.ScheduledCompletionTime, &session.CompletedAt,
			&session.CreatedAt, &session.UpdatedAt)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, session)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return sessions, nil
}

// GetDueBeforeGameTime retrieves training sessions that should be processed by the given game time.
// This is the hot path for worker simulation - it joins with scheduled_events to find sessions due.
func (s *TrainingSessionStore) GetDueBeforeGameTime(
	ctx context.Context,
	gameTime time.Time,
	limit int,
) ([]*model.TrainingSession, error) {
	if s.db == nil {
		return nil, errors.New("database connection is nil")
	}

	query := `
		SELECT ts.id, ts.boxer_id, ts.training_type_id, ts.scheduled_event_id,
		       ts.duration_hours, ts.planned_strength_gain, ts.planned_defense_gain,
		       ts.planned_agility_gain, ts.status, ts.scheduled_completion_time, ts.completed_at,
		       ts.created_at, ts.updated_at
		FROM training_sessions ts
		JOIN scheduled_events se ON ts.scheduled_event_id = se.id
		WHERE ts.status = 'pending'
		  AND se.event_time <= $1
		  AND NOT se.processed
		ORDER BY se.event_time ASC
		LIMIT $2`

	rows, err := s.db.QueryContext(ctx, query, gameTime, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var sessions []*model.TrainingSession
	for rows.Next() {
		session := &model.TrainingSession{}
		err := rows.Scan(
			&session.ID, &session.BoxerID, &session.TrainingTypeID, &session.ScheduledEventID,
			&session.DurationHours, &session.PlannedStrengthGain, &session.PlannedDefenseGain,
			&session.PlannedAgilityGain, &session.Status, &session.ScheduledCompletionTime, &session.CompletedAt,
			&session.CreatedAt, &session.UpdatedAt)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, session)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return sessions, nil
}

// Create inserts a new training session and returns the generated ID
func (s *TrainingSessionStore) Create(ctx context.Context, session *model.TrainingSession) error {
	if s.db == nil {
		return errors.New("database connection is nil")
	}

	query := `
		INSERT INTO training_sessions (
			boxer_id, training_type_id, scheduled_event_id,
			duration_hours, planned_strength_gain, planned_defense_gain,
			planned_agility_gain, status, scheduled_completion_time, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, 'pending', $8, $9, $10)
		RETURNING id`

	now := time.Now()
	session.CreatedAt = now
	session.UpdatedAt = now
	session.Status = model.TrainingSessionPending

	err := s.db.QueryRowContext(ctx, query,
		session.BoxerID, session.TrainingTypeID, session.ScheduledEventID,
		session.DurationHours, session.PlannedStrengthGain, session.PlannedDefenseGain,
		session.PlannedAgilityGain, session.ScheduledCompletionTime, now, now).Scan(&session.ID)

	return err
}

// CreateTx inserts a new pending training session inside the caller's
// transaction and returns the generated ID on the session. It mirrors Create
// for use in multi-statement transactions (e.g. the MAT-186 condition decision
// effect).
func (s *TrainingSessionStore) CreateTx(ctx context.Context, tx *sql.Tx, session *model.TrainingSession) error {
	query := `
		INSERT INTO training_sessions (
			boxer_id, training_type_id, scheduled_event_id,
			duration_hours, planned_strength_gain, planned_defense_gain,
			planned_agility_gain, status, scheduled_completion_time, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, 'pending', $8, $9, $10)
		RETURNING id`

	now := time.Now()
	session.CreatedAt = now
	session.UpdatedAt = now
	session.Status = model.TrainingSessionPending

	err := tx.QueryRowContext(ctx, query,
		session.BoxerID, session.TrainingTypeID, session.ScheduledEventID,
		session.DurationHours, session.PlannedStrengthGain, session.PlannedDefenseGain,
		session.PlannedAgilityGain, session.ScheduledCompletionTime, now, now).Scan(&session.ID)

	return err
}

// UpdateStatus updates the status of a training session (e.g., to completed or cancelled)
func (s *TrainingSessionStore) UpdateStatus(ctx context.Context, id domain.TrainingSessionID, status model.TrainingSessionStatus) error {
	if s.db == nil {
		return errors.New("database connection is nil")
	}

	if err := validateTrainingSessionID(id); err != nil {
		return err
	}

	// First check if the session exists and is pending (only pending sessions can be updated)
	query := `
		SELECT status FROM training_sessions WHERE id = $1`

	var currentStatus string
	err := s.db.QueryRowContext(ctx, query, int(id)).Scan(&currentStatus)
	if err == sql.ErrNoRows {
		return ErrTrainingSessionNotFound
	}
	if err != nil {
		return err
	}

	// If completing a session, set completed_at timestamp
	var completedAt *time.Time
	if status == model.TrainingSessionCompleted {
		now := time.Now()
		completedAt = &now
	}

	// Update the status
	updateQuery := `
		UPDATE training_sessions
		SET status = $2, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1 AND status = 'pending'`

	if completedAt != nil {
		updateQuery = `
			UPDATE training_sessions
			SET status = $2, completed_at = $3, updated_at = CURRENT_TIMESTAMP
			WHERE id = $1 AND status = 'pending'`

		_, err = s.db.ExecContext(ctx, updateQuery, int(id), status, completedAt)
	} else {
		_, err = s.db.ExecContext(ctx, updateQuery, int(id), status)
	}

	return err
}

// MarkAsCompletedTx marks a training session as completed within a transaction.
func (s *TrainingSessionStore) MarkAsCompletedTx(ctx context.Context, tx *sql.Tx, id domain.TrainingSessionID) error {
	if tx == nil {
		return errors.New("transaction is nil")
	}

	if err := validateTrainingSessionID(id); err != nil {
		return err
	}

	query := `
		UPDATE training_sessions
		SET status = $2, completed_at = $3, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1 AND status = 'pending'`

	now := time.Now()
	result, err := tx.ExecContext(ctx, query, int(id), model.TrainingSessionCompleted, now)
	if err != nil {
		return err
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return ErrTrainingSessionNotFound
	}

	return nil
}

// GetAllPending retrieves all training sessions with pending status
func (s *TrainingSessionStore) GetAllPending(ctx context.Context) ([]*model.TrainingSession, error) {
	query := `SELECT id, boxer_id, training_type_id, scheduled_event_id,
			duration_hours, planned_strength_gain, planned_defense_gain,
			planned_agility_gain, status, scheduled_completion_time, completed_at, created_at, updated_at
		FROM training_sessions
		WHERE status = $1
		ORDER BY created_at ASC`

	rows, err := s.db.QueryContext(ctx, query, model.TrainingSessionPending)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sessions []*model.TrainingSession
	for rows.Next() {
		var session model.TrainingSession
		if err := rows.Scan(
			&session.ID,
			&session.BoxerID,
			&session.TrainingTypeID,
			&session.ScheduledEventID,
			&session.DurationHours,
			&session.PlannedStrengthGain,
			&session.PlannedDefenseGain,
			&session.PlannedAgilityGain,
			&session.Status,
			&session.ScheduledCompletionTime,
			&session.CompletedAt,
			&session.CreatedAt,
			&session.UpdatedAt,
		); err != nil {
			return nil, err
		}
		sessions = append(sessions, &session)
	}

	if err = rows.Err(); err != nil {
		return nil, err
	}

	return sessions, nil
}

// MarkAsCancelled marks a training session as cancelled
func (s *TrainingSessionStore) MarkAsCancelled(ctx context.Context, id domain.TrainingSessionID) error {
	return s.UpdateStatus(ctx, id, model.TrainingSessionCancelled)
}

// GetCompletedHistoryWithTypes retrieves completed training sessions with training type details for a boxer
// This is used by the MAT-147 Training History feature
func (s *TrainingSessionStore) GetCompletedHistoryWithTypes(ctx context.Context, boxerID domain.BoxerID) ([]model.TrainingHistoryResponse, error) {
	if s.db == nil {
		return nil, errors.New("database connection is nil")
	}

	if err := storeValidateBoxerID(boxerID); err != nil {
		return nil, err
	}

	query := `
		SELECT
			ts.id,
			ts.boxer_id,
			tt.name as training_type,
			ts.duration_hours,
			tt.energy_cost * CAST(ts.duration_hours AS INTEGER) as energy_cost,
			ts.planned_strength_gain as strength_gain,
			ts.planned_defense_gain as defense_gain,
			ts.planned_agility_gain as agility_gain,
			CAST((ts.planned_strength_gain + ts.planned_defense_gain + ts.planned_agility_gain) * ts.duration_hours * 10 AS INTEGER) as xp_gained,
			ts.completed_at
		FROM training_sessions ts
		JOIN training_types tt ON ts.training_type_id = tt.id
		WHERE ts.boxer_id = $1
		  AND ts.status = 'completed'
		ORDER BY ts.completed_at DESC`

	rows, err := s.db.QueryContext(ctx, query, int(boxerID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var history []model.TrainingHistoryResponse
	for rows.Next() {
		var h model.TrainingHistoryResponse
		err := rows.Scan(
			&h.ID,
			&h.BoxerID,
			&h.TrainingType,
			&h.DurationHours,
			&h.EnergyCost,
			&h.StrengthGain,
			&h.DefenseGain,
			&h.AgilityGain,
			&h.XPGained,
			&h.CompletedAt)
		if err != nil {
			return nil, err
		}
		history = append(history, h)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Return empty slice instead of nil for consistent JSON serialization
	if history == nil {
		return []model.TrainingHistoryResponse{}, nil
	}

	return history, nil
}

// GetStatProgression retrieves stat progression data points for a boxer's chart (MAT-147)
// Returns cumulative stat values over time based on completed training sessions
func (s *TrainingSessionStore) GetStatProgression(ctx context.Context, boxerID domain.BoxerID) (*model.StatProgressionResponse, error) {
	if s.db == nil {
		return nil, errors.New("database connection is nil")
	}

	if err := storeValidateBoxerID(boxerID); err != nil {
		return nil, err
	}

	// Get boxer's initial stats and creation time
	boxerQuery := `
		SELECT strength, defense, agility, created_at
		FROM boxers WHERE id = $1`

	var baseStrength, baseDefense, baseAgility float64
	var createdAt time.Time
	err := s.db.QueryRowContext(ctx, boxerQuery, int(boxerID)).Scan(
		&baseStrength, &baseDefense, &baseAgility, &createdAt)
	if err == sql.ErrNoRows {
		return &model.StatProgressionResponse{Points: []model.StatProgressionPoint{}}, nil
	}
	if err != nil {
		return nil, err
	}

	// Get all completed training sessions ordered by completion time
	query := `
		SELECT
			ts.planned_strength_gain,
			ts.planned_defense_gain,
			ts.planned_agility_gain,
			ts.completed_at
		FROM training_sessions ts
		WHERE ts.boxer_id = $1
		  AND ts.status = 'completed'
		ORDER BY ts.completed_at ASC`

	rows, err := s.db.QueryContext(ctx, query, int(boxerID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	// Build cumulative stat progression points
	var points []model.StatProgressionPoint

	// Add initial point (boxer creation)
	points = append(points, model.StatProgressionPoint{
		Date:     createdAt,
		Strength: baseStrength,
		Defense:  baseDefense,
		Agility:  baseAgility,
	})

	// Accumulate gains from each completed session
	cumulativeSTR := baseStrength
	cumulativeDEF := baseDefense
	cumulativeAGI := baseAgility

	for rows.Next() {
		var strGain, defGain, agiGain float64
		var completedAt time.Time

		err := rows.Scan(&strGain, &defGain, &agiGain, &completedAt)
		if err != nil {
			return nil, err
		}

		// Update cumulative stats
		cumulativeSTR += strGain
		cumulativeDEF += defGain
		cumulativeAGI += agiGain

		// Add point for this training session
		points = append(points, model.StatProgressionPoint{
			Date:     completedAt,
			Strength: cumulativeSTR,
			Defense:  cumulativeDEF,
			Agility:  cumulativeAGI,
		})
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &model.StatProgressionResponse{Points: points}, nil
}
