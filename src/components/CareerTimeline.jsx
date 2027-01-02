/**
 * CareerTimeline - Curated biography spine (MAT-208, Direction B "Tale of
 * the Tape").
 *
 * Self-fetching section over GET /boxers/{id}/timeline: type-colored dots and
 * badges on a gold gradient spine, game-time "Day N" labels anchored to the
 * career span, fight links, load-more pagination, and a merge-on-refresh that
 * protects already-loaded pages (NewsPage mergeFresh idiom).
 */

import React, { useState, useEffect, useCallback, useRef } from 'react';
import { Link } from 'react-router-dom';
import { fetchCareerTimeline } from '../api/career';

const PAGE_SIZE = 30;

/** Type → dot/badge treatment. Dot colors match the plan's Review Focus map. */
export const TIMELINE_TYPE_STYLES = {
  fight: { dot: 'bg-success', badge: 'bg-success/15 text-success-light border-success/40', label: 'Fight' },
  upset: { dot: 'bg-danger-bright', badge: 'bg-danger/15 text-red-400 border-danger/40', label: 'Upset' },
  milestone: { dot: 'bg-victory-gold', badge: 'bg-victory-gold/15 text-victory-light border-victory-gold/35', label: 'Milestone' },
  goal: { dot: 'bg-primary', badge: 'bg-primary/15 text-blue-400 border-primary/40', label: 'Goal' },
  setback: { dot: 'bg-warning', badge: 'bg-warning/15 text-warning-bright border-warning/40', label: 'Setback' },
  retirement: { dot: 'bg-gray-400', badge: 'bg-gray-400/15 text-gray-300 border-gray-400/40', label: 'Retirement' },
  rivalry: { dot: 'bg-accent-purple', badge: 'bg-accent-purple/20 text-purple-400 border-accent-purple/45', label: 'Rivalry' },
};

const DEFAULT_STYLE = TIMELINE_TYPE_STYLES.milestone;

/**
 * Stable identity for a curated item (the API gives no id). Fight id and
 * opponent id are included because the backend emits constant labels like
 * "Setback and comeback" for every setback — two distinct events at the same
 * game-time stamp must not collapse into one.
 */
function itemKey(item) {
  return `${item.occurred_at}|${item.type}|${item.label}|${item.fight_id || ''}|${(item.opponent && item.opponent.id) || ''}`;
}

/**
 * Game-time label for an item: "Day N" measured from the career-span anchor,
 * or a short UTC date when there is no anchor. Never emits NaN.
 * @param {Object} item - { occurred_at }
 * @param {string|null} anchorIso - career_span.first ISO timestamp or null
 * @returns {string}
 */
export function gameDayLabel(item, anchorIso) {
  if (!item || !item.occurred_at) return '';
  const occurred = new Date(item.occurred_at);
  if (Number.isNaN(occurred.getTime())) return '';

  if (anchorIso) {
    const anchor = new Date(anchorIso);
    if (!Number.isNaN(anchor.getTime())) {
      const MS_PER_DAY = 86400000;
      const days = Math.floor((occurred.getTime() - anchor.getTime()) / MS_PER_DAY);
      return `Day ${Math.max(0, days)}`;
    }
  }

  return occurred.toLocaleDateString('en-US', { month: 'short', day: 'numeric', timeZone: 'UTC' });
}

/** Merge freshly polled page-1 items into the loaded list (dedupe by key). */
export function mergeFresh(current, fresh) {
  if (!current.length) return [...fresh];
  const seen = new Set(current.map(itemKey));
  const added = fresh.filter((i) => !seen.has(itemKey(i)));
  return added.length ? [...added, ...current] : current;
}

const CareerTimeline = ({ boxerId, refreshTick, summaryAnchor }) => {
  const [items, setItems] = useState([]);
  const [page, setPage] = useState(1);
  const [hasNext, setHasNext] = useState(false);
  const [isLoading, setIsLoading] = useState(true);
  const [isError, setIsError] = useState(false);
  const tickRef = useRef(refreshTick);

  const loadPage = useCallback(async (targetPage, { mode = 'replace' } = {}) => {
    try {
      const res = await fetchCareerTimeline(boxerId, { page: targetPage, limit: PAGE_SIZE });
      setItems((prev) => {
        if (mode === 'merge') return mergeFresh(prev, res.items || []);
        if (mode === 'append') {
          const seen = new Set(prev.map(itemKey));
          const added = (res.items || []).filter((i) => !seen.has(itemKey(i)));
          return [...prev, ...added];
        }
        return res.items || [];
      });
      // Only advance the pagination cursor for loads that actually fetch a new
      // page; a refresh merge of page 1 must not rewind the cursor (the user's
      // next "load more" would re-fetch page 2 instead of advancing to 3).
      setHasNext(Boolean(res.pagination && res.pagination.has_next));
      if (mode !== 'merge') setPage(targetPage);
      setIsError(false);
    } catch (err) {
      console.error('Failed to load career timeline:', err);
      setIsError(true);
    } finally {
      setIsLoading(false);
    }
  }, [boxerId]);

  // Initial + reload on boxer change.
  useEffect(() => {
    if (!boxerId) return;
    setIsLoading(true);
    loadPage(1);
  }, [boxerId, loadPage]);

  // Refresh: re-fetch page 1 and merge when the world clock moves on.
  useEffect(() => {
    if (refreshTick === undefined || refreshTick === tickRef.current) return;
    tickRef.current = refreshTick;
    loadPage(1, { mode: 'merge' });
  }, [refreshTick, loadPage]);

  const handleLoadMore = () => {
    if (!hasNext || isLoading) return;
    setIsLoading(true);
    loadPage(page + 1, { mode: 'append' });
  };

  const handleRetry = () => {
    setIsLoading(true);
    loadPage(1);
  };

  if (isError && !items.length) {
    return (
      <section aria-label="Career timeline" className="bg-navy-overlay border border-white/10 rounded-xl p-6 text-center mb-6">
        <p className="text-sm text-white/60 mb-3">Couldn't load the career timeline.</p>
        <button
          type="button"
          onClick={handleRetry}
          className="px-4 py-2 rounded-md text-sm font-semibold bg-primary hover:bg-primary-dark text-white focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-light focus-visible:outline-offset-2"
        >
          Retry
        </button>
      </section>
    );
  }

  if (isLoading && !items.length) {
    return (
      <section aria-label="Career timeline" className="bg-navy-overlay border border-white/10 rounded-xl p-6 mb-6 space-y-3">
        <div className="h-4 bg-white/5 rounded animate-pulse w-1/3" />
        <div className="h-10 bg-white/5 rounded animate-pulse" />
        <div className="h-10 bg-white/5 rounded animate-pulse" />
      </section>
    );
  }

  return (
    <section aria-label="Career timeline" className="mb-6">
      <h3 className="font-serif-display text-sm font-semibold uppercase tracking-[0.2em] text-victory-gold mb-4">
        The Career So Far
      </h3>

      {!items.length ? (
        <div className="bg-navy-overlay border border-white/10 rounded-xl p-6 text-center">
          <p className="text-sm text-white/60 italic font-serif-display">
            No notable events yet — the story is still being written.
          </p>
        </div>
      ) : (
        <div className="relative pl-7">
          {/* Spine */}
          <div aria-hidden="true" className="absolute left-2 top-2 bottom-2 w-0.5 rounded bg-gradient-to-b from-victory-gold via-accent-purple/40 to-transparent" />

          <ol className="space-y-3 list-none m-0 p-0">
            {items.map((item) => {
              const style = TIMELINE_TYPE_STYLES[item.type] || DEFAULT_STYLE;
              return (
                <li key={itemKey(item)} className="relative">
                  {/* Dot */}
                  <span
                    aria-hidden="true"
                    className={`absolute -left-[22px] top-3 w-3 h-3 rounded-full bg-navy-dark border-2 ${style.dot.replace('bg-', 'border-')}`}
                  />
                  <div className="bg-navy-overlay border border-white/10 rounded-lg px-4 py-3">
                    <div className="flex items-baseline gap-2 flex-wrap">
                      <span className="text-[0.6rem] font-bold uppercase tracking-widest text-white/40">
                        {gameDayLabel(item, summaryAnchor || null)}
                      </span>
                      <span className={`inline-flex items-center px-2 py-0.5 rounded-full text-[0.55rem] font-bold uppercase tracking-wider border ${style.badge}`}>
                        {style.label}
                      </span>
                    </div>
                    <p className="text-sm text-white/90 mt-1 m-0">
                      {item.label}
                      {item.fight_id && (
                        <>
                          {' '}
                          <Link
                            to={`/fight/${item.fight_id}`}
                            className="text-primary-light hover:text-primary font-semibold focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-light focus-visible:outline-offset-2"
                          >
                            View fight →
                          </Link>
                        </>
                      )}
                    </p>
                  </div>
                </li>
              );
            })}
          </ol>
        </div>
      )}

      {hasNext && (
        <div className="text-center mt-4">
          <button
            type="button"
            onClick={handleLoadMore}
            disabled={isLoading}
            className="px-5 py-2 rounded-full text-xs font-semibold text-victory-gold border border-victory-gold/35 bg-victory-gold/5 hover:bg-victory-gold/10 disabled:opacity-50 focus-visible:outline focus-visible:outline-2 focus-visible:outline-victory-gold focus-visible:outline-offset-2"
          >
            {isLoading ? 'Loading…' : 'Load more events'}
          </button>
        </div>
      )}
    </section>
  );
};

export default CareerTimeline;