package store

import (
	"context"
	"errors"
	"testing"

	"github.com/mormm/boxing/internal/model"
)

func TestPersonaStore_UpsertAndGet(t *testing.T) {
	testDB := setupTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))

	ps := NewPersonaStore(testDB)
	if err := ps.Upsert(ctx, &model.Persona{BoxerID: int(boxers[0]), Archetype: "Brawler", Aggression: 80, Discipline: 40, Ambition: 60, Caution: 30, Potential: 90}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	got, err := ps.GetByBoxerID(ctx, int(boxers[0]))
	if err != nil {
		t.Fatalf("GetByBoxerID: %v", err)
	}
	if got.Archetype != "Brawler" || got.Aggression != 80 || got.Potential != 90 {
		t.Fatalf("stored persona mismatch: %+v", got)
	}
	if n, _ := ps.Count(ctx); n != 1 {
		t.Fatalf("Count = %d, want 1", n)
	}
}

func TestPersonaStore_UpsertIdempotentAndRefreshes(t *testing.T) {
	testDB := setupTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))
	ps := NewPersonaStore(testDB)

	if err := ps.Upsert(ctx, &model.Persona{BoxerID: int(boxers[0]), Archetype: "Brawler", Aggression: 10}); err != nil {
		t.Fatalf("first Upsert: %v", err)
	}
	// Re-upsert the same boxer with new values: must refresh, not duplicate or error.
	if err := ps.Upsert(ctx, &model.Persona{BoxerID: int(boxers[0]), Archetype: "Tank", Aggression: 90}); err != nil {
		t.Fatalf("re-Upsert: %v", err)
	}
	if n, _ := ps.Count(ctx); n != 1 {
		t.Fatalf("Count after re-upsert = %d, want 1", n)
	}
	got, _ := ps.GetByBoxerID(ctx, int(boxers[0]))
	if got.Archetype != "Tank" || got.Aggression != 90 {
		t.Fatalf("re-upsert did not refresh values: %+v", got)
	}
}

func TestPersonaStore_GetByBoxerIDNotFound(t *testing.T) {
	testDB := setupTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))
	if _, err := NewPersonaStore(testDB).GetByBoxerID(ctx, int(boxers[0])); !errors.Is(err, ErrPersonaNotFound) {
		t.Fatalf("want ErrPersonaNotFound, got %v", err)
	}
}
