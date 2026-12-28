package store

import (
	"context"
	"time"

	"github.com/mormm/boxing/internal/model"
)

// GetWorldCalendar returns scheduled fights in [from, to] enriched with boxer
// names and a player-involved flag, ordered by scheduled_time ascending and
// capped by limit (the world fight calendar read, MAT-196). AI boxers carry a
// persona row; player_involved is true when at least one fighter has none.
func (s *FightStore) GetWorldCalendar(ctx context.Context, from, to time.Time, limit int) ([]*model.WorldCalendarFight, error) {
	if limit <= 0 {
		limit = 200
	}

	query := `
		SELECT f.id, f.boxer1_id, f.boxer2_id, f.status, f.scheduled_time, f.start_time, f.end_time,
		       f.round, b1.name AS boxer1_name, b2.name AS boxer2_name,
		       b1.nickname AS boxer1_nickname, b2.nickname AS boxer2_nickname,
		       (NOT EXISTS (SELECT 1 FROM personas p WHERE p.boxer_id = f.boxer1_id)
		        OR NOT EXISTS (SELECT 1 FROM personas p WHERE p.boxer_id = f.boxer2_id)) AS player_involved
		FROM fights f
		JOIN boxers b1 ON b1.id = f.boxer1_id
		JOIN boxers b2 ON b2.id = f.boxer2_id
		WHERE f.status = 'scheduled'
		  AND f.scheduled_time >= $1
		  AND f.scheduled_time <= $2
		ORDER BY f.scheduled_time ASC
		LIMIT $3`

	rows, err := s.db.QueryContext(ctx, query, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var fights []*model.WorldCalendarFight
	for rows.Next() {
		f := &model.WorldCalendarFight{}
		if err := rows.Scan(
			&f.ID,
			&f.Boxer1ID,
			&f.Boxer2ID,
			&f.Status,
			&f.ScheduledTime,
			&f.StartTime,
			&f.EndTime,
			&f.Round,
			&f.Boxer1Name,
			&f.Boxer2Name,
			&f.Boxer1Nickname,
			&f.Boxer2Nickname,
			&f.PlayerInvolved,
		); err != nil {
			return nil, err
		}
		fights = append(fights, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if fights == nil {
		return []*model.WorldCalendarFight{}, nil // an empty window is an empty list, not nil
	}
	return fights, nil
}
