package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/model"
)

// stubCalendar is a calendarProvider that records the arguments it is called
// with and always returns an empty (non-nil) list. It lets the handler's
// window-defaulting and limit-clamping be tested deterministically without a
// database.
type stubCalendar struct {
	gotFrom, gotTo time.Time
	gotLimit       int
}

func (s *stubCalendar) GetCalendar(ctx context.Context, from, to time.Time, limit int) ([]*model.Fight, error) {
	s.gotFrom, s.gotTo, s.gotLimit = from, to, limit
	return []*model.Fight{}, nil
}

// testNow is the fixed game-time anchor the tests resolve the default window
// against.
func testNow() time.Time {
	return time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
}

// worldFightsTestHandler wires a WorldFightsHandler over a stub calendar and a
// fixed game-time anchor. NewWorldFightsHandler is called with a nil DB because
// the handler's own game-clock is immediately overridden by the fixed anchor.
func worldFightsTestHandler(stub *stubCalendar, now time.Time) *WorldFightsHandler {
	h := NewWorldFightsHandler(stub, nil)
	h.now = func(ctx context.Context) (time.Time, error) { return now, nil }
	return h
}

// TestWorldFights_DefaultWindow: with no query params the handler returns 200,
// a from <= to window anchored at game-now (to = now + 14d), a non-null fights
// array, and passes the default limit (50) to the calendar.
func TestWorldFights_DefaultWindow(t *testing.T) {
	now := testNow()
	stub := &stubCalendar{}
	h := worldFightsTestHandler(stub, now)

	req := httptest.NewRequest("GET", "/world/fights", nil)
	w := httptest.NewRecorder()
	h.GetFights(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}

	var body struct {
		Success bool `json:"success"`
		Data    struct {
			From   string `json:"from"`
			To     string `json:"to"`
			Fights []any  `json:"fights"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("bad JSON: %v; body=%s", err, w.Body.String())
	}
	if !body.Success {
		t.Fatalf("success = false; body=%s", w.Body.String())
	}
	from, ferr := time.Parse(time.RFC3339, body.Data.From)
	to, terr := time.Parse(time.RFC3339, body.Data.To)
	if ferr != nil || terr != nil {
		t.Fatalf("from/to not RFC3339: %v %v", ferr, terr)
	}
	if from.After(to) {
		t.Fatalf("from (%s) is after to (%s)", body.Data.From, body.Data.To)
	}
	if body.Data.Fights == nil {
		t.Fatalf("fights must be a JSON array, not null; body=%s", w.Body.String())
	}
	if !stub.gotFrom.Equal(now) {
		t.Fatalf("from passed to calendar = %s, want %s", stub.gotFrom, now)
	}
	wantTo := now.Add(14 * 24 * time.Hour)
	if !stub.gotTo.Equal(wantTo) {
		t.Fatalf("to passed to calendar = %s, want %s", stub.gotTo, wantTo)
	}
	if stub.gotLimit != 50 {
		t.Fatalf("limit passed to calendar = %d, want 50", stub.gotLimit)
	}
}

// TestWorldFights_LimitClamp: a limit above the ceiling is clamped to 200
// before the calendar is consulted, and the response stays valid JSON.
func TestWorldFights_LimitClamp(t *testing.T) {
	stub := &stubCalendar{}
	h := worldFightsTestHandler(stub, testNow())

	req := httptest.NewRequest("GET", "/world/fights?limit=9999", nil)
	w := httptest.NewRecorder()
	h.GetFights(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	if !json.Valid(w.Body.Bytes()) {
		t.Fatalf("response is not valid JSON: %s", w.Body.String())
	}
	if stub.gotLimit != 200 {
		t.Fatalf("limit passed to calendar = %d, want 200 (clamped)", stub.gotLimit)
	}
}

// TestWorldFights_BadFrom: an unparseable 'from' returns 400 with the standard
// error envelope (and no success flag).
func TestWorldFights_BadFrom(t *testing.T) {
	stub := &stubCalendar{}
	h := worldFightsTestHandler(stub, testNow())

	req := httptest.NewRequest("GET", "/world/fights?from=not-a-date", nil)
	w := httptest.NewRecorder()
	h.GetFights(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
	}
	var body struct {
		Success bool `json:"success"`
		Error   *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("bad JSON: %v; body=%s", err, w.Body.String())
	}
	if body.Error == nil {
		t.Fatalf("expected standard error envelope; body=%s", w.Body.String())
	}
	if body.Success {
		t.Fatalf("success must be false on error; body=%s", w.Body.String())
	}
}
