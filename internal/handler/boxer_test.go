package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	handler := NewBoxerHandler(nil, nil, nil, nil) // Using nil stores for this test - we're just testing request parsing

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
	handler := NewBoxerHandler(nil, nil, nil, nil) // Using nil stores for this test - we're just testing request parsing

	req := httptest.NewRequest("GET", "/boxers/1", nil)
	w := httptest.NewRecorder()

	handler.GetBoxer(w, req)

	// We expect a 503 error since we don't have a real database connection (Service Unavailable)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
}

func TestBoxerHandler_UpdateBoxer(t *testing.T) {
	// Test with a valid boxer update request
	handler := NewBoxerHandler(nil, nil, nil, nil) // Using nil stores for this test - we're just testing request parsing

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
	handler := NewBoxerHandler(nil, nil, nil, nil) // Using nil stores for this test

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

	h := NewBoxerHandler(store.NewBoxerStore(testDB), nil, ps, testDB)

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
		h := NewBoxerHandler(bs, nil, ps, nil)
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
		h := NewBoxerHandler(bs, nil, ps, testDB)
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

		h := NewBoxerHandler(bs, nil, ps, testDB)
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
