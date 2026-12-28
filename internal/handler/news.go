package handler

import (
	"fmt"
	"sort"
	"time"

	"github.com/mormm/boxing/internal/store"
)

// newsJSON is the API shape of one news item (MAT-195). boxer_ids is always a
// non-nil slice (serializes as [] not null); link is nil unless the underlying
// world event is tied to a fight.
type newsJSON struct {
	ID         int64     `json:"id"`
	Headline   string    `json:"headline"`
	Body       string    `json:"body"`
	EventType  string    `json:"event_type"`
	Importance int       `json:"importance"`
	OccurredAt time.Time `json:"occurred_at"`
	BoxerIDs   []int     `json:"boxer_ids"`
	Link       *string   `json:"link"`
}

// toNewsJSON maps a stored news item (with its joined event facts) to the API
// shape. boxer_ids are the distinct non-zero actor/target ids, ascending;
// link is "/fight/{id}" when the event has a fight id, else nil.
func toNewsJSON(item store.NewsItem) newsJSON {
	ids := make([]int, 0, 2)
	seen := map[int]bool{}
	for _, id := range []int{item.ActorID, item.TargetID} {
		if id != 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)

	out := newsJSON{
		ID:         item.ID,
		Headline:   item.Headline,
		Body:       item.Body,
		EventType:  string(item.EventType),
		Importance: int(item.Importance),
		OccurredAt: item.PublishedAt.UTC(),
		BoxerIDs:   ids,
	}
	if item.FightID != 0 {
		link := fmt.Sprintf("/fight/%d", item.FightID)
		out.Link = &link
	}
	return out
}
