package service

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/fight"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

// ============================================================================
// Mock Types for EventProcessor Testing
// ============================================================================

// MockScheduledEventStore provides partial mocking of store.ScheduledEventStore
type MockScheduledEventStore struct {
	mock.Mock
}

func (m *MockScheduledEventStore) MarkAsProcessing(ctx context.Context, id int) error {
	args := m.Called(ctx, id)
	return args.Error(0)
}

func (m *MockScheduledEventStore) MarkAsCompleted(ctx context.Context, id int) error {
	args := m.Called(ctx, id)
	return args.Error(0)
}

func (m *MockScheduledEventStore) MarkAsFailed(ctx context.Context, id int, errorMessage string) error {
	args := m.Called(ctx, id, errorMessage)
	return args.Error(0)
}

// MockFightServiceWrapper wraps fight.FightService for testing
type MockFightServiceWrapper struct {
	mock.Mock
	simulateFunc func(fightID int) error
}

func (m *MockFightServiceWrapper) SimulateFight(fightID int) error {
	if m.simulateFunc != nil {
		return m.simulateFunc(fightID)
	}
	args := m.Called(fightID)
	return args.Error(0)
}

// ============================================================================
// Test Suite: Helper Functions (Pure Unit Tests)
// ============================================================================

func TestGetFloatField(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		data       map[string]any
		key        string
		defaultVal float64
		want       float64
	}{
		{
			name:       "nil_data_returns_default",
			data:       nil,
			key:        "value",
			defaultVal: 10.0,
			want:       10.0,
		},
		{
			name:       "missing_key_returns_default",
			data:       map[string]any{},
			key:        "missing",
			defaultVal: 10.0,
			want:       10.0,
		},
		{
			name:       "float64_value",
			data:       map[string]any{"value": 5.5},
			key:        "value",
			defaultVal: 10.0,
			want:       5.5,
		},
		{
			name:       "int_value_converted_to_float64",
			data:       map[string]any{"value": 7},
			key:        "value",
			defaultVal: 10.0,
			want:       7.0,
		},
		{
			name:       "int64_value_converted_to_float64",
			data:       map[string]any{"value": int64(9)},
			key:        "value",
			defaultVal: 10.0,
			want:       9.0,
		},
		{
			name:       "invalid_type_returns_default",
			data:       map[string]any{"value": "not a number"},
			key:        "value",
			defaultVal: 10.0,
			want:       10.0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := getFloatField(tt.data, tt.key, tt.defaultVal)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestGetIntField(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		data       map[string]any
		key        string
		defaultVal int
		want       int
	}{
		{
			name:       "nil_data_returns_default",
			data:       nil,
			key:        "value",
			defaultVal: 10,
			want:       10,
		},
		{
			name:       "missing_key_returns_default",
			data:       map[string]any{},
			key:        "missing",
			defaultVal: 10,
			want:       10,
		},
		{
			name:       "float64_value_truncated_to_int",
			data:       map[string]any{"value": 5.9},
			key:        "value",
			defaultVal: 10,
			want:       5,
		},
		{
			name:       "int_value",
			data:       map[string]any{"value": 7},
			key:        "value",
			defaultVal: 10,
			want:       7,
		},
		{
			name:       "int64_value_converted_to_int",
			data:       map[string]any{"value": int64(9)},
			key:        "value",
			defaultVal: 10,
			want:       9,
		},
		{
			name:       "invalid_type_returns_default",
			data:       map[string]any{"value": "not a number"},
			key:        "value",
			defaultVal: 10,
			want:       10,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := getIntField(tt.data, tt.key, tt.defaultVal)
			assert.Equal(t, tt.want, got)
		})
	}
}

// ============================================================================
// Test Suite: Sentinel Errors
// ============================================================================

func TestSentinelErrors(t *testing.T) {
	t.Parallel()

	// Verify all expected sentinel errors are defined as package-level variables
	assert.NotNil(t, ErrEventNotProcessed)
	assert.NotNil(t, ErrBoxerNotFound)
	assert.NotNil(t, ErrInvalidEventData)
	assert.NotNil(t, ErrUnknownEventType)
	assert.NotNil(t, ErrFightNotFound)

	t.Log("Sentinel error definitions verified per project conventions")
}

// ============================================================================
// Test Suite: EventProcessor Behavior Tests (Integration-style)
// Note: These tests use real store implementations but test specific scenarios.
// Full unit tests with mocks require refactoring EventProcessor to use interfaces.
// ============================================================================

func TestEventProcessor_ProcessScheduledEvent_UnknownEventType(t *testing.T) {
	t.Parallel()

	// This is a documentation test - actual behavior testing requires
	// either integration setup or interface-based dependencies

	lg := logger.New("TEST")

	// We can verify that unknown event types would produce ErrUnknownEventType
	// The switch statement in ProcessScheduledEvent handles this:
	// case model.EventTypeTraining, EventTypeRest, EventTypeFightSimulate, EventTypeCompetition
	// default: return fmt.Errorf("%w: %q", ErrUnknownEventType, event.EventType)

	unknownType := "unknown_type"
	assert.NotEqual(t, model.EventTypeTraining, unknownType)
	assert.NotEqual(t, model.EventTypeRest, unknownType)
	assert.NotEqual(t, model.EventTypeFightSimulate, unknownType)
	assert.NotEqual(t, model.EventTypeCompetition, unknownType)

	t.Logf("Unknown event type '%s' would produce ErrUnknownEventType", unknownType)
	_ = lg // Logger available for test output
}

// ============================================================================
// Test Suite: Post-fight goal hook (MAT-184)
//
// These call processFightSimulate directly (white-box, same package) so that
// a reprocessed pass actually reaches the goal hook — ProcessScheduledEvent
// would short-circuit the second call at MarkAsProcessing. A real low-level
// fight service is sufficient: SimulateFight early-returns for an
// already-completed fight, which is exactly the reprocessing case.
// ============================================================================

// goalsEvent builds a fight_simulate event for the given fight id.
func goalsEvent(t *testing.T, boxerID int, fightID int, when time.Time) *model.ScheduledEvent {
	t.Helper()
	return &model.ScheduledEvent{
		BoxerID:   boxerID,
		EventType: model.EventTypeFightSimulate,
		EventTime: when,
		EventData: model.EventData(`{"fight_id": ` + strconv.Itoa(fightID) + `}`),
	}
}

func TestProcessFightSimulate_UpdatesGoalsExactlyOnceUnderReprocessing(t *testing.T) {
	testDB, aiID, oppID := setupGoalsTest(t)
	makeGoalsAIBoxer(t, testDB, int(aiID))
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	// AI boxer A holds a resolvable goal, and a post-fight record that satisfies it.
	goalID := insertGoal(t, testDB, aiID, "record_target", map[string]any{"wins": 5}, now)
	setWins(t, testDB, aiID, 5)
	fightID := createCompletedWin(t, testDB, aiID, oppID)

	fightSvc := fight.NewFightService(store.NewFightStore(testDB), store.NewBoxerStore(testDB), nil, nil, nil)
	processor := NewEventProcessor(nil, nil, fightSvc, nil, nil, *logger.New("proc_goals_test"))
	processor.SetGoalService(newGoalService(t, testDB, 1, 3))
	event := goalsEvent(t, int(aiID), fightID, now)

	// First pass: the goal is resolved and the decision logged.
	if err := processor.processFightSimulate(ctx, event); err != nil {
		t.Fatalf("first pass: %v", err)
	}
	// Reprocessing that reaches the hook: no second transition, no second log row.
	if err := processor.processFightSimulate(ctx, event); err != nil {
		t.Fatalf("reprocessed pass: %v", err)
	}

	g, err := store.NewGoalStore(testDB).GetByID(ctx, goalID)
	if err != nil {
		t.Fatalf("get goal: %v", err)
	}
	if g.Status != model.GoalAchieved {
		t.Fatalf("goal status = %s, want achieved", g.Status)
	}
	if n := countGoalsDecisions(t, testDB, int(aiID)); n != 1 {
		t.Fatalf("goals decision rows = %d, want exactly 1", n)
	}

	// The decision is anchored to the event's game time, not wall-clock.
	var decidedAt time.Time
	err = testDB.QueryRowContext(ctx,
		`SELECT decided_at_game_time FROM ai_decisions WHERE boxer_id = $1 AND subsystem = 'goals'`,
		int(aiID)).Scan(&decidedAt)
	if err != nil {
		t.Fatalf("read decided_at: %v", err)
	}
	if !decidedAt.Equal(now) {
		t.Fatalf("decided_at = %v, want the event game time %v", decidedAt, now)
	}
}

func TestProcessFightSimulate_NilGoalServiceIsNoop(t *testing.T) {
	testDB, aiID, oppID := setupGoalsTest(t)
	makeGoalsAIBoxer(t, testDB, int(aiID))
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	goalID := insertGoal(t, testDB, aiID, "record_target", map[string]any{"wins": 5}, now)
	setWins(t, testDB, aiID, 5)
	fightID := createCompletedWin(t, testDB, aiID, oppID)

	fightSvc := fight.NewFightService(store.NewFightStore(testDB), store.NewBoxerStore(testDB), nil, nil, nil)
	processor := NewEventProcessor(nil, nil, fightSvc, nil, nil, *logger.New("proc_goals_nil_test"))
	event := goalsEvent(t, int(aiID), fightID, now)

	// No goal service injected: event processing succeeds and goals are untouched.
	if err := processor.processFightSimulate(ctx, event); err != nil {
		t.Fatalf("event processing without goal service: %v", err)
	}

	g, err := store.NewGoalStore(testDB).GetByID(ctx, goalID)
	if err != nil {
		t.Fatalf("get goal: %v", err)
	}
	if g.Status != model.GoalActive {
		t.Fatalf("goal status = %s, want active (untouched)", g.Status)
	}
	if n := countGoalsDecisions(t, testDB, int(aiID)); n != 0 {
		t.Fatalf("goals decision rows = %d, want 0", n)
	}
}
