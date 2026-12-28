package service

import (
	"context"

	"github.com/mormm/boxing/internal/store"
)

// NewsService is the business-logic layer for the news feed API (MAT-195).
// It is a thin pass-through over NewsStore — the read path has no rules of
// its own yet — kept as a separate layer so validation and future enrichment
// (e.g. caching, boxer name resolution) have a home without touching handlers.
type NewsService struct {
	store *store.NewsStore
}

// NewNewsService returns a NewsService bound to the given store.
func NewNewsService(s *store.NewsStore) *NewsService {
	return &NewsService{store: s}
}

// List returns news items joined with their world events, newest first,
// applying the filter and page bounds. limit/offset are passed through to
// the store unchanged (the handler derives them from the query string).
func (s *NewsService) List(ctx context.Context, f store.NewsFilter, limit, offset int) ([]store.NewsItem, error) {
	return s.store.ListFiltered(ctx, f, limit, offset)
}
