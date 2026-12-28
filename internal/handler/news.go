package handler

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"

	pkgerrors "github.com/mormm/boxing/internal/errors"
	"github.com/mormm/boxing/internal/service"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// News pagination bounds (MAT-195): ticket-pinned defaults, distinct from
// domain.DefaultLimit.
const (
	newsDefaultLimit = 25
	newsMaxLimit     = 100
)

// NewsHandler serves the public news feed (MAT-195).
type NewsHandler struct {
	svc *service.NewsService
}

// NewNewsHandler returns a NewsHandler bound to the given service.
func NewNewsHandler(svc *service.NewsService) *NewsHandler {
	return &NewsHandler{svc: svc}
}

// List handles GET /news — the paginated, newest-first news feed.
//
// Query parameters:
//
//	page          — 1-indexed page (default 1)
//	limit         — page size (default 25, max 100)
//	importance    — exact level: 1, 2 or 3
//	boxer_id      — only news about that boxer (actor or target)
//	since         — RFC3339 game time; only news published strictly after it
func (h *NewsHandler) List(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	const maxPage = 1000000 // guards (page-1)*limit against int overflow on huge ?page= values

	page := 1
	if s := q.Get("page"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > maxPage {
			pkgerrors.WriteError(w, pkgerrors.BadRequest("page must be a positive integer"))
			return
		}
		page = n
	}

	limit := newsDefaultLimit
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			pkgerrors.WriteError(w, pkgerrors.BadRequest("limit must be a positive integer"))
			return
		}
		if n > newsMaxLimit {
			n = newsMaxLimit
		}
		limit = n
	}

	filter := store.NewsFilter{}
	if s := q.Get("importance"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || !world.Importance(n).Valid() {
			pkgerrors.WriteError(w, pkgerrors.BadRequest("importance must be 1, 2 or 3"))
			return
		}
		filter.Importance = world.Importance(n)
	}
	if s := q.Get("boxer_id"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			pkgerrors.WriteError(w, pkgerrors.BadRequest("boxer_id must be a positive integer"))
			return
		}
		filter.BoxerID = n
	}
	if s := q.Get("since"); s != "" {
		ts, err := time.Parse(time.RFC3339, s)
		if err != nil {
			pkgerrors.WriteError(w, pkgerrors.BadRequest("since must be an RFC3339 timestamp"))
			return
		}
		filter.Since = ts
	}

	offset := (page - 1) * limit

	// Fetch one extra row to derive has_next without a COUNT(*).
	items, err := h.svc.List(r.Context(), filter, limit+1, offset)
	if err != nil {
		pkgerrors.WriteError(w, pkgerrors.Internal("failed to load news"))
		return
	}

	hasNext := len(items) > limit
	if hasNext {
		items = items[:limit]
	}
	jsonItems := make([]newsJSON, 0, len(items))
	for _, item := range items {
		jsonItems = append(jsonItems, toNewsJSON(item))
	}

	pkgerrors.WriteSuccess(w, http.StatusOK, map[string]any{
		"items": jsonItems,
		"pagination": map[string]any{
			"page":     page,
			"limit":    limit,
			"has_next": hasNext,
		},
	})
}

// newsJSON is the API shape of one news item (MAT-195). boxer_ids is always a
// non-nil slice (serializes as [] not null); link is nil unless the underlying
// world event is tied to a fight.
type newsJSON struct {
	ID         int64     `json:"id"`
	Headline   string    `json:"headline"`
	Body       string    `json:"body"`
	EventType  string    `json:"event_type"`
	Importance int       `json:"importance"`
	OccurredAt time.Time `json:"occurred_at"`
	BoxerIDs   []int     `json:"boxer_ids"`
	Link       *string   `json:"link"`
}

// toNewsJSON maps a stored news item (with its joined event facts) to the API
// shape. boxer_ids are the distinct non-zero actor/target ids, ascending;
// link is "/fight/{id}" when the event has a fight id, else nil.
func toNewsJSON(item store.NewsItem) newsJSON {
	ids := make([]int, 0, 2)
	seen := map[int]bool{}
	for _, id := range []int{item.ActorID, item.TargetID} {
		if id != 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)

	out := newsJSON{
		ID:         item.ID,
		Headline:   item.Headline,
		Body:       item.Body,
		EventType:  string(item.EventType),
		Importance: int(item.Importance),
		OccurredAt: item.PublishedAt.UTC(),
		BoxerIDs:   ids,
	}
	if item.FightID != 0 {
		link := fmt.Sprintf("/fight/%d", item.FightID)
		out.Link = &link
	}
	return out
}
