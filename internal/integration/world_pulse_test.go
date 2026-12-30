//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/handler"
	"github.com/mormm/boxing/internal/platform/cors"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// TestWorldPulse_CountsWindowedEvents verifies CountEventsSince buckets events
// by type inside the window and excludes older ones (MAT-203).
func TestWorldPulse_CountsWindowedEvents(t *testing.T) {
	weStore, testDB, boxerID := setupWorldEventTest(t)
	ctx := context.Background()

	// Anchor events relative to the fresh DB's game clock default:
	// game_anchor = 2030-01-01 08:00:00, running at speed 60 — occurred_at is
	// stored verbatim, so use explicit timestamps around "now-ish".
	recent := time.Date(2030, 1, 1, 7, 0, 0, 0, time.UTC)  // inside a 24h window ending 08:00
	old := time.Date(2029, 12, 30, 7, 0, 0, 0, time.UTC)   // far outside

	insert := func(evtType world.EventType, at time.Time) {
		t.Helper()
		if _, err := weStore.Insert(ctx, world.Event{
			Type: evtType, Importance: world.ImportanceMinor,
			ActorID: boxerID, OccurredAt: at,
		}); err != nil {
			t.Fatalf("insert %s event: %v", evtType, err)
		}
	}

	insert(world.EventFightResult, recent)
	insert(world.EventUpset, recent)
	insert(world.EventRetirement, recent)
	insert(world.EventFightResult, old) // must not be counted

	counts, err := weStore.CountEventsSince(ctx, time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("CountEventsSince: %v", err)
	}

	if counts["fight_result"] != 1 {
		t.Errorf("fight_result count = %d, want 1 (old event excluded)", counts["fight_result"])
	}
	if counts["upset"] != 1 || counts["retirement"] != 1 {
		t.Errorf("unexpected counts: %+v", counts)
	}
	if _, ok := counts["rank_movement"]; ok {
		t.Errorf("types with no events must be absent from the map")
	}
	_ = testDB
}

// TestWorldPulse_Endpoint verifies GET /world/pulse returns the formatted one-
// line pulse over a fresh migrated DB (default clock running from game start).
func TestWorldPulse_Endpoint(t *testing.T) {
	testDB, _ := db.FreshDatabaseWithMigrations(t, "world_pulse", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()

	var userID int
	if err := testDB.QueryRowContext(ctx, `
		INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		VALUES ($1, $2, $3, NOW(), NOW()) RETURNING id`,
		"pulse_user", "pulse@example.com", "hashed").Scan(&userID); err != nil {
		t.Fatalf("create user: %v", err)
	}
	boxerID := newTestBoxer(t, store.NewBoxerStore(testDB), ctx, userID, "Pulse Boxer")

	weStore := store.NewWorldEventStore(testDB)
	// Event at the default game anchor (2030-01-01 08:00 UTC): inside the
	// 24h window of a freshly initialized running clock.
	if _, err := weStore.Insert(ctx, world.Event{
		Type: world.EventFightResult, Importance: world.ImportanceMajor,
		ActorID: boxerID, OccurredAt: time.Date(2030, 1, 1, 8, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("insert event: %v", err)
	}

	h := handler.NewWorldPulseHandler(weStore, testDB)
	router := mux.NewRouter()
	router.Use(cors.Middleware)
	router.HandleFunc("/world/pulse", h.GetPulse).Methods("GET")

	server := httptest.NewServer(router)
	defer server.Close()

	resp, err := http.Get(server.URL + "/world/pulse")
	if err != nil {
		t.Fatalf("GET /world/pulse: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var parsed struct {
		Success bool `json:"success"`
		Data    struct {
			Pulse       string `json:"pulse"`
			WindowHours int    `json:"window_hours"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !parsed.Success {
		t.Fatalf("expected success envelope, got %+v", parsed)
	}
	if parsed.Data.WindowHours != 24 {
		t.Errorf("window_hours = %d, want 24", parsed.Data.WindowHours)
	}
	if parsed.Data.Pulse == "" || parsed.Data.Pulse == "A quiet day in the boxing world" {
		t.Errorf("pulse = %q, want a fights-completed segment", parsed.Data.Pulse)
	}
}