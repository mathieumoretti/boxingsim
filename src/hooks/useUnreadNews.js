/**
 * useUnreadNews — per-player news unread indicator (MAT-203).
 *
 * v1 design (documented in the MAT-203 plan): the dot is driven by a local
 * "last seen" marker in localStorage compared against the newest item from
 * GET /news?boxer_id=…; markRead() both persists the marker locally and POSTs
 * /news/read so the server row stays authoritative for future multi-device use.
 * A single global marker (not per-boxer) keeps v1 lightweight — "anything new
 * since you last looked" is the product intent.
 */

import { useCallback, useEffect, useState } from 'react';
import { fetchNewsForBoxer, markNewsRead as postNewsRead } from '../api/news';
import { fetchUserBoxers } from '../api/users';

export const LAST_SEEN_STORAGE_KEY = 'mat:lastSeenNews';

/** Read the local last-seen marker (ISO string or null). */
export function readLastSeen() {
  try {
    return localStorage.getItem(LAST_SEEN_STORAGE_KEY);
  } catch {
    return null;
  }
}

/** Persist the local last-seen marker. */
export function writeLastSeen(iso) {
  try {
    localStorage.setItem(LAST_SEEN_STORAGE_KEY, iso);
  } catch {
    // Storage full/blocked — the dot simply won't clear this session.
  }
}

/**
 * Track whether the player has news they haven't seen.
 *
 * Pass either a boxerId directly, or a userId (with the user's boxers fetched
 * internally — used by nav indicators that only know the logged-in user).
 *
 * @param {number|null} boxerIdOrUserId - Boxer id for relevance filtering.
 * @param {Object} [options]
 * @param {boolean} [options.enabled=true] - Set false when there is no authenticated user.
 * @param {number} [options.userId] - When set (and no boxerId), resolve the user's first boxer.
 * @returns {{ hasUnread: boolean, isLoading: boolean, markRead: () => Promise<void>, refresh: () => Promise<void> }}
 */
export function useUnreadNews(boxerIdOrUserId, { enabled = true, userId = null } = {}) {
  const [hasUnread, setHasUnread] = useState(false);
  const [isLoading, setIsLoading] = useState(Boolean(enabled && (boxerIdOrUserId || userId)));
  const [resolvedBoxerId, setResolvedBoxerId] = useState(boxerIdOrUserId || null);

  // Resolve the user's first boxer when only a userId is known.
  useEffect(() => {
    if (boxerIdOrUserId || !enabled || !userId) {
      setResolvedBoxerId(boxerIdOrUserId || null);
      return undefined;
    }
    let cancelled = false;
    fetchUserBoxers(userId)
      .then((boxers) => {
        if (!cancelled) setResolvedBoxerId(boxers.length ? boxers[0].id : null);
      })
      .catch(() => {
        if (!cancelled) setResolvedBoxerId(null);
      });
    return () => { cancelled = true; };
  }, [boxerIdOrUserId, enabled, userId]);

  const boxerId = boxerIdOrUserId || resolvedBoxerId;

  const refresh = useCallback(async () => {
    if (!boxerId) return;
    try {
      const payload = await fetchNewsForBoxer(boxerId, { limit: 1 });
      const items = payload.items || [];
      const lastSeen = readLastSeen();
      // No marker yet → the first news ever published counts as unread;
      // otherwise compare against the newest item's occurrence time.
      const newest = items.length ? Date.parse(items[0].occurred_at) : NaN;
      const threshold = lastSeen ? Date.parse(lastSeen) : -Infinity;
      setHasUnread(Number.isFinite(newest) && newest > threshold);
    } catch {
      // A failed check must not raise a false dot or break the app.
      setHasUnread(false);
    } finally {
      setIsLoading(false);
    }
  }, [boxerId]);

  useEffect(() => {
    if (!enabled || !boxerId) {
      setIsLoading(false);
      return undefined;
    }
    refresh();
    return undefined;
  }, [enabled, boxerId, refresh]);

  const markRead = useCallback(async () => {
    // Optimistic local clear first so the dot disappears immediately.
    writeLastSeen(new Date().toISOString());
    setHasUnread(false);
    try {
      const result = await postNewsRead();
      const serverSeen = result?.data?.last_seen_news;
      if (serverSeen) writeLastSeen(serverSeen); // align with the server's game-time stamp
    } catch {
      // Server row is best-effort in v1; the local marker already cleared the dot.
    }
  }, []);

  return { hasUnread, isLoading, markRead, refresh };
}

export default useUnreadNews;