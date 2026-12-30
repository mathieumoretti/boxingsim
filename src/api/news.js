/**
 * News API - Data access layer for the public news feed (MAT-202)
 * and the per-player news read state (MAT-203).
 */

import { apiGetJson, apiPostJson } from './client';

/**
 * Fetch a page of the world news feed, newest first.
 *
 * @param {Object} [params] - Query params
 * @param {number} [params.page=1] - 1-indexed page number
 * @param {number} [params.limit=25] - Page size (server caps at 100)
 * @returns {Promise<Object>} Payload: { items, pagination: { page, limit, has_next } }
 */
export async function fetchNews({ page = 1, limit = 25 } = {}) {
  const query = new URLSearchParams({ page: String(page), limit: String(limit) });
  const data = await apiGetJson(`/api/news?${query.toString()}`);
  return (data && data.data) || { items: [], pagination: { page, limit, has_next: false } };
}

/**
 * Fetch the newest news involving one boxer (MAT-203 player relevance).
 * v1 relevance = the boxer is actor or target of the underlying world event;
 * the server filter does the matching.
 *
 * @param {number} boxerId - Boxer whose relevant news to fetch
 * @param {Object} [params] - Query params
 * @param {number} [params.limit=3] - Page size (dashboard shows 3)
 * @returns {Promise<Object>} Payload: { items, pagination } — same shape as fetchNews
 */
export async function fetchNewsForBoxer(boxerId, { limit = 3 } = {}) {
  const query = new URLSearchParams({ boxer_id: String(boxerId), limit: String(limit) });
  const data = await apiGetJson(`/api/news?${query.toString()}`);
  return (data && data.data) || { items: [], pagination: { page: 1, limit, has_next: false } };
}

/**
 * Mark the current player's news as seen (MAT-203 unread indicator). The
 * server stamps game-time NOW(); no body parameters. Requires auth — the
 * client attaches the JWT and a 401 triggers the standard redirect.
 *
 * @returns {Promise<Object|null>} Parsed body ({ data: { last_seen_news } }) or null
 */
export async function markNewsRead() {
  return apiPostJson('/api/news/read', {});
}

/**
 * Fetch the dashboard's one-line world pulse (MAT-203): event counts over the
 * trailing 24 game hours, pre-formatted server-side.
 *
 * @returns {Promise<Object>} Payload: { pulse: string, window_hours: number }
 */
export async function fetchWorldPulse() {
  const data = await apiGetJson('/api/world/pulse');
  return (data && data.data) || { pulse: '', window_hours: 24 };
}