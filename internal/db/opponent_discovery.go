package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mormm/boxing/internal/availability"
	"github.com/mormm/boxing/internal/model"
)

var ErrNoOpponentsFound = errors.New("no opponents found matching criteria")

// OpponentFilter defines filtering criteria for opponent discovery.
type OpponentFilter struct {
	BoxerID        int     // Filter opponents for this boxer
	MinLevel       int     // Minimum opponent level (default: boxer.Lvl - 3)
	MaxLevel       int     // Maximum opponent level (default: boxer.Lvl + 3)
	IncludeAI      bool    // Include AI fighters (default: true)
	ExcludeOwned   bool    // Exclude player-owned boxers (default: true)
	AvailableOnly  bool    // Not currently in fight (default: true)
	HealthyOnly    bool    // Health > threshold (default: true, threshold=30)
	MinHealth      float64 // Minimum health threshold (default: 30)
	MaxResults     int     // Limit results (default: 50)
	PreferRankings bool    // Sort by ranking tier proximity
	// Now is the current game time. It gates the availability condition clauses
	// (forced rest/recovery deadlines, fatigue) and the is_active_rest flag —
	// never wall-clock (MAT-191/MAT-209). Zero disables them; callers that set
	// AvailableOnly must supply it.
	Now time.Time
}

// ApplyDefaults sets default values for unset filter fields based on the boxer's stats.
// If MinLevel equals MaxLevel and both are non-zero, treats it as a +/- range around boxer level.
func (f *OpponentFilter) ApplyDefaults(boxerLevel int, defaultMinHealth float64) {
	// Check if MinLevel and MaxLevel were set to the same value (indicating a +/- range)
	if f.MinLevel > 0 && f.MinLevel == f.MaxLevel {
		// Treat as level range: boxerLevel +/- MinLevel
		rangeValue := f.MinLevel
		f.MinLevel = boxerLevel - rangeValue
		if f.MinLevel < 1 {
			f.MinLevel = 1
		}
		f.MaxLevel = boxerLevel + rangeValue
	} else {
		// Apply defaults if MinLevel or MaxLevel not set
		if f.MinLevel == 0 {
			f.MinLevel = boxerLevel - 3
			if f.MinLevel < 1 {
				f.MinLevel = 1
			}
		}
		if f.MaxLevel == 0 {
			f.MaxLevel = boxerLevel + 3
		}
	}
	// Note: boolean fields (IncludeAI, ExcludeOwned, etc.) are not defaulted here
	// to allow explicit false values from the caller. Defaults should be set in handler.
	if f.MinHealth == 0 {
		f.MinHealth = defaultMinHealth
	}
	if f.MaxResults == 0 {
		f.MaxResults = 50
	}
}

// RankedOpponent represents a boxer with ranking and matchability information.
type RankedOpponent struct {
	Boxer           *model.Boxer `json:"boxer"`
	Rank            int          `json:"rank,omitempty"`          // Ranking position if available
	RankingScore    float64      `json:"ranking_score,omitempty"` // Score used for ranking
	LevelDifference int          `json:"level_difference"`        // Difference from requesting boxer's level
	IsAI            bool         `json:"is_ai"`                   // True if user_id is null (AI fighter)
	IsActiveRest    bool         `json:"is_active_rest"`          // True if currently resting
}

// FindOpponents retrieves available opponents for a boxer with intelligent filtering.
// This replaces the naive GetAvailableOpponents which returned all boxers without filtering.
func FindOpponents(db *sql.DB, boxerID int, filter OpponentFilter) ([]*RankedOpponent, error) {
	// Get the requesting boxer's level first to apply defaults and avoid correlated subqueries (MAT-132)
	boxer, err := GetBoxerByID(db, boxerID)
	if err != nil {
		return nil, err
	}

	// Apply defaults based on boxer's level
	filter.ApplyDefaults(boxer.Level, 30.0)

	// Build query with filters - pass boxerLevel as parameter to avoid correlated subqueries (MAT-132)
	query, params := buildOpponentQuery(filter, boxer.Level)

	rows, err := db.Query(query, params...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	opponents := []*RankedOpponent{}
	for rows.Next() {
		opponent := &RankedOpponent{Boxer: &model.Boxer{}}
		err := rows.Scan(
			&opponent.Boxer.ID,
			&opponent.Boxer.UserID,
			&opponent.Boxer.Name,
			&opponent.Boxer.Nickname,
			&opponent.Boxer.PositionX,
			&opponent.Boxer.PositionY,
			&opponent.Boxer.Health,
			&opponent.Boxer.Energy,
			&opponent.Boxer.Strength,
			&opponent.Boxer.Defense,
			&opponent.Boxer.Agility,
			&opponent.Boxer.Experience,
			&opponent.Boxer.Level,
			&opponent.Boxer.FatigueScore,
			&opponent.Boxer.Wins,
			&opponent.Boxer.Losses,
			&opponent.Boxer.Draws,
			&opponent.Boxer.Knockouts,
			&opponent.Boxer.KnockdownsSuffered,
			&opponent.Boxer.CreatedAt,
			&opponent.Boxer.UpdatedAt,
			&opponent.LevelDifference,
			&opponent.IsActiveRest,
		)
		if err != nil {
			return nil, err
		}

		// Determine if this is an AI fighter (user_id is null/0)
		opponent.IsAI = opponent.Boxer.UserID == 0

		opponents = append(opponents, opponent)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(opponents) == 0 {
		return nil, ErrNoOpponentsFound
	}

	return opponents, nil
}

// buildOpponentQuery constructs the SQL query based on filter criteria.
// boxerLevel is passed as a parameter to avoid correlated subqueries (MAT-132 performance fix).
func buildOpponentQuery(filter OpponentFilter, boxerLevel int) (string, []any) {
	var params []any

	// $1 — current game time for the is_active_rest flag (MAT-191); nil when
	// unset so the EXISTS subquery skips the comparison. Game time only, never
	// wall-clock NOW() (MAT-209 class bug).
	params = append(params, any(nil))
	if !filter.Now.IsZero() {
		params[0] = filter.Now
	}

	// Add base parameters
	params = append(params, filter.BoxerID) // $2 - boxerID for exclusion
	params = append(params, boxerLevel)     // $3 - boxer's level for level_difference calculation (MAT-132)
	boxerIDParam := "$2"
	boxerLevelParam := "$3"

	params = append(params, filter.MinLevel) // $4 - min level
	minLevelParam := "$4"

	params = append(params, filter.MaxLevel) // $5 - max level
	maxLevelParam := "$5"

	var whereClauses []string

	// Exclude the requesting boxer
	whereClauses = append(whereClauses, "b.id != "+boxerIDParam)

	// Exclude retired boxers (MAT-187)
	whereClauses = append(whereClauses, "b.retired_at IS NULL")

	// Exclude player-owned boxers (same user_id)
	if filter.ExcludeOwned {
		whereClauses = append(whereClauses, "b.user_id != (SELECT user_id FROM boxers WHERE id = "+boxerIDParam+")")
	}

	// Filter by level range
	whereClauses = append(whereClauses, "b.level >= "+minLevelParam+" AND b.level <= "+maxLevelParam)

	// Filter by health
	if filter.HealthyOnly {
		params = append(params, filter.MinHealth) // min health (if needed)
		minHealthParam := fmt.Sprintf("$%d", len(params))
		whereClauses = append(whereClauses, "b.health > "+minHealthParam)
	}

	// Exclude boxers currently in fights
	if filter.AvailableOnly {
		whereClauses = append(whereClauses, `
			NOT EXISTS (
				SELECT 1 FROM fights f
				WHERE (f.boxer1_id = b.id OR f.boxer2_id = b.id)
				AND f.status IN ('scheduled', 'in_progress')
			)
		`)

		// Availability condition gating (MAT-191): mirror the domain predicate
		// in SQL so unavailable boxers never surface as candidates. Game time
		// only — Now is supplied by the caller, never NOW().
		params = append(params, filter.Now) // forced-rest deadline
		nowParam := fmt.Sprintf("$%d", len(params))
		whereClauses = append(whereClauses, "(b.forced_rest_until IS NULL OR b.forced_rest_until <= "+nowParam+")")

		params = append(params, filter.Now) // forced-recovery deadline
		nowParam2 := fmt.Sprintf("$%d", len(params))
		whereClauses = append(whereClauses, "(b.forced_recovery_until IS NULL OR b.forced_recovery_until <= "+nowParam2+")")

		params = append(params, availability.ExhaustionThreshold)
		fatigueParam := fmt.Sprintf("$%d", len(params))
		whereClauses = append(whereClauses, "b.fatigue_score < "+fatigueParam)

		// The predicate's canonical health floor always applies under
		// availability gating (HealthyOnly's stricter `>` clause may add on
		// top; together they are equivalent to the predicate's `< MinHealth`
		// rejection).
		params = append(params, availability.MinHealthThreshold)
		healthParam := fmt.Sprintf("$%d", len(params))
		whereClauses = append(whereClauses, "b.health >= "+healthParam)
	}

	// Filter AI vs human (user_id IS NULL for AI fighters)
	if !filter.IncludeAI {
		whereClauses = append(whereClauses, "b.user_id IS NOT NULL")
	}

	// Build WHERE clause
	whereClause := strings.Join(whereClauses, " AND ")

	// Base query - use passed boxerLevel parameter instead of correlated subquery (MAT-132)
	query := `
		SELECT
			b.id, b.user_id, b.name, b.nickname, b.position_x, b.position_y,
			b.health, b.energy, b.strength, b.defense, b.agility,
			b.experience, b.level, b.fatigue_score,
			b.wins, b.losses, b.draws, b.knockouts, b.knockdowns_suffered,
			b.created_at, b.updated_at,
			(b.level - ` + boxerLevelParam + `) AS level_difference,
			EXISTS (
				SELECT 1 FROM scheduled_events se
				WHERE se.boxer_id = b.id
				AND se.event_type = 'rest'
				AND ($1::timestamptz IS NULL OR se.event_time > $1::timestamptz)
				AND NOT se.processed
			) AS is_active_rest
		FROM boxers b
		WHERE ` + whereClause

	// Add ordering - use parameter instead of correlated subquery (MAT-132)
	if filter.PreferRankings {
		query += `
			ORDER BY ABS(b.level - ` + boxerLevelParam + `) ASC,
				CASE WHEN wins + losses + draws > 0 THEN wins::float / (wins + losses + draws)::float ELSE 0 END DESC
		`
	} else {
		query += " ORDER BY ABS(b.level - " + boxerLevelParam + ") ASC, b.level DESC"
	}

	// Add limit
	if filter.MaxResults > 0 {
		params = append(params, filter.MaxResults)
		limitParam := fmt.Sprintf("$%d", len(params))
		query += " LIMIT " + limitParam
	}

	return query, params
}
