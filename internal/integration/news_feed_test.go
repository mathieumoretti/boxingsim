//go:build integration

package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/handler"
	"github.com/mormm/boxing/internal/service"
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

// --- HTTP-level coverage (MAT-195) -----------------------------------------

// newsHTTPFixture returns the fixture's DB plus a handler wired over it.
func newsHTTPFixture(t *testing.T) (*sql.DB, *handler.NewsHandler, int, int) {
	t.Helper()
	_, testDB, _, boxerA, boxerB := newsFeedFixture(t)
	h := handler.NewNewsHandler(service.NewNewsService(store.NewNewsStore(testDB)))
	return testDB, h, boxerA, boxerB
}

type newsAPIResponse struct {
	Success bool `json:"success"`
	Data    struct {
		Items []struct {
			ID         int64   `json:"id"`
			Headline   string  `json:"headline"`
			Body       string  `json:"body"`
			EventType  string  `json:"event_type"`
			Importance int     `json:"importance"`
			OccurredAt string  `json:"occurred_at"`
			BoxerIDs   []int   `json:"boxer_ids"`
			Link       *string `json:"link"`
		} `json:"items"`
		Pagination struct {
			Page    int  `json:"page"`
			Limit   int  `json:"limit"`
			HasNext bool `json:"has_next"`
		} `json:"pagination"`
	} `json:"data"`
}

func getNews(t *testing.T, h *handler.NewsHandler, query string) newsAPIResponse {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/news"+query, nil)
	rr := httptest.NewRecorder()
	h.List(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /news%s -> %d: %s", query, rr.Code, rr.Body.String())
	}
	var resp newsAPIResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v (body: %s)", err, rr.Body.String())
	}
	return resp
}

func TestNewsFeed_API_EnvelopeAndFields(t *testing.T) {
	_, h, boxerA, boxerB := newsHTTPFixture(t)
	resp := getNews(t, h, "")
	if !resp.Success {
		t.Fatalf("success flag not true: %+v", resp)
	}
	if len(resp.Data.Items) != 3 {
		t.Fatalf("items = %d, want 3", len(resp.Data.Items))
	}
	fight := resp.Data.Items[1] // fight headline (t1)
	if fight.EventType != "fight_result" || fight.Importance != 3 {
		t.Errorf("fight item: type=%q importance=%d", fight.EventType, fight.Importance)
	}
	if fight.Link == nil || *fight.Link == "" {
		t.Errorf("fight item link is empty; want /fight/<id>")
	} else {
		var fid int
		if _, err := fmt.Sscanf(*fight.Link, "/fight/%d", &fid); err != nil || fid <= 0 {
			t.Errorf("link = %q, want /fight/<positive id>", *fight.Link)
		}
	}
	retire := resp.Data.Items[0]
	if retire.Link != nil {
		t.Errorf("retirement item link = %v, want null", *retire.Link)
	}
	if len(retire.BoxerIDs) != 1 || retire.BoxerIDs[0] != boxerB {
		t.Errorf("retirement boxer_ids = %v, want [%d]", retire.BoxerIDs, boxerB)
	}
	upset := resp.Data.Items[2]
	wantIDs := []int{boxerA, boxerB}
	sort.Ints(wantIDs)
	if len(upset.BoxerIDs) != 2 || upset.BoxerIDs[0] != wantIDs[0] || upset.BoxerIDs[1] != wantIDs[1] {
		t.Errorf("upset boxer_ids = %v, want %v", upset.BoxerIDs, wantIDs)
	}
	if resp.Data.Pagination.Page != 1 || resp.Data.Pagination.HasNext {
		t.Errorf("pagination = %+v, want page 1 no next", resp.Data.Pagination)
	}
}

func TestNewsFeed_API_Filters(t *testing.T) {
	_, h, boxerA, _ := newsHTTPFixture(t)

	resp := getNews(t, h, fmt.Sprintf("?boxer_id=%d", boxerA))
	if len(resp.Data.Items) != 2 {
		t.Errorf("boxer A filter: %d items, want 2", len(resp.Data.Items))
	}

	resp = getNews(t, h, "?importance=3")
	if len(resp.Data.Items) != 1 || resp.Data.Items[0].Importance != 3 {
		t.Errorf("importance=3: %d items, want exactly one world-level item", len(resp.Data.Items))
	}

	// Since = the fight publication time minus 1s (RFC3339 truncates to whole
	// seconds): exactly the fight and retirement rows are strictly newer.
	since := time.Now().UTC().Add(-2*time.Hour - time.Second).Format(time.RFC3339)
	resp = getNews(t, h, "?since="+since)
	if len(resp.Data.Items) != 2 {
		t.Errorf("since filter: %d items, want 2 (fight + retirement)", len(resp.Data.Items))
	}
	for _, it := range resp.Data.Items {
		if it.EventType == "upset" {
			t.Errorf("since filter returned the older upset row")
		}
	}
}

func TestNewsFeed_API_PaginationWalk(t *testing.T) {
	_, h, _, _ := newsHTTPFixture(t)
	seen := map[int64]bool{}
	pages := 0
	for page := 1; page <= 5; page++ {
		resp := getNews(t, h, fmt.Sprintf("?page=%d&limit=2", page))
		if len(resp.Data.Items) == 0 {
			if resp.Data.Pagination.HasNext {
				t.Fatalf("page %d empty but has_next=true", page)
			}
			break
		}
		pages++
		for _, it := range resp.Data.Items {
			if seen[it.ID] {
				t.Fatalf("duplicate item id %d across pages", it.ID)
			}
			seen[it.ID] = true
		}
		if !resp.Data.Pagination.HasNext && page < 2 {
			t.Errorf("page %d of 3 items should have has_next=true at limit=2", page)
		}
		if resp.Data.Pagination.HasNext && page >= 3 {
			t.Errorf("page %d should be the last (has_next=false)", page)
		}
	}
	if len(seen) != 3 || pages != 2 {
		t.Fatalf("walk saw %d unique items over %d pages, want 3 over 2", len(seen), pages)
	}
}

func TestNewsFeed_API_EmptyResultSet(t *testing.T) {
	testDB, _, _, _ := newsHTTPFixture(t) // testDB is the fixture's *sql.DB
	if _, err := testDB.Exec(`DELETE FROM news`); err != nil {
		t.Fatalf("clear news: %v", err)
	}
	h := handler.NewNewsHandler(service.NewNewsService(store.NewNewsStore(testDB)))
	req := httptest.NewRequest(http.MethodGet, "/news", nil)
	rr := httptest.NewRecorder()
	h.List(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rr.Code, rr.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	data, _ := raw["data"].(map[string]any)
	items, ok := data["items"].([]any)
	if !ok || items == nil {
		t.Fatalf("items must be a JSON array (empty not null): %s", rr.Body.String())
	}
	if len(items) != 0 {
		t.Fatalf("items = %d, want 0", len(items))
	}
}

func TestNewsFeed_API_p95Under50ms(t *testing.T) {
	if testing.Short() {
		t.Skip("p95 sanity skipped in short mode")
	}
	testDB, _, _, boxerA := newsHTTPFixture(t)
	ctx := context.Background()

	// Bulk-seed 1000 world events + news rows in one statement each. The FK /
	// UNIQUE(world_event_id) constraints require one event per row.
	_, err := testDB.ExecContext(ctx, `
		INSERT INTO world_events (type, importance, actor_boxer_id, data, occurred_at)
		SELECT 'rank_movement', 2 + (i % 2), $1,
			jsonb_build_object('pre_rank', i, 'post_rank', i - 1),
			'Today'::timestamp + (i || ' minutes')::interval
		FROM generate_series(1, 1000) AS i`, boxerA)
	if err != nil {
		t.Fatalf("bulk world_events: %v", err)
	}
	_, err = testDB.ExecContext(ctx, `
		INSERT INTO news (world_event_id, headline, body, importance, published_at)
		SELECT id, 'Bulk headline ' || id, 'Bulk body', importance, occurred_at
		FROM world_events
		WHERE NOT EXISTS (SELECT 1 FROM news n WHERE n.world_event_id = world_events.id)`)
	if err != nil {
		t.Fatalf("bulk news: %v", err)
	}

	h := handler.NewNewsHandler(service.NewNewsService(store.NewNewsStore(testDB)))
	durations := make([]time.Duration, 0, 20)
	for i := 1; i <= 20; i++ {
		start := time.Now()
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/news?page=%d&limit=25", (i%10)+1), nil)
		rr := httptest.NewRecorder()
		h.List(rr, req)
		durations = append(durations, time.Since(start))
		if rr.Code != http.StatusOK {
			t.Fatalf("request %d -> %d: %s", i, rr.Code, rr.Body.String())
		}
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p95 := durations[18] // 19th-smallest of 20 samples ≈ p95
	if p95 > 50*time.Millisecond {
		t.Errorf("p95 = %v, want < 50ms (all: %v)", p95, durations)
	}
	t.Logf("p95 = %v over 20 requests on a 1003-row table", p95)
}
