package handler

import (
	"database/sql"
	"net/http"
	"time"

	"github.com/mormm/boxing/internal/auth"
	pkgerrors "github.com/mormm/boxing/internal/errors"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/store"
)

// NewsReadHandler serves the per-player news read state (MAT-203). It owns the
// only mutation on the news surface: marking news as seen. The timestamp is
// GAME time — the same clock as news.published_at — so unread comparisons stay
// consistent when the world clock is paused; a failing clock falls back to
// wall-clock time (better an approximately-right marker than a 500).
type NewsReadHandler struct {
	newsStore *store.NewsStore
	db        *sql.DB
}

// NewNewsReadHandler returns a NewsReadHandler bound to the given store and
// database (the latter backs game-time resolution via WorldClockModel).
func NewNewsReadHandler(newsStore *store.NewsStore, db *sql.DB) *NewsReadHandler {
	return &NewsReadHandler{newsStore: newsStore, db: db}
}

// MarkRead handles POST /news/read — records the authenticated player's
// "news seen" timestamp. The request body is ignored; there are no parameters.
func (h *NewsReadHandler) MarkRead(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromRequest(r)
	if user == nil {
		pkgerrors.WriteError(w, pkgerrors.Unauthorized("Authentication failed"))
		return
	}

	seenAt := h.gameNowOrWall(r)

	if err := h.newsStore.MarkNewsRead(r.Context(), user.ID, seenAt); err != nil {
		pkgerrors.WriteError(w, pkgerrors.Internal("Failed to mark news as read"))
		return
	}

	pkgerrors.WriteSuccess(w, http.StatusOK, map[string]any{
		"last_seen_news": seenAt.UTC().Format(time.RFC3339),
	})
}

// gameNowOrWall resolves the current game time, falling back to wall-clock now
// when the world clock is unavailable (fresh database, clock table missing).
func (h *NewsReadHandler) gameNowOrWall(r *http.Request) time.Time {
	if h.db != nil {
		if ts, err := (&model.WorldClockModel{}).GetCurrentGameTime(r.Context(), h.db); err == nil && !ts.IsZero() {
			return ts
		}
	}
	return time.Now().UTC()
}
