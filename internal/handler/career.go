package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/mormm/boxing/internal/domain"
	pkgerrors "github.com/mormm/boxing/internal/errors"
	"github.com/mormm/boxing/internal/service"
)

// CareerHandler exposes the AI boxer career API: a per-boxer career timeline
// (GET /boxers/{id}/career) and the AI roster (GET /boxers?scope=ai).
type CareerHandler struct {
	svc *service.CareerService
}

// NewCareerHandler creates a CareerHandler backed by the given CareerService.
func NewCareerHandler(svc *service.CareerService) *CareerHandler {
	return &CareerHandler{svc: svc}
}

// writeCareerPage sends the standard success envelope with a page of items and
// its pagination block.
func writeCareerPage(w http.ResponseWriter, p domain.Pagination, items any, hasNext bool) {
	pkgerrors.WriteSuccess(w, http.StatusOK, map[string]any{
		"items": items,
		"pagination": map[string]any{
			"page":     p.Page,
			"limit":    p.Limit,
			"has_next": hasNext,
		},
	})
}

// GetCareer returns the boxer's career timeline (completed fights and
// milestone world events, newest first), paginated.
func (h *CareerHandler) GetCareer(w http.ResponseWriter, r *http.Request) {
	// Routes are registered as /boxers/{id}/career; extract the id segment.
	idStr := strings.Split(strings.TrimPrefix(r.URL.Path, "/boxers/"), "/")[0]
	boxerID, err := strconv.Atoi(idStr)
	if err != nil {
		pkgerrors.WriteError(w, pkgerrors.Validation("id", "Invalid boxer ID"))
		return
	}

	p := domain.Pagination{}
	if err := p.FromQuery(r.URL.Query()); err != nil {
		pkgerrors.WriteError(w, pkgerrors.BadRequest("Invalid pagination parameters"))
		return
	}

	items, err := h.svc.Timeline(r.Context(), boxerID)
	if err != nil {
		if errors.Is(err, service.ErrBoxerNotFound) {
			pkgerrors.WriteError(w, pkgerrors.NotFound("boxer"))
			return
		}
		pkgerrors.WriteError(w, pkgerrors.Internal("Failed to load career timeline"))
		return
	}

	page, hasNext := domain.Slice(p, items)
	writeCareerPage(w, p, page, hasNext)
}

// ListAI returns the AI roster (boxers with a persona), optionally filtered by
// career stage and archetype, paginated.
func (h *CareerHandler) ListAI(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	if q.Get("scope") != "ai" {
		pkgerrors.WriteError(w, pkgerrors.BadRequest("scope must be 'ai'"))
		return
	}

	stage := domain.CareerStage(q.Get("stage"))
	if stage != "" && !stage.Valid() {
		pkgerrors.WriteError(w, pkgerrors.BadRequest("Invalid career stage"))
		return
	}

	p := domain.Pagination{}
	if err := p.FromQuery(q); err != nil {
		pkgerrors.WriteError(w, pkgerrors.BadRequest("Invalid pagination parameters"))
		return
	}

	summaries, err := h.svc.AIBoxers(r.Context(), service.AIBoxerFilter{
		Stage:     stage,
		Archetype: q.Get("archetype"),
	})
	if err != nil {
		pkgerrors.WriteError(w, pkgerrors.Internal("Failed to load AI roster"))
		return
	}

	page, hasNext := domain.Slice(p, summaries)
	writeCareerPage(w, p, page, hasNext)
}
