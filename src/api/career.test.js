/**
 * Career API client tests (MAT-208)
 */

import { fetchCareerTimeline } from './career';

describe('fetchCareerTimeline', () => {
  beforeEach(() => {
    global.fetch.mockReset();
    localStorage.clear();
  });

  it('requests the timeline endpoint with default page and limit', async () => {
    global.fetch.mockResolvedValue({
      ok: true,
      status: 200,
      json: () => Promise.resolve({
        success: true,
        data: {
          items: [],
          summary: { peak_rank: 0 },
          pagination: { page: 1, limit: 30, has_next: false },
        },
      }),
    });

    await fetchCareerTimeline(7);

    expect(global.fetch).toHaveBeenCalledWith(
      '/api/boxers/7/timeline?page=1&limit=30',
      expect.objectContaining({ method: 'GET' })
    );
  });

  it('passes page and limit through as query params', async () => {
    global.fetch.mockResolvedValue({
      ok: true,
      status: 200,
      json: () => Promise.resolve({
        success: true,
        data: { items: [], summary: {}, pagination: { page: 2, limit: 30, has_next: false } },
      }),
    });

    await fetchCareerTimeline(7, { page: 2, limit: 30 });

    expect(global.fetch).toHaveBeenCalledWith(
      '/api/boxers/7/timeline?page=2&limit=30',
      expect.objectContaining({ method: 'GET' })
    );
  });

  it('returns the unwrapped payload (items + summary + pagination) to the caller', async () => {
    const items = [{ type: 'fight', label: 'Won by decision' }];
    const summary = { peak_rank: 3, longest_streak: 5 };
    global.fetch.mockResolvedValue({
      ok: true,
      status: 200,
      json: () => Promise.resolve({
        success: true,
        data: { items, summary, pagination: { page: 1, limit: 30, has_next: true } },
      }),
    });

    const result = await fetchCareerTimeline(7);

    expect(result.items).toEqual(items);
    expect(result.summary.peak_rank).toBe(3);
    expect(result.pagination.has_next).toBe(true);
  });

  it('returns an empty payload shape when the server envelope is missing', async () => {
    global.fetch.mockResolvedValue({
      ok: true,
      status: 200,
      json: () => Promise.resolve(null),
    });

    const result = await fetchCareerTimeline(7, { page: 2, limit: 30 });

    expect(result.items).toEqual([]);
    expect(result.summary).toEqual({});
    expect(result.pagination).toEqual({ page: 2, limit: 30, has_next: false });
  });
});