//go:build integration

package integration

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// newsFeedFixture inserts three world events with matching news rows and
// returns their store handles plus the two boxer ids:
//
//	(a) upset, actor=A target=B, importance 2, at t0
//	(b) fight_result WITH fight_id, actor=A target=B, importance 3, at t1 > t0
//	(c) retirement, actor=B only, no fight, importance 2, at t2 > t1
func newsFeedFixture(t *testing.T) (*store.NewsStore, *sql.DB, *store.WorldEventStore, int, int) {
	t.Helper()
	weStore, testDB, boxerA := setupWorldEventTest(t)

	ctx := context.Background()

	// Second boxer (target of the upset and fight result).
	var userID int
	if err := testDB.QueryRowContext(ctx, `
		INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		VALUES ($1, $2, $3, NOW(), NOW()) RETURNING id`,
		"news_feed_user2", "news_feed2@example.com", "hashed").Scan(&userID); err != nil {
		t.Fatalf("create second user: %v", err)
	}
	boxerB := newTestBoxer(t, store.NewBoxerStore(testDB), ctx, userID, "News Feed Target")

	ns := store.NewNewsStore(testDB)
	t0 := time.Now().UTC().Add(-3 * time.Hour)
	t1 := t0.Add(time.Hour)
	t2 := t0.Add(2 * time.Hour)

	// (a) upset A over B, importance 2, no fight.
	idA, err := weStore.Insert(ctx, world.Event{
		Type: world.EventUpset, Importance: world.ImportanceMajor,
		ActorID: boxerA, TargetID: boxerB,
		Data: map[string]any{"rank_gap": 4}, OccurredAt: t0,
	})
	if err != nil {
		t.Fatalf("insert upset event: %v", err)
	}
	if _, err := ns.Insert(ctx, store.News{
		WorldEventID: idA, Headline: "Upset headline", Body: "Upset body",
		Importance: world.ImportanceMajor, PublishedAt: t0,
	}); err != nil {
		t.Fatalf("insert upset news: %v", err)
	}

	// (b) fight_result with a real fight row, importance 3.
	var fightID int
	if err := testDB.QueryRowContext(ctx, `
		INSERT INTO fights (boxer1_id, boxer2_id, status, scheduled_time, start_time, end_time)
		VALUES ($1, $2, 'completed', $3, $3, $3) RETURNING id`,
		boxerA, boxerB, t1).Scan(&fightID); err != nil {
		t.Fatalf("insert fight: %v", err)
	}
	idB, err := weStore.Insert(ctx, world.Event{
		Type: world.EventFightResult, Importance: world.ImportanceWorld,
		ActorID: boxerA, TargetID: boxerB, FightID: fightID,
		Data: map[string]any{"method": "knockout", "round": 7}, OccurredAt: t1,
	})
	if err != nil {
		t.Fatalf("insert fight_result event: %v", err)
	}
	if _, err := ns.Insert(ctx, store.News{
		WorldEventID: idB, Headline: "Fight headline", Body: "Fight body",
		Importance: world.ImportanceWorld, PublishedAt: t1,
	}); err != nil {
		t.Fatalf("insert fight news: %v", err)
	}

	// (c) retirement of B only — actor=B, no target, no fight.
	idC, err := weStore.Insert(ctx, world.Event{
		Type: world.EventRetirement, Importance: world.ImportanceMajor,
		ActorID: boxerB,
		Data:    map[string]any{}, OccurredAt: t2,
	})
	if err != nil {
		t.Fatalf("insert retirement event: %v", err)
	}
	if _, err := ns.Insert(ctx, store.News{
		WorldEventID: idC, Headline: "Retirement headline", Body: "Retirement body",
		Importance: world.ImportanceMajor, PublishedAt: t2,
	}); err != nil {
		t.Fatalf("insert retirement news: %v", err)
	}

	return ns, testDB, weStore, boxerA, boxerB
}

func TestNewsStore_ListFiltered_Unfiltered_NewestFirst(t *testing.T) {
	ns, _, _, _, _ := newsFeedFixture(t)
	items, err := ns.ListFiltered(context.Background(), store.NewsFilter{}, 10, 0)
	if err != nil {
		t.Fatalf("ListFiltered: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("len = %d, want 3", len(items))
	}
	// Newest first: (c) retirement t2, (b) fight t1, (a) upset t0.
	wantOrder := []string{"Retirement headline", "Fight headline", "Upset headline"}
	for i, want := range wantOrder {
		if items[i].Headline != want {
			t.Errorf("items[%d].Headline = %q, want %q", i, items[i].Headline, want)
		}
	}
	// Joined event facts must ride along.
	if items[1].EventType != world.EventFightResult || items[1].FightID == 0 {
		t.Errorf("fight item: type=%q fightID=%d, want fight_result with a fight id", items[1].EventType, items[1].FightID)
	}
	if items[2].ActorID == 0 || items[2].TargetID == 0 {
		t.Errorf("upset item: actor=%d target=%d, want both boxer ids", items[2].ActorID, items[2].TargetID)
	}
}

func TestNewsStore_ListFiltered_BoxerFilter(t *testing.T) {
	ns, testDB, _, boxerA, boxerB := newsFeedFixture(t)
	ctx := context.Background()

	// Boxer A is actor of (a) and (b): both match.
	items, err := ns.ListFiltered(ctx, store.NewsFilter{BoxerID: boxerA}, 10, 0)
	if err != nil {
		t.Fatalf("ListFiltered A: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("A filter len = %d, want 2 (a+b)", len(items))
	}

	// Boxer B is target of (a),(b) and actor of (c): all three match — the
	// OR-target rule.
	items, err = ns.ListFiltered(ctx, store.NewsFilter{BoxerID: boxerB}, 10, 0)
	if err != nil {
		t.Fatalf("ListFiltered B: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("B filter len = %d, want 3 (a+b+c)", len(items))
	}

	// A boxer with no news matches nothing.
	var userID int
	if err := testDB.QueryRowContext(ctx, `SELECT id FROM users LIMIT 1`).Scan(&userID); err != nil {
		t.Fatalf("lookup user: %v", err)
	}
	unrelated := newTestBoxer(t, store.NewBoxerStore(testDB), ctx, userID, "Unrelated Boxer")
	items, err = ns.ListFiltered(ctx, store.NewsFilter{BoxerID: unrelated}, 10, 0)
	if err != nil {
		t.Fatalf("ListFiltered unrelated: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("unrelated filter len = %d, want 0", len(items))
	}
}

func TestNewsStore_ListFiltered_ImportanceExact(t *testing.T) {
	ns, _, _, _, _ := newsFeedFixture(t)
	items, err := ns.ListFiltered(context.Background(), store.NewsFilter{Importance: world.ImportanceMajor}, 10, 0)
	if err != nil {
		t.Fatalf("ListFiltered importance: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("importance=2 len = %d, want 2 (a+c, exact match excludes the world-level item)", len(items))
	}
	for _, it := range items {
		if it.Importance != world.ImportanceMajor {
			t.Errorf("item importance = %d, want 2", it.Importance)
		}
	}
}

func TestNewsStore_ListFiltered_Since(t *testing.T) {
	ns, _, _, _, _ := newsFeedFixture(t)
	// The fixture anchors at t0 = now-3h; fight news published at t1 = t0+1h.
	// since=t1 must return only strictly newer rows: just the retirement (c).
	t1 := time.Now().UTC().Add(-2 * time.Hour)
	items, err := ns.ListFiltered(context.Background(), store.NewsFilter{Since: t1}, 10, 0)
	if err != nil {
		t.Fatalf("ListFiltered since: %v", err)
	}
	if len(items) != 1 || items[0].Headline != "Retirement headline" {
		t.Fatalf("since len/headline = %d/%v, want exactly the retirement row", len(items), items)
	}
}
