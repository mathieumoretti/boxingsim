package db

import (
	"testing"
)

// TestFindOpponentsExcludesRetired verifies a retired boxer is never returned
// as an opponent candidate (MAT-187).
func TestFindOpponentsExcludesRetired(t *testing.T) {
	testDB, cleanup := FreshDatabaseWithMigrations(t, "opponent_retired", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})

	var userID, boxerA, boxerB int
	if err := testDB.QueryRow(
		"INSERT INTO users (username, email, hashed_password, created_at, updated_at) VALUES ('oduser','od@example.com','h',NOW(),NOW()) RETURNING id").
		Scan(&userID); err != nil {
		t.Fatalf("create user: %v", err)
	}
	for _, name := range []string{"Boxer A", "Boxer B"} {
		var id int
		if err := testDB.QueryRow(
			"INSERT INTO boxers (user_id, name, position_x, position_y, health, energy, strength, defense, agility, level) VALUES ($1,$2,0,0,100,100,70,60,80,5) RETURNING id",
			userID, name).Scan(&id); err != nil {
			t.Fatalf("create boxer %s: %v", name, err)
		}
		if boxerA == 0 {
			boxerA = id
		} else {
			boxerB = id
		}
	}

	filter := OpponentFilter{
		BoxerID:       boxerA,
		MinLevel:      1,
		MaxLevel:      10,
		ExcludeOwned:  false,
		HealthyOnly:   false,
		AvailableOnly: false,
		IncludeAI:     true,
		MaxResults:    50,
	}

	// While active, B is a valid candidate.
	active, err := FindOpponents(testDB, boxerA, filter)
	if err != nil {
		t.Fatalf("FindOpponents (active): %v", err)
	}
	found := false
	for _, o := range active {
		if o.Boxer.ID == boxerB {
			found = true
		}
	}
	if !found {
		t.Fatalf("candidate boxer B not present while active (%d opponents returned)", len(active))
	}

	// Retire B -> it must no longer be a candidate.
	if _, err := testDB.Exec("UPDATE boxers SET retired_at = NOW() WHERE id = $1", boxerB); err != nil {
		t.Fatalf("retire boxer B: %v", err)
	}
	after, _ := FindOpponents(testDB, boxerA, filter)
	for _, o := range after {
		if o.Boxer.ID == boxerB {
			t.Fatalf("retired boxer B was returned as an opponent candidate")
		}
	}
}
