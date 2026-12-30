package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

// MAT-198: the boxer_setbacks table's UNIQUE(boxer_id, fight_id) constraint is
// the per-fight idempotency guard; peak rank improves-only; the avoidance flag
// round-trips and expires by game time.

func setupSetbackTestDB(t *testing.T) (*sql.DB, []int) {
	t.Helper()
	testDB := setupTestDB(t)
	if testDB == nil {
		return nil, nil
	}
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))
	ids := make([]int, len(boxers))
	for i, b := range boxers {
		ids[i] = int(b)
	}
	return testDB, ids
}

func TestSetbackStore_InsertTxAndDuplicate(t *testing.T) {
	testDB, ids := setupSetbackTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	s := NewSetbackStore(testDB)

	tx, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	if err := s.InsertTx(ctx, tx, ids[0], 101, "first_loss", time.Now()); err != nil {
		t.Fatalf("InsertTx: %v", err)
	}
	// Duplicate (boxer, fight) must fail with the sentinel. Use a SAVEPOINT so
	// the failed statement doesn't abort the tx (Postgres semantics).
	if _, err := tx.ExecContext(ctx, `SAVEPOINT sp`); err != nil {
		t.Fatalf("SAVEPOINT: %v", err)
	}
	err = s.InsertTx(ctx, tx, ids[0], 101, "upset", time.Now())
	if !errors.Is(err, ErrSetbackAlreadyRecorded) {
		t.Fatalf("duplicate InsertTx err = %v, want ErrSetbackAlreadyRecorded", err)
	}
	if _, err := tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT sp`); err != nil {
		t.Fatalf("ROLLBACK TO SAVEPOINT: %v", err)
	}
	// A different fight for the same boxer is allowed.
	if err := s.InsertTx(ctx, tx, ids[0], 102, "streak_broken", time.Now()); err != nil {
		t.Fatalf("InsertTx different fight: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
}

func TestSetbackStore_ExistsForFight(t *testing.T) {
	testDB, ids := setupSetbackTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	s := NewSetbackStore(testDB)

	exists, err := s.ExistsForFight(ctx, ids[0], 201)
	if err != nil {
		t.Fatalf("ExistsForFight: %v", err)
	}
	if exists {
		t.Fatal("ExistsForFight = true before insert, want false")
	}

	tx, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	if err := s.InsertTx(ctx, tx, ids[0], 201, "upset", time.Now()); err != nil {
		t.Fatalf("InsertTx: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	exists, err = s.ExistsForFight(ctx, ids[0], 201)
	if err != nil {
		t.Fatalf("ExistsForFight: %v", err)
	}
	if !exists {
		t.Fatal("ExistsForFight = false after insert, want true")
	}
	exists, err = s.ExistsForFight(ctx, ids[0], 202)
	if err != nil {
		t.Fatalf("ExistsForFight: %v", err)
	}
	if exists {
		t.Fatal("ExistsForFight = true for other fight, want false")
	}
}

func TestSetbackStore_UpdatePeakRankTx(t *testing.T) {
	testDB, ids := setupSetbackTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	s := NewSetbackStore(testDB)

	setPeak := func(boxerID int, v any) {
		t.Helper()
		_, err := testDB.ExecContext(ctx,
			`INSERT INTO personas (boxer_id, archetype, peak_rank) VALUES ($1, 'test', $2)`,
			boxerID, v)
		if err != nil {
			t.Fatalf("insert persona: %v", err)
		}
	}
	getPeak := func(boxerID int) *int {
		t.Helper()
		var v *int
		err := testDB.QueryRowContext(ctx,
			`SELECT peak_rank FROM personas WHERE boxer_id = $1`, boxerID).Scan(&v)
		if err != nil {
			t.Fatalf("get peak: %v", err)
		}
		return v
	}

	// NULL -> 25 affects 1 row.
	setPeak(ids[0], nil)
	tx := mustTx(t, testDB)
	n, err := s.UpdatePeakRankTx(ctx, tx, ids[0], 25)
	if err != nil {
		t.Fatalf("UpdatePeakRankTx: %v", err)
	}
	if n != 1 {
		t.Fatalf("NULL -> 25: rows = %d, want 1", n)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if p := getPeak(ids[0]); p == nil || *p != 25 {
		t.Fatalf("peak after NULL -> 25 = %v, want 25", p)
	}

	// 25 -> 20 (improves) affects 1; 20 -> 40 (worsens) affects 0; rank <= 0 no-op.
	tx = mustTx(t, testDB)
	n, err = s.UpdatePeakRankTx(ctx, tx, ids[0], 20)
	if err != nil {
		t.Fatalf("UpdatePeakRankTx: %v", err)
	}
	if n != 1 {
		t.Fatalf("25 -> 20: rows = %d, want 1", n)
	}
	n, err = s.UpdatePeakRankTx(ctx, tx, ids[0], 40)
	if err != nil {
		t.Fatalf("UpdatePeakRankTx: %v", err)
	}
	if n != 0 {
		t.Fatalf("20 -> 40: rows = %d, want 0", n)
	}
	n, err = s.UpdatePeakRankTx(ctx, tx, ids[0], 0)
	if err != nil {
		t.Fatalf("UpdatePeakRankTx: %v", err)
	}
	if n != 0 {
		t.Fatalf("rank 0: rows = %d, want 0", n)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	// Rollback also proves worsening attempts don't mutate state.
	if p := getPeak(ids[0]); p == nil || *p != 25 {
		t.Fatalf("peak after rollback = %v, want 25", p)
	}
}

func TestSetbackStore_AvoidanceRoundTrip(t *testing.T) {
	testDB, ids := setupSetbackTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	s := NewSetbackStore(testDB)
	now := time.Now().UTC()

	// Fresh boxer: not avoiding.
	active, _, err := s.GetAvoidance(ctx, ids[0], now)
	if err != nil {
		t.Fatalf("GetAvoidance: %v", err)
	}
	if active {
		t.Fatal("fresh boxer avoidance active, want false")
	}

	tx := mustTx(t, testDB)
	until := now.Add(28 * 24 * time.Hour)
	if err := s.SetAvoidanceTx(ctx, tx, ids[0], until); err != nil {
		t.Fatalf("SetAvoidanceTx: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	active, gotUntil, err := s.GetAvoidance(ctx, ids[0], now)
	if err != nil {
		t.Fatalf("GetAvoidance: %v", err)
	}
	if !active {
		t.Fatal("avoidance not active after set, want true")
	}
	if gotUntil.Round(time.Microsecond) != until.Round(time.Microsecond) {
		t.Fatalf("until = %v, want %v", gotUntil, until)
	}

	// Expired: now past until Ã¢â€ â€™ inactive.
	active, _, err = s.GetAvoidance(ctx, ids[0], until.Add(time.Hour))
	if err != nil {
		t.Fatalf("GetAvoidance: %v", err)
	}
	if active {
		t.Fatal("avoidance active after expiry, want false")
	}

	// Clear resets both columns.
	tx = mustTx(t, testDB)
	if err := s.ClearAvoidanceTx(ctx, tx, ids[0]); err != nil {
		t.Fatalf("ClearAvoidanceTx: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	active, _, err = s.GetAvoidance(ctx, ids[0], now)
	if err != nil {
		t.Fatalf("GetAvoidance: %v", err)
	}
	if active {
		t.Fatal("avoidance active after clear, want false")
	}
	var flag bool
	var untilCol *time.Time
	err = testDB.QueryRowContext(ctx,
		`SELECT setback_avoid_higher_ranked, setback_avoid_until FROM boxers WHERE id = $1`, ids[0]).
		Scan(&flag, &untilCol)
	if err != nil {
		t.Fatalf("query columns: %v", err)
	}
	if flag || untilCol != nil {
		t.Fatalf("columns after clear = (%v, %v), want (false, NULL)", flag, untilCol)
	}
}

func mustTx(t *testing.T, db *sql.DB) *sql.Tx {
	t.Helper()
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	return tx
}
