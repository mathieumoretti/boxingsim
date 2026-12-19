package news

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// Emitter persists the generated news for a world event inside the caller's
// transaction (MAT-192, ADR-010 §7): the news row commits or rolls back with
// the event and the fight that produced it.
type Emitter struct {
	store  *store.NewsStore
	logger logger.Logger
	// rules supplies the rank-movement band for headlines. It must match the
	// rules the caller uses to classify event importance, so a "top N"
	// headline band and the major/minor split always agree. Zero-valued fields
	// fall back to the ADR defaults (world.DefaultImportanceRules).
	rules world.ImportanceRules
}

// NewEmitter returns an Emitter bound to the given store and logger. rules
// must be the same rule table the caller classifies importance with; pass
// world.ImportanceRules{} to render the ADR default bands.
func NewEmitter(ns *store.NewsStore, lg logger.Logger, rules world.ImportanceRules) *Emitter {
	return &Emitter{store: ns, logger: lg, rules: rules}
}

// EmitTx writes the news row for one world event in the caller's
// transaction. eventID is the world_events.id just inserted; e carries
// type/importance/actor/target/data. It is a no-op (nil) when
// e.Importance < 2, when boxer facts are missing, or when Generate
// returns ok=false (logged). It returns an error only on a failed news
// insert, which aborts the caller's transaction.
func (em *Emitter) EmitTx(ctx context.Context, tx *sql.Tx, eventID int64, e world.Event) error {
	if e.Importance < world.ImportanceMajor {
		return nil
	}

	id := []int{}
	if e.ActorID != 0 {
		id = append(id, e.ActorID)
	}
	if e.TargetID != 0 {
		id = append(id, e.TargetID)
	}

	boxers := make(map[int]BoxerFacts, len(id))
	if len(id) > 0 {
		placeholders := make([]string, len(id))
		args := make([]any, len(id))
		for i, v := range id {
			placeholders[i] = fmt.Sprintf("$%d", i+1)
			args[i] = v
		}
		query := fmt.Sprintf(`SELECT id, name, wins, losses, draws FROM boxers WHERE id IN (%s)`, strings.Join(placeholders, ", "))
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var f BoxerFacts
			var boxerID int
			if err := rows.Scan(&boxerID, &f.Name, &f.Wins, &f.Losses, &f.Draws); err != nil {
				return err
			}
			boxers[boxerID] = f
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}

	generated, ok := Generate(e, Context{Boxers: boxers, Rules: em.rules})
	if !ok {
		em.logger.Warn("news generation skipped", "event_id", eventID, "type", string(e.Type))
		return nil
	}

	_, err := em.store.InsertTx(ctx, tx, store.News{
		WorldEventID: eventID,
		Headline:     generated.Headline,
		Body:         generated.Body,
		Importance:   e.Importance,
		PublishedAt:  e.OccurredAt,
	})
	return err
}
