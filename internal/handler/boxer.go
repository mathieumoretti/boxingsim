package handler

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"
	"time"

	"github.com/mormm/boxing/internal/auth"
	"github.com/mormm/boxing/internal/availability"
	"github.com/mormm/boxing/internal/domain"
	pkgerrors "github.com/mormm/boxing/internal/errors"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/store"
)

// BoxerHandler handles boxer-related HTTP requests
type BoxerHandler struct {
	boxerStore           *store.BoxerStore
	scheduledEventStore  *store.ScheduledEventStore
	personaStore         *store.PersonaStore         // nil-safe: if nil, persona stays null
	goalStore            *store.GoalStore            // nil-safe: if nil, active_goals stays empty
	db                   *sql.DB                     // nil-safe: if nil, currentAge falls back to stored age
	goalMaxAge           time.Duration               // 0 = no max-age filter on active goals
	trainingSessionStore *store.TrainingSessionStore // nil-safe: if nil, next_action omits training plans
	fightStore           *store.FightStore           // nil-safe: if nil, available flag skips upcoming-fight fact
	worldClock           *model.WorldClockModel      // nil-safe: if nil, available flag uses wall-clock now
	rivalryStore         *store.RivalryStore         // MAT-205: nil-safe: if nil, rivals stays an empty array
}

// SetRivalryStore injects the rivalry store (MAT-205). Nil-safe: leaving it
// unset simply drops the rivals field to an empty array, so existing
// NewBoxerHandler call sites that don't set it stay unchanged.
func (h *BoxerHandler) SetRivalryStore(rs *store.RivalryStore) {
	h.rivalryStore = rs
}

// SetAvailabilityDeps injects the fight store and world clock used by the
// AI-boxer `available` flag (MAT-191). Both are nil-safe: without them the
// flag degrades to a predicate check on boxer state alone.
func (h *BoxerHandler) SetAvailabilityDeps(fightStore *store.FightStore, worldClock *model.WorldClockModel) {
	h.fightStore = fightStore
	h.worldClock = worldClock
}

// SetTrainingSessionStore injects the training-session store (MAT-186). Nil-safe:
// leaving it unset simply drops training plans from the next_action projection,
// so existing NewBoxerHandler call sites that don't set it stay unchanged.
func (h *BoxerHandler) SetTrainingSessionStore(ts *store.TrainingSessionStore) {
	h.trainingSessionStore = ts
}

func NewBoxerHandler(boxerStore *store.BoxerStore, scheduledEventStore *store.ScheduledEventStore,
	personaStore *store.PersonaStore, goalStore *store.GoalStore, db *sql.DB, goalMaxAge time.Duration,
) *BoxerHandler {
	return &BoxerHandler{
		boxerStore:          boxerStore,
		scheduledEventStore: scheduledEventStore,
		personaStore:        personaStore,
		goalStore:           goalStore,
		db:                  db,
		goalMaxAge:          goalMaxAge,
	}
}

// enrichBoxerResponse converts a Boxer entity to BoxerResponse and adds rest status fields (MAT-89)
func (h *BoxerHandler) enrichBoxerResponse(ctx context.Context, boxer *model.Boxer) (*model.BoxerResponse, error) {
	response := &model.BoxerResponse{
		ID:                    boxer.ID,
		UserID:                boxer.UserID,
		Name:                  boxer.Name,
		Nickname:              boxer.Nickname,
		PositionX:             boxer.PositionX,
		PositionY:             boxer.PositionY,
		Health:                boxer.Health,
		Energy:                boxer.Energy,
		Strength:              boxer.Strength,
		Defense:               boxer.Defense,
		Agility:               boxer.Agility,
		Experience:            boxer.Experience,
		Level:                 boxer.Level,
		FatigueScore:          boxer.FatigueScore,
		ForcedRestUntil:       boxer.ForcedRestUntil,
		ForcedRecoveryUntil:   boxer.ForcedRecoveryUntil,
		NextAvailableAt:       boxer.NextAvailableAt,
		RetiredAt:             boxer.RetiredAt,
		Wins:                  boxer.Wins,
		Losses:                boxer.Losses,
		Draws:                 boxer.Draws,
		Knockouts:             boxer.Knockouts,
		KnockdownsSuffered:    boxer.KnockdownsSuffered,
		IsOnForcedRecovery:    boxer.IsOnRecovery(),
		NeedsMedicalAttention: boxer.NeedsMedicalAttention(),
		HasActiveRest:         false,
		NextAvailableTraining: nil,
		CreatedAt:             boxer.CreatedAt,
		UpdatedAt:             boxer.UpdatedAt,
	}

	now := time.Now()

	// Pending rest events drive both HasActiveRest/NextAvailableTraining
	// (MAT-89/MAT-96) and the read-only next_action projection (MAT-186). A
	// fetch error degrades to "no rest", matching the prior err==nil guard.
	var pendingRest []*model.ScheduledEvent
	if h.scheduledEventStore != nil {
		pendingRest, _ = h.scheduledEventStore.GetPendingByBoxerIDAndType(ctx, domain.BoxerID(boxer.ID), model.EventTypeRest)
	}
	if len(pendingRest) > 0 {
		response.HasActiveRest = true
		response.NextAvailableTraining = &pendingRest[0].EventTime
	}

	// Override with forced rest if applicable (more restrictive)
	if boxer.ForcedRestUntil != nil && now.Before(*boxer.ForcedRestUntil) {
		response.HasActiveRest = true
		response.NextAvailableTraining = boxer.ForcedRestUntil
	}

	// Populate the persona for AI boxers (MAT-180). Nil-safe: a player boxer
	// (no persona row) or a nil personaStore leaves response.Persona == nil.
	if h.personaStore != nil {
		if p, err := h.personaStore.GetByBoxerID(ctx, boxer.ID); err == nil {
			response.Persona = &p
		}
	}

	// Availability verdict for AI boxers (MAT-191): the shared domain predicate.
	// Clock split per MAT-96: forced_rest_until is wall-clock; retired_at and
	// forced_recovery_until are game time. Player boxers keep both fields nil.
	if response.Persona != nil {
		nowGT := time.Now()
		if h.worldClock != nil && h.db != nil {
			if gt, err := h.worldClock.GetCurrentGameTime(ctx, h.db); err == nil {
				nowGT = gt
			}
		}
		upcoming := false
		if h.fightStore != nil {
			if inFight, err := h.fightStore.BoxerInFight(ctx, domain.BoxerID(boxer.ID)); err == nil {
				upcoming = inFight
			}
		}
		ok, reason := availability.Check(availability.Input{
			RetiredAt:           boxer.RetiredAt,
			FatigueScore:        boxer.FatigueScore,
			Health:              boxer.Health,
			ForcedRecoveryUntil: boxer.ForcedRecoveryUntil,
			Now:                 nowGT,
			UpcomingFight:       upcoming,
		})
		if ok && boxer.ForcedRestUntil != nil && time.Now().Before(*boxer.ForcedRestUntil) {
			ok, reason = false, availability.ReasonForcedRest
		}
		response.Available = &ok
		if !ok {
			reasonStr := string(reason)
			response.UnavailableReason = &reasonStr
		}
	}

	// Populate age and career stage for AI boxers (MAT-182). Only AI boxers
	// (persona row) get these fields; player boxers keep them nil (JSON null).
	if response.Persona != nil {
		age := h.currentAge(ctx, boxer)
		stage := string(domain.ClassifyStage(age, boxer.Level, boxer.Wins+boxer.Losses+boxer.Draws))
		response.Age = &age
		response.CareerStage = &stage
	}

	// Populate active career goals for AI boxers (MAT-184). Player boxers (no
	// persona row) and handlers without a goal store always get an empty
	// slice (JSON []), never null.
	if response.Persona != nil && h.goalStore != nil {
		response.ActiveGoals = h.activeGoals(ctx, boxer.ID)
	} else {
		response.ActiveGoals = []model.Goal{}
	}

	// Populate active rivals for AI boxers (MAT-205). Player boxers (no persona
	// row), handlers without a rivalry store, and fetch errors all degrade to an
	// empty slice (JSON []), never null.
	response.Rivals = h.activeRivals(ctx, response)

	// Read-only next_action (MAT-186): the boxer's soonest pending train-or-rest
	// plan, whichever completes first. Nil when nothing is scheduled. A missing
	// store or a fetch error degrades to fewer plans and never breaks GetBoxer.
	var pendingSessions []model.TrainingSession
	if h.trainingSessionStore != nil {
		if ps, err := h.trainingSessionStore.GetPendingByBoxerID(ctx, domain.BoxerID(boxer.ID)); err == nil {
			pendingSessions = make([]model.TrainingSession, 0, len(ps))
			for _, s := range ps {
				if s != nil {
					pendingSessions = append(pendingSessions, *s)
				}
			}
		}
	}
	pendingRestValues := make([]model.ScheduledEvent, 0, len(pendingRest))
	for _, e := range pendingRest {
		if e != nil {
			pendingRestValues = append(pendingRestValues, *e)
		}
	}
	response.NextAction = nextActionFromPlans(pendingSessions, pendingRestValues)

	return response, nil
}

// restHoursFromEventData reads the rest duration (hours) out of a rest event's
// payload. A missing key (or an empty/malformed payload, which ToMap degrades
// to a nil map) yields 0 rather than an error.
func restHoursFromEventData(d model.EventData) float64 {
	if v, ok := d.ToMap()["rest_hours"].(float64); ok {
		return v
	}
	return 0
}

// nextActionFromPlans projects a boxer's soonest pending train-or-rest plan
// (MAT-186). Among pending training sessions (completing at
// ScheduledCompletionTime) and pending rest events (firing at EventTime), the
// one with the earliest time wins. A rest action carries a nil TrainingTypeID;
// with no pending plan at all the result is nil.
func nextActionFromPlans(sessions []model.TrainingSession, restEvents []model.ScheduledEvent) *model.NextAction {
	var best *model.NextAction
	consider := func(na *model.NextAction) {
		if best == nil || na.ScheduledAt.Before(best.ScheduledAt) {
			best = na
		}
	}
	for _, s := range sessions {
		if s.Status != model.TrainingSessionPending || s.ScheduledCompletionTime == nil {
			continue
		}
		id := s.TrainingTypeID
		consider(&model.NextAction{
			Action: "train", TrainingTypeID: &id,
			DurationHours: s.DurationHours, ScheduledAt: *s.ScheduledCompletionTime,
		})
	}
	for _, e := range restEvents {
		if e.EventTime.IsZero() {
			continue
		}
		consider(&model.NextAction{
			Action: "rest", TrainingTypeID: nil,
			DurationHours: restHoursFromEventData(e.EventData), ScheduledAt: e.EventTime,
		})
	}
	return best
}

// activeGoals returns the boxer's active career goals (MAT-184), fresh-filtered
// against world-clock game time when a max age is configured. Any failure path
// degrades to an empty slice: reading goals must never break GetBoxer.
func (h *BoxerHandler) activeGoals(ctx context.Context, boxerID int) []model.Goal {
	gameNow := time.Now()
	if h.db != nil {
		if gt, err := (&model.WorldClockModel{}).GetCurrentGameTime(ctx, h.db); err == nil && !gt.IsZero() {
			gameNow = gt
		}
	}
	goals, err := h.goalStore.GetActiveFresh(ctx, boxerID, gameNow, h.goalMaxAge)
	if err != nil {
		goals, err = h.goalStore.GetActive(ctx, boxerID)
		if err != nil {
			return []model.Goal{}
		}
	}
	if goals == nil {
		goals = []model.Goal{}
	}
	return goals
}

// activeRivals returns the boxer's active rivalries (MAT-205) as DTOs with the
// rival's resolved name. Only AI boxers (persona row on the response) carry
// rivals; player boxers, a missing store, and any fetch error degrade to an
// empty slice: reading rivals must never break GetBoxer.
func (h *BoxerHandler) activeRivals(ctx context.Context, response *model.BoxerResponse) []model.RivalDTO {
	if response.Persona == nil || h.rivalryStore == nil {
		return []model.RivalDTO{}
	}
	rivalries, err := h.rivalryStore.ListActiveForBoxer(ctx, response.ID)
	if err != nil {
		// Degrade silently: an empty rivals array is better than a failed GetBoxer.
		return []model.RivalDTO{}
	}
	out := make([]model.RivalDTO, 0, len(rivalries))
	for _, r := range rivalries {
		otherID := r.BoxerB
		if otherID == response.ID {
			otherID = r.BoxerA
		}
		name := ""
		if h.boxerStore != nil {
			if other, err := h.boxerStore.GetByID(ctx, domain.BoxerID(otherID)); err == nil {
				name = other.Name
			}
		}
		out = append(out, model.RivalDTO{
			BoxerID:   otherID,
			Name:      name,
			Intensity: r.Intensity,
			Since:     r.CreatedGameAt,
		})
	}
	return out
}

// currentAge returns the boxer's current age: the stored age advanced by the
// whole years elapsed since age_as_of on the world clock (MAT-182). Falls back
// to the stored age when the db handle is missing, age_as_of is unset, or the
// world clock cannot be read.
func (h *BoxerHandler) currentAge(ctx context.Context, boxer *model.Boxer) int {
	if h.db == nil || boxer.AgeAsOf == nil {
		return boxer.Age
	}
	gt, err := (&model.WorldClockModel{}).GetCurrentGameTime(ctx, h.db)
	if err != nil || gt.IsZero() {
		return boxer.Age
	}
	return domain.AgeAt(boxer.Age, *boxer.AgeAsOf, gt)
}

// enrichBoxersResponse enriches a slice of Boxer entities with rest status fields (MAT-89)
func (h *BoxerHandler) enrichBoxersResponse(ctx context.Context, boxers []*model.Boxer) ([]*model.BoxerResponse, error) {
	responses := make([]*model.BoxerResponse, 0, len(boxers))
	for _, boxer := range boxers {
		response, err := h.enrichBoxerResponse(ctx, boxer)
		if err != nil {
			return nil, err
		}
		responses = append(responses, response)
	}
	return responses, nil
}

// CreateBoxer handles creating a new boxer
func (h *BoxerHandler) CreateBoxer(w http.ResponseWriter, r *http.Request) {
	var boxerCreate model.BoxerCreate
	if err := BindJSON(r, &boxerCreate); err != nil {
		pkgerrors.WriteError(w, pkgerrors.BadRequest("Invalid JSON"))
		return
	}

	// Get authenticated user from context (injected by middleware)
	user := auth.UserFromRequest(r)
	if user == nil {
		pkgerrors.WriteError(w, pkgerrors.Unauthorized("Authentication failed"))
		return
	}

	// Validate the boxer creation request
	if boxerCreate.Name == "" {
		pkgerrors.WriteError(w, pkgerrors.Validation("name", "Boxer name is required"))
		return
	}

	if boxerCreate.Strength < 0 || boxerCreate.Defense < 0 || boxerCreate.Agility < 0 {
		pkgerrors.WriteError(w, pkgerrors.Validation("stats", "Strength, defense, and agility must be non-negative"))
		return
	}

	// Check if database connection is available
	if h.boxerStore == nil {
		pkgerrors.WriteError(w, pkgerrors.ServiceUnavailable())
		return
	}

	// Create the boxer in the database using the boxerStore
	boxer := &model.Boxer{
		UserID:     user.ID,
		Name:       boxerCreate.Name,
		Nickname:   boxerCreate.Nickname,
		PositionX:  boxerCreate.PositionX,
		PositionY:  boxerCreate.PositionY,
		Health:     100.0,
		Energy:     100.0,
		Strength:   boxerCreate.Strength,
		Defense:    boxerCreate.Defense,
		Agility:    boxerCreate.Agility,
		Experience: 0.0,
		Level:      1,
	}

	err := h.boxerStore.Create(r.Context(), boxer)
	if err != nil {
		pkgerrors.WriteError(w, pkgerrors.Internal("Failed to create boxer"))
		return
	}

	pkgerrors.WriteSuccess(w, http.StatusCreated, map[string]any{
		"message": "Boxer created successfully",
		"boxer":   boxer,
	})
}

// GetBoxer handles retrieving a boxer by ID
func (h *BoxerHandler) GetBoxer(w http.ResponseWriter, r *http.Request) {
	// Parse ID from URL path
	idStr := r.URL.Path[len("/boxers/"):]
	id, err := strconv.Atoi(idStr)
	if err != nil {
		pkgerrors.WriteError(w, pkgerrors.Validation("id", "Invalid boxer ID"))
		return
	}

	// Check if database connection is available
	if h.boxerStore == nil {
		pkgerrors.WriteError(w, pkgerrors.ServiceUnavailable())
		return
	}

	boxer, getErr := h.boxerStore.GetByID(r.Context(), domain.BoxerID(id))
	if getErr != nil {
		if getErr.Error() == "no rows in result set" {
			pkgerrors.WriteError(w, pkgerrors.NotFound("boxer"))
		} else {
			pkgerrors.WriteError(w, pkgerrors.Internal("Failed to retrieve boxer"))
		}
		return
	}

	// Enrich boxer response with rest status (MAT-89)
	enrichedResponse, err := h.enrichBoxerResponse(r.Context(), boxer)
	if err != nil {
		pkgerrors.WriteError(w, pkgerrors.Internal("Failed to enrich boxer response"))
		return
	}

	pkgerrors.WriteJSON(w, http.StatusOK, enrichedResponse)
}

// UpdateBoxer handles updating a boxer
func (h *BoxerHandler) UpdateBoxer(w http.ResponseWriter, r *http.Request) {
	// Parse ID from URL path
	idStr := r.URL.Path[len("/boxers/"):]
	id, parseErr := strconv.Atoi(idStr)
	if parseErr != nil {
		pkgerrors.WriteError(w, pkgerrors.Validation("id", "Invalid boxer ID"))
		return
	}

	var boxerUpdate model.BoxerUpdate
	if err := BindJSON(r, &boxerUpdate); err != nil {
		pkgerrors.WriteError(w, pkgerrors.BadRequest("Invalid JSON"))
		return
	}

	// Check if database connection is available
	if h.boxerStore == nil {
		pkgerrors.WriteError(w, pkgerrors.ServiceUnavailable())
		return
	}

	// Get the existing boxer to update
	boxer, getErr := h.boxerStore.GetByID(r.Context(), domain.BoxerID(id))
	if getErr != nil {
		if getErr.Error() == "no rows in result set" {
			pkgerrors.WriteError(w, pkgerrors.NotFound("boxer"))
		} else {
			pkgerrors.WriteError(w, pkgerrors.Internal("Failed to retrieve boxer"))
		}
		return
	}

	// Update the boxer fields with provided values or keep existing ones
	if boxerUpdate.Name != nil {
		boxer.Name = *boxerUpdate.Name
	}
	if boxerUpdate.Nickname != nil {
		boxer.Nickname = boxerUpdate.Nickname
	}
	if boxerUpdate.PositionX != nil {
		boxer.PositionX = *boxerUpdate.PositionX
	}
	if boxerUpdate.PositionY != nil {
		boxer.PositionY = *boxerUpdate.PositionY
	}
	if boxerUpdate.Strength != nil {
		boxer.Strength = *boxerUpdate.Strength
	}
	if boxerUpdate.Defense != nil {
		boxer.Defense = *boxerUpdate.Defense
	}
	if boxerUpdate.Agility != nil {
		boxer.Agility = *boxerUpdate.Agility
	}

	// Update the boxer in the database
	updateErr := h.boxerStore.Update(r.Context(), boxer)
	if updateErr != nil {
		pkgerrors.WriteError(w, pkgerrors.Internal("Failed to update boxer"))
		return
	}

	pkgerrors.WriteSuccess(w, http.StatusOK, map[string]any{
		"message": "Boxer updated successfully",
		"id":      id,
	})
}

// GetBoxersByUserID handles retrieving all boxers for the authenticated user
func (h *BoxerHandler) GetBoxersByUserID(w http.ResponseWriter, r *http.Request) {
	// Get authenticated user from context (injected by middleware)
	user := auth.UserFromRequest(r)
	if user == nil {
		pkgerrors.WriteError(w, pkgerrors.Unauthorized("Authentication failed"))
		return
	}

	// Check if database connection is available
	if h.boxerStore == nil {
		// Return empty array if no database connection
		pkgerrors.WriteJSON(w, http.StatusOK, []*model.BoxerResponse{})
		return
	}

	// Get the boxers from the database using the boxerStore
	boxers, err := h.boxerStore.GetByUserID(r.Context(), domain.UserID(user.ID))
	if err != nil {
		pkgerrors.WriteError(w, pkgerrors.Internal("Failed to retrieve boxers"))
		return
	}

	// Enrich boxer responses with rest status (MAT-89)
	enrichedBoxers, err := h.enrichBoxersResponse(r.Context(), boxers)
	if err != nil {
		pkgerrors.WriteError(w, pkgerrors.Internal("Failed to enrich boxer responses"))
		return
	}

	pkgerrors.WriteJSON(w, http.StatusOK, enrichedBoxers)
}
