/**
 * NewsPage (MAT-202)
 *
 * The world's front page: "The Circuit Wire", a daily newspaper edition over
 * GET /news. The liveliest page in the app by design — editorial masthead, a
 * top-story spotlight for world-shaking news, and a chronologically tagged
 * wire below (the user asked for pazzaz here; other pages stay utilitarian).
 *
 * Polling mirrors FightCalendarPage's world-time cadence (5s): fresh page-1
 * fetches merge into the list by id (no re-render storms); a paused world
 * freezes the paper and says so.
 */

import React, { useState, useEffect, useCallback, useRef, useMemo } from 'react';
import { Link } from 'react-router-dom';
import { fetchNews } from '../api/news';
import { fetchUserBoxers } from '../api/users';
import { fetchWorldTime } from '../api/world';
import { getUser } from '../utils/auth';
import TopBar from './TopBar';
import LoadingSpinner from './ui/LoadingSpinner';
import { ErrorDisplay } from './ErrorDisplay';
import { SkipLink } from './SkipLink';

const POLL_INTERVAL_MS = 5000;
const PAGE_SIZE = 25;

const IMPORTANCE_WORLD = 3;

/** UTC game-date key (YYYY-MM-DD) for an ISO timestamp. */
function dayKey(iso) {
  const d = new Date(iso);
  return `${d.getUTCFullYear()}-${String(d.getUTCMonth() + 1).padStart(2, '0')}-${String(d.getUTCDate()).padStart(2, '0')}`;
}

/**
 * Long-form edition date, e.g. "Saturday, December 27, 2026" — game time.
 * Prefers the world clock (the paper is dated with today, even on quiet days);
 * falls back to the newest item's date; null when neither exists.
 */
export function editionLabel(gameTime, items) {
  const iso = gameTime || (items.length ? items[0].occurred_at : null);
  if (!iso) return null;
  const d = new Date(iso);
  return d.toLocaleDateString('en-US', {
    weekday: 'long',
    month: 'long',
    day: 'numeric',
    year: 'numeric',
    timeZone: 'UTC',
  });
}

/**
 * Merge polled page-1 items into the loaded list: prepend unseen ids (server
 * order is newest-first), keep everything already loaded below. Dedupes by id.
 */
export function mergeFresh(current, fresh) {
  if (!current.length) return [...fresh];
  const seen = new Set(current.map((i) => i.id));
  const added = fresh.filter((i) => !seen.has(i.id));
  return added.length ? [...added, ...current] : current;
}

/** Newest importance-3 item in the loaded window, or null. */
export function pickTopStory(items) {
  for (const item of items) {
    if (item.importance === IMPORTANCE_WORLD) return item;
  }
  return null;
}

const FIGHT_LINK_LABELS = {
  fight_result: 'View the fight',
};

function FightLink({ link, eventType }) {
  if (!link) return null;
  const label = FIGHT_LINK_LABELS[eventType] || 'View fight';
  return (
    <Link
      to={link}
      className="inline-flex items-center gap-1 text-xs font-semibold text-victory-gold hover:text-victory-light transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-yellow-400 focus-visible:outline-offset-2"
    >
      {label} <span aria-hidden="true">→</span>
    </Link>
  );
}

/** One wire entry. World items get a gold "WORLD" kicker; player items an accent edge. */
function NewsRow({ item, playerRelevant }) {
  const isWorld = item.importance === IMPORTANCE_WORLD;
  const when = new Date(item.occurred_at);
  const dateLabel = when.toLocaleDateString('en-US', { month: 'short', day: 'numeric', timeZone: 'UTC' });
  const timeLabel = when.toLocaleTimeString('en-US', { hour: 'numeric', minute: '2-digit', timeZone: 'UTC' });

  return (
    <li data-player-relevant={playerRelevant ? 'true' : undefined}>
      <article
        className={`relative rounded-lg border p-4 transition-all duration-200 hover:-translate-y-0.5 focus-within:outline-2 focus-within:outline-yellow-400 ${
          playerRelevant
            ? 'border-victory-gold/50 bg-navy-overlay shadow-glow-gold'
            : isWorld
              ? 'border-white/15 bg-navy-overlay'
              : 'border-white/8 bg-white/[0.03]'
        }`}
      >
        {isWorld && (
          <p className="text-[0.6rem] font-bold tracking-[0.2em] text-victory-gold mb-1" aria-label="World importance">
            WORLD
          </p>
        )}
        {playerRelevant && (
          <p className="text-[0.6rem] font-bold tracking-[0.2em] text-victory-gold/90 mb-1" aria-label="Involves your boxer">
            YOUR BOXER
          </p>
        )}
        <h3 className={`font-semibold leading-snug ${isWorld ? 'text-base md:text-lg text-text-bright' : 'text-sm md:text-base text-text-bright/90'}`}>
          {item.headline}
        </h3>
        {item.body && (
          <p className="mt-1 text-sm text-gray-400 leading-relaxed">{item.body}</p>
        )}
        <div className="mt-2 flex items-center justify-between gap-3">
          <span className="text-xs text-gray-500 tabular-nums">
            {dateLabel} · {timeLabel} UTC
          </span>
          <FightLink link={item.link} eventType={item.event_type} />
        </div>
      </article>
    </li>
  );
}

function TopStory({ item, playerRelevant }) {
  const when = new Date(item.occurred_at);
  const dateLabel = when.toLocaleDateString('en-US', { month: 'long', day: 'numeric', timeZone: 'UTC' });
  return (
    <section aria-label="Top story" className="mb-10">
      <article
        data-player-relevant={playerRelevant ? 'true' : undefined}
        className={`relative overflow-hidden rounded-xl border border-victory-gold/40 bg-gradient-to-br from-navy-medium via-navy-dark to-navy-medium p-6 md:p-8 shadow-glow-gold ${
          playerRelevant ? 'ring-2 ring-victory-gold/60' : ''
        }`}
      >
        <div className="flex items-center gap-3 mb-3">
          <span className="h-px flex-1 bg-gradient-to-r from-transparent via-victory-gold/60 to-transparent" aria-hidden="true" />
          <span className="text-[0.65rem] font-bold tracking-[0.3em] text-victory-gold">TOP STORY</span>
          <span className="h-px flex-1 bg-gradient-to-r from-transparent via-victory-gold/60 to-transparent" aria-hidden="true" />
        </div>
        <h2 className="font-serif-display text-xl md:text-3xl font-bold text-white leading-tight mb-2">
          {item.headline}
        </h2>
        {item.body && (
          <p className="text-sm md:text-base text-gray-300 leading-relaxed mb-4 max-w-prose">{item.body}</p>
        )}
        <div className="flex items-center justify-between gap-3">
          <span className="text-xs text-gray-500 tabular-nums">{dateLabel} · game time</span>
          <FightLink link={item.link} eventType={item.event_type} />
        </div>
      </article>
    </section>
  );
}

const NewsPage = ({ user, onLogout }) => {
  const [items, setItems] = useState([]);
  const [hasNext, setHasNext] = useState(false);
  const [page, setPage] = useState(1);
  const [isLoading, setIsLoading] = useState(true);
  const [isLoadingMore, setIsLoadingMore] = useState(false);
  const [error, setError] = useState('');
  const [clockRunning, setClockRunning] = useState(true);
  const [gameTime, setGameTime] = useState(null);
  const [playerBoxerIds, setPlayerBoxerIds] = useState(() => new Set());

  // Refs so the polling interval reads fresh values without re-subscribing.
  const clockRunningRef = useRef(true);
  const inFlightRef = useRef(false);
  const itemsRef = useRef([]);

  useEffect(() => {
    itemsRef.current = items;
  }, [items]);

  const currentUser = user || getUser();
  const userId = currentUser?.id;

  // Player boxer ids — fetched once; highlighting is data-driven (MAT-202 AC).
  useEffect(() => {
    if (!userId) return;
    let cancelled = false;
    fetchUserBoxers(userId)
      .then((boxers) => {
        if (!cancelled) setPlayerBoxerIds(new Set(boxers.map((b) => b.id)));
      })
      .catch(() => {
        // Highlighting is cosmetic — a failure here must not block the feed.
      });
    return () => { cancelled = true; };
  }, [userId]);

  const loadPage = useCallback(async (targetPage) => {
    if (inFlightRef.current) return; // skip tick while a request is pending
    inFlightRef.current = true;
    setError('');
    try {
      const payload = await fetchNews({ page: targetPage, limit: PAGE_SIZE });
      setHasNext(Boolean(payload.pagination?.has_next));
      setPage(targetPage);
      if (targetPage === 1) {
        // Poll merge: fresh items prepend; the loaded history below stays put.
        setItems((current) => mergeFresh(current, payload.items || []));
      } else {
        setItems((current) => {
          const seen = new Set(current.map((i) => i.id));
          return [...current, ...(payload.items || []).filter((i) => !seen.has(i.id))];
        });
      }
    } catch (err) {
      setError(err.message || 'Failed to load the news feed');
    } finally {
      inFlightRef.current = false;
      setIsLoading(false);
      setIsLoadingMore(false);
    }
  }, []);

  useEffect(() => {
    loadPage(1);
  }, [loadPage]);

  // World-clock tick: refresh clock state always; refetch page 1 only while running.
  useEffect(() => {
    const tick = async () => {
      try {
        const world = await fetchWorldTime();
        setClockRunning(Boolean(world.clock_running));
        clockRunningRef.current = Boolean(world.clock_running);
        if (world.current_game_time) setGameTime(world.current_game_time);
      } catch {
        // A failed clock read keeps the last known state; next tick retries.
      }
      if (clockRunningRef.current) {
        loadPage(1);
      }
    };

    tick();
    const interval = setInterval(tick, POLL_INTERVAL_MS);
    return () => clearInterval(interval);
  }, [loadPage]);

  const handleLoadMore = useCallback(() => {
    if (isLoadingMore || !hasNext) return;
    setIsLoadingMore(true);
    loadPage(page + 1);
  }, [isLoadingMore, hasNext, page, loadPage]);

  const topStory = useMemo(() => pickTopStory(items), [items]);
  const wireItems = useMemo(
    () => (topStory ? items.filter((i) => i.id !== topStory.id) : items),
    [items, topStory]
  );
  const edition = editionLabel(gameTime, items);

  return (
    <main className="min-h-screen bg-gradient-to-br from-navy-dark to-navy-medium">
      <SkipLink />
      <TopBar currentUser={currentUser} onLogout={onLogout} />
      <div className="pt-[calc(64px+24px)] px-4 md:px-8 pb-12 max-w-3xl mx-auto">
        {/* Masthead — the one expressive moment in the app */}
        <header className="text-center mb-10">
          <h1 className="font-serif-display text-3xl md:text-5xl font-bold tracking-tight text-white news-masthead-underline inline-block pb-2">
            The Circuit Wire
          </h1>
          <p className="mt-2 text-xs md:text-sm uppercase tracking-[0.25em] text-victory-gold/90">
            World dispatches from the boxing circuit
          </p>
          <p className="mt-1 text-sm text-gray-400 tabular-nums" aria-label="Edition date">
            {edition ? `Edition of ${edition}` : 'No edition yet'}
          </p>
        </header>

        {!clockRunning && (
          <div
            role="status"
            className="flex items-center gap-2 p-3 mb-6 rounded-lg bg-warning/15 text-warning border border-warning/30 text-sm font-medium"
          >
            <span className="w-2 h-2 rounded-full bg-warning" aria-hidden="true"></span>
            World paused — the paper is frozen until the clock resumes.
          </div>
        )}

        {isLoading && !items.length && <LoadingSpinner />}

        {!isLoading && error && (
          <ErrorDisplay error={error} onRetry={() => loadPage(1)} title="News unavailable" />
        )}

        {!isLoading && !error && items.length === 0 && (
          <div className="text-center py-16">
            <p className="font-serif-display text-xl text-text-bright mb-2">The circuit is quiet so far…</p>
            <p className="text-sm text-gray-400">Dispatches arrive as the world lives its life. Check back after the next tick.</p>
          </div>
        )}

        {!isLoading && !error && items.length > 0 && (
          <div className={isLoading ? 'opacity-60 transition-opacity duration-200' : ''}>
            {topStory && <TopStory item={topStory} playerRelevant={itemHasPlayer(topStory, playerBoxerIds)} />}

            {wireItems.length > 0 && (
              <section aria-label="Latest dispatches">
                <div className="flex items-center gap-3 mb-4" aria-hidden="true">
                  <span className="h-px flex-1 bg-white/15" />
                  <h2 className="text-xs font-bold tracking-[0.3em] text-gray-400">THE WIRE</h2>
                  <span className="h-px flex-1 bg-white/15" />
                </div>
                <ul className="flex flex-col gap-3 list-none p-0 m-0">
                  {wireItems.map((item) => (
                    <NewsRow key={item.id} item={item} playerRelevant={itemHasPlayer(item, playerBoxerIds)} />
                  ))}
                </ul>
              </section>
            )}

            {hasNext && (
              <div className="text-center mt-8">
                <button
                  type="button"
                  onClick={handleLoadMore}
                  disabled={isLoadingMore}
                  className="px-6 py-2.5 rounded-lg border border-victory-gold/40 text-victory-gold text-sm font-semibold hover:bg-victory-gold/10 transition-all duration-150 focus-visible:outline-2 focus-visible:outline-yellow-400 focus-visible:outline-offset-2 disabled:opacity-50 disabled:cursor-not-allowed"
                >
                  {isLoadingMore ? 'Loading…' : 'Load more dispatches'}
                </button>
              </div>
            )}
          </div>
        )}
      </div>
    </main>
  );
};

/** True when any of the item's boxers belongs to the player. */
function itemHasPlayer(item, playerBoxerIds) {
  return (item.boxer_ids || []).some((id) => playerBoxerIds.has(id));
}

export default NewsPage;