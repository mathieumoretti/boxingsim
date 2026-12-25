package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mormm/boxing/internal/boxer"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
)

var (
	ErrInvalidBoxerID      = errors.New("invalid boxer ID")
	ErrBoxerAlreadyRetired = errors.New("store: boxer already retired")
)

// BoxerStore implements the BoxerRepository interface
type BoxerStore struct {
	db *sql.DB
}

func NewBoxerStore(db *sql.DB) *BoxerStore {
	return &BoxerStore{
		db: db,
	}
}

// validateBoxerID checks if the boxer ID is valid (> 0).
func validateBoxerID(id domain.BoxerID) error {
	if !id.IsValid() {
		return ErrInvalidBoxerID
	}
	return nil
}

// Create creates a new boxer in the database
func (s *BoxerStore) Create(ctx context.Context, boxer *model.Boxer) error {
	query := `
		INSERT INTO boxers (
			user_id, name, nickname, position_x, position_y,
			health, energy, strength, defense, agility,
			experience, level, fatigue_score, forced_rest_until,
			forced_recovery_until, next_available_at,
			wins, losses, draws, knockouts, knockdowns_suffered,
			created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16,
		           $17, $18, $19, $20, $21, $22, $23)
		RETURNING id`

	now := time.Now()
	boxer.CreatedAt = now
	boxer.UpdatedAt = now

	err := s.db.QueryRowContext(ctx, query,
		boxer.UserID, boxer.Name, boxer.Nickname, boxer.PositionX, boxer.PositionY,
		boxer.Health, boxer.Energy, boxer.Strength, boxer.Defense, boxer.Agility,
		boxer.Experience, boxer.Level, boxer.FatigueScore, boxer.ForcedRestUntil,
		boxer.ForcedRecoveryUntil, boxer.NextAvailableAt,
		boxer.Wins, boxer.Losses, boxer.Draws, boxer.Knockouts, boxer.KnockdownsSuffered,
		boxer.CreatedAt, boxer.UpdatedAt,
	).Scan(&boxer.ID)

	return err
}

// GetByID retrieves a boxer by ID
func (s *BoxerStore) GetByID(ctx context.Context, id domain.BoxerID) (*model.Boxer, error) {
	if err := validateBoxerID(id); err != nil {
		return nil, err
	}

	query := `
		SELECT id, user_id, name, nickname, position_x, position_y,
		       health, energy, strength, defense, agility,
		       experience, level, fatigue_score, forced_rest_until,
		       forced_recovery_until, next_available_at,
		       wins, losses, draws, knockouts, knockdowns_suffered,
		       created_at, updated_at, age, age_as_of, retired_at
		FROM boxers WHERE id = $1`

	row := s.db.QueryRowContext(ctx, query, int(id))

	boxer := &model.Boxer{}
	var ageAsOf sql.NullTime
	var retiredAt sql.NullTime
	err := row.Scan(
		&boxer.ID, &boxer.UserID, &boxer.Name, &boxer.Nickname, &boxer.PositionX, &boxer.PositionY,
		&boxer.Health, &boxer.Energy, &boxer.Strength, &boxer.Defense, &boxer.Agility,
		&boxer.Experience, &boxer.Level, &boxer.FatigueScore, &boxer.ForcedRestUntil,
		&boxer.ForcedRecoveryUntil, &boxer.NextAvailableAt,
		&boxer.Wins, &boxer.Losses, &boxer.Draws, &boxer.Knockouts, &boxer.KnockdownsSuffered,
		&boxer.CreatedAt, &boxer.UpdatedAt, &boxer.Age, &ageAsOf, &retiredAt,
	)
	if err != nil {
		return nil, err
	}
	if ageAsOf.Valid {
		t := ageAsOf.Time
		boxer.AgeAsOf = &t
	}
	if retiredAt.Valid {
		t := retiredAt.Time
		boxer.RetiredAt = &t
	}

	return boxer, nil
}

// ListAI returns AI boxers (those with a persona row), ordered by level DESC, name ASC.
// An empty archetype matches all archetypes.
func (s *BoxerStore) ListAI(ctx context.Context, archetype string) ([]*model.Boxer, error) {
	query := `
		SELECT b.id, b.user_id, b.name, b.nickname, b.position_x, b.position_y,
		       b.health, b.energy, b.strength, b.defense, b.agility,
		       b.experience, b.level, b.fatigue_score, b.forced_rest_until,
		       b.forced_recovery_until, b.next_available_at,
		       b.wins, b.losses, b.draws, b.knockouts, b.knockdowns_suffered,
		       b.created_at, b.updated_at, b.age, b.age_as_of, b.retired_at
		FROM boxers b
		JOIN personas p ON p.boxer_id = b.id`
	args := []any{}
	if archetype != "" {
		query += ` WHERE p.archetype = $1`
		args = append(args, archetype)
	}
	query += ` ORDER BY b.level DESC, b.name ASC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	boxers := []*model.Boxer{}
	for rows.Next() {
		boxer := &model.Boxer{}
		var ageAsOf sql.NullTime
		var retiredAt sql.NullTime
		if err := rows.Scan(
			&boxer.ID, &boxer.UserID, &boxer.Name, &boxer.Nickname, &boxer.PositionX, &boxer.PositionY,
			&boxer.Health, &boxer.Energy, &boxer.Strength, &boxer.Defense, &boxer.Agility,
			&boxer.Experience, &boxer.Level, &boxer.FatigueScore, &boxer.ForcedRestUntil,
			&boxer.ForcedRecoveryUntil, &boxer.NextAvailableAt,
			&boxer.Wins, &boxer.Losses, &boxer.Draws, &boxer.Knockouts, &boxer.KnockdownsSuffered,
			&boxer.CreatedAt, &boxer.UpdatedAt, &boxer.Age, &ageAsOf, &retiredAt,
		); err != nil {
			return nil, err
		}
		if ageAsOf.Valid {
			t := ageAsOf.Time
			boxer.AgeAsOf = &t
		}
		if retiredAt.Valid {
			t := retiredAt.Time
			boxer.RetiredAt = &t
		}
		boxers = append(boxers, boxer)
	}
	return boxers, rows.Err()
}

// GetNames returns a map from boxer ID to name for the given IDs; unknown IDs are omitted.
// Empty/nil ids returns an empty map without querying.
func (s *BoxerStore) GetNames(ctx context.Context, ids []int) (map[int]string, error) {
	names := make(map[int]string, len(ids))
	if len(ids) == 0 {
		return names, nil
	}

	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = id
	}

	query := fmt.Sprintf(`SELECT id, name FROM boxers WHERE id IN (%s)`, strings.Join(placeholders, ","))
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var id int
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		names[id] = name
	}
	return names, rows.Err()
}

// GetByIDWithLock retrieves a boxer by ID with an exclusive row lock (SELECT FOR UPDATE).
// Must be called within a transaction to properly hold the lock.
func (s *BoxerStore) GetByIDWithLock(ctx context.Context, id domain.BoxerID) (*model.Boxer, error) {
	if err := validateBoxerID(id); err != nil {
		return nil, err
	}

	query := `
		SELECT id, user_id, name, nickname, position_x, position_y,
		       health, energy, strength, defense, agility,
		       experience, level, fatigue_score, forced_rest_until,
		       wins, losses, draws, knockouts, knockdowns_suffered,
		       created_at, updated_at, age, age_as_of, retired_at
		FROM boxers WHERE id = $1
		FOR UPDATE`

	row := s.db.QueryRowContext(ctx, query, int(id))

	boxer := &model.Boxer{}
	var ageAsOf sql.NullTime
	var retiredAt sql.NullTime
	err := row.Scan(
		&boxer.ID, &boxer.UserID, &boxer.Name, &boxer.Nickname, &boxer.PositionX, &boxer.PositionY,
		&boxer.Health, &boxer.Energy, &boxer.Strength, &boxer.Defense, &boxer.Agility,
		&boxer.Experience, &boxer.Level, &boxer.FatigueScore, &boxer.ForcedRestUntil,
		&boxer.Wins, &boxer.Losses, &boxer.Draws, &boxer.Knockouts, &boxer.KnockdownsSuffered,
		&boxer.CreatedAt, &boxer.UpdatedAt, &boxer.Age, &ageAsOf, &retiredAt,
	)
	if err != nil {
		return nil, err
	}
	if ageAsOf.Valid {
		t := ageAsOf.Time
		boxer.AgeAsOf = &t
	}
	if retiredAt.Valid {
		t := retiredAt.Time
		boxer.RetiredAt = &t
	}

	return boxer, nil
}

// GetByIDWithLockTx retrieves a boxer by ID with an exclusive row lock within a transaction.
func (s *BoxerStore) GetByIDWithLockTx(ctx context.Context, tx *sql.Tx, id domain.BoxerID) (*model.Boxer, error) {
	if err := validateBoxerID(id); err != nil {
		return nil, err
	}

	query := `
		SELECT id, user_id, name, nickname, position_x, position_y,
		       health, energy, strength, defense, agility,
		       experience, level, fatigue_score, forced_rest_until,
		       wins, losses, draws, knockouts, knockdowns_suffered,
		       created_at, updated_at, age, age_as_of, retired_at
		FROM boxers WHERE id = $1
		FOR UPDATE`

	row := tx.QueryRowContext(ctx, query, int(id))

	boxer := &model.Boxer{}
	var ageAsOf sql.NullTime
	var retiredAt sql.NullTime
	err := row.Scan(
		&boxer.ID, &boxer.UserID, &boxer.Name, &boxer.Nickname, &boxer.PositionX, &boxer.PositionY,
		&boxer.Health, &boxer.Energy, &boxer.Strength, &boxer.Defense, &boxer.Agility,
		&boxer.Experience, &boxer.Level, &boxer.FatigueScore, &boxer.ForcedRestUntil,
		&boxer.Wins, &boxer.Losses, &boxer.Draws, &boxer.Knockouts, &boxer.KnockdownsSuffered,
		&boxer.CreatedAt, &boxer.UpdatedAt, &boxer.Age, &ageAsOf, &retiredAt,
	)
	if err != nil {
		return nil, err
	}
	if ageAsOf.Valid {
		t := ageAsOf.Time
		boxer.AgeAsOf = &t
	}
	if retiredAt.Valid {
		t := retiredAt.Time
		boxer.RetiredAt = &t
	}

	return boxer, nil
}

// validateUserID checks if the user ID is valid (> 0).
func validateUserID(id domain.UserID) error {
	if !id.IsValid() {
		return fmt.Errorf("invalid user ID: %d", id)
	}
	return nil
}

// GetByUserID retrieves all boxers for a user
func (s *BoxerStore) GetByUserID(ctx context.Context, userID domain.UserID) ([]*model.Boxer, error) {
	if err := validateUserID(userID); err != nil {
		return nil, err
	}

	query := `
		SELECT id, user_id, name, nickname, position_x, position_y,
		       health, energy, strength, defense, agility,
		       experience, level, fatigue_score, forced_rest_until,
		       wins, losses, draws, knockouts, knockdowns_suffered,
		       created_at, updated_at, age, age_as_of, retired_at
		FROM boxers WHERE user_id = $1 ORDER BY created_at DESC`

	rows, err := s.db.QueryContext(ctx, query, int(userID))
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = rows.Close()
	}()

	var boxers []*model.Boxer = make([]*model.Boxer, 0)
	for rows.Next() {
		boxer := &model.Boxer{}
		var ageAsOf sql.NullTime
		var retiredAt sql.NullTime
		err := rows.Scan(
			&boxer.ID, &boxer.UserID, &boxer.Name, &boxer.Nickname, &boxer.PositionX, &boxer.PositionY,
			&boxer.Health, &boxer.Energy, &boxer.Strength, &boxer.Defense, &boxer.Agility,
			&boxer.Experience, &boxer.Level, &boxer.FatigueScore, &boxer.ForcedRestUntil,
			&boxer.Wins, &boxer.Losses, &boxer.Draws, &boxer.Knockouts, &boxer.KnockdownsSuffered,
			&boxer.CreatedAt, &boxer.UpdatedAt, &boxer.Age, &ageAsOf, &retiredAt,
		)
		if err != nil {
			return nil, err
		}
		if ageAsOf.Valid {
			t := ageAsOf.Time
			boxer.AgeAsOf = &t
		}
		if retiredAt.Valid {
			t := retiredAt.Time
			boxer.RetiredAt = &t
		}
		boxers = append(boxers, boxer)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return boxers, nil
}

// Update updates a boxer's information
func (s *BoxerStore) Update(ctx context.Context, boxer *model.Boxer) error {
	query := `
		UPDATE boxers SET
			name = $1, nickname = $2, position_x = $3, position_y = $4,
			health = $5, energy = $6, strength = $7, defense = $8, agility = $9,
			experience = $10, level = $11, fatigue_score = $12, forced_rest_until = $13,
			forced_recovery_until = $14, next_available_at = $15,
			wins = $16, losses = $17, draws = $18, knockouts = $19, knockdowns_suffered = $20,
			updated_at = $21
		WHERE id = $22`

	now := time.Now()
	boxer.UpdatedAt = now

	_, err := s.db.ExecContext(ctx, query,
		boxer.Name, boxer.Nickname, boxer.PositionX, boxer.PositionY,
		boxer.Health, boxer.Energy, boxer.Strength, boxer.Defense, boxer.Agility,
		boxer.Experience, boxer.Level, boxer.FatigueScore, boxer.ForcedRestUntil,
		boxer.ForcedRecoveryUntil, boxer.NextAvailableAt,
		boxer.Wins, boxer.Losses, boxer.Draws, boxer.Knockouts, boxer.KnockdownsSuffered,
		boxer.UpdatedAt, boxer.ID,
	)

	return err
}

// UpdateTx updates a boxer's information within a transaction.
func (s *BoxerStore) UpdateTx(ctx context.Context, tx *sql.Tx, boxer *model.Boxer) error {
	query := `
		UPDATE boxers SET
			name = $1, nickname = $2, position_x = $3, position_y = $4,
			health = $5, energy = $6, strength = $7, defense = $8, agility = $9,
			experience = $10, level = $11, fatigue_score = $12, forced_rest_until = $13,
			forced_recovery_until = $14, next_available_at = $15,
			wins = $16, losses = $17, draws = $18, knockouts = $19, knockdowns_suffered = $20,
			updated_at = $21
		WHERE id = $22`

	now := time.Now()
	boxer.UpdatedAt = now

	_, err := tx.ExecContext(ctx, query,
		boxer.Name, boxer.Nickname, boxer.PositionX, boxer.PositionY,
		boxer.Health, boxer.Energy, boxer.Strength, boxer.Defense, boxer.Agility,
		boxer.Experience, boxer.Level, boxer.FatigueScore, boxer.ForcedRestUntil,
		boxer.ForcedRecoveryUntil, boxer.NextAvailableAt,
		boxer.Wins, boxer.Losses, boxer.Draws, boxer.Knockouts, boxer.KnockdownsSuffered,
		boxer.UpdatedAt, boxer.ID,
	)

	return err
}

// SetStatsTx applies a development evaluation's stat changes (MAT-183)
// within the caller's transaction. Values must already be clamped to [0,100].
func (s *BoxerStore) SetStatsTx(ctx context.Context, tx *sql.Tx, boxerID domain.BoxerID, strength, defense, agility float64) error {
	if err := validateBoxerID(boxerID); err != nil {
		return err
	}

	query := `
		UPDATE boxers
		SET strength = $2, defense = $3, agility = $4, updated_at = NOW()
		WHERE id = $1`

	result, err := tx.ExecContext(ctx, query, int(boxerID), strength, defense, agility)
	if err != nil {
		return err
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetRetiredAtTx atomically records a boxer's retirement (MAT-187) within the
// caller's transaction. The WHERE retired_at IS NULL guard makes it an
// idempotent claim: a boxer that already retired returns ErrBoxerAlreadyRetired
// and changes nothing.
func (s *BoxerStore) SetRetiredAtTx(ctx context.Context, tx *sql.Tx, boxerID int, at time.Time) error {
	query := `
		UPDATE boxers
		SET retired_at = $2, updated_at = $3
		WHERE id = $1 AND retired_at IS NULL`

	// retired_at is TIMESTAMPTZ (boxer-state, like next_available_at) while
	// updated_at is naive TIMESTAMP: two params, one per column type.
	result, err := tx.ExecContext(ctx, query, boxerID, at, at)
	if err != nil {
		return err
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrBoxerAlreadyRetired
	}
	return nil
}

// Delete deletes a boxer by ID
func (s *BoxerStore) Delete(ctx context.Context, id domain.BoxerID) error {
	if err := validateBoxerID(id); err != nil {
		return err
	}

	query := "DELETE FROM boxers WHERE id = $1"
	_, err := s.db.ExecContext(ctx, query, int(id))
	return err
}

// UpdateFightResult atomically updates fight statistics for two boxers
func (s *BoxerStore) UpdateFightResult(
	ctx context.Context,
	boxer1ID, boxer2ID domain.BoxerID,
	result boxer.FightResult,
) error {
	if err := validateBoxerID(boxer1ID); err != nil {
		return err
	}
	if err := validateBoxerID(boxer2ID); err != nil {
		return err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	// Build update query for boxer 1
	var boxer1SQL string
	var boxer1Args []interface{}

	if result.IsDraw {
		boxer1SQL = "UPDATE boxers SET draws = draws + $1, updated_at = $2 WHERE id = $3"
		boxer1Args = []interface{}{1, time.Now(), int(boxer1ID)}
	} else if result.Boxer1Wins {
		boxer1SQL = "UPDATE boxers SET wins = wins + 1"
		if result.IsKnockout {
			boxer1SQL += ", knockouts = knockouts + 1"
		}
		boxer1SQL += ", updated_at = $1 WHERE id = $2"
		boxer1Args = []interface{}{time.Now(), int(boxer1ID)}
	} else {
		boxer1SQL = "UPDATE boxers SET losses = losses + 1"
		if result.Boxer1Knockdowned {
			boxer1SQL += ", knockdowns_suffered = knockdowns_suffered + 1"
		}
		boxer1SQL += ", updated_at = $1 WHERE id = $2"
		boxer1Args = []interface{}{time.Now(), int(boxer1ID)}
	}

	// Execute boxer 1 update
	_, err = tx.ExecContext(ctx, boxer1SQL, boxer1Args...)
	if err != nil {
		return err
	}

	// Build update query for boxer 2
	var boxer2SQL string
	var boxer2Args []interface{}

	if result.IsDraw {
		boxer2SQL = "UPDATE boxers SET draws = draws + $1, updated_at = $2 WHERE id = $3"
		boxer2Args = []interface{}{1, time.Now(), int(boxer2ID)}
	} else if !result.Boxer1Wins { // boxer 2 wins
		boxer2SQL = "UPDATE boxers SET wins = wins + 1"
		if result.IsKnockout {
			boxer2SQL += ", knockouts = knockouts + 1"
		}
		boxer2SQL += ", updated_at = $1 WHERE id = $2"
		boxer2Args = []interface{}{time.Now(), int(boxer2ID)}
	} else {
		boxer2SQL = "UPDATE boxers SET losses = losses + 1"
		if result.Boxer2Knockdowned {
			boxer2SQL += ", knockdowns_suffered = knockdowns_suffered + 1"
		}
		boxer2SQL += ", updated_at = $1 WHERE id = $2"
		boxer2Args = []interface{}{time.Now(), int(boxer2ID)}
	}

	// Execute boxer 2 update
	_, err = tx.ExecContext(ctx, boxer2SQL, boxer2Args...)
	if err != nil {
		return err
	}

	return tx.Commit()
}
