package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/mormm/boxing/internal/store"
)

// NewsService is the business-logic layer for the news feed API (MAT-195).
// It is a thin pass-through over NewsStore — the read path has no rules of
// its own yet — kept as a separate layer so validation and future enrichment
// (e.g. caching, boxer name resolution) have a home without touching handlers.
type NewsService struct {
	store *store.NewsStore
}

// NewNewsService returns a NewsService bound to the given store.
func NewNewsService(s *store.NewsStore) *NewsService {
	return &NewsService{store: s}
}

// List returns news items joined with their world events, newest first,
// applying the filter and page bounds. limit/offset are passed through to
// the store unchanged (the handler derives them from the query string).
func (s *NewsService) List(ctx context.Context, f store.NewsFilter, limit, offset int) ([]store.NewsItem, error) {
	return s.store.ListFiltered(ctx, f, limit, offset)
}

// QuietWorldPulse is the one-line summary rendered when the window holds no
// event types the pulse summarizes (MAT-203).
const QuietWorldPulse = "A quiet day in the boxing world"

// FormatWorldPulse renders per-type world-event counts as the dashboard's
// one-line "world pulse" (MAT-203): "12 fights completed · 1 retirement".
// Fight outcomes fold fight_result and upset together; retirements count
// separately. Segments with zero counts are omitted; an all-zero window
// yields QuietWorldPulse. Segment order is fixed (fights, then retirements)
// so the line is stable across requests.
func FormatWorldPulse(counts map[string]int) string {
	fights := counts["fight_result"] + counts["upset"]
	retirements := counts["retirement"]

	parts := make([]string, 0, 2)
	if fights > 0 {
		parts = append(parts, plural(fights, "fight completed", "fights completed"))
	}
	if retirements > 0 {
		parts = append(parts, plural(retirements, "retirement"))
	}
	if len(parts) == 0 {
		return QuietWorldPulse
	}
	return strings.Join(parts, " · ")
}

// plural renders "N noun[s]" with a trivial singular/plural rule. irregular
// carries the explicit plural form when adding "s" would be wrong
// ("fight completed" → "fights completed").
func plural(n int, noun string, irregular ...string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, noun)
	}
	if len(irregular) > 0 {
		return fmt.Sprintf("%d %s", n, irregular[0])
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
