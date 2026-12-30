/**
 * useUnreadNews hook tests (MAT-203)
 */

import { renderHook, act, waitFor } from '@testing-library/react';
import { useUnreadNews } from './useUnreadNews';

const LAST_SEEN_KEY = 'mat:lastSeenNews';

const newsPayload = (items) => ({
  ok: true,
  status: 200,
  json: () => Promise.resolve({ success: true, data: { items, pagination: { page: 1, limit: 1, has_next: false } } }),
});

describe('useUnreadNews', () => {
  beforeEach(() => {
    global.fetch.mockReset();
    localStorage.clear();
  });

  it('reports unread when a boxer-news item is newer than the last-seen marker', async () => {
    localStorage.setItem(LAST_SEEN_KEY, '2030-01-01T00:00:00Z');
    global.fetch.mockResolvedValue(newsPayload([
      { id: 1, headline: 'Fresh news', occurred_at: '2030-01-02T00:00:00Z' },
    ]));

    const { result } = renderHook(() => useUnreadNews(5));

    await waitFor(() => expect(result.current.hasUnread).toBe(true));
  });

  it('reports no unread when all items predate the last-seen marker', async () => {
    localStorage.setItem(LAST_SEEN_KEY, '2030-01-02T00:00:00Z');
    global.fetch.mockResolvedValue(newsPayload([
      { id: 1, headline: 'Old news', occurred_at: '2030-01-01T00:00:00Z' },
    ]));

    const { result } = renderHook(() => useUnreadNews(5));

    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(result.current.hasUnread).toBe(false);
  });

  it('treats a missing marker as "everything is unread" once news exists', async () => {
    global.fetch.mockResolvedValue(newsPayload([
      { id: 1, headline: 'First ever news', occurred_at: '2030-01-01T00:00:00Z' },
    ]));

    const { result } = renderHook(() => useUnreadNews(5));

    await waitFor(() => expect(result.current.hasUnread).toBe(true));
  });

  it('markRead clears the dot and persists the marker + POSTs to the server', async () => {
    localStorage.setItem(LAST_SEEN_KEY, '2030-01-01T00:00:00Z');
    global.fetch.mockResolvedValue(newsPayload([
      { id: 1, headline: 'Fresh news', occurred_at: '2030-01-02T00:00:00Z' },
    ]));

    const { result } = renderHook(() => useUnreadNews(5));
    await waitFor(() => expect(result.current.hasUnread).toBe(true));

    global.fetch.mockResolvedValue({
      ok: true,
      status: 200,
      json: () => Promise.resolve({ success: true, data: { last_seen_news: '2030-01-03T00:00:00Z' } }),
    });

    await act(async () => {
      await result.current.markRead();
    });

    expect(result.current.hasUnread).toBe(false);
    expect(localStorage.getItem(LAST_SEEN_KEY)).toBe('2030-01-03T00:00:00Z');
    const postCall = global.fetch.mock.calls.find(([, opts]) => opts?.method === 'POST');
    expect(postCall).toBeDefined();
    expect(postCall[0]).toContain('/api/news/read');
  });

  it('survives fetch failures with hasUnread false and no crash', async () => {
    global.fetch.mockRejectedValue(new Error('network down'));

    const { result } = renderHook(() => useUnreadNews(5));

    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(result.current.hasUnread).toBe(false);
  });

  it('does not fetch when disabled (no user logged in)', async () => {
    const { result } = renderHook(() => useUnreadNews(null, { enabled: false }));

    await act(async () => {
      await Promise.resolve();
    });
    expect(global.fetch).not.toHaveBeenCalled();
    expect(result.current.hasUnread).toBe(false);
  });
});