package handler

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	pkgerrors "github.com/mormm/boxing/internal/errors"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/service"
	"github.com/mormm/boxing/internal/store"
)

// World pulse window (MAT-203): 24 game hours back from the current game time.
const worldPulseWindow = 24 * time.Hour

// WorldPulseHandler serves GET /world/pulse — the dashboard's one-line
// "what happened in the world" summary (MAT-203). Public like the other world
// endpoints; the counts are global, not player-specific.
type WorldPulseHandler struct {
	eventStore *store.WorldEventStore
	db         *sql.DB
}

// NewWorldPulseHandler returns a WorldPulseHandler bound to the event store
// and database (the latter backs game-time resolution).
func NewWorldPulseHandler(eventStore *store.WorldEventStore, db *sql.DB) *WorldPulseHandler {
	return &WorldPulseHandler{eventStore: eventStore, db: db}
}

// GetPulse handles GET /world/pulse. The window is anchored at the current
// game time minus 24h; when the world clock is unavailable it falls back to
// wall-clock time so a fresh or broken clock still answers instead of 500ing.
func (h *WorldPulseHandler) GetPulse(w http.ResponseWriter, r *http.Request) {
	gameNow := h.gameNowOrWall(r.Context())
	since := gameNow.Add(-worldPulseWindow)

	counts, err := h.eventStore.CountEventsSince(r.Context(), since)
	if err != nil {
		pkgerrors.WriteError(w, pkgerrors.Internal("Failed to load world pulse"))
		return
	}

	pkgerrors.WriteSuccess(w, http.StatusOK, map[string]any{
		"pulse":        service.FormatWorldPulse(counts),
		"window_hours": int(worldPulseWindow.Hours()),
	})
}

// gameNowOrWall resolves the current game time, falling back to wall-clock now
// when the world clock is unavailable (fresh database, missing clock row).
func (h *WorldPulseHandler) gameNowOrWall(ctx context.Context) time.Time {
	if h.db != nil {
		if ts, err := (&model.WorldClockModel{}).GetCurrentGameTime(ctx, h.db); err == nil && !ts.IsZero() {
			return ts
		}
	}
	return time.Now().UTC()
}
