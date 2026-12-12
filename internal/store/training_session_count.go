package store

import (
	"context"
	"time"

	"github.com/mormm/boxing/internal/domain"
)

// CountCompletedBetween returns the number of a boxer's completed training
// sessions in [from, to) — used by the development engine (MAT-183) as the
// per-period training boost input.
func (s *TrainingSessionStore) CountCompletedBetween(ctx context.Context, boxerID domain.BoxerID, from, to time.Time) (int, error) {
	if err := storeValidateBoxerID(boxerID); err != nil {
		return 0, err
	}

	var count int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM training_sessions
		WHERE boxer_id = $1
		AND status = 'completed'
		AND completed_at >= $2
		AND completed_at < $3`,
		int(boxerID), from, to).Scan(&count)
	if err != nil {
		return 0, err
	}
	return count, nil
}
