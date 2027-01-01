//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mormm/boxing/internal/handler"
	"github.com/mormm/boxing/internal/world"
)

// newCareerAPIHarness builds the Task-3 career harness (real stores, nil
// redis) behind the real CareerHandler, so these tests exercise the full
// HTTP → handler → service → store path.
func newCareerAPIHarness(t *testing.T) (h *careerE2EHarness, api *handler.CareerHandler) {
	t.Helper()
	h = newCareerE2EHarness(t)
	return h, handler.NewCareerHandler(h.svc)
}

func TestCareerAPI(t *testing.T) {
	h, api := newCareerAPIHarness(t)

	// Seed the same shape of career as the service-level test: one completed
	// fight, one milestone, one excluded fight_result.
	now := time.Now().Truncate(time.Microsecond)
	h.seedEvent(world.Event{
		Type: world.EventGoalAchieved, Importance: world.ImportanceMinor,
		ActorID: h.aiID, Data: map[string]any{"goal": "title"}, OccurredAt: now,
	})
	fightID := h.seedCompletedWin(h.aiID, h.oppID)
	h.seedEvent(world.Event{
		Type: world.EventFightResult, Importance: world.ImportanceMinor,
		ActorID: h.aiID, FightID: fightID, OccurredAt: time.Now().Truncate(time.Microsecond),
	})

	t.Run("career timeline over HTTP", func(t *testing.T) {
		req := httptest.NewRequest("GET", fmt.Sprintf("/boxers/%d/career", h.aiID), nil)
		w := httptest.NewRecorder()

		api.GetCareer(w, req)

		require.Equal(t, http.StatusOK, w.Code)
		var body struct {
			Success bool           `json:"success"`
			Data    map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		require.True(t, body.Success)

		items, ok := body.Data["items"].([]any)
		require.True(t, ok, "items must be a JSON array, got %T", body.Data["items"])
		require.Len(t, items, 2, "fight + milestone, fight_result excluded")
		first, _ := items[0].(map[string]any)
		// MAT-206: curated items carry the stable type vocabulary, not the
		// legacy kind field.
		assert.Equal(t, "fight", first["type"])

		pag := body.Data["pagination"].(map[string]any)
		assert.Equal(t, false, pag["has_next"])
		assert.EqualValues(t, 1, pag["page"])
		assert.EqualValues(t, 30, pag["limit"]) // MAT-206: ticket-pinned default

		// MAT-206: the envelope carries the computed summary block.
		summary, ok := body.Data["summary"].(map[string]any)
		require.True(t, ok, "data must carry a summary object")
		assert.Contains(t, summary, "peak_rank")
		assert.Contains(t, summary, "longest_streak")
	})

	t.Run("unknown boxer returns 404 error body", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/boxers/999999/career", nil)
		w := httptest.NewRecorder()

		api.GetCareer(w, req)

		require.Equal(t, http.StatusNotFound, w.Code)
		var body struct {
			Error *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		require.NotNil(t, body.Error)
		assert.Equal(t, "boxer not found", body.Error.Message)
	})

	t.Run("roster requires scope=ai", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/boxers", nil)
		w := httptest.NewRecorder()
		api.ListAI(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("roster over HTTP contains AI boxer only", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/boxers?scope=ai", nil)
		w := httptest.NewRecorder()

		api.ListAI(w, req)

		require.Equal(t, http.StatusOK, w.Code)
		var body struct {
			Success bool           `json:"success"`
			Data    map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		require.True(t, body.Success)

		items, ok := body.Data["items"].([]any)
		require.True(t, ok, "items must be a JSON array, got %T", body.Data["items"])
		require.NotEmpty(t, items)

		foundAI := false
		for _, raw := range items {
			it, ok := raw.(map[string]any)
			require.True(t, ok, "roster item must be an object")
			id, _ := it["id"].(float64)
			switch int(id) {
			case h.aiID:
				foundAI = true
				assert.Equal(t, "CareerAI", it["name"])
			case h.oppID, h.bareID:
				t.Fatalf("player boxer %d leaked into the AI roster", int(id))
			}
		}
		assert.True(t, foundAI, "AI boxer missing from roster")
	})

	t.Run("invalid stage is rejected over HTTP", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/boxers?scope=ai&stage=legend", nil)
		w := httptest.NewRecorder()

		api.ListAI(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})
}

// TestCareerHandler_Bounds pins the MAT-206 pagination contract: default 30,
// clamp to 100, 400 on non-positive/non-numeric values (news.go pattern).
func TestCareerHandler_Bounds(t *testing.T) {
	h, api := newCareerAPIHarness(t)

	limitOf := func(t *testing.T, query string) int {
		t.Helper()
		req := httptest.NewRequest("GET", fmt.Sprintf("/boxers/%d/career%s", h.aiID, query), nil)
		w := httptest.NewRecorder()
		api.GetCareer(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		var body struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		pag := body.Data["pagination"].(map[string]any)
		l, _ := pag["limit"].(float64)
		return int(l)
	}

	t.Run("default limit is 30", func(t *testing.T) {
		assert.Equal(t, 30, limitOf(t, ""))
	})

	t.Run("limit above max clamps to 100", func(t *testing.T) {
		assert.Equal(t, 100, limitOf(t, "?limit=500"))
	})

	for _, q := range []string{"?limit=0", "?limit=-5", "?limit=abc"} {
		t.Run("invalid limit rejected: "+q, func(t *testing.T) {
			req := httptest.NewRequest("GET", fmt.Sprintf("/boxers/%d/career%s", h.aiID, q), nil)
			w := httptest.NewRecorder()
			api.GetCareer(w, req)
			assert.Equal(t, http.StatusBadRequest, w.Code)
		})
	}

	t.Run("invalid page rejected", func(t *testing.T) {
		req := httptest.NewRequest("GET", fmt.Sprintf("/boxers/%d/career?page=-1", h.aiID), nil)
		w := httptest.NewRecorder()
		api.GetCareer(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code)
	})
}

// TestCareerHandler_AliasParity proves /boxers/{id}/timeline is the same
// surface as /boxers/{id}/career: identical data for the same fixture. The
// httptest requests carry the alias path so the handler's id extraction runs
// against the real route shape; the mux registration itself is pinned by
// TestCareerTimelineRouteRegistered (cmd/server wiring).
func TestCareerHandler_AliasParity(t *testing.T) {
	h, api := newCareerAPIHarness(t)

	now := time.Now().Truncate(time.Microsecond)
	h.seedEvent(world.Event{
		Type: world.EventGoalAchieved, Importance: world.ImportanceMinor,
		ActorID: h.aiID, Data: map[string]any{"goal_type": "rank_target"}, OccurredAt: now,
	})
	h.seedCompletedWin(h.aiID, h.oppID)

	get := func(path string) string {
		req := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		api.GetCareer(w, req) // alias routes to the same handler method
		require.Equal(t, http.StatusOK, w.Code)
		return w.Body.String()
	}

	assert.Equal(t, get(fmt.Sprintf("/boxers/%d/career", h.aiID)),
		get(fmt.Sprintf("/boxers/%d/timeline", h.aiID)))
}

// TestCareerTimelineRouteRegistered pins the MAT-206 alias in the real server
// wiring: cmd/server/main.go must register GET /boxers/{id}/timeline. Deleting
// that registration fails this test (it parses main.go's source), which the
// handler-level parity test alone cannot catch.
func TestCareerTimelineRouteRegistered(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "cmd", "server", "main.go"))
	require.NoError(t, err)
	assert.Contains(t, string(src), `"/boxers/{id}/timeline"`,
		"cmd/server/main.go must register the MAT-206 /timeline alias")
}
