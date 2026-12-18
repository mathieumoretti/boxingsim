package news

import (
	"testing"

	"github.com/mormm/boxing/internal/world"
)

// Fixture facts (pinned by the plan, MAT-192):
//
//	boxer 1 = Rico Vega  5-2-0
//	boxer 2 = Jack Steele 10-1-0  (one loss in = the first-defeat case)
//	boxer 3 = Jack Steele 10-3-0  (plain-defeat loser: Losses != 1)
var (
	rico             BoxerFacts = BoxerFacts{Name: "Rico Vega", Wins: 5, Losses: 2, Draws: 0}
	steelFirstDefeat BoxerFacts = BoxerFacts{Name: "Jack Steele", Wins: 10, Losses: 1, Draws: 0}
	steelPlain       BoxerFacts = BoxerFacts{Name: "Jack Steele", Wins: 10, Losses: 3, Draws: 0}
)

func ctx12() Context {
	return Context{Boxers: map[int]BoxerFacts{1: rico, 2: steelFirstDefeat}}
}

func ctx13() Context {
	return Context{Boxers: map[int]BoxerFacts{1: rico, 3: steelPlain}}
}

func evt(t world.EventType, imp world.Importance, actor, target int, data map[string]any) world.Event {
	return world.Event{Type: t, Importance: imp, ActorID: actor, TargetID: target, Data: data}
}

func TestGenerate(t *testing.T) {
	upsetData := map[string]any{"winner_pre_rank": 15, "loser_pre_rank": 11, "rank_gap": 4}
	decisionData := map[string]any{"method": "decision", "is_knockout": false, "round": 12}
	knockoutData := map[string]any{"method": "knockout", "is_knockout": true, "round": 7}

	cases := []struct {
		name   string
		event  world.Event
		ctx    Context
		wantOK bool
		want   Headline
	}{
		{
			name:   "upset neutral",
			event:  evt(world.EventUpset, world.ImportanceMajor, 1, 2, upsetData),
			ctx:    ctx12(),
			wantOK: true,
			want:   Headline{Headline: "Rico Vega pulls off a 4-place upset over Jack Steele", Body: "Ranked #15, Rico Vega defeated Jack Steele, who entered at #11."},
		},
		{
			name:   "upset player winner",
			event:  evt(world.EventUpset, world.ImportanceMajor, 1, 2, upsetData),
			ctx:    Context{Boxers: map[int]BoxerFacts{1: rico, 2: steelFirstDefeat}, PlayerBoxerID: 1},
			wantOK: true,
			want:   Headline{Headline: "Your boxer Rico Vega pulls off a 4-place upset over Jack Steele", Body: "Ranked #15, Rico Vega defeated Jack Steele, who entered at #11."},
		},
		{
			name:   "upset player loser",
			event:  evt(world.EventUpset, world.ImportanceMajor, 1, 2, upsetData),
			ctx:    Context{Boxers: map[int]BoxerFacts{1: rico, 2: steelFirstDefeat}, PlayerBoxerID: 2},
			wantOK: true,
			want:   Headline{Headline: "Rico Vega pulls off a 4-place upset over Your boxer Jack Steele", Body: "Ranked #15, Rico Vega defeated Jack Steele, who entered at #11."},
		},
		{
			name:  "upset missing rank gap",
			event: evt(world.EventUpset, world.ImportanceMajor, 1, 2, map[string]any{"winner_pre_rank": 15, "loser_pre_rank": 11}),
			ctx:   ctx12(),
		},
		{
			name:  "upset wrong rank gap type",
			event: evt(world.EventUpset, world.ImportanceMajor, 1, 2, map[string]any{"rank_gap": "4"}),
			ctx:   ctx12(),
		},
		{
			name:   "new number one",
			event:  evt(world.EventRankMovement, world.ImportanceWorld, 2, 0, map[string]any{"pre_rank": 2, "post_rank": 1}),
			ctx:    ctx12(),
			wantOK: true,
			want:   Headline{Headline: "Jack Steele takes the world #1 ranking", Body: "Jack Steele moves up from #2 to lead the world."},
		},
		{
			name:   "top ten entry",
			event:  evt(world.EventRankMovement, world.ImportanceMajor, 1, 0, map[string]any{"pre_rank": 11, "post_rank": 10}),
			ctx:    ctx12(),
			wantOK: true,
			want:   Headline{Headline: "Rico Vega climbs into the top 10 at #10", Body: "Rico Vega rises from #11 to #10."},
		},
		{
			name:   "top ten exit",
			event:  evt(world.EventRankMovement, world.ImportanceMajor, 1, 0, map[string]any{"pre_rank": 10, "post_rank": 11}),
			ctx:    ctx12(),
			wantOK: true,
			want:   Headline{Headline: "Rico Vega slips out of the top 10", Body: "Rico Vega drops from #10 to #11."},
		},
		{
			// Ruling: brief listed importance 1; Generate rejects importance < 2
			// first, so the row is pinned at importance 2 to exercise
			// "mid-pack movement has no template".
			name:  "mid pack movement",
			event: evt(world.EventRankMovement, world.ImportanceMajor, 1, 0, map[string]any{"pre_rank": 5, "post_rank": 7}),
			ctx:   ctx12(),
		},
		{
			// Ruling: plain-defeat loser is id 3 (Losses != 1); the fixture's
			// boxer 2 (Losses = 1) triggers the first-defeat variant.
			name:   "decision win",
			event:  evt(world.EventFightResult, world.ImportanceMajor, 1, 3, decisionData),
			ctx:    ctx13(),
			wantOK: true,
			want:   Headline{Headline: "Rico Vega defeats Jack Steele by decision", Body: "Rico Vega beat Jack Steele on the cards after 12 rounds."},
		},
		{
			name:   "knockout win",
			event:  evt(world.EventFightResult, world.ImportanceMajor, 1, 3, knockoutData),
			ctx:    ctx13(),
			wantOK: true,
			want:   Headline{Headline: "Rico Vega defeats Jack Steele by knockout", Body: "Rico Vega knocked Jack Steele out in round 7."},
		},
		{
			name:   "first defeat",
			event:  evt(world.EventFightResult, world.ImportanceMajor, 1, 2, decisionData),
			ctx:    ctx12(),
			wantOK: true,
			want:   Headline{Headline: "Rico Vega ends Jack Steele's unbeaten run", Body: "It was Jack Steele's first defeat."},
		},
		{
			name:   "player as winner",
			event:  evt(world.EventFightResult, world.ImportanceMajor, 1, 3, decisionData),
			ctx:    Context{Boxers: map[int]BoxerFacts{1: rico, 3: steelPlain}, PlayerBoxerID: 1},
			wantOK: true,
			want:   Headline{Headline: "Your boxer Rico Vega defeats Jack Steele by decision", Body: "Rico Vega beat Jack Steele on the cards after 12 rounds."},
		},
		{
			name:   "player as loser",
			event:  evt(world.EventFightResult, world.ImportanceMajor, 1, 3, decisionData),
			ctx:    Context{Boxers: map[int]BoxerFacts{1: rico, 3: steelPlain}, PlayerBoxerID: 3},
			wantOK: true,
			want:   Headline{Headline: "Rico Vega defeats Your boxer Jack Steele by decision", Body: "Rico Vega beat Jack Steele on the cards after 12 rounds."},
		},
		{
			// Ruling: brief listed importance 1; pinned at importance 2 so the
			// draw template (not the importance gate) is what is tested.
			name:   "draw",
			event:  evt(world.EventFightResult, world.ImportanceMajor, 1, 2, map[string]any{"method": "draw", "is_knockout": false, "round": 12}),
			ctx:    ctx12(),
			wantOK: true,
			want:   Headline{Headline: "Rico Vega and Jack Steele end in a draw", Body: "No winner was declared after 12 rounds."},
		},
		{
			name:   "retirement",
			event:  evt(world.EventRetirement, world.ImportanceWorld, 1, 0, nil),
			ctx:    ctx12(),
			wantOK: true,
			want:   Headline{Headline: "Rico Vega hangs up the gloves after a 5-2-0 career", Body: "Rico Vega ends a career of 5 wins, 2 losses and 0 draws."},
		},
		{
			name:  "minor importance produces no news",
			event: evt(world.EventGoalAchieved, world.ImportanceMinor, 1, 0, map[string]any{"goal_type": "rival", "note": ""}),
			ctx:   ctx12(),
		},
		{
			name:  "missing boxer",
			event: evt(world.EventUpset, world.ImportanceMajor, 1, 99, upsetData),
			ctx:   Context{Boxers: map[int]BoxerFacts{1: rico}},
		},
		{
			name:  "fight result missing method",
			event: evt(world.EventFightResult, world.ImportanceMajor, 1, 3, map[string]any{"is_knockout": false, "round": 12}),
			ctx:   ctx13(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Generate(tc.event, tc.ctx)
			if ok != tc.wantOK {
				t.Fatalf("Generate ok = %v, want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if got != tc.want {
				t.Errorf("got headline %q body %q, want headline %q body %q",
					got.Headline, got.Body, tc.want.Headline, tc.want.Body)
			}
		})
	}
}
