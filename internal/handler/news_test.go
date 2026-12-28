package handler

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	_ "github.com/lib/pq" // postgres driver for the placeholder-db test

	"github.com/mormm/boxing/internal/service"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

func TestToNewsJSON_BoxerIDs(t *testing.T) {
	tests := []struct {
		name     string
		actor    int
		target   int
		wantIDs  []int
		fightID  int
		wantLink *string
	}{
		{"dedupes actor==target", 5, 5, []int{5}, 0, nil},
		{"actor zero keeps target only", 0, 7, []int{7}, 0, nil},
		{"ascending order", 2, 9, []int{2, 9}, 0, nil},
		{"target before actor sorts ascending", 9, 2, []int{2, 9}, 0, nil},
		{"no ids yields empty non-nil slice", 0, 0, []int{}, 0, nil},
		{"fight id produces link", 3, 4, []int{3, 4}, 42, func() *string { s := "/fight/42"; return &s }()},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			item := store.NewsItem{
				News:      store.News{ID: 11, Headline: "H", Body: "B", Importance: world.ImportanceWorld},
				EventType: world.EventFightResult, ActorID: tc.actor, TargetID: tc.target, FightID: tc.fightID,
			}
			got := toNewsJSON(item)
			if !jsonEqual(got.BoxerIDs, tc.wantIDs) {
				t.Errorf("BoxerIDs = %v, want %v", got.BoxerIDs, tc.wantIDs)
			}
			if got.BoxerIDs == nil {
				t.Errorf("BoxerIDs is nil; must serialize as [] not null")
			}
			if !strPtrEqual(got.Link, tc.wantLink) {
				t.Errorf("Link = %v, want %v", got.Link, tc.wantLink)
			}
		})
	}
}

func TestToNewsJSON_LinkNilWithoutFight(t *testing.T) {
	item := store.NewsItem{
		News:      store.News{ID: 1},
		EventType: world.EventRetirement, ActorID: 8,
	}
	got := toNewsJSON(item)
	if got.Link != nil {
		t.Errorf("Link = %v, want nil for a non-fight event", *got.Link)
	}
}

func TestToNewsJSON_ScalarFields(t *testing.T) {
	published := time.Date(2026, 12, 28, 10, 30, 0, 0, time.FixedZone("X", 3600))
	item := store.NewsItem{
		News: store.News{
			ID: 77, Headline: "Head!", Body: "Body.",
			Importance: world.ImportanceWorld, PublishedAt: published,
		},
		EventType: world.EventUpset, ActorID: 1, TargetID: 2,
	}
	got := toNewsJSON(item)
	if got.ID != 77 {
		t.Errorf("ID = %d, want 77", got.ID)
	}
	if got.Headline != "Head!" || got.Body != "Body." {
		t.Errorf("headline/body mismatch: %q/%q", got.Headline, got.Body)
	}
	if got.EventType != string(world.EventUpset) {
		t.Errorf("EventType = %q, want %q", got.EventType, world.EventUpset)
	}
	if got.Importance != 3 {
		t.Errorf("Importance = %d, want 3", got.Importance)
	}
	if !got.OccurredAt.Equal(published.UTC()) {
		t.Errorf("OccurredAt = %v, want UTC-normalized %v", got.OccurredAt, published.UTC())
	}
	// JSON round-trip: keys must match the contract.
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, key := range []string{"id", "headline", "body", "event_type", "importance", "occurred_at", "boxer_ids", "link"} {
		if _, ok := m[key]; !ok {
			t.Errorf("JSON missing key %q: %s", key, raw)
		}
	}
}

// newTestNewsHandler builds a handler whose service is bound to a nil *sql.DB.
// Validation-failure paths never touch the store; the one dispatch-past-
// validation case asserts a non-400 status (the nil db yields 500), proving
// the request got through parameter validation.
func newTestNewsHandler() *NewsHandler {
	return NewNewsHandler(service.NewNewsService(store.NewNewsStore(nil)))
}

func TestNewsHandler_List_BadParams(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{"limit zero", "?limit=0"},
		{"limit non-numeric", "?limit=abc"},
		{"limit negative", "?limit=-5"},
		{"page negative", "?page=-1"},
		{"page non-numeric", "?page=x"},
		{"page huge (overflow guard)", "?page=99999999999999999999"},
		{"importance too high", "?importance=9"},
		{"importance zero", "?importance=0"},
		{"importance non-numeric", "?importance=x"},
		{"boxer_id negative", "?boxer_id=-3"},
		{"boxer_id non-numeric", "?boxer_id=x"},
		{"since not a date", "?since=not-a-date"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodGet, "/news"+tc.query, nil)
			newTestNewsHandler().List(w, r)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 for %s (body: %s)", w.Code, tc.query, w.Body.String())
			}
			var body map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatalf("error envelope not JSON: %v", err)
			}
			if _, ok := body["error"]; !ok {
				t.Errorf("response missing \"error\" key: %s", w.Body.String())
			}
			if _, ok := body["success"]; ok {
				t.Errorf("error response must not carry \"success\": %s", w.Body.String())
			}
		})
	}
}

func TestNewsHandler_List_ValidParamsPastValidation(t *testing.T) {
	// All params valid: the handler must reach the store. A closed db surfaces
	// as a query error → 500; the point is it is NOT a 400 (validation passed).
	db, err := sql.Open("postgres", "postgres://invalid@127.0.0.1:1/none?sslmode=disable&connect_timeout=1s")
	if err != nil {
		t.Fatalf("open placeholder db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/news?boxer_id=1&importance=2&page=1&limit=10", nil)
	NewNewsHandler(service.NewNewsService(store.NewNewsStore(db))).List(w, r)
	if w.Code == http.StatusBadRequest {
		t.Fatalf("valid params rejected with 400: %s", w.Body.String())
	}
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 from the failing store (proves validation passed)", w.Code)
	}
}

func jsonEqual(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func strPtrEqual(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
