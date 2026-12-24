package handler

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/model"
)

// TestNextActionFromSessions: a pending training session projects to a "train"
// next_action carrying its type id and duration, completing at its scheduled
// completion time.
func TestNextActionFromSessions(t *testing.T) {
	now := time.Now()
	tid := 3
	sess := []model.TrainingSession{{
		ID: 1, TrainingTypeID: tid, DurationHours: 4,
		Status: model.TrainingSessionPending, ScheduledCompletionTime: &now,
	}}
	got := nextActionFromPlans(sess, nil)
	if got == nil || got.Action != "train" || got.TrainingTypeID == nil || *got.TrainingTypeID != 3 || got.DurationHours != 4 {
		t.Fatalf("train next_action wrong: %+v", got)
	}
}

// TestNextActionFromRest: a pending rest event projects to a "rest" next_action
// with a null training_type_id and the rest duration from its payload.
func TestNextActionFromRest(t *testing.T) {
	now := time.Now()
	data, _ := json.Marshal(map[string]any{"rest_hours": 6})
	rests := []model.ScheduledEvent{{EventType: model.EventTypeRest, EventTime: now, EventData: data}}
	got := nextActionFromPlans(nil, rests)
	if got == nil || got.Action != "rest" || got.TrainingTypeID != nil || got.DurationHours != 6 {
		t.Fatalf("rest next_action wrong: %+v", got)
	}
}

// TestNextActionSoonestWins: when both a training session and a rest event are
// pending, whichever completes earliest is the next action.
func TestNextActionSoonestWins(t *testing.T) {
	early, late := time.Now().Add(time.Hour), time.Now().Add(3*time.Hour)
	tid := 3
	sess := []model.TrainingSession{{TrainingTypeID: tid, Status: model.TrainingSessionPending, ScheduledCompletionTime: &early}}
	data, _ := json.Marshal(map[string]any{"rest_hours": 6})
	rests := []model.ScheduledEvent{{EventType: model.EventTypeRest, EventTime: late, EventData: data}}
	if got := nextActionFromPlans(sess, rests); got == nil || got.Action != "train" {
		t.Fatalf("soonest (train) should win, got %+v", got)
	}
}

// TestNextActionNoneIsNil: with no pending plan at all the projection is nil
// (rendered as JSON null), never an empty action object.
func TestNextActionNoneIsNil(t *testing.T) {
	if got := nextActionFromPlans(nil, nil); got != nil {
		t.Fatalf("no pending plan must be nil, got %+v", got)
	}
}
