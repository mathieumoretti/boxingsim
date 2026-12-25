package service

import (
	"testing"

	"github.com/mormm/boxing/internal/model"
)

func TestFilterTrainableTypeIDs(t *testing.T) {
	strength := &model.TrainingType{ID: 1, StrengthGainFactor: 1.0}
	defense := &model.TrainingType{ID: 2, DefenseGainFactor: 1.0}
	mixed := &model.TrainingType{ID: 3, StrengthGainFactor: 0.5, AgilityGainFactor: 0.5}

	cases := []struct {
		name  string
		types []*model.TrainingType
		str   float64
		def   float64
		agi   float64
		want  []int
	}{
		{"all maxed -> none offered", []*model.TrainingType{strength, defense, mixed}, 100, 100, 100, nil},
		{"strength maxed -> strength-only type dropped", []*model.TrainingType{strength, defense, mixed}, 100, 50, 50, []int{2, 3}},
		{"all trainable -> all kept", []*model.TrainingType{strength, defense, mixed}, 50, 50, 50, []int{1, 2, 3}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := filterTrainableTypeIDs(tc.types, tc.str, tc.def, tc.agi)
			wantSet := map[int]bool{}
			for _, id := range tc.want {
				wantSet[id] = true
			}
			if len(got) != len(tc.want) {
				t.Fatalf("len(got) = %d (got %v), want %d (%v)", len(got), got, len(tc.want), tc.want)
			}
			for _, id := range got {
				if !wantSet[id] {
					t.Fatalf("unexpected id %d in %v (want %v)", id, got, tc.want)
				}
			}
		})
	}
}
