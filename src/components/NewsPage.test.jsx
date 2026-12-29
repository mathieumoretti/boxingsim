/**
 * NewsPage tests (MAT-202)
 */

import React from 'react';
import { screen, act } from '@testing-library/react';
import renderWithProviders from '../test/render';
import NewsPage from './NewsPage';

const newsResponse = (items, pagination = {}) => ({
  ok: true,
  status: 200,
  json: () => Promise.resolve({
    success: true,
    data: {
      items,
      pagination: { page: 1, limit: 25, has_next: false, ...pagination },
    },
  }),
});

const newsItem = (overrides) => ({
  id: 1,
  headline: 'Ida storms past Cal to claim top-10 spot',
  body: 'A routine workout turned statement.',
  event_type: 'rank_movement',
  importance: 2,
  occurred_at: '2026-12-27T12:00:00Z',
  boxer_ids: [10],
  link: null,
  ...overrides,
});

const worldTimeResponse = (overrides) => ({
  ok: true,
  status: 200,
  json: () => Promise.resolve({
    current_game_time: '2026-12-27T00:00:00Z',
    clock_running: true,
    ...overrides,
  }),
});

const boxersResponse = (boxers) => ({
  ok: true,
  status: 200,
  json: () => Promise.resolve(boxers),
});

// fetch mock answering /world/time, user-boxers, and /news endpoints.
function mockEndpoints({ items = [], clockRunning = true, boxers = [] } = {}) {
  global.fetch.mockImplementation((url) => {
    const u = String(url);
    if (u.includes('/world/time')) {
      return Promise.resolve(worldTimeResponse({ clock_running: clockRunning }));
    }
    if (u.includes('/users/') && u.includes('/boxers')) {
      return Promise.resolve(boxersResponse(boxers));
    }
    return Promise.resolve(newsResponse(items));
  });
}

describe('NewsPage', () => {
  beforeEach(() => {
    global.fetch.mockReset();
    localStorage.clear();
    jest.useRealTimers();
  });

  afterEach(() => {
    jest.useRealTimers();
  });

  it('renders the masthead and page heading', async () => {
    mockEndpoints();
    renderWithProviders(<NewsPage />);
    expect(await screen.findByRole('heading', { name: /the circuit wire/i })).toBeInTheDocument();
  });

  describe('daily edition line', () => {
    it('shows the current game date from the world clock in the masthead', async () => {
      // Item is older than the current game day — the paper is dated today.
      mockEndpoints({ items: [newsItem({ occurred_at: '2026-12-25T08:00:00Z' })] });
      renderWithProviders(<NewsPage />);
      expect(await screen.findByText(/edition of .*december 27/i)).toBeInTheDocument();
      expect(screen.queryByText(/december 25/i)).not.toBeInTheDocument();
    });

    it('still shows an edition for a quiet day with no dispatches', async () => {
      mockEndpoints({ items: [] });
      renderWithProviders(<NewsPage />);
      expect(await screen.findByText(/edition of .*december 27/i)).toBeInTheDocument();
    });

    it('falls back to the newest item date when the clock is unavailable', async () => {
      global.fetch.mockImplementation((url) => {
        const u = String(url);
        if (u.includes('/world/time')) return Promise.reject(new Error('clock down'));
        if (u.includes('/users/')) return Promise.resolve(boxersResponse([]));
        return Promise.resolve(newsResponse([newsItem({ occurred_at: '2026-12-24T09:00:00Z' })]));
      });
      renderWithProviders(<NewsPage />);
      expect(await screen.findByText(/edition of .*december 24/i)).toBeInTheDocument();
    });

    it('shows a no-edition line when neither clock nor items are available', async () => {
      global.fetch.mockImplementation((url) => {
        const u = String(url);
        if (u.includes('/world/time')) return Promise.reject(new Error('clock down'));
        if (u.includes('/users/')) return Promise.resolve(boxersResponse([]));
        return Promise.resolve(newsResponse([]));
      });
      renderWithProviders(<NewsPage />);
      expect(await screen.findByText(/no edition yet/i)).toBeInTheDocument();
    });
  });

  describe('top story spotlight', () => {
    it('promotes the newest importance-3 item to the spotlight', async () => {
      mockEndpoints({
        items: [
          newsItem({ id: 1, importance: 2, headline: 'Minor move', occurred_at: '2026-12-27T10:00:00Z' }),
          newsItem({ id: 2, importance: 3, headline: 'World-shaking upset', occurred_at: '2026-12-27T12:00:00Z' }),
        ],
      });
      renderWithProviders(<NewsPage />);
      const heading = await screen.findByRole('heading', { name: /world-shaking upset/i });
      expect(heading).toBeInTheDocument();
      // Spotlight is a heading level 2 under the masthead h1.
      expect(heading.closest('[aria-label], section, article')).not.toBeNull();
    });

    it('does not render a spotlight when no importance-3 item exists', async () => {
      mockEndpoints({ items: [newsItem({ importance: 1, headline: 'Minor move' })] });
      renderWithProviders(<NewsPage />);
      await screen.findByText(/minor move/i);
      expect(screen.queryByRole('heading', { level: 2 })).not.toBeInTheDocument();
    });

    it('promotes the newest of multiple importance-3 items and keeps the rest on the wire', async () => {
      // Server order is newest-first (published_at DESC) — fixture honors that.
      mockEndpoints({
        items: [
          newsItem({ id: 2, importance: 3, headline: 'Newest world story', occurred_at: '2026-12-27T12:00:00Z' }),
          newsItem({ id: 1, importance: 3, headline: 'Older world story', occurred_at: '2026-12-26T12:00:00Z' }),
        ],
      });
      renderWithProviders(<NewsPage />);
      // Newest world item is the spotlight (h2), not duplicated on the wire.
      expect(await screen.findByRole('heading', { level: 2, name: /newest world story/i })).toBeInTheDocument();
      // Older world item survives as a wire row (h3).
      const older = await screen.findByRole('heading', { level: 3, name: /older world story/i });
      expect(older).toBeInTheDocument();
    });
  });

  describe('importance styling without badges', () => {
    it('renders minor items with subdued treatment (no importance text badge)', async () => {
      // Distinct from the default fixture headline — polling refetches the same
      // page every 5s and DOM dumps truncate, so identical headlines could match
      // a previous test's render.
      mockEndpoints({ items: [newsItem({ importance: 1, headline: 'Quiet sparring session noted' })] });
      renderWithProviders(<NewsPage />);
      const item = await screen.findByText(/quiet sparring session noted/i);
      // No badge-like element carrying the raw importance number.
      expect(screen.queryByText(/^1$/)).not.toBeInTheDocument();
      expect(item).toBeInTheDocument();
    });

    it('marks world-importance wire rows distinctly from minor ones', async () => {
      // Newest-first: the top world item becomes the spotlight; this one stays
      // on the wire, where world rows carry a WORLD kicker and minor rows don't.
      mockEndpoints({
        items: [
          newsItem({ id: 3, importance: 3, headline: 'Bigger championship headline', occurred_at: '2026-12-27T14:00:00Z' }),
          newsItem({ id: 1, importance: 3, headline: 'Championship stakes confirmed', occurred_at: '2026-12-27T12:00:00Z' }),
          newsItem({ id: 2, importance: 1, headline: 'Gym opens downtown', occurred_at: '2026-12-27T10:00:00Z' }),
        ],
      });
      renderWithProviders(<NewsPage />);
      const world = await screen.findByText(/championship stakes confirmed/i);
      const minor = screen.getByText(/gym opens downtown/i);
      // Both render as wire rows (the top story is the h2 spotlight). World items
      // get a "WORLD" kicker inside their row; minor items don't.
      const worldRow = world.closest('article');
      const minorRow = minor.closest('article');
      expect(worldRow).toHaveTextContent(/world/i);
      expect(minorRow).not.toHaveTextContent(/\bworld\b/i);
    });
  });

  describe('player relevance', () => {
    it('highlights items involving the player boxers via boxer_ids', async () => {
      mockEndpoints({
        items: [
          newsItem({ id: 1, headline: 'Your fighter shines', boxer_ids: [42] }),
          newsItem({ id: 2, headline: 'Unrelated bout', boxer_ids: [77] }),
        ],
        boxers: [{ id: 42 }, { id: 99 }],
      });
      renderWithProviders(<NewsPage user={{ id: 7 }} />);
      const yours = await screen.findByText(/your fighter shines/i);
      const theirs = screen.getByText(/unrelated bout/i);
      expect(yours.closest('[data-player-relevant="true"]')).not.toBeNull();
      expect(theirs.closest('[data-player-relevant]')).toBeNull();
    });

    it('highlights when the player boxer is the target, not just actor', async () => {
      mockEndpoints({
        items: [newsItem({ headline: 'Rival picks a fight', boxer_ids: [7, 42] })],
        boxers: [{ id: 42 }],
      });
      renderWithProviders(<NewsPage user={{ id: 7 }} />);
      const item = await screen.findByText(/rival picks a fight/i);
      expect(item.closest('[data-player-relevant="true"]')).not.toBeNull();
    });

    it('renders no highlights when the user has no boxers', async () => {
      mockEndpoints({ items: [newsItem({ boxer_ids: [42] })], boxers: [] });
      renderWithProviders(<NewsPage user={{ id: 7 }} />);
      const item = await screen.findByText(/ida storms past/i);
      expect(item.closest('[data-player-relevant="true"]')).toBeNull();
    });
  });

  describe('links', () => {
    it('renders a deep link to the fight when the item carries one', async () => {
      mockEndpoints({ items: [newsItem({ link: '/fight/123' })] });
      renderWithProviders(<NewsPage />);
      const link = await screen.findByRole('link', { name: /fight 123|view fight/i });
      expect(link).toHaveAttribute('href', '/fight/123');
    });

    it('renders no link when the item has none', async () => {
      mockEndpoints({ items: [newsItem({ link: null })] });
      renderWithProviders(<NewsPage />);
      await screen.findByText(/ida storms past/i);
      expect(screen.queryByRole('link', { name: /view fight/i })).not.toBeInTheDocument();
    });
  });

  describe('empty and error states', () => {
    it('shows the friendly empty state for a fresh world', async () => {
      mockEndpoints({ items: [] });
      renderWithProviders(<NewsPage />);
      expect(await screen.findByText(/the circuit is quiet so far/i)).toBeInTheDocument();
    });

    it('shows an error display when the feed fails', async () => {
      global.fetch.mockImplementation((url) => {
        if (String(url).includes('/world/time')) return Promise.resolve(worldTimeResponse());
        if (String(url).includes('/users/')) return Promise.resolve(boxersResponse([]));
        return Promise.resolve({ ok: false, status: 500, json: () => Promise.resolve({ message: 'boom' }) });
      });
      renderWithProviders(<NewsPage />);
      expect(await screen.findByText(/news unavailable/i)).toBeInTheDocument();
    });
  });

  describe('load more', () => {
    it('appends the next page when Load more dispatches are clicked', async () => {
      // The mock answers by requested page param, like the real API — a
      // call-counting mock breaks because polling also fetches page 1.
      global.fetch.mockImplementation((url) => {
        const u = String(url);
        if (u.includes('/world/time')) return Promise.resolve(worldTimeResponse());
        if (u.includes('/users/')) return Promise.resolve(boxersResponse([]));
        const page = Number(new URL(u, 'http://x').searchParams.get('page') || 1);
        if (page === 1) {
          return Promise.resolve(newsResponse(
            [newsItem({ id: 2, headline: 'Page one story' })],
            { has_next: true }
          ));
        }
        return Promise.resolve(newsResponse([
          newsItem({ id: 2, headline: 'Page one story' }),
          newsItem({ id: 1, headline: 'Page two story', occurred_at: '2026-12-26T09:00:00Z' }),
        ]));
      });

      renderWithProviders(<NewsPage />);
      await screen.findByText(/page one story/i);
      const button = await screen.findByRole('button', { name: /load more dispatches/i });
      await act(async () => { button.click(); });

      expect(await screen.findByText(/page two story/i)).toBeInTheDocument();
      expect(screen.getAllByText(/page one story/i)).toHaveLength(1);
    });

    it('hides Load more when has_next is false', async () => {
      mockEndpoints({ items: [newsItem()], });
      renderWithProviders(<NewsPage />);
      await screen.findByText(/ida storms past/i);
      expect(screen.queryByRole('button', { name: /load more/i })).not.toBeInTheDocument();
    });
  });

  describe('polling', () => {
    it('stops polling when the world is paused', async () => {
      jest.useFakeTimers();
      mockEndpoints({ items: [], clockRunning: false });
      renderWithProviders(<NewsPage />);
      await act(async () => { await Promise.resolve(); });

      const before = global.fetch.mock.calls.filter(([url]) => String(url).includes('/news')).length;
      await act(async () => { jest.advanceTimersByTime(20000); });
      const after = global.fetch.mock.calls.filter(([url]) => String(url).includes('/news')).length;

      expect(after).toBe(before);
    });

    it('shows the paused state banner when the world is paused', async () => {
      mockEndpoints({ items: [], clockRunning: false });
      renderWithProviders(<NewsPage />);
      expect(await screen.findByText(/world paused/i)).toBeInTheDocument();
    });

    it('merges newly polled items without duplicating existing ones', async () => {
      jest.useFakeTimers();
      let first = true;
      global.fetch.mockImplementation((url) => {
        const u = String(url);
        if (u.includes('/world/time')) return Promise.resolve(worldTimeResponse());
        if (u.includes('/users/')) return Promise.resolve(boxersResponse([]));
        if (first) {
          first = false;
          return Promise.resolve(newsResponse([newsItem({ id: 1, headline: 'Original story' })]));
        }
        return Promise.resolve(newsResponse([
          newsItem({ id: 1, headline: 'Original story' }),
          newsItem({ id: 5, headline: 'Breaking news arrives', occurred_at: '2026-12-27T13:00:00Z' }),
        ]));
      });

      renderWithProviders(<NewsPage />);
      await screen.findByText(/original story/i);

      await act(async () => { jest.advanceTimersByTime(5000); });

      expect(screen.getByText(/breaking news arrives/i)).toBeInTheDocument();
      const originals = screen.getAllByText(/original story/i);
      expect(originals).toHaveLength(1);
    });
  });
});