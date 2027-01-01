package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/mormm/boxing/internal/domain"
	pkgerrors "github.com/mormm/boxing/internal/errors"
	"github.com/mormm/boxing/internal/model"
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

// Career timeline pagination bounds (MAT-206): ticket-pinned default, same
// max as the news feed. Parsed manually (news.go pattern) because
// domain.Pagination's DefaultLimit is 20.
const (
	careerDefaultLimit = 30
	careerMaxLimit     = 100
	careerMaxPage      = 1000000 // guards (page-1)*limit against int overflow
)

// GetCareer returns the boxer's curated career timeline (MAT-206): labeled
// biography items newest-first plus the computed summary block, paginated.
// Also served at /boxers/{id}/timeline (alias — same handler).
func (h *CareerHandler) GetCareer(w http.ResponseWriter, r *http.Request) {
	// Routes are registered as /boxers/{id}/career|/timeline; extract the id segment.
	idStr := strings.Split(strings.TrimPrefix(r.URL.Path, "/boxers/"), "/")[0]
	boxerID, err := strconv.Atoi(idStr)
	if err != nil {
		pkgerrors.WriteError(w, pkgerrors.Validation("id", "Invalid boxer ID"))
		return
	}

	q := r.URL.Query()

	page := 1
	if s := q.Get("page"); s != "" {
		n, perr := strconv.Atoi(s)
		if perr != nil || n < 1 || n > careerMaxPage {
			pkgerrors.WriteError(w, pkgerrors.BadRequest("page must be a positive integer"))
			return
		}
		page = n
	}

	limit := careerDefaultLimit
	if s := q.Get("limit"); s != "" {
		n, lerr := strconv.Atoi(s)
		if lerr != nil || n <= 0 {
			pkgerrors.WriteError(w, pkgerrors.BadRequest("limit must be a positive integer"))
			return
		}
		if n > careerMaxLimit {
			n = careerMaxLimit
		}
		limit = n
	}

	view, err := h.svc.TimelineView(r.Context(), boxerID)
	if err != nil {
		if errors.Is(err, service.ErrBoxerNotFound) {
			pkgerrors.WriteError(w, pkgerrors.NotFound("boxer"))
			return
		}
		pkgerrors.WriteError(w, pkgerrors.Internal("Failed to load career timeline"))
		return
	}

	items := view.Items
	if items == nil {
		items = []model.CuratedItem{} // never serialize null
	}
	p := domain.Pagination{Page: page, Limit: limit}
	pageItems, hasNext := domain.Slice(p, items)

	pkgerrors.WriteSuccess(w, http.StatusOK, map[string]any{
		"items": pageItems,
		"summary": map[string]any{
			"peak_rank":      view.Summary.PeakRank,
			"best_win":       view.Summary.BestWin,
			"longest_streak": view.Summary.LongestStreak,
			"career_span":    view.Summary.CareerSpan,
			"retired":        view.Summary.Retired,
			"retired_at":     view.Summary.RetiredAt,
		},
		"pagination": map[string]any{
			"page":     page,
			"limit":    limit,
			"has_next": hasNext,
		},
	})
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
