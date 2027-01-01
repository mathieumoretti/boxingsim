package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/auth"
	db "github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/store"
	"github.com/stretchr/testify/assert"
)

func TestBoxerHandler_CreateBoxer(t *testing.T) {
	// Test with a valid boxer creation request
	handler := NewBoxerHandler(nil, nil, nil, nil, nil, 0) // Using nil stores for this test - we're just testing request parsing

	boxerCreate := map[string]interface{}{
		"name":       "Test Boxer",
		"nickname":   "TB",
		"position_x": 0.0,
		"position_y": 0.0,
		"strength":   10.0,
		"defense":    8.0,
		"agility":    12.0,
	}

	jsonData, _ := json.Marshal(boxerCreate)
	req := httptest.NewRequest("POST", "/boxers", bytes.NewBuffer(jsonData))
	req.Header.Set("Content-Type", "application/json")

	// Inject mock authenticated user into context (simulating middleware)
	mockUser := &model.User{ID: 1, Username: "testuser"}
	req = req.WithContext(auth.WithUser(req.Context(), mockUser))

	w := httptest.NewRecorder()

	handler.CreateBoxer(w, req)

	// We expect a 503 error since we don't have a real database connection (Service Unavailable)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
}

func TestBoxerHandler_GetBoxer(t *testing.T) {
	// Test with valid ID
	handler := NewBoxerHandler(nil, nil, nil, nil, nil, 0) // Using nil stores for this test - we're just testing request parsing

	req := httptest.NewRequest("GET", "/boxers/1", nil)
	w := httptest.NewRecorder()

	handler.GetBoxer(w, req)

	// We expect a 503 error since we don't have a real database connection (Service Unavailable)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
}

func TestBoxerHandler_UpdateBoxer(t *testing.T) {
	// Test with a valid boxer update request
	handler := NewBoxerHandler(nil, nil, nil, nil, nil, 0) // Using nil stores for this test - we're just testing request parsing

	boxerUpdate := map[string]interface{}{
		"name":     "Updated Boxer",
		"strength": 15.0,
		"defense":  12.0,
		"agility":  18.0,
	}

	jsonData, _ := json.Marshal(boxerUpdate)
	req := httptest.NewRequest("PUT", "/boxers/1", bytes.NewBuffer(jsonData))
	req.Header.Set("Content-Type", "application/json")

	w := httptest.NewRecorder()

	handler.UpdateBoxer(w, req)

	// We expect a 503 error since we don't have a real database connection (Service Unavailable)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
}

func TestBoxerHandler_GetBoxersByUserID(t *testing.T) {
	// Test with valid user ID
	handler := NewBoxerHandler(nil, nil, nil, nil, nil, 0) // Using nil stores for this test

	req := httptest.NewRequest("GET", "/users/1/boxers", nil)

	// Inject mock authenticated user into context (simulating middleware)
	mockUser := &model.User{ID: 1, Username: "testuser"}
	req = req.WithContext(auth.WithUser(req.Context(), mockUser))

	w := httptest.NewRecorder()

	handler.GetBoxersByUserID(w, req)

	// We expect OK status since we have an implementation now (stub response)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestBoxerResponse_PersonaJSON(t *testing.T) {
	// Player boxer: nil persona must serialise as "persona":null (key present).
	j, err := json.Marshal(model.BoxerResponse{ID: 1, Persona: nil})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(j, []byte(`"persona":null`)) {
		t.Fatalf("nil persona must serialise as null, got %s", j)
	}

	// AI boxer: set persona must serialise as an object.
	p := &model.Persona{BoxerID: 1, Archetype: "Brawler", Aggression: 80, Potential: 90}
	j2, err := json.Marshal(model.BoxerResponse{ID: 1, Persona: p})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(j2, []byte(`"persona":{"boxer_id":1,"archetype":"Brawler"`)) {
		t.Fatalf("set persona must serialise as an object, got %s", j2)
	}
}

func TestBoxerHandler_PersonaEnrichment(t *testing.T) {
	testDB, _ := db.FreshDatabaseWithMigrations(t, "boxer_persona", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()

	mkBoxer := func(name string) *model.Boxer {
		var uid int
		if err := testDB.QueryRowContext(ctx,
			`INSERT INTO users (username, email, hashed_password, created_at, updated_at)
			 VALUES ($1, $2, $3, NOW(), NOW()) RETURNING id`,
			"persona_"+name, name+"@example.com", "hashed").Scan(&uid); err != nil {
			t.Fatalf("create user: %v", err)
		}
		b := &model.Boxer{UserID: uid, Name: name, Health: 100, Energy: 100, Strength: 70, Defense: 60, Agility: 80, Level: 1}
		if err := store.NewBoxerStore(testDB).Create(ctx, b); err != nil {
			t.Fatalf("create boxer: %v", err)
		}
		return b
	}

	playerBoxer := mkBoxer("player")
	aiBoxer := mkBoxer("ai")
	ps := store.NewPersonaStore(testDB)
	if err := ps.Upsert(ctx, &model.Persona{BoxerID: aiBoxer.ID, Archetype: "Brawler", Aggression: 80, Discipline: 40, Ambition: 60, Caution: 30, Potential: 90}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	h := NewBoxerHandler(store.NewBoxerStore(testDB), nil, ps, nil, testDB, 0)

	gotPlayer, err := h.enrichBoxerResponse(ctx, playerBoxer)
	if err != nil {
		t.Fatalf("enrich player: %v", err)
	}
	if gotPlayer.Persona != nil {
		t.Fatalf("player boxer should have nil persona, got %+v", gotPlayer.Persona)
	}

	gotAI, err := h.enrichBoxerResponse(ctx, aiBoxer)
	if err != nil {
		t.Fatalf("enrich AI: %v", err)
	}
	if gotAI.Persona == nil {
		t.Fatal("AI boxer should have a persona")
	}
	if gotAI.Persona.Archetype != "Brawler" || gotAI.Persona.Potential != 90 {
		t.Fatalf("AI persona mismatch: %+v", gotAI.Persona)
	}
}

func TestEnrichBoxerResponse_AgeAndStage(t *testing.T) {
	testDB, _ := db.FreshDatabaseWithMigrations(t, "boxer_age", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()
	bs := store.NewBoxerStore(testDB)

	mkBoxer := func(name string) *model.Boxer {
		var uid int
		if err := testDB.QueryRowContext(ctx,
			`INSERT INTO users (username, email, hashed_password, created_at, updated_at)
			 VALUES ($1, $2, $3, NOW(), NOW()) RETURNING id`,
			"age_"+name, name+"@example.com", "hashed").Scan(&uid); err != nil {
			t.Fatalf("create user: %v", err)
		}
		b := &model.Boxer{UserID: uid, Name: name, Health: 100, Energy: 100, Strength: 70, Defense: 60, Agility: 80, Level: 1}
		if err := bs.Create(ctx, b); err != nil {
			t.Fatalf("create boxer: %v", err)
		}
		return b
	}

	playerBoxer := mkBoxer("player")
	aiBoxer := mkBoxer("ai")
	ps := store.NewPersonaStore(testDB)
	if err := ps.Upsert(ctx, &model.Persona{BoxerID: aiBoxer.ID, Archetype: "Brawler", Aggression: 80, Discipline: 40, Ambition: 60, Caution: 30, Potential: 90}); err != nil {
		t.Fatalf("Upsert persona: %v", err)
	}

	t.Run("AI boxer with NULL age_as_of falls back to stored age", func(t *testing.T) {
		fresh, err := bs.GetByID(ctx, domain.BoxerID(aiBoxer.ID))
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		if fresh.AgeAsOf != nil {
			t.Fatalf("precondition: age_as_of should be NULL, got %v", *fresh.AgeAsOf)
		}
		if fresh.Age != 21 {
			t.Fatalf("precondition: DB default age should be 21, got %d", fresh.Age)
		}

		// nil db forces the stored-age fallback path.
		h := NewBoxerHandler(bs, nil, ps, nil, nil, 0)
		resp, err := h.enrichBoxerResponse(ctx, fresh)
		if err != nil {
			t.Fatalf("enrich: %v", err)
		}
		if resp.Persona == nil {
			t.Fatal("AI boxer should have a persona")
		}
		if resp.Age == nil || *resp.Age != 21 {
			t.Fatalf("age should fall back to stored 21, got %v", resp.Age)
		}
		// 21y / level 1 / 0 fights hits rule 2 (age <= 21 && totalFights < 10).
		if resp.CareerStage == nil || *resp.CareerStage != "rookie" {
			t.Fatalf("stage for 21y/1L/0F should be rookie, got %v", resp.CareerStage)
		}
	})

	t.Run("player boxer has nil age and stage", func(t *testing.T) {
		h := NewBoxerHandler(bs, nil, ps, nil, testDB, 0)
		resp, err := h.enrichBoxerResponse(ctx, playerBoxer)
		if err != nil {
			t.Fatalf("enrich: %v", err)
		}
		if resp.Age != nil || resp.CareerStage != nil {
			t.Fatalf("player boxer must have nil age/stage, got age=%v stage=%v", resp.Age, resp.CareerStage)
		}
	})

	t.Run("world clock advances AI boxer age", func(t *testing.T) {
		// age_as_of is set more than one 365.25-day year before the 2030 game
		// anchor: exactly 365 days would round down to 0 elapsed years.
		if _, err := testDB.ExecContext(ctx, `UPDATE boxers SET age_as_of = $1 WHERE id = $2`,
			time.Date(2028, 6, 1, 8, 0, 0, 0, time.UTC), aiBoxer.ID); err != nil {
			t.Fatalf("set age_as_of: %v", err)
		}
		fresh, err := bs.GetByID(ctx, domain.BoxerID(aiBoxer.ID))
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		if fresh.AgeAsOf == nil {
			t.Fatal("precondition: age_as_of should now be set")
		}

		h := NewBoxerHandler(bs, nil, ps, nil, testDB, 0)
		resp, err := h.enrichBoxerResponse(ctx, fresh)
		if err != nil {
			t.Fatalf("enrich: %v", err)
		}
		// Game clock starts at 2030-01-01 (migration 00002) and only moves forward,
		// so an age recorded at 2028-06-01 must have advanced by at least one year.
		if resp.Age == nil || *resp.Age <= 21 {
			t.Fatalf("age should have advanced past 21 (world clock runs from 2030), got %v", resp.Age)
		}
		if resp.CareerStage == nil {
			t.Fatal("career stage should be set for an AI boxer")
		}
	})
}

func TestBoxerHandler_GoalsEnrichment(t *testing.T) {
	testDB, _ := db.FreshDatabaseWithMigrations(t, "boxer_goals", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()

	mkBoxer := func(name string) *model.Boxer {
		var uid int
		if err := testDB.QueryRowContext(ctx,
			`INSERT INTO users (username, email, hashed_password, created_at, updated_at)
			 VALUES ($1, $2, $3, NOW(), NOW()) RETURNING id`,
			"goals_"+name, name+"@example.com", "hashed").Scan(&uid); err != nil {
			t.Fatalf("create user: %v", err)
		}
		b := &model.Boxer{UserID: uid, Name: name, Health: 100, Energy: 100, Strength: 70, Defense: 60, Agility: 80, Level: 1}
		if err := store.NewBoxerStore(testDB).Create(ctx, b); err != nil {
			t.Fatalf("create boxer: %v", err)
		}
		return b
	}

	playerBoxer := mkBoxer("player")
	aiBoxer := mkBoxer("ai")
	agingBoxer := mkBoxer("aging")
	ps := store.NewPersonaStore(testDB)
	for _, b := range []*model.Boxer{aiBoxer, agingBoxer} {
		if err := ps.Upsert(ctx, &model.Persona{BoxerID: b.ID, Archetype: "Brawler", Aggression: 80, Discipline: 40, Ambition: 60, Caution: 30, Potential: 90}); err != nil {
			t.Fatalf("Upsert persona for boxer %d: %v", b.ID, err)
		}
	}

	// The fresh-goal window is measured against world-clock game time (which
	// runs from 2030), so goal rows are stamped with game time, not the wall
	// clock — otherwise a "fresh" goal inserted at wall-clock now would look
	// ~3 years old to the filter.
	gameNow := time.Now()
	if gt, err := (&model.WorldClockModel{}).GetCurrentGameTime(ctx, testDB); err == nil && !gt.IsZero() {
		gameNow = gt
	}

	gs := store.NewGoalStore(testDB)

	// Game-time stamping is now part of the production insert path — no
	// re-stamping here (the old UPDATE blocks masked the C1 wall-clock bug).
	if _, err := gs.Insert(ctx, aiBoxer.ID, model.Goal{Type: "rank_target", Params: map[string]any{"criterion": "overall", "rank": 5}, Priority: 0.7, Status: model.GoalActive}, gameNow); err != nil {
		t.Fatalf("Insert goal: %v", err)
	}

	if _, err := gs.Insert(ctx, agingBoxer.ID, model.Goal{Type: "skill_target", Params: map[string]any{"stat": "defense", "value": 80}, Priority: 0.6, Status: model.GoalActive}, gameNow.Add(-40*24*time.Hour)); err != nil {
		t.Fatalf("Insert goal: %v", err)
	}

	h := NewBoxerHandler(store.NewBoxerStore(testDB), nil, ps, gs, testDB, 30*24*time.Hour)

	gotPlayer, err := h.enrichBoxerResponse(ctx, playerBoxer)
	if err != nil {
		t.Fatalf("enrich player: %v", err)
	}
	if gotPlayer.Persona != nil {
		t.Fatalf("player boxer should have nil persona, got %+v", gotPlayer.Persona)
	}
	if len(gotPlayer.ActiveGoals) != 0 {
		t.Fatalf("player boxer must have zero active goals, got %d", len(gotPlayer.ActiveGoals))
	}

	gotAI, err := h.enrichBoxerResponse(ctx, aiBoxer)
	if err != nil {
		t.Fatalf("enrich AI: %v", err)
	}
	if len(gotAI.ActiveGoals) < 1 {
		t.Fatalf("AI boxer should have at least one active goal, got %d", len(gotAI.ActiveGoals))
	}
	if gotAI.ActiveGoals[0].Type != "rank_target" {
		t.Fatalf("goal type mismatch: %s", gotAI.ActiveGoals[0].Type)
	}

	gotOld, err := h.enrichBoxerResponse(ctx, agingBoxer)
	if err != nil {
		t.Fatalf("enrich aging: %v", err)
	}
	if len(gotOld.ActiveGoals) != 0 {
		t.Fatalf("a goal older than the max age must be filtered out, got %d goals", len(gotOld.ActiveGoals))
	}
}

func TestBoxerHandler_GoalsJSON(t *testing.T) {
	testDB, _ := db.FreshDatabaseWithMigrations(t, "boxer_goals_json", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()

	mkBoxer := func(name string) *model.Boxer {
		var uid int
		if err := testDB.QueryRowContext(ctx,
			`INSERT INTO users (username, email, hashed_password, created_at, updated_at)
			 VALUES ($1, $2, $3, NOW(), NOW()) RETURNING id`,
			"goalsjson_"+name, name+"@example.com", "hashed").Scan(&uid); err != nil {
			t.Fatalf("create user: %v", err)
		}
		b := &model.Boxer{UserID: uid, Name: name, Health: 100, Energy: 100, Strength: 70, Defense: 60, Agility: 80, Level: 1}
		if err := store.NewBoxerStore(testDB).Create(ctx, b); err != nil {
			t.Fatalf("create boxer: %v", err)
		}
		return b
	}

	playerBoxer := mkBoxer("player")
	aiBoxer := mkBoxer("ai")
	ps := store.NewPersonaStore(testDB)
	if err := ps.Upsert(ctx, &model.Persona{BoxerID: aiBoxer.ID, Archetype: "Brawler", Aggression: 80, Discipline: 40, Ambition: 60, Caution: 30, Potential: 90}); err != nil {
		t.Fatalf("Upsert persona: %v", err)
	}
	gameNow := time.Now()
	if gt, err := (&model.WorldClockModel{}).GetCurrentGameTime(ctx, testDB); err == nil && !gt.IsZero() {
		gameNow = gt
	}
	gs := store.NewGoalStore(testDB)
	// Stamped with world-clock game time directly in the insert (no
	// re-stamping) — the old UPDATE block masked the C1 wall-clock bug.
	if _, err := gs.Insert(ctx, aiBoxer.ID, model.Goal{Type: "record_target", Params: map[string]any{"wins": 10}, Priority: 0.8, Status: model.GoalActive}, gameNow); err != nil {
		t.Fatalf("Insert goal: %v", err)
	}

	h := NewBoxerHandler(store.NewBoxerStore(testDB), nil, ps, gs, testDB, 30*24*time.Hour)

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/boxers/"+strconv.Itoa(playerBoxer.ID), nil)
	h.GetBoxer(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GetBoxer player: %d %s", w.Code, w.Body.String())
	}
	if !bytes.Contains(w.Body.Bytes(), []byte(`"active_goals":[]`)) {
		t.Fatalf("player boxer response must contain \"active_goals\":[], got %s", w.Body.String())
	}

	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest("GET", "/boxers/"+strconv.Itoa(aiBoxer.ID), nil)
	h.GetBoxer(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("GetBoxer AI: %d %s", w2.Code, w2.Body.String())
	}
	body := w2.Body.String()
	if !bytes.Contains(w2.Body.Bytes(), []byte(`"type":"record_target"`)) ||
		!bytes.Contains(w2.Body.Bytes(), []byte(`"wins":10`)) ||
		!bytes.Contains(w2.Body.Bytes(), []byte(`"status":"active"`)) {
		t.Fatalf("AI boxer response must contain the active goal's type/params/status, got %s", body)
	}
}

// MAT-205: the `rivals` field on the boxer response. An AI boxer with an
// active rivalry gets it listed (id, name, intensity, since = created_game_at);
// a player boxer and a rival-less AI boxer both get `[]`, never null.
func TestBoxerHandler_RivalsJSON(t *testing.T) {
	testDB, _ := db.FreshDatabaseWithMigrations(t, "boxer_rivals", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()

	mkBoxer := func(name string) *model.Boxer {
		var uid int
		if err := testDB.QueryRowContext(ctx,
			`INSERT INTO users (username, email, hashed_password, created_at, updated_at)
			 VALUES ($1, $2, $3, NOW(), NOW()) RETURNING id`,
			"rivals_"+name, name+"@example.com", "hashed").Scan(&uid); err != nil {
			t.Fatalf("create user: %v", err)
		}
		b := &model.Boxer{UserID: uid, Name: name, Health: 100, Energy: 100, Strength: 70, Defense: 60, Agility: 80, Level: 1}
		if err := store.NewBoxerStore(testDB).Create(ctx, b); err != nil {
			t.Fatalf("create boxer: %v", err)
		}
		return b
	}

	playerBoxer := mkBoxer("player")
	aiBoxer := mkBoxer("rival_ai")
	rivalBoxer := mkBoxer("rival_foe")
	quietAI := mkBoxer("quiet_ai")
	ps := store.NewPersonaStore(testDB)
	for _, b := range []*model.Boxer{aiBoxer, quietAI} {
		if err := ps.Upsert(ctx, &model.Persona{BoxerID: b.ID, Archetype: "Brawler", Aggression: 80, Discipline: 40, Ambition: 60, Caution: 30, Potential: 90}); err != nil {
			t.Fatalf("Upsert persona for boxer %d: %v", b.ID, err)
		}
	}

	rs := store.NewRivalryStore(testDB)
	tx, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	since := time.Date(2030, 6, 1, 12, 0, 0, 0, time.UTC)
	if err := rs.InsertTx(ctx, tx, rivalBoxer.ID, aiBoxer.ID, 2, since); err != nil {
		t.Fatalf("InsertTx rivalry: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	h := NewBoxerHandler(store.NewBoxerStore(testDB), nil, ps, store.NewGoalStore(testDB), testDB, 30*24*time.Hour)
	h.SetRivalryStore(rs)

	// Player boxer: empty array, never null.
	w := httptest.NewRecorder()
	h.GetBoxer(w, httptest.NewRequest("GET", "/boxers/"+strconv.Itoa(playerBoxer.ID), nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GetBoxer player: %d %s", w.Code, w.Body.String())
	}
	if !bytes.Contains(w.Body.Bytes(), []byte(`"rivals":[]`)) {
		t.Fatalf("player boxer response must contain \"rivals\":[], got %s", w.Body.String())
	}

	// Rival-less AI boxer: also an empty array.
	w2 := httptest.NewRecorder()
	h.GetBoxer(w2, httptest.NewRequest("GET", "/boxers/"+strconv.Itoa(quietAI.ID), nil))
	if w2.Code != http.StatusOK {
		t.Fatalf("GetBoxer quiet AI: %d %s", w2.Code, w2.Body.String())
	}
	if !bytes.Contains(w2.Body.Bytes(), []byte(`"rivals":[]`)) {
		t.Fatalf("quiet AI boxer response must contain \"rivals\":[], got %s", w2.Body.String())
	}

	// AI boxer with an active rivalry: listed with name, intensity, and since.
	w3 := httptest.NewRecorder()
	h.GetBoxer(w3, httptest.NewRequest("GET", "/boxers/"+strconv.Itoa(aiBoxer.ID), nil))
	if w3.Code != http.StatusOK {
		t.Fatalf("GetBoxer rival AI: %d %s", w3.Code, w3.Body.String())
	}
	var env struct {
		Data model.BoxerResponse `json:"data"`
	}
	if err := json.Unmarshal(w3.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal response: %v (%s)", err, w3.Body.String())
	}
	if len(env.Data.Rivals) != 1 {
		t.Fatalf("AI boxer should have exactly one rival, got %+v", env.Data.Rivals)
	}
	r := env.Data.Rivals[0]
	if r.BoxerID != rivalBoxer.ID || r.Name != "rival_foe" || r.Intensity != 2 {
		t.Fatalf("rival mismatch: %+v (want id %d, name rival_foe, intensity 2)", r, rivalBoxer.ID)
	}
	if !r.Since.Equal(since) {
		t.Fatalf("rival since = %v, want %v", r.Since, since)
	}
}
