package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/model"
)

// Task 2 (MAT-187): the boxers.retired_at column is the retirement idempotency
// guard. Setting it once must be visible through the getter and Idempotent on
// a second call (ErrBoxerAlreadyRetired); the goal hook must report an
// achieved retirement goal.

func TestBoxerStore_SetRetiredAtTx(t *testing.T) {
	testDB := setupTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))
	boxerStore := NewBoxerStore(testDB)

	// Fresh boxer: not retired.
	b, err := boxerStore.GetByID(ctx, boxers[0])
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if b.RetiredAt != nil {
		t.Fatalf("fresh boxer RetiredAt = %v, want nil", b.RetiredAt)
	}
	if b.IsRetired() {
		t.Fatalf("fresh boxer IsRetired() = true, want false")
	}

	at := time.Now().UTC().Truncate(time.Second)
	tx, err := testDB.Begin()
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if err := boxerStore.SetRetiredAtTx(ctx, tx, int(boxers[0]), at); err != nil {
		_ = tx.Rollback()
		t.Fatalf("SetRetiredAtTx: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	// After commit the column is visible and the boxer reports retired.
	again, err := boxerStore.GetByID(ctx, boxers[0])
	if err != nil {
		t.Fatalf("GetByID (after): %v", err)
	}
	if again.RetiredAt == nil {
		t.Fatalf("RetiredAt = nil, want set")
	}
	if !again.IsRetired() {
		t.Fatalf("IsRetired() = false, want true")
	}
	if !again.RetiredAt.Equal(at) {
		t.Fatalf("RetiredAt = %v, want %v", again.RetiredAt, at)
	}

	// The other boxers in the fixture are untouched.
	others, err := boxerStore.GetByID(ctx, boxers[1])
	if err != nil {
		t.Fatalf("GetByID (other): %v", err)
	}
	if others.RetiredAt != nil {
		t.Fatalf("unrelated boxer RetiredAt = %v, want nil", others.RetiredAt)
	}
}

func TestBoxerStore_SetRetiredAtTx_AlreadyRetired(t *testing.T) {
	testDB := setupTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))
	boxerStore := NewBoxerStore(testDB)

	first := time.Now().UTC().Truncate(time.Second)
	tx, err := testDB.Begin()
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if err := boxerStore.SetRetiredAtTx(ctx, tx, int(boxers[0]), first); err != nil {
		_ = tx.Rollback()
		t.Fatalf("first SetRetiredAtTx: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	// A second retirement of the same boxer must be rejected and must not
	// overwrite the original retired_at timestamp.
	tx2, err := testDB.Begin()
	if err != nil {
		t.Fatalf("Begin2: %v", err)
	}
	err = boxerStore.SetRetiredAtTx(ctx, tx2, int(boxers[0]), first.Add(48*time.Hour))
	_ = tx2.Rollback()
	if !errors.Is(err, ErrBoxerAlreadyRetired) {
		t.Fatalf("second SetRetiredAtTx err = %v, want ErrBoxerAlreadyRetired", err)
	}

	b, err := boxerStore.GetByID(ctx, boxers[0])
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if !b.RetiredAt.Equal(first) {
		t.Fatalf("RetiredAt = %v, want original %v (second set must be a no-op)", b.RetiredAt, first)
	}
}

func TestGoalStore_HasAchievedGoalOfType(t *testing.T) {
	testDB := setupTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))
	goalStore := NewGoalStore(testDB)

	now := time.Now()
	// Boxer 0: an achieved retirement goal (the dormant hook).
	rid, err := goalStore.Insert(ctx, int(boxers[0]), model.Goal{Type: "retirement", Params: map[string]any{}, Priority: 1.0}, now)
	if err != nil {
		t.Fatalf("Insert retirement goal: %v", err)
	}
	tx, err := testDB.Begin()
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if err := goalStore.ResolveTx(ctx, tx, rid, model.GoalAchieved, "goal met", now); err != nil {
		_ = tx.Rollback()
		t.Fatalf("ResolveTx: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	// Boxer 1: an ACTIVE retirement goal — achieved=false (hook only fires once achieved).
	if _, err := goalStore.Insert(ctx, int(boxers[1]), model.Goal{Type: "retirement", Params: map[string]any{}, Priority: 1.0}, now); err != nil {
		t.Fatalf("Insert active retirement goal: %v", err)
	}

	// Boxer 2: an achieved goal of a different type — must not count.
	oid, err := goalStore.Insert(ctx, int(boxers[2]), model.Goal{Type: "rank_target", Params: map[string]any{"rank": 5}, Priority: 0.9}, now)
	if err != nil {
		t.Fatalf("Insert rank goal: %v", err)
	}
	tx2, err := testDB.Begin()
	if err != nil {
		t.Fatalf("Begin2: %v", err)
	}
	if err := goalStore.ResolveTx(ctx, tx2, oid, model.GoalAchieved, "reached rank 5", now); err != nil {
		_ = tx2.Rollback()
		t.Fatalf("ResolveTx rank: %v", err)
	}
	if err := tx2.Commit(); err != nil {
		t.Fatalf("Commit2: %v", err)
	}

	cases := []struct {
		name     string
		boxer    int
		goalType string
		want     bool
	}{
		{"achieved retirement goal", int(boxers[0]), "retirement", true},
		{"active retirement goal is not a hook", int(boxers[1]), "retirement", false},
		{"achieved goal of another type", int(boxers[2]), "retirement", false},
		{"other type has no retirement goal", int(boxers[2]), "rank_target", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := goalStore.HasAchievedGoalOfType(ctx, tc.boxer, tc.goalType)
			if err != nil {
				t.Fatalf("HasAchievedGoalOfType: %v", err)
			}
			if got != tc.want {
				t.Fatalf("HasAchievedGoalOfType(%d, %q) = %v, want %v", tc.boxer, tc.goalType, got, tc.want)
			}
		})
	}
}
