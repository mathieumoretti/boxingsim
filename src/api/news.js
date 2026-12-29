/**
 * News API - Data access layer for the public news feed (MAT-202)
 */

import { apiGetJson } from './client';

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