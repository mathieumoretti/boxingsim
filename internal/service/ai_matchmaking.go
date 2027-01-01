package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/lib/pq"
	"github.com/mormm/boxing/internal/ai"
	"github.com/mormm/boxing/internal/availability"
	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/matchmaking"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
)

// Decision-log actions for the matchmaking subsystem.
const (
	actionSelectOpponent = "select_opponent"
	actionSkip           = "skip"
)

// Skip reasons (logged in the decision's inputs and carried in Outcome.Reason).
// The availability-gate reasons are owned by internal/availability (MAT-191);
// only matchmaking-specific skips live here.
const (
	reasonNotAI         = "not_ai"
	reasonNoGoals       = "no_goals"
	reasonNoCandidates  = "no_candidates"
	reasonAvoidHighRisk = "avoid_high_risk" // MAT-198: every candidate was high-risk while avoidance is active
)

// RivalBonusPerIntensity is the bounded utility bonus an active rivalry adds
// per intensity point (MAT-205 §4): +0.10 at intensity 1 up to +0.30 at 3.
// The bonus is additive on top of the engine's utility and lives in the
// service layer — the pure engine never sees it. Bounded so that within its
// range it can flip a marginal preference (goal-gap-sized) but never override
// availability or a decisive fit gap.
const RivalBonusPerIntensity = 0.10

// Outcome is the result of one matchmaking run. OpponentID 0 means no
// selection; Reason then carries the skip reason.
type Outcome struct {
	BoxerID    int
	OpponentID int // 0 = no selection
	Reason     string
	Utilities  map[string]float64
	Weights    map[string]float64
}

// rivalBonus maps a rivalry intensity to its additive utility bonus.
func rivalBonus(intensity int) float64 {
	if intensity <= 0 {
		return 0
	}
	return RivalBonusPerIntensity * float64(intensity)
}

// MatchmakingService is the AI-versus-AI opponent selection service
// (MAT-189): readiness gate → candidate generation → pure engine selection →
// decision log. It does not book fights — MAT-190 consumes the logged
// decision (action "select_opponent", inputs.opponent_id, stable anchor).
type MatchmakingService struct {
	db            *sql.DB
	boxerStore    *store.BoxerStore
	personaStore  *store.PersonaStore
	goalStore     *store.GoalStore
	fightStore    *store.FightStore
	rankingsStore *store.RankingsStore
	setbackStore  *store.SetbackStore // MAT-198: high-risk avoidance flag (nil = filter disabled)
	upsetGap      int                 // MAT-198: rank gap defining a "high-risk" candidate (<=0 = filter disabled)
	rivalryStore  *store.RivalryStore // MAT-205: bounded rematch bonus source (nil = bonus disabled)
	decisions     *DecisionService
	logger        logger.Logger
}

// NewMatchmakingService wires a MatchmakingService over db. setbackStore may
// be nil and upsetGap <= 0 to disable the MAT-198 avoidance filter; callers
// pass world.DefaultImportanceRules.UpsetMinRankGap when unconfigured.
func NewMatchmakingService(
	db *sql.DB,
	boxerStore *store.BoxerStore,
	personaStore *store.PersonaStore,
	goalStore *store.GoalStore,
	fightStore *store.FightStore,
	rankingsStore *store.RankingsStore,
	setbackStore *store.SetbackStore,
	upsetGap int,
	lg logger.Logger,
) *MatchmakingService {
	return &MatchmakingService{
		db:            db,
		boxerStore:    boxerStore,
		personaStore:  personaStore,
		goalStore:     goalStore,
		fightStore:    fightStore,
		rankingsStore: rankingsStore,
		setbackStore:  setbackStore,
		upsetGap:      upsetGap,
		decisions:     NewDecisionService(db),
		logger:        lg,
	}
}

// SetRivalryStore wires the MAT-205 rivalry store for the bounded rematch
// bonus. A nil store disables the bonus entirely (path inert, selection
// identical to the pre-MAT-205 engine).
func (s *MatchmakingService) SetRivalryStore(rs *store.RivalryStore) {
	s.rivalryStore = rs
}

// Run selects an opponent for one AI boxer at game time now and records the
// decision (selection or skip) in the ai_decisions log.
func (s *MatchmakingService) Run(ctx context.Context, boxerID int, now domain.GameTime) (Outcome, error) {
	boxer, err := s.boxerStore.GetByID(ctx, domain.BoxerID(boxerID))
	if err != nil {
		return Outcome{}, fmt.Errorf("matchmaking: fetch boxer %d: %w", boxerID, err)
	}
	nowTime := now.AsTime()

	// (1) Readiness gate — the first miss is the skip reason (still logged).
	var persona model.Persona
	var goals []model.Goal
	reason := ""
	p, perr := s.personaStore.GetByBoxerID(ctx, boxerID)
	if perr != nil {
		if !errors.Is(perr, store.ErrPersonaNotFound) && !errors.Is(perr, sql.ErrNoRows) {
			return Outcome{}, fmt.Errorf("matchmaking: fetch persona %d: %w", boxerID, perr)
		}
		reason = reasonNotAI
	} else {
		persona = p
	}
	if reason == "" {
		// Single availability predicate (MAT-191): retired / forced recovery /
		// upcoming fight / fatigued / unhealthy, first miss wins. Reason values
		// are unchanged from the previous inline gate. Clock split per MAT-96:
		// forced_rest_until is a wall-clock deadline checked against wall now;
		// the rest are game-time columns checked against the caller's game time.
		wallNow := time.Now()
		ok, availReason := availability.Check(availability.Input{
			RetiredAt:           boxer.RetiredAt,
			FatigueScore:        boxer.FatigueScore,
			Health:              boxer.Health,
			ForcedRecoveryUntil: boxer.ForcedRecoveryUntil,
			Now:                 nowTime,
			UpcomingFight:       s.hasUpcomingFight(ctx, boxerID, nowTime),
		})
		if ok && boxer.ForcedRestUntil != nil && wallNow.Before(*boxer.ForcedRestUntil) {
			ok, availReason = false, availability.ReasonForcedRest
		}
		if !ok {
			reason = string(availReason)
		}
	}
	if reason == "" {
		g, gerr := s.goalStore.GetActive(ctx, boxerID)
		if gerr != nil {
			return Outcome{}, fmt.Errorf("matchmaking: fetch goals %d: %w", boxerID, gerr)
		}
		goals = g
		if len(goals) == 0 {
			reason = reasonNoGoals
		}
	}
	if reason != "" {
		return s.log(ctx, s.buildRecord(boxerID, now, actionSkip, 0, reason, nil, nil, nil), Outcome{
			BoxerID: boxerID, Reason: reason, Utilities: map[string]float64{},
		})
	}

	// (2) Candidate generation, within the level band. ExcludeOwned is
	// deliberately false: AI boxers are owned by a shared system user, so the
	// same-owner clause ("b.user_id != <subject's user_id>") would filter out
	// every AI candidate. Self-exclusion is still enforced by the "b.id != $1"
	// clause; the service additionally drops the subject defensively. AI-only
	// selection is enforced below via persona presence.
	opponents, err := db.FindOpponents(s.db, boxerID, db.OpponentFilter{
		BoxerID:       boxerID,
		IncludeAI:     true,
		ExcludeOwned:  false,
		AvailableOnly: true,
		HealthyOnly:   true,
		MinHealth:     MinHealthThreshold,
		MinLevel:      boxer.Level - 5,
		MaxLevel:      boxer.Level + 5,
		MaxResults:    50,
		Now:           nowTime, // game time for availability gating (MAT-191)
	})
	if err != nil {
		// An empty level band is a skip, not a failure: the boxer simply has
		// nobody in reach at this game time.
		if !errors.Is(err, db.ErrNoOpponentsFound) {
			return Outcome{}, fmt.Errorf("matchmaking: find opponents %d: %w", boxerID, err)
		}
		return s.log(ctx, s.buildRecord(boxerID, now, actionSkip, 0, reasonNoCandidates, nil, nil, nil), Outcome{
			BoxerID: boxerID, Reason: reasonNoCandidates, Utilities: map[string]float64{},
		})
	}

	// AI boxers are the boxers that carry a persona: boxers.user_id is NOT
	// NULL and AI boxers are owned by a shared system user, so persona
	// presence is the repo-wide "is AI" signal (MAT-180).
	aiIDs, err := s.aiBoxerIDs(ctx, opponents)
	if err != nil {
		return Outcome{}, fmt.Errorf("matchmaking: check personas %d: %w", boxerID, err)
	}

	// (3) Selection (pure engine, seeded by the ADR formula). The subject's rank
	// is read before candidate assembly: MAT-198's avoidance filter needs it to
	// judge which candidates are high-risk.
	myRank := s.powerRank(ctx, boxerID)

	avoidActive := false
	if s.setbackStore != nil {
		active, _, aerr := s.setbackStore.GetAvoidance(ctx, boxerID, nowTime)
		if aerr != nil {
			return Outcome{}, fmt.Errorf("matchmaking: avoidance check %d: %w", boxerID, aerr)
		}
		avoidActive = active && s.upsetGap > 0
	}

	rivalTargets := rivalTargetIDs(goals)
	engineCandidates := make([]matchmaking.Candidate, 0, len(opponents))
	droppedHighRisk := false
	for _, r := range opponents {
		if r.Boxer == nil || r.IsActiveRest || r.Boxer.ID == boxerID || !aiIDs[r.Boxer.ID] {
			continue
		}
		// MAT-198 §3: while high-risk avoidance is active, drop candidates ranked
		// better than the subject by >= upsetGap. A better rank is a numerically
		// SMALLER number, so "better by at least the gap" means
		// myRank - candRank >= upsetGap. Unranked (0) boxers are never high-risk.
		if avoidActive {
			candRank := s.powerRank(ctx, r.Boxer.ID)
			if candRank > 0 && myRank > 0 && myRank-candRank >= s.upsetGap {
				droppedHighRisk = true
				continue
			}
		}
		engineCandidates = append(engineCandidates, matchmaking.Candidate{
			ID:            r.Boxer.ID,
			Rank:          r.Rank,
			Level:         r.Boxer.Level,
			Fit:           ScoreOpponent(boxer, r.Boxer).OverallScore,
			IsRivalTarget: rivalTargets[r.Boxer.ID],
		})
	}
	if len(engineCandidates) == 0 {
		reason := reasonNoCandidates
		if droppedHighRisk {
			reason = reasonAvoidHighRisk
		}
		return s.log(ctx, s.buildRecord(boxerID, now, actionSkip, 0, reason, nil, nil, nil), Outcome{
			BoxerID: boxerID, Reason: reason, Utilities: map[string]float64{},
		})
	}
	engineIn := matchmaking.Input{
		MyRank:     myRank,
		MyLevel:    boxer.Level,
		Aggression: persona.Aggression,
		Caution:    persona.Caution,
		RankTarget: topRankTarget(goals),
		Candidates: engineCandidates,
		Seed:       ai.SeedAt(domain.BoxerID(boxerID), now),
	}
	res := matchmaking.Evaluate(engineIn)
	// Priority order (MAT-205 §4): availability gating → level filter → goal
	// logic (rival_challenge/rank_target inside the engine) → utility + rival
	// bonus. The bonus is applied HERE, in the service layer on top of the
	// engine's scored utilities: it never re-adds an ineligible candidate and
	// never touches the engine's core weights — eligibility and fit stay exactly
	// as Evaluate returned them.
	res = s.applyRivalBonus(ctx, boxerID, engineIn, res)
	scored := scoredFromUtilities(res.Utilities)

	if res.Chosen == 0 {
		return s.log(ctx, s.buildRecord(boxerID, now, actionSkip, 0, res.Reason, res.Utilities, res.Weights, scored), Outcome{
			BoxerID: boxerID, Reason: res.Reason, Utilities: res.Utilities, Weights: res.Weights,
		})
	}

	// (4) Log the selection and return.
	rec := s.buildRecord(boxerID, now, actionSelectOpponent, res.Chosen, matchmaking.ReasonSelected, res.Utilities, res.Weights, scored)
	outcome := Outcome{
		BoxerID: boxerID, OpponentID: res.Chosen, Reason: matchmaking.ReasonSelected,
		Utilities: res.Utilities, Weights: res.Weights,
	}
	return s.log(ctx, rec, outcome)
}

// applyRivalBonus adds the bounded rivalry bonus (MAT-205 §4) to each engine
// candidate's utility BEFORE selection: Utility = engineUtility +
// RivalBonusPerIntensity * intensity, then the SAME pure ai.Decide picks the
// argmax with its seeded tie-break. The bonus never re-adds an ineligible
// candidate (only ids present in res.Utilities can carry it) and never
// touches the engine's weights — eligibility and fit stay exactly as Evaluate
// returned them. Bounded so that within its range it can flip a marginal
// preference (goal-gap-sized) but never override availability or a decisive
// fit gap. A nil store, no rivals, or a fetch error leaves the result exactly
// as the engine returned it (fail-open to the pre-MAT-205 behavior).
func (s *MatchmakingService) applyRivalBonus(ctx context.Context, boxerID int, in matchmaking.Input, res matchmaking.Result) matchmaking.Result {
	// Chosen == 0 means the engine selected nobody (skip); the bonus must not
	// resurrect a selection the pure engine declined.
	if s.rivalryStore == nil || res.Chosen == 0 || len(res.Utilities) == 0 {
		return res
	}
	rivals, err := s.rivalryStore.ListActiveForBoxer(ctx, boxerID)
	if err != nil {
		s.logger.Warn("matchmaking: rival lookup failed; applying no bonus", "boxer_id", boxerID, "error", err)
		return res
	}
	if len(rivals) == 0 {
		return res
	}

	// Only candidates the engine actually scored can carry a bonus.
	candidateIDs := make(map[int]bool, len(res.Utilities))
	for idStr := range res.Utilities {
		id, err := strconv.Atoi(idStr)
		if err == nil {
			candidateIDs[id] = true
		}
	}

	bonusByID := make(map[int]float64, len(rivals))
	for _, r := range rivals {
		other := r.BoxerB
		if other == boxerID {
			other = r.BoxerA
		}
		if !candidateIDs[other] {
			continue // rival not a viable candidate this run (e.g. level-filtered) — never re-added
		}
		if b := rivalBonus(r.Intensity); b > bonusByID[other] {
			bonusByID[other] = b // strongest rivalry wins if several rows exist (shouldn't)
		}
	}
	if len(bonusByID) == 0 {
		return res
	}

	scored := make([]ai.Candidate, 0, len(in.Candidates))
	for _, c := range in.Candidates {
		idStr := strconv.Itoa(c.ID)
		u, ok := res.Utilities[idStr]
		if !ok {
			continue // engine deemed the candidate ineligible (level filter): no utility, never re-added
		}
		scored = append(scored, ai.Candidate{Action: idStr, Utility: round6Utility(u + bonusByID[c.ID])})
	}

	d, err := ai.Decide(ai.Snapshot{Candidates: scored}, ai.NewRng(in.Seed))
	if err != nil {
		// Unreachable with a non-empty candidate set; keep the engine's result.
		return res
	}
	chosen, err := strconv.Atoi(d.Chosen)
	if err != nil {
		return res
	}
	return matchmaking.Result{
		Chosen:    chosen,
		Reason:    res.Reason,
		Utilities: d.Utilities,
		Weights:   res.Weights,
	}
}

// round6Utility rounds a post-bonus utility to 6 decimals, matching the
// engine's internal rounding so logged utilities stay uniform.
func round6Utility(x float64) float64 {
	return math.Round(x*1e6) / 1e6
}

// RunBatch runs Run for the given boxers, in ascending id order, processing
// at most maxPerRun when maxPerRun > 0 (0 = no cap). A per-boxer error is
// warn-logged and recorded as Outcome{BoxerID: id, Reason: "error"} without
// aborting the batch; RunBatch itself only errors when there is nothing to
// process.
func (s *MatchmakingService) RunBatch(ctx context.Context, boxerIDs []int, now domain.GameTime, maxPerRun int) ([]Outcome, error) {
	if len(boxerIDs) == 0 {
		return nil, fmt.Errorf("matchmaking: no boxers to process")
	}
	ids := make([]int, len(boxerIDs))
	copy(ids, boxerIDs)
	sort.Ints(ids)
	if maxPerRun > 0 && len(ids) > maxPerRun {
		ids = ids[:maxPerRun]
	}
	outcomes := make([]Outcome, 0, len(ids))
	for _, id := range ids {
		outcome, err := s.Run(ctx, id, now)
		if err != nil {
			s.logger.Warn("matchmaking: run failed", "boxer_id", id, "error", err)
			outcome = Outcome{BoxerID: id, Reason: "error"}
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes, nil
}

// powerRank returns the boxer's current power-score rank, or 0 when unranked /
// the lookup fails (a failed lookup must never fail matchmaking).
func (s *MatchmakingService) powerRank(ctx context.Context, boxerID int) int {
	pos, err := s.rankingsStore.GetRankingByPosition(ctx, boxerID, model.RankingByPowerScore)
	if err != nil || pos == nil {
		return 0
	}
	return pos.Rank
}

// hasUpcomingFight reports whether the boxer has a scheduled or in-progress
// fight at or after now (mirrors ConditionService.upcomingFightHours).
func (s *MatchmakingService) hasUpcomingFight(ctx context.Context, boxerID int, now time.Time) bool {
	fights, err := s.fightStore.GetByBoxer(ctx, domain.BoxerID(boxerID), 50)
	if err != nil {
		s.logger.Warn("matchmaking: fetch fights failed", "boxer_id", boxerID, "error", err)
		return false
	}
	for _, f := range fights {
		if f.Boxer1ID != boxerID && f.Boxer2ID != boxerID {
			continue
		}
		if f.Status != model.FightStatusScheduled && f.Status != model.FightStatusInProgress {
			continue
		}
		if f.ScheduledTime == nil || (*f.ScheduledTime).Before(now) {
			continue
		}
		return true
	}
	return false
}

// aiBoxerIDs returns, among the given candidates, the boxer ids that carry a
// persona row (the "is AI" signal).
func (s *MatchmakingService) aiBoxerIDs(ctx context.Context, candidates []*db.RankedOpponent) (map[int]bool, error) {
	ids := make([]int, 0, len(candidates))
	for _, r := range candidates {
		if r.Boxer != nil {
			ids = append(ids, r.Boxer.ID)
		}
	}
	out := map[int]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT boxer_id FROM personas WHERE boxer_id = ANY($1)`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// scoredCandidate is one (id, utility) pair for the decision-log candidate
// vector.
type scoredCandidate struct {
	id int
	u  float64
}

// buildRecord assembles the forensic ai.DecisionRecord (MAT-179): subsystem,
// engine version, seed, action, utilities, and the stable handoff anchor
// MAT-190 consumes.
func (s *MatchmakingService) buildRecord(
	boxerID int, now domain.GameTime, action string, opponentID int, reason string,
	utilities map[string]float64, weights map[string]float64, cands []scoredCandidate,
) ai.DecisionRecord {
	if utilities == nil {
		utilities = map[string]float64{}
	}
	if weights == nil {
		weights = map[string]float64{}
	}
	candidateList := make([]any, 0, len(cands))
	for _, c := range cands {
		candidateList = append(candidateList, map[string]any{"id": c.id, "utility": c.u})
	}
	return ai.DecisionRecord{
		BoxerID:       domain.BoxerID(boxerID),
		DecidedAt:     now,
		Subsystem:     ai.SubsystemMatchmaking,
		EngineVersion: matchmaking.Version,
		Seed:          ai.SeedAt(domain.BoxerID(boxerID), now),
		Action:        action,
		Utilities:     utilities,
		Inputs: map[string]any{
			"opponent_id":     opponentID,
			"reason":          reason,
			"candidate_count": len(cands),
			"weights":         weights,
			"candidates":      candidateList,
			"anchor":          fmt.Sprintf("mm-%d-%d", boxerID, now.AsTime().UTC().Unix()/3600),
		},
	}
}

// log appends the decision row and returns the outcome; a failed log fails
// the run (the decision either fully takes effect or neither does — the row
// is the whole effect here).
func (s *MatchmakingService) log(ctx context.Context, rec ai.DecisionRecord, out Outcome) (Outcome, error) {
	if err := s.decisions.RecordDecision(ctx, rec); err != nil {
		return Outcome{}, fmt.Errorf("matchmaking: log decision %d: %w", int(rec.BoxerID), err)
	}
	return out, nil
}

// scoredFromUtilities converts the engine's Utilities map (id-string keys)
// into a stable id-ascending candidate vector for the decision log.
func scoredFromUtilities(utilities map[string]float64) []scoredCandidate {
	ids := make([]int, 0, len(utilities))
	for id := range utilities {
		if v, err := strconv.Atoi(id); err == nil {
			ids = append(ids, v)
		}
	}
	sort.Ints(ids)
	out := make([]scoredCandidate, 0, len(ids))
	for _, id := range ids {
		out = append(out, scoredCandidate{id: id, u: utilities[fmt.Sprintf("%d", id)]})
	}
	return out
}

// rivalTargetIDs collects the boxer ids targeted by active rival_challenge
// goals.
func rivalTargetIDs(goals []model.Goal) map[int]bool {
	out := map[int]bool{}
	for _, g := range goals {
		if g.Type != "rival_challenge" {
			continue
		}
		if id, ok := paramInt(g.Params["boxer_id"]); ok {
			out[id] = true
		}
	}
	return out
}

// topRankTarget returns the rank from the highest-priority active
// rank_target goal (0 when none).
func topRankTarget(goals []model.Goal) int {
	bestPriority := -1.0
	target := 0
	for _, g := range goals {
		if g.Type != "rank_target" {
			continue
		}
		rank, ok := paramInt(g.Params["rank"])
		if !ok {
			continue
		}
		if g.Priority > bestPriority {
			bestPriority = g.Priority
			target = rank
		}
	}
	return target
}

// paramInt coerces a JSONB scalar (int, int64, float64, json.Number) to int.
func paramInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	}
	return 0, false
}
