package service

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// MAT-206 curation: the career timeline is the event log + completed fights
// filtered and re-labeled per boxer into a readable biography. No free text
// generation — every label comes from the deterministic table below.

// Curated timeline item types (the stable vocabulary UIs render icons for).
const (
	curateTypeFight      = "fight"
	curateTypeUpset      = "upset"
	curateTypeMilestone  = "milestone"
	curateTypeGoal       = "goal"
	curateTypeSetback    = "setback"
	curateTypeRetirement = "retirement"
	curateTypeRivalry    = "rivalry"
)

// curatedItem is the intermediate row curateTimeline builds before sorting:
// it carries the sort keys (time, kind rank, id) alongside the public item.
type curatedItem struct {
	item    model.CuratedItem
	id      int64 // event id or fight id — tiebreaker, higher first
	isFight bool  // at equal time, fights sort before events
}

// curateTimeline merges completed fights and curated world events into one
// biography list for boxer myID: newest first; ties break fight-before-event,
// then higher id first. Events whose type is not in the curation table (or
// whose role doesn't fit — e.g. a target-role retirement) are excluded.
// names maps boxer id → display name; unknown ids render as "#<id>".
func curateTimeline(myID int, fights []model.Fight, events []store.WorldEvent, names map[int]string) []model.CuratedItem {
	out := make([]curatedItem, 0, len(fights)+len(events))

	for _, f := range fights {
		if f.Status != model.FightStatusCompleted {
			continue
		}
		ci, ok := curateFight(myID, f, names)
		if !ok {
			continue
		}
		out = append(out, curatedItem{item: ci.item, id: int64(f.ID), isFight: true})
	}

	for _, e := range events {
		ci, ok := curateEvent(myID, e, names)
		if !ok {
			continue
		}
		out = append(out, curatedItem{item: ci, id: e.ID})
	}

	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if !a.item.OccurredAt.Equal(b.item.OccurredAt) {
			return a.item.OccurredAt.After(b.item.OccurredAt) // newest first
		}
		if a.isFight != b.isFight {
			return a.isFight // fight before event at equal time
		}
		return a.id > b.id // higher id first
	})

	items := make([]model.CuratedItem, 0, len(out))
	for _, c := range out {
		items = append(items, c.item)
	}
	return items
}

// curateFight labels one completed fight from myID's perspective.
func curateFight(myID int, f model.Fight, names map[int]string) (curatedItem, bool) {
	oppID := f.Boxer2ID
	if oppID == myID {
		oppID = f.Boxer1ID
	}
	occurred := fightOccurredAt(f)

	var itype, label string
	switch {
	case f.WinnerID == nil:
		itype, label = curateTypeFight, fmt.Sprintf("Drew with %s", oppLabel(oppID, names))
	case *f.WinnerID == myID:
		itype = curateTypeFight
		if boolData(f.Data, "is_knockout") {
			label = fmt.Sprintf("Knockout win vs %s", oppLabel(oppID, names))
		} else {
			label = fmt.Sprintf("Won by decision vs %s", oppLabel(oppID, names))
		}
	default:
		itype = curateTypeFight
		if boolData(f.Data, "is_knockout") {
			label = fmt.Sprintf("Lost by knockout to %s", oppLabel(oppID, names))
		} else {
			label = fmt.Sprintf("Lost by decision to %s", oppLabel(oppID, names))
		}
	}

	fightID := f.ID
	return curatedItem{item: model.CuratedItem{
		OccurredAt: occurred,
		Type:       itype,
		Label:      label,
		Importance: importanceForFight(f),
		FightID:    &fightID,
		Opponent:   &model.TimelineOpponent{ID: oppID, Name: names[oppID]},
	}}, true
}

// curateEvent labels one world event from myID's perspective. Types outside
// the curation table (fight_result, rank_movement) are excluded; role
// mismatches (target-only retirement) are skipped.
func curateEvent(myID int, e store.WorldEvent, names map[int]string) (model.CuratedItem, bool) {
	imp := int(e.Importance)
	oppID := 0
	if e.ActorID == myID {
		oppID = e.TargetID
	} else if e.TargetID == myID {
		oppID = e.ActorID
	}

	var itype, label string
	switch e.Type {
	case world.EventUpset:
		// Emitters set actor = winner (fight.go); a target-role row is
		// labeled defensively rather than skipped.
		if e.ActorID == myID {
			itype = curateTypeUpset
			label = fmt.Sprintf("Upset win over #%d ranked %s", intData(e.Data, "loser_pre_rank"), oppLabel(oppID, names))
		} else {
			itype = curateTypeUpset
			label = fmt.Sprintf("Beaten in an upset by %s", oppLabel(oppID, names))
		}
	case world.EventCareerMilestone:
		itype = curateTypeMilestone
		switch stringData(e.Data, "kind") {
		case "first_win":
			label = "First professional win"
		case "first_ko":
			label = "First knockout"
		case "streak_3":
			label = fmt.Sprintf("Three-fight winning streak (%d)", intData(e.Data, "streak"))
		case "loss_to_higher_ranked":
			label = "Lost to a higher-ranked opponent"
		default:
			return model.CuratedItem{}, false // unknown milestone kind: not curated
		}
	case world.EventGoalAchieved:
		itype = curateTypeGoal
		if gt := stringData(e.Data, "goal_type"); gt != "" {
			label = fmt.Sprintf("Achieved goal (%s)", gt)
		} else {
			label = "Achieved a career goal"
		}
	case world.EventGoalSetbackComeback:
		itype, label = curateTypeSetback, "Setback and comeback"
	case world.EventRetirement:
		if e.ActorID != myID {
			return model.CuratedItem{}, false // target-role retirement rows are skipped
		}
		itype = curateTypeRetirement
		if age := intData(e.Data, "age"); age > 0 {
			label = fmt.Sprintf("Retired at age %d", age)
		} else {
			label = "Retired"
		}
	case world.EventRivalryFormed:
		itype = curateTypeRivalry
		label = fmt.Sprintf("%s became a rival", oppLabel(oppID, names))
	case world.EventRivalryEscalated:
		itype = curateTypeRivalry
		label = fmt.Sprintf("Rivalry with %s intensified", oppLabel(oppID, names))
	case world.EventRivalryExpired:
		itype = curateTypeRivalry
		label = fmt.Sprintf("Rivalry with %s faded", oppLabel(oppID, names))
	default:
		return model.CuratedItem{}, false // fight_result, rank_movement: excluded
	}

	var fightID *int
	if e.FightID != 0 {
		fightID = &[]int{e.FightID}[0]
	}
	var opp *model.TimelineOpponent
	if oppID != 0 {
		opp = &model.TimelineOpponent{ID: oppID, Name: names[oppID]}
	}
	return model.CuratedItem{
		OccurredAt: e.OccurredAt,
		Type:       itype,
		Label:      label,
		Importance: imp,
		FightID:    fightID,
		Opponent:   opp,
	}, true
}

// curateSummary computes the peak/career block from the same bounded window
// the timeline was built from (see spec's window caveat): peak rank from
// rank_movement post-ranks, best win = lowest-ranked-number opponent beaten,
// longest streak = leading-wins walk over completed fights newest-first,
// span from the curated items' time bounds. Retired state comes from the
// boxer row.
func curateSummary(boxer *model.Boxer, items []model.CuratedItem, fights []model.Fight, events []store.WorldEvent, names map[int]string) model.CareerSummary {
	s := model.CareerSummary{}
	if boxer != nil {
		s.Retired = boxer.IsRetired()
		s.RetiredAt = boxer.RetiredAt
	}

	// Peak rank: min positive post_rank across the boxer's rank movements.
	for _, e := range events {
		if e.Type != world.EventRankMovement {
			continue
		}
		if r := intData(e.Data, "post_rank"); r > 0 && (s.PeakRank == 0 || r < s.PeakRank) {
			s.PeakRank = r
		}
	}

	// Longest streak: walk completed fights newest-first, count leading wins.
	longest := 0
	completed := make([]model.Fight, 0, len(fights))
	for _, f := range fights {
		if f.Status == model.FightStatusCompleted {
			completed = append(completed, f)
		}
	}
	sort.SliceStable(completed, func(i, j int) bool {
		return fightOccurredAt(completed[i]).After(fightOccurredAt(completed[j]))
	})
	run := 0
	myID := 0
	if boxer != nil {
		myID = boxer.ID
	}
	for _, f := range completed {
		if f.WinnerID != nil && *f.WinnerID == myID {
			run++
			if run > longest {
				longest = run
			}
		} else {
			run = 0
		}
	}
	s.LongestStreak = longest

	// Best win: among wins, the opponent with the best (lowest, non-zero)
	// pre-rank; unranked opponents rank last; ties → most recent fight.
	var best *winCand
	for _, f := range completed {
		if f.WinnerID == nil || boxer == nil || *f.WinnerID != boxer.ID {
			continue
		}
		oppID := f.Boxer2ID
		if oppID == boxer.ID {
			oppID = f.Boxer1ID
		}
		pre := opponentPreRank(f, boxer.ID)
		c := winCand{fight: f, oppID: oppID, preRank: pre}
		if best == nil || betterWin(c, *best) {
			best = &c
		}
	}
	if best != nil {
		s.BestWin = &model.BestWin{
			OpponentID:   best.oppID,
			OpponentName: names[best.oppID],
			FightID:      best.fight.ID,
		}
	}

	// Career span from the curated items' bounds — a deliberate deviation from
	// the spec's "full fetched set": a biography spans its memorable moments,
	// so a history of only excluded events (e.g. rank movements) yields no
	// span rather than one built from noise (MAT-206 review note).
	for _, it := range items {
		if s.CareerSpan == nil {
			s.CareerSpan = &model.CareerSpan{First: it.OccurredAt, Last: it.OccurredAt}
			continue
		}
		if it.OccurredAt.Before(s.CareerSpan.First) {
			s.CareerSpan.First = it.OccurredAt
		}
		if it.OccurredAt.After(s.CareerSpan.Last) {
			s.CareerSpan.Last = it.OccurredAt
		}
	}

	return s
}

// winCand is one best-win candidate: a completed fight the boxer won.
type winCand struct {
	fight   model.Fight
	oppID   int
	preRank int // opponent's pre-fight rank; 0 = unranked
}

// betterWin reports whether candidate a beats incumbent b: lower non-zero
// pre-rank wins; unranked (0) is worst; equal rank → more recent fight.
func betterWin(a, b winCand) bool {
	aRank, bRank := a.preRank, b.preRank
	if aRank == 0 {
		aRank = 1 << 30
	}
	if bRank == 0 {
		bRank = 1 << 30
	}
	if aRank != bRank {
		return aRank < bRank
	}
	return fightOccurredAt(a.fight).After(fightOccurredAt(b.fight))
}

// opponentPreRank reads the opponent's pre-fight rank from fight data
// (boxer1_pre_rank/boxer2_pre_rank); 0 when unranked or absent.
func opponentPreRank(f model.Fight, myID int) int {
	pre1 := intData(f.Data, "boxer1_pre_rank")
	pre2 := intData(f.Data, "boxer2_pre_rank")
	if f.Boxer1ID == myID {
		return pre2
	}
	return pre1
}

// fightOccurredAt is the career timeline's time choice for a fight: end
// time, else scheduled time, else zero.
func fightOccurredAt(f model.Fight) time.Time {
	if f.EndTime != nil {
		return *f.EndTime
	}
	if f.ScheduledTime != nil {
		return *f.ScheduledTime
	}
	return time.Time{}
}

// oppLabel renders an opponent as their name when known, else "#<id>",
// else "an unknown opponent" when the id is absent entirely.
func oppLabel(id int, names map[int]string) string {
	if id == 0 {
		return "an unknown opponent"
	}
	if n, ok := names[id]; ok && strings.TrimSpace(n) != "" {
		return n
	}
	return fmt.Sprintf("#%d", id)
}

// intData reads an integer from JSON-decoded event/fight data. Floats and
// ints both occur (encoding/json decodes numbers as float64); anything else
// or missing yields 0.
func intData(m map[string]any, key string) int {
	v, ok := m[key]
	if !ok {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	default:
		return 0
	}
}

// stringData reads a non-empty string from JSON-decoded data, "" otherwise.
func stringData(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// boolData reads a boolean from JSON-decoded data, false otherwise.
func boolData(m map[string]any, key string) bool {
	b, _ := m[key].(bool)
	return b
}

// importanceForFight derives the timeline item's importance for a fight:
// upsets (rank gap) are major, KO finishes notable, everything else minor.
func importanceForFight(f model.Fight) int {
	pre1 := intData(f.Data, "boxer1_pre_rank")
	pre2 := intData(f.Data, "boxer2_pre_rank")
	if pre1 > 0 && pre2 > 0 {
		gap := pre1 - pre2
		if gap < 0 {
			gap = -gap
		}
		if gap >= world.DefaultImportanceRules.UpsetMinRankGap {
			return int(world.ImportanceMajor)
		}
	}
	if boolData(f.Data, "is_knockout") {
		return int(world.ImportanceMajor)
	}
	return int(world.ImportanceMinor)
}
