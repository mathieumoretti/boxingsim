package handler

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"strconv"
	"time"

	pkgerrors "github.com/mormm/boxing/internal/errors"
	"github.com/mormm/boxing/internal/model"
)

// World fight calendar query defaults (MAT-190).
const (
	calendarDefaultLimit  = 50
	calendarMinLimit      = 1
	calendarMaxLimit      = 200
	calendarDefaultWindow = 14 * 24 * time.Hour
)

// calendarProvider is the calendar read surface the handler needs.
// *service.AISchedulingService satisfies it.
type calendarProvider interface {
	GetWorldCalendar(ctx context.Context, from, to time.Time, limit int) ([]*model.WorldCalendarFight, error)
}

// gameClock resolves the current game time, used to anchor the default window.
type gameClock func(ctx context.Context) (time.Time, error)

// WorldFightsHandler serves the public world fight calendar (GET /world/fights).
type WorldFightsHandler struct {
	calendar calendarProvider
	now      gameClock
}

// NewWorldFightsHandler creates a WorldFightsHandler. calendar supplies the
// scheduled fights; db backs the default window's game-time resolution.
func NewWorldFightsHandler(calendar calendarProvider, db *sql.DB) *WorldFightsHandler {
	return &WorldFightsHandler{
		calendar: calendar,
		now: func(ctx context.Context) (time.Time, error) {
			return (&model.WorldClockModel{}).GetCurrentGameTime(ctx, db)
		},
	}
}

// GetFights returns the world fight calendar for [from, to]. Defaults:
// from = game-now, to = game-now + 14d; limit defaults to 50 and is clamped to
// [1, 200]. Bad dates or limit return 400 with the standard error envelope.
func (h *WorldFightsHandler) GetFights(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	from, to, limit, apiErr := resolveCalendarWindow(ctx, r.URL.Query(), h.now)
	if apiErr != nil {
		pkgerrors.WriteError(w, apiErr)
		return
	}

	fights, err := h.calendar.GetWorldCalendar(ctx, from, to, limit)
	if err != nil {
		pkgerrors.WriteError(w, pkgerrors.Internal("Failed to load fight calendar"))
		return
	}

	pkgerrors.WriteSuccess(w, http.StatusOK, map[string]any{
		"from":   from.UTC().Format(time.RFC3339),
		"to":     to.UTC().Format(time.RFC3339),
		"fights": fights,
	})
}

// resolveCalendarWindow turns the query params into a concrete [from, to]
// window and a clamped limit. It parses and validates any supplied dates before
// touching the world clock, so a bad date is always a 400. resolveNow supplies
// the game-time anchor and is only called when a bound is left to default.
func resolveCalendarWindow(ctx context.Context, q url.Values, resolveNow gameClock) (from, to time.Time, limit int, apiErr *pkgerrors.APIError) {
	fromStr := q.Get("from")
	toStr := q.Get("to")

	fromSet := false
	if fromStr != "" {
		parsed, err := time.Parse(time.RFC3339, fromStr)
		if err != nil {
			return time.Time{}, time.Time{}, 0, pkgerrors.BadRequest("Invalid 'from' date (expected RFC3339)")
		}
		from, fromSet = parsed, true
	}

	toSet := false
	if toStr != "" {
		parsed, err := time.Parse(time.RFC3339, toStr)
		if err != nil {
			return time.Time{}, time.Time{}, 0, pkgerrors.BadRequest("Invalid 'to' date (expected RFC3339)")
		}
		to, toSet = parsed, true
	}

	if !fromSet || !toSet {
		if resolveNow == nil {
			return time.Time{}, time.Time{}, 0, pkgerrors.Internal("World clock unavailable")
		}
		anchor, err := resolveNow(ctx)
		if err != nil {
			return time.Time{}, time.Time{}, 0, pkgerrors.Internal("Failed to resolve game time")
		}
		if !fromSet {
			from = anchor
		}
		if !toSet {
			to = anchor.Add(calendarDefaultWindow)
		}
	}

	limit = calendarDefaultLimit
	if limitStr := q.Get("limit"); limitStr != "" {
		parsed, err := strconv.Atoi(limitStr)
		if err != nil {
			return time.Time{}, time.Time{}, 0, pkgerrors.BadRequest("Invalid 'limit' (expected integer)")
		}
		limit = parsed
		if limit < calendarMinLimit {
			limit = calendarMinLimit
		}
		if limit > calendarMaxLimit {
			limit = calendarMaxLimit
		}
	}

	return from, to, limit, nil
}
