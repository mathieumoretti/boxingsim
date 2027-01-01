package model

import "time"

// Boxer represents a boxer in the system
type Boxer struct {
	ID                  int        `json:"id"`
	UserID              int        `json:"user_id"`
	Name                string     `json:"name"`
	Nickname            *string    `json:"nickname"`
	PositionX           float64    `json:"position_x"`
	PositionY           float64    `json:"position_y"`
	Health              float64    `json:"health"`
	Energy              float64    `json:"energy"`
	Strength            float64    `json:"strength"`
	Defense             float64    `json:"defense"`
	Agility             float64    `json:"agility"`
	Experience          float64    `json:"experience"`
	Level               int        `json:"level"`
	Age                 int        `json:"age"`
	AgeAsOf             *time.Time `json:"age_as_of"`
	FatigueScore        float64    `json:"fatigue_score"`
	ForcedRestUntil     *time.Time `json:"forced_rest_until"`
	ForcedRecoveryUntil *time.Time `json:"forced_recovery_until"`
	NextAvailableAt     *time.Time `json:"next_available_at"`
	// RetiredAt is the game time an AI boxer ended its career (MAT-187).
	// Nil means the boxer is active; non-nil means retired.
	RetiredAt          *time.Time `json:"retired_at"`
	Wins               int        `json:"wins"`
	Losses             int        `json:"losses"`
	Draws              int        `json:"draws"`
	Knockouts          int        `json:"knockouts"`
	KnockdownsSuffered int        `json:"knockdowns_suffered"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

// IsRetired reports whether the boxer has ended its career (MAT-187).
func (b *Boxer) IsRetired() bool {
	return b.RetiredAt != nil
}

// BoxerCreate represents a request to create a new boxer
type BoxerCreate struct {
	Name      string  `json:"name" binding:"required,min=1,max=100"`
	Nickname  *string `json:"nickname"`
	PositionX float64 `json:"position_x" binding:"min=0"`
	PositionY float64 `json:"position_y" binding:"min=0"`
	Strength  float64 `json:"strength" binding:"min=0"`
	Defense   float64 `json:"defense" binding:"min=0"`
	Agility   float64 `json:"agility" binding:"min=0"`
}

// BoxerUpdate represents a request to update a boxer
type BoxerUpdate struct {
	Name      *string  `json:"name" binding:"omitempty,min=1,max=100"`
	Nickname  *string  `json:"nickname"`
	PositionX *float64 `json:"position_x" binding:"omitempty,min=0"`
	PositionY *float64 `json:"position_y" binding:"omitempty,min=0"`
	Strength  *float64 `json:"strength" binding:"omitempty,min=0"`
	Defense   *float64 `json:"defense" binding:"omitempty,min=0"`
	Agility   *float64 `json:"agility" binding:"omitempty,min=0"`
}

// BoxerResponse represents a boxer for API responses
type BoxerResponse struct {
	ID                    int         `json:"id"`
	UserID                int         `json:"user_id"`
	Name                  string      `json:"name"`
	Nickname              *string     `json:"nickname"`
	PositionX             float64     `json:"position_x"`
	PositionY             float64     `json:"position_y"`
	Health                float64     `json:"health"`
	Energy                float64     `json:"energy"`
	Strength              float64     `json:"strength"`
	Defense               float64     `json:"defense"`
	Agility               float64     `json:"agility"`
	Experience            float64     `json:"experience"`
	Level                 int         `json:"level"`
	FatigueScore          float64     `json:"fatigue_score"`
	ForcedRestUntil       *time.Time  `json:"forced_rest_until"`
	ForcedRecoveryUntil   *time.Time  `json:"forced_recovery_until"`
	NextAvailableAt       *time.Time  `json:"next_available_at"`
	RetiredAt             *time.Time  `json:"retired_at"`
	Wins                  int         `json:"wins"`
	Losses                int         `json:"losses"`
	Draws                 int         `json:"draws"`
	Age                   *int        `json:"age"`
	CareerStage           *string     `json:"career_stage"`
	Knockouts             int         `json:"knockouts"`
	KnockdownsSuffered    int         `json:"knockdowns_suffered"`
	Persona               *Persona    `json:"persona"`      // nil for player boxers
	ActiveGoals           []Goal      `json:"active_goals"` // empty for player boxers
	Rivals                []RivalDTO  `json:"rivals"`       // MAT-205: empty for player boxers and rival-less AI boxers
	IsOnForcedRecovery    bool        `json:"is_on_forced_recovery"`
	NeedsMedicalAttention bool        `json:"needs_medical_attention"`
	HasActiveRest         bool        `json:"has_active_rest"`
	NextAvailableTraining *time.Time  `json:"next_available_training,omitempty"`
	NextAction            *NextAction `json:"next_action"` // nil when no pending train/rest plan (MAT-186)
	// Availability verdict for AI boxers (MAT-191), computed by the shared
	// domain predicate. Nil for player boxers — additive, no client breakage.
	Available         *bool     `json:"available,omitempty"`
	UnavailableReason *string   `json:"unavailable_reason,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// NextAction is the read-only projection of a boxer's soonest pending
// train-or-rest plan (MAT-186). The AI condition manager schedules these plans;
// this DTO surfaces the one that completes first so the client can show what
// the boxer is about to do. TrainingTypeID is null for a rest action.
type NextAction struct {
	Action         string    `json:"action"`           // "train" | "rest"
	TrainingTypeID *int      `json:"training_type_id"` // null for rest
	DurationHours  float64   `json:"duration_hours"`
	ScheduledAt    time.Time `json:"scheduled_at"` // completion time
}

// IsOnRecovery returns true if boxer is currently in forced recovery period
func (b *Boxer) IsOnRecovery() bool {
	if b.ForcedRecoveryUntil == nil {
		return false
	}
	return time.Now().Before(*b.ForcedRecoveryUntil)
}

// NeedsMedicalAttention returns true if boxer health is critically low (< 30%)
func (b *Boxer) NeedsMedicalAttention() bool {
	return b.Health < 30.0
}

// StatsAdd represents stats to add to a boxer
type StatsAdd struct {
	Strength   *float64 `json:"strength"`
	Defense    *float64 `json:"defense"`
	Agility    *float64 `json:"agility"`
	Experience *float64 `json:"experience"`
}

// CreateUserBoxerRequest represents a request to create a user and boxer
type CreateUserBoxerRequest struct {
	ID        int    `json:"id"`
	Username  string `json:"username" binding:"required,min=1,max=100"`
	Email     string `json:"email" binding:"required,email"`
	Password  string `json:"password" binding:"required,min=6"`
	BoxerName string `json:"boxer_name" binding:"required,min=1,max=100"`
}

// BoxerStats represents boxer statistics for updates
type BoxerStats struct {
	Experience float64 `json:"experience"`
	Level      int     `json:"level"`
}
