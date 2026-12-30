/**
 * News API client tests (MAT-202, MAT-203)
 */

import { fetchNews, fetchNewsForBoxer, markNewsRead, fetchWorldPulse } from './news';

describe('fetchNews', () => {
  beforeEach(() => {
    global.fetch.mockReset();
    localStorage.clear();
  });

  it('requests page 1 with the default limit when called without arguments', async () => {
    global.fetch.mockResolvedValue({
      ok: true,
      status: 200,
      json: () => Promise.resolve({ success: true, data: { items: [], pagination: { page: 1, limit: 25, has_next: false } } }),
    });

    await fetchNews();

    expect(global.fetch).toHaveBeenCalledWith(
      '/api/news?page=1&limit=25',
      expect.objectContaining({ method: 'GET' })
    );
  });

  it('passes page and limit through as query params', async () => {
    global.fetch.mockResolvedValue({
      ok: true,
      status: 200,
      json: () => Promise.resolve({ success: true, data: { items: [], pagination: { page: 3, limit: 10, has_next: false } } }),
    });

    await fetchNews({ page: 3, limit: 10 });

    expect(global.fetch).toHaveBeenCalledWith(
      '/api/news?page=3&limit=10',
      expect.objectContaining({ method: 'GET' })
    );
  });

  it('returns the payload (items + pagination) to the caller', async () => {
    const items = [{ id: 1, headline: 'Hello world' }];
    global.fetch.mockResolvedValue({
      ok: true,
      status: 200,
      json: () => Promise.resolve({ success: true, data: { items, pagination: { page: 1, limit: 25, has_next: false } } }),
    });

    const result = await fetchNews();

    expect(result.items).toEqual(items);
    expect(result.pagination.page).toBe(1);
  });
});

describe('fetchNewsForBoxer (MAT-203)', () => {
  beforeEach(() => {
    global.fetch.mockReset();
    localStorage.clear();
  });

  it('requests the feed filtered by boxer_id with the given limit', async () => {
    global.fetch.mockResolvedValue({
      ok: true,
      status: 200,
      json: () => Promise.resolve({ success: true, data: { items: [], pagination: { page: 1, limit: 3, has_next: false } } }),
    });

    await fetchNewsForBoxer(42);

    expect(global.fetch).toHaveBeenCalledWith(
      '/api/news?boxer_id=42&limit=3',
      expect.objectContaining({ method: 'GET' })
    );
  });

  it('honors a custom limit', async () => {
    global.fetch.mockResolvedValue({
      ok: true,
      status: 200,
      json: () => Promise.resolve({ success: true, data: { items: [], pagination: { page: 1, limit: 10, has_next: false } } }),
    });

    await fetchNewsForBoxer(7, { limit: 10 });

    expect(global.fetch).toHaveBeenCalledWith(
      '/api/news?boxer_id=7&limit=10',
      expect.objectContaining({ method: 'GET' })
    );
  });

  it('returns an empty payload shape when the server envelope is missing', async () => {
    global.fetch.mockResolvedValue({
      ok: true,
      status: 200,
      json: () => Promise.resolve(null),
    });

    const result = await fetchNewsForBoxer(1);
    expect(result.items).toEqual([]);
  });
});

describe('markNewsRead (MAT-203)', () => {
  beforeEach(() => {
    global.fetch.mockReset();
    localStorage.clear();
  });

  it('POSTs to /api/news/read with an empty JSON body', async () => {
    global.fetch.mockResolvedValue({
      ok: true,
      status: 200,
      json: () => Promise.resolve({ success: true, data: { last_seen_news: '2030-01-01T08:00:00Z' } }),
    });

    await markNewsRead();

    expect(global.fetch).toHaveBeenCalledWith(
      '/api/news/read',
      expect.objectContaining({ method: 'POST', body: '{}' })
    );
  });
});

describe('fetchWorldPulse (MAT-203)', () => {
  beforeEach(() => {
    global.fetch.mockReset();
    localStorage.clear();
  });

  it('requests /api/world/pulse and returns the pulse payload', async () => {
    global.fetch.mockResolvedValue({
      ok: true,
      status: 200,
      json: () => Promise.resolve({ success: true, data: { pulse: '12 fights completed · 1 retirement', window_hours: 24 } }),
    });

    const result = await fetchWorldPulse();

    expect(global.fetch).toHaveBeenCalledWith(
      '/api/world/pulse',
      expect.objectContaining({ method: 'GET' })
    );
    expect(result.pulse).toBe('12 fights completed · 1 retirement');
    expect(result.window_hours).toBe(24);
  });
});