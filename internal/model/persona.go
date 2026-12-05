package model

import "time"

// Persona is the stable identity of one AI boxer: its archetype plus five
// fixed trait/drive ratings, each 0-100 (ADR-010 §6). Present only for AI
// boxers; its existence is the "is AI" signal for MAT-180.
type Persona struct {
	BoxerID    int       `json:"boxer_id"`
	Archetype  string    `json:"archetype"`
	Aggression float64   `json:"aggression"`
	Discipline float64   `json:"discipline"`
	Ambition   float64   `json:"ambition"`
	Caution    float64   `json:"caution"`
	Potential  float64   `json:"potential"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}
