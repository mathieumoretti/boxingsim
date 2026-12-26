//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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
		assert.Equal(t, "fight", first["kind"])

		pag := body.Data["pagination"].(map[string]any)
		assert.Equal(t, false, pag["has_next"])
		assert.EqualValues(t, 1, pag["page"])
		assert.EqualValues(t, 20, pag["limit"])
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
