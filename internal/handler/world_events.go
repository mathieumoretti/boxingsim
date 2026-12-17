package handler

import (
	"net/http"
	"strconv"
	"time"

	"github.com/mormm/boxing/internal/domain"
	pkgerrors "github.com/mormm/boxing/internal/errors"
	"github.com/mormm/boxing/internal/service"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// WorldEventsHandler serves the public world event feed (MAT-181).
type WorldEventsHandler struct {
	svc *service.WorldEventService
}

// NewWorldEventHandler returns a WorldEventsHandler.
func NewWorldEventHandler(svc *service.WorldEventService) *WorldEventsHandler {
	return &WorldEventsHandler{svc: svc}
}

// worldEventJSON is the API shape of one world event. Zero-valued
// actor/target/fight ids serialize as null (the row did not involve that
// entity).
type worldEventJSON struct {
	ID         int64          `json:"id"`
	Type       string         `json:"type"`
	Importance int            `json:"importance"`
	ActorID    *int           `json:"actor_boxer_id"`
	TargetID   *int           `json:"target_boxer_id"`
	FightID    *int           `json:"fight_id"`
	Data       map[string]any `json:"data"`
	OccurredAt time.Time      `json:"occurred_at"`
}

// worldEventsResponse is the feed response with pagination metadata.
type worldEventsResponse struct {
	Events     []worldEventJSON `json:"events"`
	Pagination struct {
		Page    int  `json:"page"`
		Limit   int  `json:"limit"`
		HasNext bool `json:"has_next"`
	} `json:"pagination"`
}

// toWorldEventJSON maps a stored event to its API shape.
func toWorldEventJSON(e store.WorldEvent) worldEventJSON {
	data := e.Data
	if data == nil {
		data = map[string]any{}
	}
	out := worldEventJSON{
		ID:         e.ID,
		Type:       string(e.Type),
		Importance: int(e.Importance),
		Data:       data,
		OccurredAt: e.OccurredAt.UTC(),
	}
	if e.ActorID != 0 {
		out.ActorID = &e.ActorID
	}
	if e.TargetID != 0 {
		out.TargetID = &e.TargetID
	}
	if e.FightID != 0 {
		out.FightID = &e.FightID
	}
	return out
}

// List handles GET /world/events — the bounded, index-supported world event
// feed (newest first).
//
// Query parameters:
//
//	boxer_id       — only events where the boxer is actor or target
//	type           — one of the closed taxonomy values (ADR-010 §7)
//	importance_min — 1, 2 or 3; only events at least this important
//	page           — 1-indexed page (default 1)
//	limit          — page size (default 20, max 100)
func (h *WorldEventsHandler) List(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	p := domain.DefaultPagination()
	if err := p.FromQuery(q); err != nil {
		pkgerrors.WriteError(w, pkgerrors.BadRequest("invalid pagination parameters"))
		return
	}

	filter := store.WorldEventFilter{}

	if s := q.Get("boxer_id"); s != "" {
		id, err := strconv.Atoi(s)
		if err != nil || id <= 0 {
			pkgerrors.WriteError(w, pkgerrors.BadRequest("boxer_id must be a positive integer"))
			return
		}
		filter.BoxerID = id
	}
	if s := q.Get("type"); s != "" {
		t := world.EventType(s)
		if !t.Valid() {
			pkgerrors.WriteError(w, pkgerrors.BadRequest("unknown event type: "+s))
			return
		}
		filter.Type = t
	}
	if s := q.Get("importance_min"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || !world.Importance(n).Valid() {
			pkgerrors.WriteError(w, pkgerrors.BadRequest("importance_min must be 1, 2 or 3"))
			return
		}
		filter.MinImportance = world.Importance(n)
	}

	offset, limit := p.BuildSQLParams()

	// Fetch one extra row to derive has_next without a COUNT(*).
	events, err := h.svc.List(r.Context(), filter, limit+1, offset)
	if err != nil {
		pkgerrors.WriteError(w, pkgerrors.Internal("failed to load world events"))
		return
	}

	hasNext := len(events) > limit
	if hasNext {
		events = events[:limit]
	}

	out := worldEventsResponse{Events: make([]worldEventJSON, 0, len(events))}
	for _, e := range events {
		out.Events = append(out.Events, toWorldEventJSON(e))
	}
	out.Pagination.Page = p.Page
	out.Pagination.Limit = p.Limit
	out.Pagination.HasNext = hasNext

	pkgerrors.WriteJSON(w, http.StatusOK, out)
}
