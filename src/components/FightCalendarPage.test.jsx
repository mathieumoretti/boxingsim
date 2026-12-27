/**
 * FightCalendarPage tests (MAT-196)
 */

import React from 'react';
import { screen, within } from '@testing-library/react';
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

describe('FightCalendarPage', () => {
  beforeEach(() => {
    global.fetch.mockReset();
    localStorage.clear();
  });

  it('renders the page heading', async () => {
    global.fetch.mockResolvedValue(mockCalendarResponse([]));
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

      const jan3 = await screen.findByRole('heading', { name: /january 3/i });
      const jan5 = screen.getByRole('heading', { name: /january 5/i });
      // Jan 3 section comes before Jan 5 (server order is earliest-first; grouping preserves it).
      expect(jan3.compareDocumentPosition(jan5) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    });

    it('groups two fights on the same day into one section, server order preserved', async () => {
      global.fetch.mockResolvedValue(mockCalendarResponse([
        fight({ id: 1, scheduled_time: '2027-01-03T08:00:00Z', boxer1_name: 'First', boxer2_name: 'Fight' }),
        fight({ id: 2, scheduled_time: '2027-01-03T20:00:00Z', boxer1_name: 'Second', boxer2_name: 'Fight' }),
      ]));

      renderWithProviders(<FightCalendarPage />);

      const headings = await screen.findAllByRole('heading', { name: /january 3/i });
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

    it('shows a status badge on each row', async () => {
      global.fetch.mockResolvedValue(mockCalendarResponse([fight({ id: 9 })]));

      renderWithProviders(<FightCalendarPage />);

      expect(await screen.findByText(/scheduled/i)).toBeInTheDocument();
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