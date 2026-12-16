package model

import "time"

// GoalStatus is the one-shot lifecycle state of a career goal:
// active -> achieved | abandoned. Resolved goals are never reactivated.
type GoalStatus string

const (
	GoalActive    GoalStatus = "active"
	GoalAchieved  GoalStatus = "achieved"
	GoalAbandoned GoalStatus = "abandoned"
)

// Goal is one career goal of an AI boxer (MAT-184). Type is a closed
// vocabulary (see migration 00018) and Params is the per-type JSONB payload,
// e.g. {"rank": 10} for rank_target or {"boxer_id": 123} for rival_challenge.
type Goal struct {
	ID             int            `json:"id"`
	BoxerID        int            `json:"boxer_id"`
	Type           string         `json:"type"`
	Params         map[string]any `json:"params"`
	Priority       float64        `json:"priority"`
	Status         GoalStatus     `json:"status"`
	ResolvedAt     *time.Time     `json:"resolved_at"`
	ResolutionNote *string        `json:"resolution_note"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}
