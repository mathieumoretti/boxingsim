package model

import "time"

// CuratedItem is one biography entry on a boxer's career timeline (MAT-206).
type CuratedItem struct {
	OccurredAt time.Time         `json:"occurred_at"`
	Type       string            `json:"type"` // fight | upset | milestone | goal | setback | retirement | rivalry
	Label      string            `json:"label"`
	Importance int               `json:"importance"`
	FightID    *int              `json:"fight_id,omitempty"`
	Opponent   *TimelineOpponent `json:"opponent,omitempty"`
}

// CareerTimeline is the full career view served by GET /boxers/{id}/career
// (and its /timeline alias, MAT-206): curated biography items newest-first
// plus the computed summary block.
type CareerTimeline struct {
	Items   []CuratedItem `json:"items"`
	Summary CareerSummary `json:"summary"`
}

// CareerSummary is the computed peak/career block served alongside items.
type CareerSummary struct {
	PeakRank      int         `json:"peak_rank"` // 0 = never ranked
	BestWin       *BestWin    `json:"best_win"`
	LongestStreak int         `json:"longest_streak"`
	CareerSpan    *CareerSpan `json:"career_span"` // nil when no items
	Retired       bool        `json:"retired"`
	RetiredAt     *time.Time  `json:"retired_at"`
}

// BestWin is the highest-ranked opponent a boxer beat (MAT-206 summary).
type BestWin struct {
	OpponentID   int    `json:"opponent_id"`
	OpponentName string `json:"opponent_name"`
	FightID      int    `json:"fight_id"`
}

// CareerSpan bounds a boxer's timeline by game time (MAT-206 summary).
type CareerSpan struct {
	First time.Time `json:"first"`
	Last  time.Time `json:"last"`
}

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
