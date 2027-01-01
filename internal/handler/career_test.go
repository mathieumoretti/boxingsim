package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mormm/boxing/internal/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// careerTestHandler wires a CareerHandler around a CareerService whose stores
// are all nil. The service degrades every view to an empty, no-error result,
// which pins the handler's parameter validation and response envelope without
// a database.
func careerTestHandler() *CareerHandler {
	return NewCareerHandler(service.NewCareerService(nil, nil, nil, nil, nil, nil, nil))
}

// assertCareerEnvelope asserts the standard success envelope: a JSON array
// "items" (possibly empty, never null) and the pagination block.
func assertCareerEnvelope(t *testing.T, w *httptest.ResponseRecorder, expectedLimit int) {
	t.Helper()
	require.Equal(t, http.StatusOK, w.Code)

	var body struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.True(t, body.Success)

	items, ok := body.Data["items"].([]any)
	require.True(t, ok, "items must be a JSON array, got: %T", body.Data["items"])
	assert.Empty(t, items)

	pag, ok := body.Data["pagination"].(map[string]any)
	require.True(t, ok, "pagination must be an object, got: %T", body.Data["pagination"])
	assert.EqualValues(t, 1, pag["page"])
	assert.EqualValues(t, expectedLimit, pag["limit"])
	assert.Equal(t, false, pag["has_next"])
}

func TestCareerHandler(t *testing.T) {
	t.Run("GetCareerRejectsInvalidBoxerID", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/boxers/notanumber/career", nil)
		w := httptest.NewRecorder()

		careerTestHandler().GetCareer(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("GetCareerRejectsInvalidLimit", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/boxers/1/career?limit=0", nil)
		w := httptest.NewRecorder()

		careerTestHandler().GetCareer(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("GetCareerCapsLimitAboveMax", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/boxers/1/career?limit=101", nil)
		w := httptest.NewRecorder()

		careerTestHandler().GetCareer(w, req)

		// MAT-206: limits above the max (100) are capped instead of erroring —
		// same behavior as every other paginated endpoint.
		assertCareerEnvelope(t, w, 100)
	})

	t.Run("GetCareerReturnsEmptyTimelineEnvelope", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/boxers/1/career", nil)
		w := httptest.NewRecorder()

		careerTestHandler().GetCareer(w, req)

		// MAT-206: ticket-pinned default limit (30), not domain.DefaultLimit.
		assertCareerEnvelope(t, w, 30)
	})

	t.Run("ListAIRejectsMissingScope", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/boxers", nil)
		w := httptest.NewRecorder()

		careerTestHandler().ListAI(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("ListAIRejectsUnknownScope", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/boxers?scope=player", nil)
		w := httptest.NewRecorder()

		careerTestHandler().ListAI(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("ListAIRejectsInvalidStage", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/boxers?scope=ai&stage=legend", nil)
		w := httptest.NewRecorder()

		careerTestHandler().ListAI(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("ListAIAllowsEmptyStage", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/boxers?scope=ai&stage=", nil)
		w := httptest.NewRecorder()

		careerTestHandler().ListAI(w, req)

		assertCareerEnvelope(t, w, 20)
	})

	t.Run("ListAIRejectsInvalidLimit", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/boxers?scope=ai&limit=0", nil)
		w := httptest.NewRecorder()

		careerTestHandler().ListAI(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})
}
