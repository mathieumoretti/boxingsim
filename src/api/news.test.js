/**
 * News API client tests (MAT-202)
 */

import { fetchNews } from './news';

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