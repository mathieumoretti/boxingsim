/**
 * FightCalendarPage tests (MAT-196)
 */

import React from 'react';
import { screen, within, act } from '@testing-library/react';
import renderWithProviders from '../test/render';
import FightCalendarPage, { groupByGameDay } from './FightCalendarPage';

const mockCalendarResponse = (fights) => ({
  ok: true,
  status: 200,
  json: () => Promise.resolve({
    success: true,
    data: { from: '2026-12-27T00:00:00Z', to: '2027-01-10T00:00:00Z', fights },
  }),
});

const fight = (overrides) => ({
  id: 1,
  boxer1_id: 10,
  boxer2_id: 11,
  boxer1_name: 'Iron Ida',
  boxer2_name: 'Counter Cal',
  status: 'scheduled',
  scheduled_time: '2027-01-03T20:00:00Z',
  start_time: null,
  end_time: null,
  round: 12,
  player_involved: false,
  ...overrides,
});

const worldTimeResponse = (overrides) => ({
  ok: true,
  status: 200,
  json: () => Promise.resolve({
    current_game_time: '2026-12-27T00:00:00Z',
    formatted_time: 'Dec 27, 2026',
    clock_running: true,
    ...overrides,
  }),
});

/** fetch mock that answers /world/time and /world/fights distinctly. */
function mockEndpoints({ fights = [], clockRunning = true } = {}) {
  global.fetch.mockImplementation((url) => {
    if (String(url).includes('/world/time')) {
      return Promise.resolve(worldTimeResponse({ clock_running: clockRunning }));
    }
    return Promise.resolve(mockCalendarResponse(fights));
  });
}

const fightCalls = () =>
  global.fetch.mock.calls.filter(([url]) => String(url).includes('/world/fights'));

describe('FightCalendarPage', () => {
  beforeEach(() => {
    global.fetch.mockReset();
    localStorage.clear();
    jest.useRealTimers();
  });

  afterEach(() => {
    jest.useRealTimers();
  });

  it('renders the page heading', async () => {
    mockEndpoints();
    renderWithProviders(<FightCalendarPage />);
    expect(await screen.findByRole('heading', { name: /world fight calendar/i })).toBeInTheDocument();
  });

  describe('day grouping', () => {
    it('renders one section per game day in earliest-fight order', async () => {
      global.fetch.mockResolvedValue(mockCalendarResponse([
        fight({ id: 1, scheduled_time: '2027-01-05T20:00:00Z' }),
        fight({ id: 2, scheduled_time: '2027-01-03T20:00:00Z', boxer1_name: 'Early Bird', boxer2_name: 'Late Start' }),
      ]));

      renderWithProviders(<FightCalendarPage />);

      const jan3 = await screen.findByRole('heading', { level: 3, name: /january 3/i });
      const jan5 = screen.getByRole('heading', { level: 3, name: /january 5/i });
      // Jan 3 section comes before Jan 5 (server order is earliest-first; grouping preserves it).
      expect(jan3.compareDocumentPosition(jan5) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    });

    it('groups two fights on the same day into one section, server order preserved', async () => {
      global.fetch.mockResolvedValue(mockCalendarResponse([
        fight({ id: 1, scheduled_time: '2027-01-03T08:00:00Z', boxer1_name: 'First', boxer2_name: 'Fight' }),
        fight({ id: 2, scheduled_time: '2027-01-03T20:00:00Z', boxer1_name: 'Second', boxer2_name: 'Fight' }),
      ]));

      renderWithProviders(<FightCalendarPage />);

      const headings = await screen.findAllByRole('heading', { level: 3, name: /january 3/i });
      expect(headings).toHaveLength(1);
      const section = headings[0].closest('section');
      const links = within(section).getAllByRole('link');
      expect(links).toHaveLength(2);
      expect(links[0]).toHaveTextContent(/First vs Fight/);
      expect(links[1]).toHaveTextContent(/Second vs Fight/);
    });
  });

  describe('rows', () => {
    it('shows boxer names with "vs" and links to the fight details page', async () => {
      global.fetch.mockResolvedValue(mockCalendarResponse([
        fight({ id: 42 }),
      ]));

      renderWithProviders(<FightCalendarPage />);

      const link = await screen.findByRole('link', { name: /iron ida vs counter cal/i });
      expect(link).toHaveAttribute('href', '/fight/42');
    });

    it('does not render "undefined" when nickname fields are absent', async () => {
      global.fetch.mockResolvedValue(mockCalendarResponse([fight({ id: 7 })]));

      renderWithProviders(<FightCalendarPage />);

      await screen.findByRole('link', { name: /iron ida vs counter cal/i });
      expect(screen.queryByText(/undefined/i)).not.toBeInTheDocument();
    });

    it('renders the boxer nickname under the name when present', async () => {
      global.fetch.mockResolvedValue(mockCalendarResponse([
        fight({ id: 8, boxer1_name: 'Iron Ida', boxer1_nickname: 'The Anvil' }),
      ]));

      renderWithProviders(<FightCalendarPage />);

      const link = await screen.findByRole('link', { name: /iron ida vs counter cal/i });
      expect(within(link).getByText(/the anvil/i)).toBeInTheDocument();
    });

    it('shows a status badge on each row', async () => {
      global.fetch.mockResolvedValue(mockCalendarResponse([fight({ id: 9 })]));

      renderWithProviders(<FightCalendarPage />);

      expect(await screen.findByText(/scheduled/i)).toBeInTheDocument();
    });
  });

  describe('polling and paused state', () => {
    beforeEach(() => {
      jest.useFakeTimers();
    });

    it('refetches fights on each world-clock tick while running', async () => {
      mockEndpoints({ fights: [fight({ id: 1 })] });
      renderWithProviders(<FightCalendarPage />);

      // Let the initial load settle.
      await screen.findByRole('link', { name: /iron ida vs counter cal/i });
      const initialCalls = fightCalls().length;
      expect(initialCalls).toBeGreaterThanOrEqual(1);

      // Two ticks → two more fight fetches (world-time also polls, which is fine).
      await act(async () => { jest.advanceTimersByTime(5000); });
      await act(async () => { jest.advanceTimersByTime(5000); });

      expect(fightCalls().length).toBeGreaterThanOrEqual(initialCalls + 2);
    });

    it('shows a paused banner and stops refetching when the clock is paused; resumes on restart', async () => {
      let running = false;
      mockEndpoints({ fights: [fight({ id: 1 })], clockRunning: false });
      // world-time answers follow the mutable `running` flag.
      global.fetch.mockImplementation((url) => {
        if (String(url).includes('/world/time')) {
          return Promise.resolve(worldTimeResponse({ clock_running: running }));
        }
        return Promise.resolve(mockCalendarResponse([fight({ id: 1 })]));
      });

      renderWithProviders(<FightCalendarPage />);
      await screen.findByRole('link', { name: /iron ida vs counter cal/i });
      expect(await screen.findByRole('status')).toHaveTextContent(/world paused/i);

      const callsWhilePaused = fightCalls().length;
      await act(async () => { jest.advanceTimersByTime(10000); });
      expect(fightCalls().length).toBe(callsWhilePaused);

      // Clock resumes → next tick refetches.
      running = true;
      await act(async () => { jest.advanceTimersByTime(5000); });
      expect(fightCalls().length).toBeGreaterThan(callsWhilePaused);
    });
  });

  describe('window control', () => {
    beforeEach(() => {
      jest.useFakeTimers();
    });

    it('renders window pills with aria-pressed and defaults to 14 days', async () => {
      mockEndpoints({ fights: [] });
      renderWithProviders(<FightCalendarPage />);

      const pill14 = await screen.findByRole('button', { name: /14 days/i });
      expect(pill14).toHaveAttribute('aria-pressed', 'true');
      expect(screen.getByRole('button', { name: /30 days/i })).toHaveAttribute('aria-pressed', 'false');
      expect(screen.getByRole('button', { name: /60 days/i })).toHaveAttribute('aria-pressed', 'false');
    });

    it('widening to 30 days requests a window ~30 game days wide', async () => {
      mockEndpoints({ fights: [] });
      renderWithProviders(<FightCalendarPage />);

      const pill30 = await screen.findByRole('button', { name: /30 days/i });
      // Let the mount tick land first so gameNowRef is populated.
      await act(async () => { jest.advanceTimersByTime(5000); });
      await act(async () => { pill30.click(); });
      await act(async () => { jest.advanceTimersByTime(0); });

      const lastCall = fightCalls().at(-1)[0];
      const url = new URL(lastCall, 'http://localhost');
      const from = new Date(url.searchParams.get('from'));
      const to = new Date(url.searchParams.get('to'));
      expect((to - from) / (24 * 3600 * 1000)).toBeCloseTo(30, 0);
      expect(pill30).toHaveAttribute('aria-pressed', 'true');
    });
  });

  describe('empty, truncation, and player states', () => {
    it('empty window: shows the window length and a widen button that refetches wider', async () => {
      jest.useFakeTimers();
      mockEndpoints({ fights: [] });
      renderWithProviders(<FightCalendarPage />);

      expect(await screen.findByText(/no fights scheduled in the next 14 days/i)).toBeInTheDocument();
      await act(async () => { jest.advanceTimersByTime(5000); }); // let the mount tick populate gameNow

      const widen = screen.getByRole('button', { name: /widen to 30 days/i });
      const callsBefore = fightCalls().length;
      await act(async () => { widen.click(); });
      await act(async () => { jest.advanceTimersByTime(0); });

      expect(fightCalls().length).toBeGreaterThan(callsBefore);
      const lastCall = fightCalls().at(-1)[0];
      const url = new URL(lastCall, 'http://localhost');
      expect(url.searchParams.get('to')).toBeTruthy();
    });

    it('exactly 200 fights: shows the truncation notice', async () => {
      const twoHundred = Array.from({ length: 200 }, (_, i) =>
        fight({ id: i + 1, scheduled_time: `2027-01-${String((i % 28) + 1).padStart(2, '0')}T12:00:00Z` })
      );
      mockEndpoints({ fights: twoHundred });
      renderWithProviders(<FightCalendarPage />);

      expect(await screen.findByText(/showing first 200 fights/i)).toBeInTheDocument();
    });

    it('player-involved fight gets a "Your fight" badge; AI fights do not', async () => {
      mockEndpoints({ fights: [
        fight({ id: 1, player_involved: true }),
        fight({ id: 2, boxer1_name: 'AI One', boxer2_name: 'AI Two', player_involved: false }),
      ] });
      renderWithProviders(<FightCalendarPage />);

      const yourFights = await screen.findAllByText(/^Your fight$/i);
      expect(yourFights).toHaveLength(1);
    });

    it('renders the TopBar for navigation with user/onLogout props', async () => {
      mockEndpoints({ fights: [] });
      renderWithProviders(<FightCalendarPage user={{ username: 'admin' }} onLogout={jest.fn()} />);

      // TopBar renders a logout control on every other page; absence means no nav.
      expect(await screen.findByRole('button', { name: /logout/i })).toBeInTheDocument();
    });

    it('day headers are sticky so the current day stays legible while scrolling', async () => {
      mockEndpoints({ fights: [fight({ id: 1 })] });
      const { container } = renderWithProviders(<FightCalendarPage />);

      await screen.findByRole('link', { name: /iron ida vs counter cal/i });
      const heading = container.querySelector('h3');
      expect(heading.className).toMatch(/sticky/);
    });

    it('day sections are ordered lists and every row is a named link', async () => {
      mockEndpoints({ fights: [fight({ id: 5 }), fight({ id: 6, scheduled_time: '2027-02-01T12:00:00Z' })] });
      renderWithProviders(<FightCalendarPage />);

      const links = await screen.findAllByRole('link', { name: /vs/i });
      expect(links).toHaveLength(2);
      // Each fight row lives in an <ol> inside its day <section> (not just any list).
      links.forEach((link) => {
        expect(link.textContent).toMatch(/vs/);
        expect(link.closest('ol')).toBeTruthy();
        expect(link.closest('section')).toBeTruthy();
      });
    });

    it('rows carry no fixed min-width that could force horizontal scroll', async () => {
      mockEndpoints({ fights: [fight({ id: 1 })] });
      const { container } = renderWithProviders(<FightCalendarPage />);

      await screen.findByRole('link', { name: /iron ida vs counter cal/i });
      const minWidths = Array.from(container.querySelectorAll('[class*="min-w-"]'))
        .map((el) => el.className)
        .filter((cls) => /min-w-\[/.test(cls)); // arbitrary values only; min-w-0 is safe
      expect(minWidths).toEqual([]);
    });
  });

  describe('groupByGameDay helper', () => {
    it('groups fights by calendar day preserving order', () => {
      const groups = groupByGameDay([
        fight({ id: 1, scheduled_time: '2027-01-05T20:00:00Z' }),
        fight({ id: 2, scheduled_time: '2027-01-03T20:00:00Z' }),
        fight({ id: 3, scheduled_time: '2027-01-03T08:00:00Z' }),
      ]);
      expect(groups).toHaveLength(2);
      // Within the day, defensive sort puts the earlier fight (08:00, id 3) first.
      expect(groups[0].fights.map((f) => f.id)).toEqual([3, 2]);
      expect(groups[1].fights.map((f) => f.id)).toEqual([1]);
    });

    it('returns an empty array for no fights', () => {
      expect(groupByGameDay([])).toEqual([]);
    });
  });
});