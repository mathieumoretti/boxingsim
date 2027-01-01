package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// MAT-205: RivalryStore persistence — canonical pair ordering is the
// concurrency guard (UNIQUE(boxer_a, boxer_b) with a<b), so both insertion
// orders must collapse to one row.

func TestRivalryStore_InsertCanonicalizesOrder(t *testing.T) {
	testDB := setupTestDB(t)
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))
	a, b := int(boxers[0]), int(boxers[2]) // a > b on purpose for one direction

	rs := NewRivalryStore(testDB)
	now := time.Now().UTC()

	tx, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer tx.Rollback() //nolint:errcheck

	// Insert in "wrong" order first (larger id as `a` argument).
	if err := rs.InsertTx(ctx, tx, b, a, 2, now); err != nil {
		t.Fatalf("InsertTx(b,a): %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	tx2, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer tx2.Rollback() //nolint:errcheck

	// Same pair in reverse order must be rejected as a duplicate.
	err = rs.InsertTx(ctx, tx2, a, b, 3, now)
	if !errors.Is(err, ErrRivalryExists) {
		t.Fatalf("InsertTx(a,b) after (b,a): want ErrRivalryExists, got %v", err)
	}
	// The failed insert aborted tx2; read in a fresh transaction.
	if err := tx2.Rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	tx3, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer tx3.Rollback() //nolint:errcheck

	// And GetPairTx must find it regardless of argument order, canonicalized.
	r, err := rs.GetPairTx(ctx, tx3, a, b)
	if err != nil {
		t.Fatalf("GetPairTx(a,b): %v", err)
	}
	if r.BoxerA != a || r.BoxerB != b {
		t.Fatalf("stored pair not canonical: got (%d,%d), want (%d,%d)", r.BoxerA, r.BoxerB, a, b)
	}
	if r.Intensity != 2 || r.State != "active" || r.RematchCount != 0 {
		t.Fatalf("unexpected row defaults: %+v", r)
	}
}

func TestRivalryStore_UpdateAndListActive(t *testing.T) {
	testDB := setupTestDB(t)
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))
	a, b, c := int(boxers[0]), int(boxers[1]), int(boxers[2])

	rs := NewRivalryStore(testDB)
	now := time.Now().UTC()

	tx, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer tx.Rollback() //nolint:errcheck

	if err := rs.InsertTx(ctx, tx, a, b, 1, now); err != nil {
		t.Fatalf("InsertTx: %v", err)
	}
	r, err := rs.GetPairTx(ctx, tx, a, b)
	if err != nil {
		t.Fatalf("GetPairTx: %v", err)
	}
	later := now.Add(time.Hour)
	if err := rs.UpdateTx(ctx, tx, r.ID, 3, 2, "expired", later); err != nil {
		t.Fatalf("UpdateTx: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	got, err := rs.GetPair(ctx, a, b)
	if err != nil {
		t.Fatalf("GetPair: %v", err)
	}
	// Timestamp comparison truncates to seconds: Postgres timestamptz stores
	// microsecond precision, so Go's nanosecond tail never survives the trip.
	if got.Intensity != 3 || got.RematchCount != 2 || got.State != "expired" || !got.UpdatedGameAt.Truncate(time.Second).Equal(later.Truncate(time.Second)) {
		t.Fatalf("update not applied: %+v", got)
	}

	// A second active rivalry for boxer a (with c) so ListActiveForBoxer has
	// to filter out the expired one and work in both column directions.
	tx3, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer tx3.Rollback() //nolint:errcheck
	if err := rs.InsertTx(ctx, tx3, a, c, 2, now); err != nil {
		t.Fatalf("InsertTx(a,c): %v", err)
	}
	if err := tx3.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	list, err := rs.ListActiveForBoxer(ctx, a)
	if err != nil {
		t.Fatalf("ListActiveForBoxer(a): %v", err)
	}
	if len(list) != 1 || list[0].BoxerB != c {
		t.Fatalf("expected only the active (a,c) rivalry for a, got %+v", list)
	}

	listC, err := rs.ListActiveForBoxer(ctx, c)
	if err != nil {
		t.Fatalf("ListActiveForBoxer(c): %v", err)
	}
	if len(listC) != 1 || listC[0].BoxerA != a {
		t.Fatalf("expected the active rivalry from the b-column direction for c, got %+v", listC)
	}
}

func TestRivalryStore_GetPairNotFound(t *testing.T) {
	testDB := setupTestDB(t)
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))

	rs := NewRivalryStore(testDB)
	tx, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer tx.Rollback() //nolint:errcheck

	_, err = rs.GetPairTx(ctx, tx, int(boxers[0]), int(boxers[1]))
	if !errors.Is(err, ErrRivalryNotFound) {
		t.Fatalf("want ErrRivalryNotFound, got %v", err)
	}
}
