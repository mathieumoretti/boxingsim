package handler

import (
	"context"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/availability"
	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/store"
)

// TestEnrichBoxerResponse_AvailabilityFlag verifies the additive `available`
// / `unavailable_reason` fields (MAT-191): AI boxers carry the predicate's
// verdict; player boxers omit both.
func TestEnrichBoxerResponse_AvailabilityFlag(t *testing.T) {
	testDB, _ := db.FreshDatabaseWithMigrations(t, "boxer_avail", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()
	bs := store.NewBoxerStore(testDB)
	ps := store.NewPersonaStore(testDB)

	mkBoxer := func(name string, withPersona bool) *model.Boxer {
		var uid int
		if err := testDB.QueryRowContext(ctx,
			`INSERT INTO users (username, email, hashed_password, created_at, updated_at)
			 VALUES ($1, $2, $3, NOW(), NOW()) RETURNING id`,
			"avail_"+name, name+"@example.com", "hashed").Scan(&uid); err != nil {
			t.Fatalf("create user: %v", err)
		}
		b := &model.Boxer{UserID: uid, Name: name, Health: 100, Energy: 100, Strength: 70, Defense: 60, Agility: 80, Level: 5}
		if err := bs.Create(ctx, b); err != nil {
			t.Fatalf("create boxer: %v", err)
		}
		if withPersona {
			if err := ps.Upsert(ctx, &model.Persona{BoxerID: b.ID, Archetype: "Brawler", Aggression: 80, Discipline: 40, Ambition: 60, Caution: 30, Potential: 90}); err != nil {
				t.Fatalf("Upsert persona: %v", err)
			}
		}
		return b
	}

	playerBoxer := mkBoxer("player", false)
	aiHealthy := mkBoxer("ai_healthy", true)
	aiResting := mkBoxer("ai_resting", true)
	aiRetired := mkBoxer("ai_retired", true)

	// Wall-clock forced rest deadline (MAT-96 clock split).
	restUntil := time.Now().Add(48 * time.Hour)
	if _, err := testDB.ExecContext(ctx, `UPDATE boxers SET forced_rest_until = $1 WHERE id = $2`, restUntil, aiResting.ID); err != nil {
		t.Fatalf("set forced rest: %v", err)
	}
	// Game-time retirement (game time starts 2030-01-01).
	if _, err := testDB.ExecContext(ctx, `UPDATE boxers SET retired_at = '2030-06-01 00:00:00+00' WHERE id = $1`, aiRetired.ID); err != nil {
		t.Fatalf("set retired_at: %v", err)
	}

	h := NewBoxerHandler(bs, nil, ps, nil, testDB, 0)

	t.Run("player boxer omits availability", func(t *testing.T) {
		fresh, err := bs.GetByID(ctx, domain.BoxerID(playerBoxer.ID))
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		resp, err := h.enrichBoxerResponse(ctx, fresh)
		if err != nil {
			t.Fatalf("enrich: %v", err)
		}
		if resp.Available != nil || resp.UnavailableReason != nil {
			t.Fatalf("player boxer should omit availability, got available=%v reason=%v", resp.Available, resp.UnavailableReason)
		}
	})

	t.Run("healthy AI boxer is available", func(t *testing.T) {
		fresh, err := bs.GetByID(ctx, domain.BoxerID(aiHealthy.ID))
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		resp, err := h.enrichBoxerResponse(ctx, fresh)
		if err != nil {
			t.Fatalf("enrich: %v", err)
		}
		if resp.Available == nil || !*resp.Available {
			t.Fatalf("healthy AI boxer should be available, got %v", resp.Available)
		}
		if resp.UnavailableReason != nil {
			t.Fatalf("available boxer should carry no reason, got %q", *resp.UnavailableReason)
		}
	})

	t.Run("resting AI boxer is unavailable with reason", func(t *testing.T) {
		fresh, err := bs.GetByID(ctx, domain.BoxerID(aiResting.ID))
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		resp, err := h.enrichBoxerResponse(ctx, fresh)
		if err != nil {
			t.Fatalf("enrich: %v", err)
		}
		if resp.Available == nil || *resp.Available {
			t.Fatalf("resting AI boxer should be unavailable, got %v", resp.Available)
		}
		if resp.UnavailableReason == nil || *resp.UnavailableReason != string(availability.ReasonForcedRest) {
			t.Fatalf("reason = %v, want %q", resp.UnavailableReason, availability.ReasonForcedRest)
		}
	})

	t.Run("retired AI boxer is unavailable with reason", func(t *testing.T) {
		fresh, err := bs.GetByID(ctx, domain.BoxerID(aiRetired.ID))
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		resp, err := h.enrichBoxerResponse(ctx, fresh)
		if err != nil {
			t.Fatalf("enrich: %v", err)
		}
		if resp.Available == nil || *resp.Available {
			t.Fatalf("retired AI boxer should be unavailable, got %v", resp.Available)
		}
		if resp.UnavailableReason == nil || *resp.UnavailableReason != string(availability.ReasonRetired) {
			t.Fatalf("reason = %v, want %q", resp.UnavailableReason, availability.ReasonRetired)
		}
	})
}
