package model

import "time"

// WorldCalendarFight is an enriched fight row for the public world fight
// calendar (MAT-196). It carries the fields a calendar client needs to render
// without follow-up lookups: boxer names and whether a human player is
// involved. AI boxers are those with a persona row; a fight is
// player-involved when at least one fighter lacks one.
type WorldCalendarFight struct {
	ID             int        `json:"id"`
	Boxer1ID       int        `json:"boxer1_id"`
	Boxer2ID       int        `json:"boxer2_id"`
	Boxer1Name     string     `json:"boxer1_name"`
	Boxer2Name     string     `json:"boxer2_name"`
	Boxer1Nickname *string    `json:"boxer1_nickname"`
	Boxer2Nickname *string    `json:"boxer2_nickname"`
	Status         string     `json:"status"`
	ScheduledTime  *time.Time `json:"scheduled_time"`
	StartTime      *time.Time `json:"start_time"`
	EndTime        *time.Time `json:"end_time"`
	Round          int        `json:"round"`
	PlayerInvolved bool       `json:"player_involved"`
}
