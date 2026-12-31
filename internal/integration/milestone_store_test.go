//go:build integration

package integration

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/store"
)

// MAT-199: MilestoneStore persistence + the UNIQUE(boxer_id, kind) guard.

type milestoneHarness struct {
	t       *testing.T
	ctx     context.Context
	db      *sql.DB
	boxers  *store.BoxerStore
	mile    *store.MilestoneStore
}

func newMilestoneHarness(t *testing.T) *milestoneHarness {
	t.Helper()
	testDB, cleanup := db.FreshDatabaseWithMigrations(t, "milestones_store", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})
	h := &milestoneHarness{
		t:      t,
		ctx:    context.Background(),
		db:     testDB,
		boxers: store.NewBoxerStore(testDB),
		mile:   store.NewMilestoneStore(testDB),
	}
	return h
}

func (h *milestoneHarness) newBoxer(name string) int {
	h.t.Helper()
	var uid int
	if err := h.db.QueryRowContext(h.ctx,
		`INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		 VALUES (gen_random_uuid()::text, gen_random_uuid()::text, 'hashed', NOW(), NOW())
		 RETURNING id`).Scan(&uid); err != nil {
		h.t.Fatalf("create user: %v", err)
	}
	b := &model.Boxer{
		UserID: uid, Name: name,
		Health: 100, Energy: 100,
		Strength: 60, Defense: 60, Agility: 80,
		Level: 5, Age: 25,
	}
	if err := h.boxers.Create(h.ctx, b); err != nil {
		h.t.Fatalf("create boxer %s: %v", name, err)
	}
	return b.ID
}

func TestMilestoneStore_InsertAndHasKind(t *testing.T) {
	h := newMilestoneHarness(t)
	boxerID := h.newBoxer("store-test")
	at := time.Now().UTC().Truncate(time.Millisecond)

	tx, err := h.db.BeginTx(h.ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := h.mile.InsertTx(h.ctx, tx, boxerID, "first_win", 0, 0, at); err != nil {
		t.Fatalf("InsertTx first_win: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	has, err := h.mile.HasKind(h.ctx, boxerID, "first_win")
	if err != nil {
		t.Fatalf("HasKind: %v", err)
	}
	if !has {
		t.Error("HasKind(first_win) = false, want true")
	}
	has, err = h.mile.HasKind(h.ctx, boxerID, "first_ko")
	if err != nil {
		t.Fatalf("HasKind: %v", err)
	}
	if has {
		t.Error("HasKind(first_ko) = true, want false")
	}
}

func TestMilestoneStore_DuplicateKindRejected(t *testing.T) {
	h := newMilestoneHarness(t)
	boxerID := h.newBoxer("dup-test")
	at := time.Now().UTC().Truncate(time.Millisecond)

	tx1, _ := h.db.BeginTx(h.ctx, nil)
	if err := h.mile.InsertTx(h.ctx, tx1, boxerID, "first_win", 0, 0, at); err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if err := tx1.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	tx2, _ := h.db.BeginTx(h.ctx, nil)
	err := h.mile.InsertTx(h.ctx, tx2, boxerID, "first_win", 0, 0, at)
	if !errors.Is(err, store.ErrMilestoneAlreadyRecorded) {
		t.Fatalf("duplicate insert: got %v, want ErrMilestoneAlreadyRecorded", err)
	}
	_ = tx2.Rollback()

	// A different kind for the same boxer is fine.
	tx3, _ := h.db.BeginTx(h.ctx, nil)
	if err := h.mile.InsertTx(h.ctx, tx3, boxerID, "streak_3", 3, 0, at); err != nil {
		t.Fatalf("different-kind insert: %v", err)
	}
	if err := tx3.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
}

func TestMilestoneStore_InvalidKindRejected(t *testing.T) {
	h := newMilestoneHarness(t)
	boxerID := h.newBoxer("invalid-kind")
	at := time.Now().UTC().Truncate(time.Millisecond)

	tx, _ := h.db.BeginTx(h.ctx, nil)
	err := h.mile.InsertTx(h.ctx, tx, boxerID, "bogus_kind", 0, 0, at)
	if err == nil {
		t.Fatal("insert with invalid kind: want CHECK violation error, got nil")
	}
	_ = tx.Rollback()
}