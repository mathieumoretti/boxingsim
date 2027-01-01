package model

import "time"

// TimelineItem is one entry in a boxer's merged career timeline.
// Kind is either "fight" (a completed fight; FightID/Opponent/Result set)
// or "milestone" (a world event; EventID/Type/Importance/Data set).
type TimelineItem struct {
	Kind       string            `json:"kind"` // "fight" | "milestone"
	OccurredAt time.Time         `json:"occurred_at"`
	FightID    *int              `json:"fight_id,omitempty"`
	Opponent   *TimelineOpponent `json:"opponent,omitempty"`
	Result     *string           `json:"result,omitempty"` // "win" | "loss" | "draw"
	EventID    *int64            `json:"event_id,omitempty"`
	Type       *string           `json:"type,omitempty"`
	Importance *int              `json:"importance,omitempty"`
	Data       map[string]any    `json:"data,omitempty"`
}

// TimelineOpponent identifies the other boxer in a fight timeline item.
type TimelineOpponent struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// AIBoxerSummary is the light DTO returned by GET /boxers?scope=ai:
// enough to browse and filter the AI world without the full boxer detail.
type AIBoxerSummary struct {
	ID          int     `json:"id"`
	Name        string  `json:"name"`
	Nickname    *string `json:"nickname,omitempty"`
	Age         int     `json:"age"`
	CareerStage string  `json:"career_stage"`
	Archetype   string  `json:"archetype"`
	Traits      Traits  `json:"traits"`
	Potential   float64 `json:"potential"`
	Wins        int     `json:"wins"`
	Losses      int     `json:"losses"`
	Draws       int     `json:"draws"`
	Retired     bool    `json:"retired"`
}

// RivalDTO is one active rivalry on a boxer's response (MAT-205): the rival
// boxer, the rivalry intensity (1-3), and the game time the current state was
// formed/last updated. Player boxers never carry rivals; AI boxers with no
// rivalries get an empty array.
type RivalDTO struct {
	BoxerID   int       `json:"boxer_id"`
	Name      string    `json:"name"`
	Intensity int       `json:"intensity"`
	Since     time.Time `json:"since"` // created_game_at of the rivalry
}

// Traits are the persona's behavioral trait values (MAT-180).
type Traits struct {
	Aggression float64 `json:"aggression"`
	Discipline float64 `json:"discipline"`
	Ambition   float64 `json:"ambition"`
	Caution    float64 `json:"caution"`
}
