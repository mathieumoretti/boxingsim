package model

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCareerJSONShapes(t *testing.T) {
	item := CuratedItem{
		OccurredAt: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		Type:       "fight", Label: "Won by decision vs X", Importance: 2,
	}
	b, err := json.Marshal(item)
	require.NoError(t, err)
	assert.JSONEq(t, `{"occurred_at":"2027-01-01T00:00:00Z","type":"fight","label":"Won by decision vs X","importance":2}`, string(b))

	s := CareerSummary{PeakRank: 3, BestWin: nil, LongestStreak: 4}
	b, err = json.Marshal(s)
	require.NoError(t, err)
	assert.JSONEq(t, `{"peak_rank":3,"best_win":null,"longest_streak":4,"career_span":null,"retired":false,"retired_at":null}`, string(b))
}
