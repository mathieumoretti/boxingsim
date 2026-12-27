package db

import (
	"testing"
	"time"
)

// TestFindOpponents_AvailableOnlyConditionGating verifies that, under
// AvailableOnly with a game-time Now (MAT-191), boxers in forced rest/recovery,
// exhausted, or below-min-health candidates are excluded, and included again
// once those facts have passed.
func TestFindOpponents_AvailableOnlyConditionGating(t *testing.T) {
	testDB, cleanup := FreshDatabaseWithMigrations(t, "opponent_avail", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})

	var userID int
	if err := testDB.QueryRow(
		"INSERT INTO users (username, email, hashed_password, created_at, updated_at) VALUES ('avuser','av@example.com','h',NOW(),NOW()) RETURNING id",
	).Scan(&userID); err != nil {
		t.Fatalf("create user: %v", err)
	}

	newBoxer := func(name string) int {
		var id int
		if err := testDB.QueryRow(
			"INSERT INTO boxers (user_id, name, position_x, position_y, health, energy, strength, defense, agility, level) VALUES ($1,$2,0,0,100,100,70,60,80,5) RETURNING id",
			userID, name).Scan(&id); err != nil {
			t.Fatalf("create boxer %s: %v", name, err)
		}
		return id
	}

	subject := newBoxer("Subject")
	healthy := newBoxer("Healthy")
	resting := newBoxer("Resting")
	recovering := newBoxer("Recovering")
	fatigued := newBoxer("Fatigued")
	unhealthy := newBoxer("Unhealthy")

	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	later := now.Add(time.Hour)
	earlier := now.Add(-time.Hour)

	if _, err := testDB.Exec(`UPDATE boxers SET forced_rest_until = $2 WHERE id = $1`, resting, later); err != nil {
		t.Fatalf("set forced rest: %v", err)
	}
	if _, err := testDB.Exec(`UPDATE boxers SET forced_recovery_until = $2 WHERE id = $1`, recovering, later); err != nil {
		t.Fatalf("set forced recovery: %v", err)
	}
	if _, err := testDB.Exec(`UPDATE boxers SET fatigue_score = 85 WHERE id = $1`, fatigued); err != nil {
		t.Fatalf("set fatigue: %v", err)
	}
	if _, err := testDB.Exec(`UPDATE boxers SET health = 20 WHERE id = $1`, unhealthy); err != nil {
		t.Fatalf("set health: %v", err)
	}

	filter := OpponentFilter{
		BoxerID:       subject,
		MinLevel:      1,
		MaxLevel:      10,
		IncludeAI:     true,
		ExcludeOwned:  false,
		AvailableOnly: true,
		HealthyOnly:   false, // predicate supplies the health gate itself
		MaxResults:    50,
	}

	findIDs := func(f OpponentFilter) map[int]bool {
		t.Helper()
		f.Now = now
		ops, err := FindOpponents(testDB, subject, f)
		if err != nil {
			t.Fatalf("FindOpponents: %v", err)
		}
		out := map[int]bool{}
		for _, o := range ops {
			out[o.Boxer.ID] = true
		}
		return out
	}

	gated := findIDs(filter)
	if !gated[healthy] {
		t.Fatalf("healthy candidate missing under availability gating")
	}
	for _, blocked := range []struct {
		name string
		id   int
	}{
		{"resting", resting}, {"recovering", recovering}, {"fatigued", fatigued}, {"unhealthy", unhealthy},
	} {
		if gated[blocked.id] {
			t.Fatalf("%s candidate was returned despite gating condition", blocked.name)
		}
	}

	// Once the conditions have passed (deadline in the past, fatigue decayed,
	// health restored), the same boxers become candidates again.
	if _, err := testDB.Exec(`UPDATE boxers SET forced_rest_until = $2::timestamptz, forced_recovery_until = $2::timestamptz WHERE id IN ($1, $3)`,
		resting, earlier, recovering); err != nil {
		t.Fatalf("expire rest/recovery: %v", err)
	}
	if _, err := testDB.Exec(`UPDATE boxers SET fatigue_score = 10, health = 90 WHERE id IN ($1, $2)`, fatigued, unhealthy); err != nil {
		t.Fatalf("recover condition: %v", err)
	}

	ungated := findIDs(filter)
	for _, id := range []struct {
		name string
		id   int
	}{{"resting", resting}, {"recovering", recovering}, {"fatigued", fatigued}, {"unhealthy", unhealthy}} {
		if !ungated[id.id] {
			t.Fatalf("%s candidate still excluded after conditions passed", id.name)
		}
	}
}

// TestFindOpponents_IsActiveRestUsesGameTime verifies is_active_rest compares
// rest event times against the supplied game time, not wall-clock NOW()
// (MAT-209 class bug).
func TestFindOpponents_IsActiveRestUsesGameTime(t *testing.T) {
	testDB, cleanup := FreshDatabaseWithMigrations(t, "opponent_restflag", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})

	var userID int
	if err := testDB.QueryRow(
		"INSERT INTO users (username, email, hashed_password, created_at, updated_at) VALUES ('rfuser','rf@example.com','h',NOW(),NOW()) RETURNING id",
	).Scan(&userID); err != nil {
		t.Fatalf("create user: %v", err)
	}
	var subject, boxer int
	for _, name := range []string{"Subject", "Resting"} {
		var id int
		if err := testDB.QueryRow(
			"INSERT INTO boxers (user_id, name, position_x, position_y, health, energy, strength, defense, agility, level) VALUES ($1,$2,0,0,100,100,70,60,80,5) RETURNING id",
			userID, name).Scan(&id); err != nil {
			t.Fatalf("create boxer %s: %v", name, err)
		}
		if subject == 0 {
			subject = id
		} else {
			boxer = id
		}
	}

	// Rest event scheduled in the game-time future but in wall-clock past.
	pastWallFutureGame := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC) // wall clock: past
	futureGame := time.Now().Add(48 * time.Hour)                      // game-time future

	if _, err := testDB.Exec(
		`INSERT INTO scheduled_events (boxer_id, event_type, event_time, processed) VALUES ($1, 'rest', $2, false)`,
		boxer, pastWallFutureGame); err != nil {
		t.Fatalf("insert rest event: %v", err)
	}

	filter := OpponentFilter{
		BoxerID:       subject,
		MinLevel:      1,
		MaxLevel:      10,
		IncludeAI:     true,
		ExcludeOwned:  false,
		AvailableOnly: false, // flag computed regardless of gating
		HealthyOnly:   false,
		MaxResults:    50,
	}

	// Game time in the past relative to the event: rest is upcoming → active.
	filter.Now = time.Date(2019, 6, 1, 0, 0, 0, 0, time.UTC)
	ops, err := FindOpponents(testDB, subject, filter)
	if err != nil {
		t.Fatalf("FindOpponents: %v", err)
	}
	for _, o := range ops {
		if o.Boxer.ID == boxer && !o.IsActiveRest {
			t.Fatalf("is_active_rest = false but rest event is in game-time future")
		}
	}

	// Game time past the event: rest is over → not active (wall-clock NOW()
	// would have said active).
	filter.Now = futureGame
	ops, err = FindOpponents(testDB, subject, filter)
	if err != nil {
		t.Fatalf("FindOpponents: %v", err)
	}
	for _, o := range ops {
		if o.Boxer.ID == boxer && o.IsActiveRest {
			t.Fatalf("is_active_rest = true but rest event ended in game time (wall-clock leak)")
		}
	}
}
