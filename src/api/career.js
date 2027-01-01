/**
 * Career API - Data access layer for the boxer career timeline (MAT-208)
 */

import { apiGetJson } from './client';

/**
 * Fetch one page of a boxer's curated career timeline, newest first.
 * Served by GET /boxers/{id}/timeline (MAT-188/206). Works for player and
 * AI boxers alike; an empty history yields empty items, never an error.
 *
 * @param {number} boxerId - The boxer's ID
 * @param {Object} [params] - Query params
 * @param {number} [params.page=1] - 1-indexed page number
 * @param {number} [params.limit=30] - Page size (server default 30, caps at 100)
 * @returns {Promise<Object>} Payload: { items, summary, pagination: { page, limit, has_next } }
 */
export async function fetchCareerTimeline(boxerId, { page = 1, limit = 30 } = {}) {
  const query = new URLSearchParams({ page: String(page), limit: String(limit) });
  const data = await apiGetJson(`/api/boxers/${boxerId}/timeline?${query.toString()}`);
  return (data && data.data) || { items: [], summary: {}, pagination: { page, limit, has_next: false } };
}