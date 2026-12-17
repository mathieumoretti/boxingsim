//go:build integration

package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/boxer"
	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/fight"
	"github.com/mormm/boxing/internal/handler"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/config"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/service"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// setupWorldEventTest creates a fresh migrated database with one boxer and a
// WorldEventStore over it.
func setupWorldEventTest(t *testing.T) (*store.WorldEventStore, *sql.DB, int) {
	t.Helper()
	testDB, _ := db.FreshDatabaseWithMigrations(t, "world_events", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()

	var userID int
	err := testDB.QueryRowContext(ctx, `
		INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		VALUES ($1, $2, $3, NOW(), NOW()) RETURNING id`,
		"world_event_user", "world_event@example.com", "hashed").Scan(&userID)
	if err != nil {
		t.Fatalf("create test user: %v", err)
	}

	boxerID := newTestBoxer(t, store.NewBoxerStore(testDB), ctx, userID, "World Event Boxer")
	return store.NewWorldEventStore(testDB), testDB, boxerID
}

// newTestBoxer inserts a boxer and returns its id.
func newTestBoxer(t *testing.T, bs *store.BoxerStore, ctx context.Context, userID int, name string) int {
	t.Helper()
	b := &model.Boxer{
		UserID:   userID,
		Name:     name,
		Energy:   100.0,
		Health:   100.0,
		Strength: 70.0,
		Defense:  60.0,
		Agility:  80.0,
		Level:    5,
	}
	if err := bs.Create(ctx, b); err != nil {
		t.Fatalf("create boxer: %v", err)
	}
	return b.ID
}

func TestWorldEventStore_InsertAndList(t *testing.T) {
	svc, _, boxerID := setupWorldEventTest(t)
	ctx := context.Background()

	now := time.Now().UTC()
	base := world.Event{
		Type:       world.EventFightResult,
		Importance: world.ImportanceMinor,
		ActorID:    boxerID,
		Data:       map[string]any{"is_knockout": true},
		OccurredAt: now,
	}

	id, err := svc.Insert(ctx, base)
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if id <= 0 {
		t.Fatalf("Insert id = %d, want > 0", id)
	}

	// Feed query: bounded, newest first.
	list, err := svc.List(ctx, store.WorldEventFilter{}, 10, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("List len = %d, want 1", len(list))
	}
	got := list[0]
	if got.Type != world.EventFightResult || got.Importance != world.ImportanceMinor ||
		got.ActorID != boxerID || got.Data["is_knockout"] != true {
		t.Fatalf("row mismatch: %+v", got)
	}
}

func TestWorldEventStore_FilterByBoxerAndType(t *testing.T) {
	svc, testDB, boxerID := setupWorldEventTest(t)
	ctx := context.Background()

	// A second real boxer (same user) so the users FK holds.
	var userID int
	if err := testDB.QueryRowContext(ctx, `SELECT user_id FROM boxers WHERE id = $1`, boxerID).Scan(&userID); err != nil {
		t.Fatalf("look up user for second boxer: %v", err)
	}
	otherID := newTestBoxer(t, store.NewBoxerStore(testDB), ctx, userID, "Other Boxer")

	now := time.Now().UTC()
	// Three events: two for boxerID (different types), one for otherID.
	mustInsert := func(e world.Event) {
		if _, err := svc.Insert(ctx, e); err != nil {
			t.Fatalf("Insert: %v", err)
		}
	}
	mustInsert(world.Event{Type: world.EventFightResult, Importance: world.ImportanceMinor, ActorID: boxerID, OccurredAt: now})
	mustInsert(world.Event{Type: world.EventRetirement, Importance: world.ImportanceMajor, ActorID: boxerID, OccurredAt: now})
	mustInsert(world.Event{Type: world.EventRetirement, Importance: world.ImportanceMajor, ActorID: otherID, OccurredAt: now})

	// Filter by boxer (actor OR target) → the two rows for boxerID.
	byBoxer, err := svc.List(ctx, store.WorldEventFilter{BoxerID: boxerID}, 10, 0)
	if err != nil {
		t.Fatalf("List(boxer): %v", err)
	}
	if len(byBoxer) != 2 {
		t.Fatalf("List(boxer) len = %d, want 2", len(byBoxer))
	}

	// Filter by type.
	byType, err := svc.List(ctx, store.WorldEventFilter{Type: world.EventRetirement}, 10, 0)
	if err != nil {
		t.Fatalf("List(type): %v", err)
	}
	if len(byType) != 2 {
		t.Fatalf("List(type) len = %d, want 2", len(byType))
	}

	// Combined: boxer + type → the one retirement row for boxerID.
	both, err := svc.List(ctx, store.WorldEventFilter{BoxerID: boxerID, Type: world.EventRetirement}, 10, 0)
	if err != nil {
		t.Fatalf("List(both): %v", err)
	}
	if len(both) != 1 {
		t.Fatalf("List(both) len = %d, want 1", len(both))
	}
}

func TestWorldEventStore_RejectsInvalidType(t *testing.T) {
	svc, _, boxerID := setupWorldEventTest(t)
	ctx := context.Background()

	_, err := svc.Insert(ctx, world.Event{
		Type:       world.EventType("bogus"),
		Importance: world.ImportanceMinor,
		ActorID:    boxerID,
		OccurredAt: time.Now().UTC(),
	})
	if err == nil {
		t.Fatal("expected error for invalid event type, got nil")
	}
}

// TestWorldEventRecordedAtFightEnd verifies that a simulated fight writes a
// fight_result world event linked to the fight, and that reprocessing a
// completed fight does not duplicate the events (MAT-181).
func TestWorldEventRecordedAtFightEnd(t *testing.T) {
	wes, testDB, boxerID := setupWorldEventTest(t)
	ctx := context.Background()

	// A second boxer for the opponent.
	var userID int
	if err := testDB.QueryRowContext(ctx, `SELECT user_id FROM boxers WHERE id = $1`, boxerID).Scan(&userID); err != nil {
		t.Fatalf("look up user for second boxer: %v", err)
	}
	opponentID := newTestBoxer(t, store.NewBoxerStore(testDB), ctx, userID, "Opponent Boxer")

	cfg, _ := config.Load()
	if cfg == nil {
		cfg = &config.Config{}
	}
	if cfg.Fight.Simulation.MaxRounds == 0 {
		cfg.Fight.Simulation = config.FightSimulationConfig{
			Version:          "1.0.0",
			MaxRounds:        12,
			DamageMultiplier: 0.1,
			EvasionThreshold: 0.4,
			EnergyDrain:      10.0,
			ExperienceGain:   50.0,
		}
	}

	boxerStore := store.NewBoxerStore(testDB)
	fightSvc := fight.NewFightService(store.NewFightStore(testDB), boxerStore, cfg, boxer.NewBoxerService(boxerStore), nil)
	fightSvc.SetWorldEvents(store.NewWorldEventStore(testDB), store.NewRankingsStore(testDB), world.DefaultImportanceRules)

	f, err := fightSvc.Schedule(boxerID, opponentID, time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatalf("Schedule: %v", err)
	}

	if err := fightSvc.SimulateFight(f.ID); err != nil {
		t.Fatalf("SimulateFight: %v", err)
	}

	events, err := wes.List(ctx, store.WorldEventFilter{}, 100, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	found := false
	for _, e := range events {
		if e.Type != world.EventFightResult || e.FightID != f.ID {
			continue
		}
		found = true
		if e.ActorID != boxerID && e.ActorID != opponentID {
			t.Errorf("fight_result actor = %d, want %d or %d", e.ActorID, boxerID, opponentID)
		}
		if e.Importance < 1 || e.Importance > 3 {
			t.Errorf("fight_result importance = %d, want 1-3", e.Importance)
		}
	}
	if !found {
		t.Fatalf("no fight_result event recorded for fight %d; got %+v", f.ID, events)
	}

	// Idempotent reprocessing: the fight is no longer 'scheduled', so a second
	// SimulateFight must be a no-op and must not duplicate world events.
	before := len(events)
	if err := fightSvc.SimulateFight(f.ID); err != nil {
		t.Fatalf("SimulateFight re-run: %v", err)
	}
	again, err := wes.List(ctx, store.WorldEventFilter{}, 100, 0)
	if err != nil {
		t.Fatalf("List after re-run: %v", err)
	}
	if len(again) != before {
		t.Fatalf("reprocessing changed world_events count: %d → %d", before, len(again))
	}
}

// TestWorldEventRecordedOnGoalAchievement verifies that an achieved AI career
// goal produces exactly one goal_achieved world event in the goal-resolution
// transaction, and that reprocessing the same fight does not duplicate it
// (MAT-181, ADR-010 §6-7).
func TestWorldEventRecordedOnGoalAchievement(t *testing.T) {
	wes, testDB, boxerID := setupWorldEventTest(t)
	ctx := context.Background()

	var userID int
	if err := testDB.QueryRowContext(ctx, `SELECT user_id FROM boxers WHERE id = $1`, boxerID).Scan(&userID); err != nil {
		t.Fatalf("look up user: %v", err)
	}
	opponentID := newTestBoxer(t, store.NewBoxerStore(testDB), ctx, userID, "Rival Boxer")

	// The AI boxer: a persona makes OnFightCompleted evaluate goals.
	personaStore := store.NewPersonaStore(testDB)
	if err := personaStore.Upsert(ctx, &model.Persona{
		BoxerID:    boxerID,
		Archetype:  "grinder",
		Aggression: 0.6,
		Discipline: 0.5,
		Ambition:   0.7,
		Caution:    0.4,
		Potential:  0.5,
	}); err != nil {
		t.Fatalf("upsert persona: %v", err)
	}

	// An active rival_challenge goal on the opponent: defeating the rival
	// achieves it.
	now := time.Now().UTC()
	goalStore := store.NewGoalStore(testDB)
	if _, err := goalStore.Insert(ctx, boxerID, model.Goal{
		Type:     "rival_challenge",
		Params:   map[string]any{"boxer_id": opponentID},
		Priority: 1.0,
	}, now); err != nil {
		t.Fatalf("insert goal: %v", err)
	}

	// A completed fight won by the AI boxer against the rival.
	var fightID int
	err := testDB.QueryRowContext(ctx, `
		INSERT INTO fights (boxer1_id, boxer2_id, status, winner_id, round, created_at, updated_at)
		VALUES ($1, $2, 'completed', $1, 12, NOW(), NOW()) RETURNING id`,
		boxerID, opponentID).Scan(&fightID)
	if err != nil {
		t.Fatalf("insert completed fight: %v", err)
	}

	boxerStore := store.NewBoxerStore(testDB)
	lg := logger.New("TEST")
	goalSvc := service.NewGoalService(testDB, boxerStore, personaStore,
		store.NewFightStore(testDB), store.NewRankingsStore(testDB), goalStore,
		30*24*time.Hour, 1, 3, *lg)
	goalSvc.SetWorldEvents(wes)

	if err := goalSvc.OnFightCompleted(ctx, domain.BoxerID(boxerID), fightID, now); err != nil {
		t.Fatalf("OnFightCompleted: %v", err)
	}

	countGoalEvents := func() []store.WorldEvent {
		list, err := wes.List(ctx, store.WorldEventFilter{Type: world.EventGoalAchieved}, 100, 0)
		if err != nil {
			t.Fatalf("List(goal_achieved): %v", err)
		}
		return list
	}

	events := countGoalEvents()
	if len(events) != 1 {
		t.Fatalf("goal_achieved events = %d, want 1: %+v", len(events), events)
	}
	e := events[0]
	if e.ActorID != boxerID || e.FightID != fightID {
		t.Errorf("event actor/fight = %d/%d, want %d/%d", e.ActorID, e.FightID, boxerID, fightID)
	}
	if e.Importance != world.ImportanceMinor {
		t.Errorf("importance = %d, want %d (ADR-010 §7: goals are minor for now)", e.Importance, world.ImportanceMinor)
	}
	if e.Data["goal_type"] != "rival_challenge" {
		t.Errorf("data.goal_type = %v, want rival_challenge", e.Data["goal_type"])
	}

	// Idempotent reprocessing: the decision log guards the second call, so no
	// duplicate event may appear.
	if err := goalSvc.OnFightCompleted(ctx, domain.BoxerID(boxerID), fightID, now); err != nil {
		t.Fatalf("OnFightCompleted re-run: %v", err)
	}
	if again := countGoalEvents(); len(again) != 1 {
		t.Fatalf("reprocessing changed goal_achieved count: 1 → %d", len(again))
	}
}

// worldEventAPIResponse mirrors the GET /world/events response shape.
type worldEventAPIResponse struct {
	Events []struct {
		ID         int64  `json:"id"`
		Type       string `json:"type"`
		Importance int    `json:"importance"`
		ActorID    *int   `json:"actor_boxer_id"`
	} `json:"events"`
	Pagination struct {
		Page    int  `json:"page"`
		Limit   int  `json:"limit"`
		HasNext bool `json:"has_next"`
	} `json:"pagination"`
}

// TestWorldEventsAPI_ListAndFilters exercises GET /world/events: the feed,
// the boxer/type/importance filters, pagination with has_next, and 400
// responses for invalid filter values (MAT-181).
func TestWorldEventsAPI_ListAndFilters(t *testing.T) {
	wes, _, boxerID := setupWorldEventTest(t)
	ctx := context.Background()

	now := time.Now().UTC()
	mustInsert := func(e world.Event) {
		if _, err := wes.Insert(ctx, e); err != nil {
			t.Fatalf("Insert: %v", err)
		}
	}
	mustInsert(world.Event{Type: world.EventFightResult, Importance: world.ImportanceMinor, ActorID: boxerID, OccurredAt: now})
	mustInsert(world.Event{Type: world.EventRetirement, Importance: world.ImportanceMajor, ActorID: boxerID, OccurredAt: now})
	mustInsert(world.Event{Type: world.EventUpset, Importance: world.ImportanceWorld, ActorID: boxerID, OccurredAt: now})

	h := handler.NewWorldEventHandler(service.NewWorldEventService(wes, world.DefaultImportanceRules, *logger.New("TEST")))
	get := func(t *testing.T, target string) (int, worldEventAPIResponse) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rr := httptest.NewRecorder()
		h.List(rr, req)
		var resp worldEventAPIResponse
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal %s (status %d): %v\nbody: %s", target, rr.Code, err, rr.Body.String())
		}
		return rr.Code, resp
	}

	// Full feed: all three events, newest first.
	code, resp := get(t, "/world/events")
	if code != http.StatusOK {
		t.Fatalf("GET /world/events status = %d, want 200", code)
	}
	if len(resp.Events) != 3 {
		t.Fatalf("feed len = %d, want 3", len(resp.Events))
	}
	if resp.Events[0].Type != string(world.EventUpset) {
		t.Fatalf("feed[0].type = %q, want %q (newest first)", resp.Events[0].Type, world.EventUpset)
	}
	if resp.Events[0].ActorID == nil || *resp.Events[0].ActorID != boxerID {
		t.Fatalf("feed[0].actor_boxer_id = %v, want %d", resp.Events[0].ActorID, boxerID)
	}
	if resp.Pagination.Page != 1 || resp.Pagination.Limit != 20 || resp.Pagination.HasNext {
		t.Fatalf("pagination = %+v, want page 1 limit 20 has_next false", resp.Pagination)
	}

	// Type filter.
	if _, resp := get(t, "/world/events?type=retirement"); len(resp.Events) != 1 || resp.Events[0].Type != "retirement" {
		t.Fatalf("type filter: %+v, want exactly the retirement event", resp.Events)
	}

	// Importance floor filter.
	if _, resp := get(t, "/world/events?importance_min=2"); len(resp.Events) != 2 {
		t.Fatalf("importance_min=2: got %d events, want 2", len(resp.Events))
	}

	// Boxer filter (actor or target).
	if _, resp := get(t, "/world/events?boxer_id=999999"); len(resp.Events) != 0 {
		t.Fatalf("boxer_id=999999 (unrelated): got %d events, want 0", len(resp.Events))
	}
	if _, resp := get(t, "/world/events?boxer_id="+strconv.Itoa(boxerID)); len(resp.Events) != 3 {
		t.Fatalf("boxer_id=%d: got %d events, want 3", boxerID, len(resp.Events))
	}

	// Pagination with has_next.
	if _, resp := get(t, "/world/events?limit=2"); len(resp.Events) != 2 || !resp.Pagination.HasNext {
		t.Fatalf("limit=2: got %+v, want 2 events has_next true", resp)
	}
	if _, resp := get(t, "/world/events?limit=2&page=2"); len(resp.Events) != 1 || resp.Pagination.HasNext {
		t.Fatalf("limit=2&page=2: got %+v, want 1 event has_next false", resp)
	}

	// Invalid filter values → 400.
	for _, target := range []string{
		"/world/events?type=bogus",
		"/world/events?importance_min=9",
		"/world/events?boxer_id=abc",
	} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rr := httptest.NewRecorder()
		h.List(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Errorf("GET %s status = %d, want 400", target, rr.Code)
		}
	}
}
