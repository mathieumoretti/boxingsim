// Package news renders deterministic headlines from world events (MAT-192).
// The generator is pure — same event + same game-state context always yields
// the same headline — and never invents a fact: any missing or mistyped
// input yields ok=false and the caller logs and skips.
package news

import (
	"fmt"

	"github.com/mormm/boxing/internal/world"
)

// BoxerFacts is the slice of a boxer row a template may render. It must come
// from the game's own state, read in the generating transaction.
type BoxerFacts struct {
	Name   string
	Wins   int
	Losses int
	Draws  int
}

// Context carries the facts and rendering options for one Generate call.
type Context struct {
	// Boxers holds the boxer facts keyed by boxer id.
	Boxers map[int]BoxerFacts
	// PlayerBoxerID selects player-relative wording ("Your boxer …") for
	// that boxer in headlines; 0 = neutral rendering.
	PlayerBoxerID int
	// Rules supplies the top-N band for rank-movement templates; zero
	// fields fall back to the ADR defaults (mirroring world.Classify).
	Rules world.ImportanceRules
}

// Headline is a generated news headline with its deterministic body.
type Headline struct {
	Headline string
	Body     string
}

// Generate renders the headline for e against ctx, reporting ok=false when
// the event cannot be rendered (importance below major, unhandled type, or a
// required fact missing/mistyped). It never invents a fact.
func Generate(e world.Event, ctx Context) (Headline, bool) {
	if e.Importance < world.ImportanceMajor {
		return Headline{}, false
	}
	switch e.Type {
	case world.EventUpset:
		return upset(e, ctx)
	case world.EventRankMovement:
		return rankMovement(e, ctx)
	case world.EventFightResult:
		return fightResult(e, ctx)
	case world.EventRetirement:
		return retirement(e, ctx)
	default:
		// goal_achieved, rivalry_*, …: no template in v1.
		return Headline{}, false
	}
}

// dataInt reads an int from the event data, rejecting missing keys and any
// other stored type (string, float64, int64, …).
func dataInt(m map[string]any, key string) (int, bool) {
	v, ok := m[key].(int)
	return v, ok
}

// nameForPrefixed applies the player-relative prefix to an already-resolved
// boxer's name.
func nameForPrefixed(ctx Context, f BoxerFacts, id int) string {
	if id == ctx.PlayerBoxerID && ctx.PlayerBoxerID != 0 {
		return "Your boxer " + f.Name
	}
	return f.Name
}

// topN resolves the rank-movement band, falling back to the ADR default.
func topN(ctx Context) int {
	if ctx.Rules.RankMovementTopN > 0 {
		return ctx.Rules.RankMovementTopN
	}
	return world.DefaultImportanceRules.RankMovementTopN
}

func upset(e world.Event, ctx Context) (Headline, bool) {
	gap, ok := dataInt(e.Data, "rank_gap")
	if !ok {
		return Headline{}, false
	}
	winnerPre, ok := dataInt(e.Data, "winner_pre_rank")
	if !ok {
		return Headline{}, false
	}
	loserPre, ok := dataInt(e.Data, "loser_pre_rank")
	if !ok {
		return Headline{}, false
	}
	wf, ok := ctx.Boxers[e.ActorID]
	if !ok {
		return Headline{}, false
	}
	lf, ok := ctx.Boxers[e.TargetID]
	if !ok {
		return Headline{}, false
	}
	winner := nameForPrefixed(ctx, wf, e.ActorID)
	loser := nameForPrefixed(ctx, lf, e.TargetID)
	return Headline{
		Headline: fmt.Sprintf("%s pulls off a %d-place upset over %s", winner, gap, loser),
		Body:     fmt.Sprintf("Ranked #%d, %s defeated %s, who entered at #%d.", winnerPre, wf.Name, lf.Name, loserPre),
	}, true
}

func rankMovement(e world.Event, ctx Context) (Headline, bool) {
	pre, ok := dataInt(e.Data, "pre_rank")
	if !ok {
		return Headline{}, false
	}
	post, ok := dataInt(e.Data, "post_rank")
	if !ok {
		return Headline{}, false
	}
	f, ok := ctx.Boxers[e.ActorID]
	if !ok {
		return Headline{}, false
	}
	name := nameForPrefixed(ctx, f, e.ActorID)
	n := topN(ctx)
	switch {
	case post == 1:
		return Headline{
			Headline: fmt.Sprintf("%s takes the world #1 ranking", name),
			Body:     fmt.Sprintf("%s moves up from #%d to lead the world.", f.Name, pre),
		}, true
	case pre > n && post <= n:
		return Headline{
			Headline: fmt.Sprintf("%s climbs into the top %d at #%d", name, n, post),
			Body:     fmt.Sprintf("%s rises from #%d to #%d.", f.Name, pre, post),
		}, true
	case pre <= n && post > n:
		return Headline{
			Headline: fmt.Sprintf("%s slips out of the top %d", name, n),
			Body:     fmt.Sprintf("%s drops from #%d to #%d.", f.Name, pre, post),
		}, true
	}
	// Mid-pack movement: no template.
	return Headline{}, false
}

func fightResult(e world.Event, ctx Context) (Headline, bool) {
	method, ok := e.Data["method"].(string)
	if !ok {
		return Headline{}, false
	}
	round, ok := dataInt(e.Data, "round")
	if !ok {
		return Headline{}, false
	}
	wf, ok := ctx.Boxers[e.ActorID]
	if !ok {
		return Headline{}, false
	}
	lf, ok := ctx.Boxers[e.TargetID]
	if !ok {
		return Headline{}, false
	}
	if method == "draw" {
		a := nameForPrefixed(ctx, wf, e.ActorID)
		b := nameForPrefixed(ctx, lf, e.TargetID)
		return Headline{
			Headline: fmt.Sprintf("%s and %s end in a draw", a, b),
			Body:     fmt.Sprintf("No winner was declared after %d rounds.", round),
		}, true
	}
	winner := nameForPrefixed(ctx, wf, e.ActorID)
	loser := nameForPrefixed(ctx, lf, e.TargetID)
	if lf.Losses == 1 {
		return Headline{
			Headline: fmt.Sprintf("%s ends %s's unbeaten run", winner, loser),
			Body:     fmt.Sprintf("It was %s's first defeat.", lf.Name),
		}, true
	}
	switch method {
	case "decision":
		return Headline{
			Headline: fmt.Sprintf("%s defeats %s by decision", winner, loser),
			Body:     fmt.Sprintf("%s beat %s on the cards after %d rounds.", wf.Name, lf.Name, round),
		}, true
	case "knockout":
		return Headline{
			Headline: fmt.Sprintf("%s defeats %s by knockout", winner, loser),
			Body:     fmt.Sprintf("%s knocked %s out in round %d.", wf.Name, lf.Name, round),
		}, true
	}
	// Unknown method: no template rather than inventing one.
	return Headline{}, false
}

func retirement(e world.Event, ctx Context) (Headline, bool) {
	f, ok := ctx.Boxers[e.ActorID]
	if !ok {
		return Headline{}, false
	}
	name := nameForPrefixed(ctx, f, e.ActorID)
	return Headline{
		Headline: fmt.Sprintf("%s hangs up the gloves after a %d-%d-%d career", name, f.Wins, f.Losses, f.Draws),
		Body:     fmt.Sprintf("%s ends a career of %d wins, %d losses and %d draws.", f.Name, f.Wins, f.Losses, f.Draws),
	}, true
}
