/**
 * World API - Data access layer for world clock and game state (MAT-120)
 */

import { apiGetJson } from './client';

/**
 * Fetch current game world time.
 *
 * @returns {Promise<Object>} World time object with current_time timestamp
 */
export async function fetchWorldTime() {
  const data = await apiGetJson(`/api/world/time`);
  return data;
}

/**
 * Fetch the world fight calendar (MAT-196). With no arguments the server
 * anchors the default window at game-now (+14 days); pass explicit RFC3339
 * from/to to widen it.
 *
 * @param {Object} [params] - Query params
 * @param {string} [params.from] - RFC3339 window start (server-anchored if omitted)
 * @param {string} [params.to] - RFC3339 window end (server-anchored if omitted)
 * @returns {Promise<Object>} Calendar payload: { from, to, fights }
 */
export async function fetchWorldFights({ from, to } = {}) {
  const query = new URLSearchParams({ limit: '200' });
  if (from) query.set('from', from);
  if (to) query.set('to', to);
  const data = await apiGetJson(`/api/world/fights?${query.toString()}`);
  return data;
}

/**
 * Get the current game time as an ISO string.
 * Convenience wrapper that extracts just the timestamp.
 *
 * @returns {Promise<string|null>} ISO datetime string or null if unavailable
 */
export async function getCurrentGameTime() {
  try {
    const data = await fetchWorldTime();
    return data.current_time || null;
  } catch (error) {
    console.error('Failed to fetch game time:', error);
    return null;
  }
}
