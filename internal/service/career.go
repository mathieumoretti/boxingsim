package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

const (
	// careerCacheTTL bounds how long a cached career response is trusted.
	careerCacheTTL = 2 * time.Minute
	// careerFetchLimit bounds both timeline halves (fights and world events).
	careerFetchLimit = 200
)

// AIBoxerFilter filters the AI roster. Empty values mean "no filter" on that dimension.
type AIBoxerFilter struct {
	Stage     domain.CareerStage
	Archetype string
}

// CareerService builds AI-boxer career views: the per-boxer timeline and the AI roster listing.
type CareerService struct {
	boxers   *store.BoxerStore
	fights   *store.FightStore
	events   *store.WorldEventStore
	personas *store.PersonaStore
	db       *sql.DB
	redis    *redis.Client
	logger   *logger.Logger
}

// NewCareerService creates a CareerService. A nil redis client disables caching;
// a nil store degrades the dependent half of a view to an empty result.
func NewCareerService(
	boxers *store.BoxerStore,
	fights *store.FightStore,
	events *store.WorldEventStore,
	personas *store.PersonaStore,
	db *sql.DB,
	redis *redis.Client,
	lg *logger.Logger,
) *CareerService {
	return &CareerService{
		boxers:   boxers,
		fights:   fights,
		events:   events,
		personas: personas,
		db:       db,
		redis:    redis,
		logger:   lg,
	}
}

// Timeline returns the boxer's career timeline: completed fights and milestone
// world events, newest first, merged into one ordered list.
func (s *CareerService) Timeline(ctx context.Context, boxerID int) ([]model.TimelineItem, error) {
	if s.redis == nil {
		return s.timelineFromDB(ctx, boxerID)
	}

	key := "career:timeline:" + strconv.Itoa(boxerID)
	if data, err := s.redis.Get(ctx, key).Bytes(); err == nil {
		var items []model.TimelineItem
		if json.Unmarshal(data, &items) == nil {
			return items, nil
		}
	}

	items, err := s.timelineFromDB(ctx, boxerID)
	if err != nil {
		return nil, err // do not cache failures
	}
	if data, merr := json.Marshal(items); merr == nil {
		if serr := s.redis.Set(ctx, key, data, careerCacheTTL).Err(); serr != nil {
			s.warn("Failed to cache career timeline", "boxerID", boxerID, "error", serr)
		}
	}
	return items, nil
}

// TimelineView returns the boxer's curated career view (MAT-206): labeled
// biography items newest-first plus the computed summary block. A service
// with nil stores degrades to an empty view (no error) — the same posture
// the legacy timeline had, which handler unit tests pin without a database.
// biography items newest-first plus the computed summary block, Redis-cached
// under a v2 key so pre-curation entries are never served. Unknown boxers
// yield ErrBoxerNotFound; a boxer with no notable history gets empty items
// and a zeroed summary (never an error).
func (s *CareerService) TimelineView(ctx context.Context, boxerID int) (*model.CareerTimeline, error) {
	if s.redis == nil {
		return s.timelineViewFromDB(ctx, boxerID)
	}

	key := "career:timeline:v2:" + strconv.Itoa(boxerID)
	if data, err := s.redis.Get(ctx, key).Bytes(); err == nil {
		var view model.CareerTimeline
		if json.Unmarshal(data, &view) == nil {
			return &view, nil
		}
	}

	view, err := s.timelineViewFromDB(ctx, boxerID)
	if err != nil {
		return nil, err // do not cache failures
	}
	if data, merr := json.Marshal(view); merr == nil {
		if serr := s.redis.Set(ctx, key, data, careerCacheTTL).Err(); serr != nil {
			s.warn("Failed to cache career timeline", "boxerID", boxerID, "error", serr)
		}
	}
	return view, nil
}

// timelineViewFromDB assembles the curated view: existence check, bounded
// fetch of both sources, curation, and best-effort opponent-name fill.
func (s *CareerService) timelineViewFromDB(ctx context.Context, boxerID int) (*model.CareerTimeline, error) {
	var boxer *model.Boxer
	if s.boxers != nil {
		var err error
		boxer, err = s.boxers.GetByID(ctx, domain.BoxerID(boxerID))
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, ErrBoxerNotFound
			}
			return nil, fmt.Errorf("failed to check boxer existence: %w", err)
		}
	}

	fightPtrs, err := s.listFights(ctx, boxerID)
	if err != nil {
		return nil, err
	}
	fights := make([]model.Fight, 0, len(fightPtrs))
	for _, f := range fightPtrs {
		if f != nil {
			fights = append(fights, *f)
		}
	}

	events, err := s.listEvents(ctx, boxerID)
	if err != nil {
		return nil, err
	}

	items := curateTimeline(boxerID, fights, events, nil)

	// Fill opponent names best-effort: unknown ids keep their "#id" label and
	// empty Opponent.Name (same posture as the legacy timeline path).
	oppIDs := make(map[int]bool)
	for _, it := range items {
		if it.Opponent != nil {
			oppIDs[it.Opponent.ID] = true
		}
	}
	names := map[int]string{}
	if len(oppIDs) > 0 && s.boxers != nil {
		ids := make([]int, 0, len(oppIDs))
		for id := range oppIDs {
			ids = append(ids, id)
		}
		if fetched, nerr := s.boxers.GetNames(ctx, ids); nerr == nil {
			names = fetched
		} else {
			s.warn("Failed to load opponent names for career timeline", "boxerID", boxerID, "error", nerr)
		}
		// Re-curate with names now known so labels use real names.
		items = curateTimeline(boxerID, fights, events, names)
	}

	summary := curateSummary(boxer, items, fights, events, names)
	if summary.BestWin != nil && summary.BestWin.OpponentName == "" {
		summary.BestWin.OpponentName = names[summary.BestWin.OpponentID]
	}

	return &model.CareerTimeline{Items: items, Summary: summary}, nil
}

// timelineFromDB assembles the timeline from the fight and world-event stores.
func (s *CareerService) timelineFromDB(ctx context.Context, boxerID int) ([]model.TimelineItem, error) {
	if s.boxers != nil {
		_, err := s.boxers.GetByID(ctx, domain.BoxerID(boxerID))
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, ErrBoxerNotFound
			}
			return nil, fmt.Errorf("failed to check boxer existence: %w", err)
		}
	}

	fightPtrs, err := s.listFights(ctx, boxerID)
	if err != nil {
		return nil, err
	}
	fights := make([]model.Fight, 0, len(fightPtrs))
	for _, f := range fightPtrs {
		if f != nil {
			fights = append(fights, *f)
		}
	}

	events, err := s.listEvents(ctx, boxerID)
	if err != nil {
		return nil, err
	}

	items := buildTimeline(boxerID, fights, events)

	// Fill opponent names (best-effort: keep the id even if the name is unknown).
	oppIDs := make(map[int]bool)
	for _, it := range items {
		if it.Opponent != nil {
			oppIDs[it.Opponent.ID] = true
		}
	}
	if len(oppIDs) > 0 && s.boxers != nil {
		ids := make([]int, 0, len(oppIDs))
		for id := range oppIDs {
			ids = append(ids, id)
		}
		names, nerr := s.boxers.GetNames(ctx, ids)
		if nerr != nil {
			return nil, fmt.Errorf("failed to load opponent names: %w", nerr)
		}
		for i := range items {
			if items[i].Opponent != nil {
				if name, ok := names[items[i].Opponent.ID]; ok {
					items[i].Opponent.Name = name
				}
			}
		}
	}

	return items, nil
}

// listFights returns the boxer's most recent fights, or an empty slice when the
// fight store is not configured.
func (s *CareerService) listFights(ctx context.Context, boxerID int) ([]*model.Fight, error) {
	if s.fights == nil {
		return nil, nil
	}
	return s.fights.GetByBoxer(ctx, domain.BoxerID(boxerID), careerFetchLimit)
}

// listEvents returns the boxer's most recent milestone world events, or an empty
// slice when the event store is not configured.
func (s *CareerService) listEvents(ctx context.Context, boxerID int) ([]store.WorldEvent, error) {
	if s.events == nil {
		return nil, nil
	}
	return s.events.List(ctx, store.WorldEventFilter{BoxerID: boxerID}, careerFetchLimit, 0)
}

// AIBoxers returns the AI roster (boxers with a persona), optionally filtered by
// career stage and archetype.
func (s *CareerService) AIBoxers(ctx context.Context, f AIBoxerFilter) ([]model.AIBoxerSummary, error) {
	if f.Stage != "" && !f.Stage.Valid() {
		return nil, fmt.Errorf("invalid career stage: %s", f.Stage)
	}

	if s.redis == nil {
		return s.aiRosterFromDB(ctx, f)
	}

	key := "career:ai:" + string(f.Stage) + ":" + f.Archetype
	if data, err := s.redis.Get(ctx, key).Bytes(); err == nil {
		var out []model.AIBoxerSummary
		if json.Unmarshal(data, &out) == nil {
			return out, nil
		}
	}

	out, err := s.aiRosterFromDB(ctx, f)
	if err != nil {
		return nil, err // do not cache failures
	}
	if data, merr := json.Marshal(out); merr == nil {
		if serr := s.redis.Set(ctx, key, data, careerCacheTTL).Err(); serr != nil {
			s.warn("Failed to cache AI roster", "stage", string(f.Stage), "archetype", f.Archetype, "error", serr)
		}
	}
	return out, nil
}

// aiRosterFromDB assembles the roster from the boxer, persona and world-clock sources.
func (s *CareerService) aiRosterFromDB(ctx context.Context, f AIBoxerFilter) ([]model.AIBoxerSummary, error) {
	out := make([]model.AIBoxerSummary, 0)
	if s.boxers == nil {
		return out, nil
	}

	boxers, err := s.boxers.ListAI(ctx, f.Archetype)
	if err != nil {
		return nil, fmt.Errorf("failed to list AI boxers: %w", err)
	}

	gameNow := time.Time{}
	if s.db != nil {
		if gt, gerr := (&model.WorldClockModel{}).GetCurrentGameTime(ctx, s.db); gerr == nil {
			gameNow = gt
		} else {
			s.warn("Failed to load game time; using recorded ages", "error", gerr)
		}
	}

	for _, b := range boxers {
		if b == nil {
			continue
		}

		// Structurally every ListAI row has a persona; on lookup failure
		// summarize with zeroed traits instead of dropping the boxer.
		var persona model.Persona
		if s.personas != nil {
			if p, perr := s.personas.GetByBoxerID(ctx, b.ID); perr == nil {
				persona = p
			}
		}

		if f.Stage != "" && !matchStage(b, gameNow, f.Stage) {
			continue
		}

		age := ageAtTime(b, gameNow)
		sum := model.AIBoxerSummary{
			ID:          b.ID,
			Name:        b.Name,
			Nickname:    b.Nickname,
			Age:         age,
			CareerStage: string(domain.ClassifyStage(age, b.Level, b.Wins+b.Losses+b.Draws)),
			Archetype:   persona.Archetype,
			Traits: model.Traits{
				Aggression: persona.Aggression,
				Discipline: persona.Discipline,
				Ambition:   persona.Ambition,
				Caution:    persona.Caution,
			},
			Potential: persona.Potential,
			Wins:      b.Wins,
			Losses:    b.Losses,
			Draws:     b.Draws,
			Retired:   b.RetiredAt != nil,
		}
		out = append(out, sum)
	}

	return out, nil
}

// buildTimeline merges completed fights and milestone events into one list,
// newest first. Ties break with fights before milestones, then ids descending
// within a kind. The result is never nil.
func buildTimeline(myID int, fights []model.Fight, events []store.WorldEvent) []model.TimelineItem {
	items := make([]model.TimelineItem, 0, len(fights)+len(events))

	for _, f := range fights {
		if f.Status != model.FightStatusCompleted {
			continue
		}
		occurred := time.Time{}
		if f.EndTime != nil {
			occurred = *f.EndTime
		} else if f.ScheduledTime != nil {
			occurred = *f.ScheduledTime
		}

		oppID := f.Boxer2ID
		if oppID == myID {
			oppID = f.Boxer1ID
		}

		var result *string
		switch {
		case f.WinnerID == nil:
			r := "draw"
			result = &r
		case *f.WinnerID == myID:
			r := "win"
			result = &r
		default:
			r := "loss"
			result = &r
		}

		id := f.ID
		items = append(items, model.TimelineItem{
			Kind:       "fight",
			OccurredAt: occurred,
			FightID:    &id,
			Opponent:   &model.TimelineOpponent{ID: oppID},
			Result:     result,
		})
	}

	for _, e := range events {
		if e.Type == world.EventFightResult {
			continue
		}
		id := e.ID
		etype := string(e.Type)
		imp := int(e.Importance)
		data := e.Data
		if data == nil {
			data = map[string]any{}
		}
		items = append(items, model.TimelineItem{
			Kind:       "milestone",
			OccurredAt: e.OccurredAt,
			EventID:    &id,
			Type:       &etype,
			Importance: &imp,
			Data:       data,
		})
	}

	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if !a.OccurredAt.Equal(b.OccurredAt) {
			return a.OccurredAt.After(b.OccurredAt)
		}
		ra, rb := kindRank(a.Kind), kindRank(b.Kind)
		if ra != rb {
			return ra < rb // "fight" (0) before "milestone" (1)
		}
		if a.Kind == "fight" {
			return *a.FightID > *b.FightID
		}
		return *a.EventID > *b.EventID
	})

	return items
}

func kindRank(kind string) int {
	if kind == "fight" {
		return 0
	}
	return 1
}

// ageAtTime returns the boxer's age at gameNow, falling back to the recorded
// age when the game clock is unavailable.
func ageAtTime(b *model.Boxer, gameNow time.Time) int {
	if gameNow.IsZero() || b.AgeAsOf == nil {
		return b.Age
	}
	return domain.AgeAt(b.Age, *b.AgeAsOf, gameNow)
}

// matchStage reports whether the boxer's stage at gameNow equals the filter stage.
func matchStage(b *model.Boxer, gameNow time.Time, stage domain.CareerStage) bool {
	age := ageAtTime(b, gameNow)
	return domain.ClassifyStage(age, b.Level, b.Wins+b.Losses+b.Draws) == stage
}

func (s *CareerService) warn(msg string, args ...any) {
	if s.logger != nil {
		s.logger.Warn(msg, args...)
	}
}
