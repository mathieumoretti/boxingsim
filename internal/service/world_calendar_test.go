package service

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

// TestGetWorldCalendar_NamesAndPlayerFlag pins the MAT-196 enrichment: boxer
// names are joined from the boxers table, and player_involved is true when at
// least one fighter lacks a persona row (personas mark AI boxers; see
// CareerHandler.ListAI). Two persona'd fighters → false; any fighter without
// a persona → true.
func TestGetWorldCalendar_NamesAndPlayerFlag(t *testing.T) {
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)

	// AI pair: both have personas → player_involved false.
	x := createAIBoxer(t, database, aiUserID, "WC Alpha", 10, 0, 100)
	y := createAIBoxer(t, database, aiUserID, "WC Beta", 10, 0, 100)
	addPersona(t, database, x, 50, 50)
	addPersona(t, database, y, 50, 50)

	// Human pair: neither has a persona → player_involved true.
	humanUserID := createUserForCalendar(t, database)
	p := createBoxerForCalendar(t, database, humanUserID, "WC Player")
	q := createBoxerForCalendar(t, database, humanUserID, "WC Rival")

	base := schedulingNow.AsTime()
	addScheduledFightAt(t, database, x, y, base.Add(2*24*time.Hour))
	addScheduledFightAt(t, database, p, q, base.Add(4*24*time.Hour))

	svc := newSchedulingServiceMM(t, database, schedCfg)
	fights, err := svc.GetWorldCalendar(context.Background(), base.Add(24*time.Hour), base.Add(10*24*time.Hour), 50)
	if err != nil {
		t.Fatalf("GetWorldCalendar: %v", err)
	}
	if len(fights) != 2 {
		t.Fatalf("len(fights) = %d, want 2", len(fights))
	}

	ai := fights[0]
	if ai.Boxer1Name != "WC Alpha" || ai.Boxer2Name != "WC Beta" {
		t.Fatalf("AI fight names = %q/%q, want WC Alpha/WC Beta", ai.Boxer1Name, ai.Boxer2Name)
	}
	if ai.PlayerInvolved {
		t.Error("AI-vs-AI fight: player_involved = true, want false")
	}
	if ai.ID <= 0 || ai.Status != "scheduled" || ai.ScheduledTime == nil {
		t.Errorf("AI fight lost base fields: id=%d status=%q scheduled=%v", ai.ID, ai.Status, ai.ScheduledTime)
	}

	hum := fights[1]
	if hum.Boxer1Name != "WC Player" || hum.Boxer2Name != "WC Rival" {
		t.Fatalf("human fight names = %q/%q, want WC Player/WC Rival", hum.Boxer1Name, hum.Boxer2Name)
	}
	if !hum.PlayerInvolved {
		t.Error("player-involved fight: player_involved = false, want true")
	}
}

// TestGetWorldCalendar_WindowOrderLimit pins window exclusion, ASC ordering by
// scheduled_time, and the limit cap.
func TestGetWorldCalendar_WindowOrderLimit(t *testing.T) {
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	a := createAIBoxer(t, database, aiUserID, "WO A", 10, 0, 100)
	b := createAIBoxer(t, database, aiUserID, "WO B", 10, 0, 100)

	base := schedulingNow.AsTime()
	// One fight before the window (excluded), three inside.
	addScheduledFightAt(t, database, a, b, base.Add(-24*time.Hour))
	addScheduledFightAt(t, database, a, b, base.Add(10*24*time.Hour))
	addScheduledFightAt(t, database, a, b, base.Add(2*24*time.Hour))
	addScheduledFightAt(t, database, a, b, base.Add(6*24*time.Hour))

	svc := newSchedulingServiceMM(t, database, schedCfg)

	fights, err := svc.GetWorldCalendar(context.Background(), base.Add(24*time.Hour), base.Add(15*24*time.Hour), 50)
	if err != nil {
		t.Fatalf("GetWorldCalendar: %v", err)
	}
	if len(fights) != 3 {
		t.Fatalf("len = %d, want 3 (pre-window fight excluded)", len(fights))
	}
	want := []time.Time{
		base.Add(2 * 24 * time.Hour),
		base.Add(6 * 24 * time.Hour),
		base.Add(10 * 24 * time.Hour),
	}
	for i, w := range want {
		if fights[i].ScheduledTime == nil || !fights[i].ScheduledTime.Equal(w) {
			t.Fatalf("fights[%d].ScheduledTime = %v, want %v (ASC order)", i, fights[i].ScheduledTime, w)
		}
	}

	capped, err := svc.GetWorldCalendar(context.Background(), base.Add(24*time.Hour), base.Add(15*24*time.Hour), 2)
	if err != nil {
		t.Fatalf("GetWorldCalendar capped: %v", err)
	}
	if len(capped) != 2 {
		t.Fatalf("capped len = %d, want 2 (limit respected)", len(capped))
	}
}

// createUserForCalendar inserts a human user (distinct from the shared AI user).
func createUserForCalendar(t *testing.T, database *sql.DB) int {
	t.Helper()
	var id int
	err := database.QueryRow(`
		INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		VALUES ('wc_human', 'wc-human@example.com', 'hashed', NOW(), NOW())
		RETURNING id`).Scan(&id)
	if err != nil {
		t.Fatalf("create human user: %v", err)
	}
	return id
}

// createBoxerForCalendar inserts a boxer with no persona row (player-owned).
func createBoxerForCalendar(t *testing.T, database *sql.DB, userID int, name string) int {
	t.Helper()
	var id int
	err := database.QueryRow(`
		INSERT INTO boxers (user_id, name, position_x, position_y, health, energy, strength, defense, agility, level, fatigue_score)
		VALUES ($1, $2, 0, 0, 100, 100, 70, 60, 80, 10, 0)
		RETURNING id`, userID, name).Scan(&id)
	if err != nil {
		t.Fatalf("create boxer %q: %v", name, err)
	}
	return id
}
