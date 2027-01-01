package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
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

// TimelineView returns the boxer's curated career view (MAT-206): labeled
// biography items newest-first plus the computed summary block, Redis-cached
// under a v2 key so pre-curation entries are never served. Unknown boxers
// yield ErrBoxerNotFound; a boxer with no notable history gets empty items
// and a zeroed summary (never an error). A service with nil stores degrades
// to an empty view (no error) — the posture handler unit tests pin without a
// database.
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

	// Collect candidate opponent ids from the raw sources so curation runs
	// exactly once with names already resolved (MAT-206 review). Unknown ids
	// keep their "#id" labels and empty Opponent.Name (best-effort posture).
	names := map[int]string{}
	if s.boxers != nil {
		oppIDs := make(map[int]bool)
		for _, f := range fights {
			if f.Boxer1ID != boxerID {
				oppIDs[f.Boxer1ID] = true
			}
			if f.Boxer2ID != boxerID {
				oppIDs[f.Boxer2ID] = true
			}
		}
		for _, e := range events {
			if e.ActorID != 0 && e.ActorID != boxerID {
				oppIDs[e.ActorID] = true
			}
			if e.TargetID != 0 && e.TargetID != boxerID {
				oppIDs[e.TargetID] = true
			}
		}
		if len(oppIDs) > 0 {
			ids := make([]int, 0, len(oppIDs))
			for id := range oppIDs {
				ids = append(ids, id)
			}
			if fetched, nerr := s.boxers.GetNames(ctx, ids); nerr == nil {
				names = fetched
			} else {
				s.warn("Failed to load opponent names for career timeline", "boxerID", boxerID, "error", nerr)
			}
		}
	}

	items := curateTimeline(boxerID, fights, events, names)
	summary := curateSummary(boxer, items, fights, events, names)

	return &model.CareerTimeline{Items: items, Summary: summary}, nil
}

// listFights returns the boxer's most recent fights, or an empty slice when the
// fight store is not configured.
func (s *CareerService) listFights(ctx context.Context, boxerID int) ([]*model.Fight, error) {
	if s.fights == nil {
		return nil, nil
	}
	return s.fights.GetByBoxer(ctx, domain.BoxerID(boxerID), careerFetchLimit)
}

// listEvents returns the boxer's most recent world events where they are
// actor OR target (MAT-206 review fix), or an empty slice when the event
// store is not configured. The generic WorldEventFilter matches only
// COALESCE(actor, target), which would hide e.g. rivalry rows (actor=lo,
// target=hi) from the higher-id member; ListForBoxerInvolving covers both.
func (s *CareerService) listEvents(ctx context.Context, boxerID int) ([]store.WorldEvent, error) {
	if s.events == nil {
		return nil, nil
	}
	return s.events.ListForBoxerInvolving(ctx, boxerID, careerFetchLimit)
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
