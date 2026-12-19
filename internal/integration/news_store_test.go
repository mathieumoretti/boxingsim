//go:build integration

package integration

import (
	"context"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

func TestNewsStore_InsertAndList(t *testing.T) {
	weStore, testDB, boxerID := setupWorldEventTest(t)
	ctx := context.Background()

	now := time.Now().UTC()
	olderEvent := world.Event{
		Type: world.EventUpset, Importance: world.ImportanceMajor,
		ActorID: boxerID, Data: map[string]any{"rank_gap": 4}, OccurredAt: now,
	}
	newerEvent := world.Event{
		Type: world.EventRankMovement, Importance: world.ImportanceWorld,
		ActorID: boxerID, Data: map[string]any{"pre_rank": 2, "post_rank": 1}, OccurredAt: now.Add(time.Hour),
	}
	idOld, err := weStore.Insert(ctx, olderEvent)
	if err != nil {
		t.Fatalf("insert older event: %v", err)
	}
	idNew, err := weStore.Insert(ctx, newerEvent)
	if err != nil {
		t.Fatalf("insert newer event: %v", err)
	}

	ns := store.NewNewsStore(testDB)
	oldRow := store.News{
		WorldEventID: idOld,
		Headline:     "Old headline",
		Body:         "Old body",
		Importance:   world.ImportanceMajor,
		PublishedAt:  now,
	}
	if _, err := ns.Insert(ctx, oldRow); err != nil {
		t.Fatalf("Insert old row: %v", err)
	}
	newRow := store.News{
		WorldEventID: idNew,
		Headline:     "New headline",
		Body:         "New body",
		Importance:   world.ImportanceWorld,
		PublishedAt:  now.Add(time.Hour),
	}
	if _, err := ns.Insert(ctx, newRow); err != nil {
		t.Fatalf("Insert new row: %v", err)
	}

	list, err := ns.List(ctx, 10, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("List len = %d, want 2", len(list))
	}
	if list[0].WorldEventID != idNew || list[0].Headline != "New headline" {
		t.Fatalf("List[0] = %+v, want the newer row first", list[0])
	}
	if list[1].WorldEventID != idOld || list[1].Headline != "Old headline" {
		t.Fatalf("List[1] = %+v, want the older row", list[1])
	}
}

func TestNewsStore_UniqueViolation(t *testing.T) {
	weStore, testDB, boxerID := setupWorldEventTest(t)
	ctx := context.Background()

	id, err := weStore.Insert(ctx, world.Event{
		Type: world.EventUpset, Importance: world.ImportanceMajor,
		ActorID: boxerID, Data: map[string]any{"rank_gap": 4}, OccurredAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("insert world event: %v", err)
	}

	ns := store.NewNewsStore(testDB)
	row := store.News{
		WorldEventID: id,
		Headline:     "Headline",
		Body:         "Body",
		Importance:   world.ImportanceMajor,
		PublishedAt:  time.Now().UTC(),
	}
	if _, err := ns.Insert(ctx, row); err != nil {
		t.Fatalf("first Insert: %v", err)
	}
	if _, err := ns.Insert(ctx, row); err == nil {
		t.Fatal("second Insert for the same world event: want error (UNIQUE world_event_id), got nil")
	}
}
