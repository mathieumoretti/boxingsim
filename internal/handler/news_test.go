package handler

import (
	"encoding/json"
	"testing"
	"time"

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
				News: store.News{ID: 11, Headline: "H", Body: "B", Importance: world.ImportanceWorld},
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
