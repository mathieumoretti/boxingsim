/**
 * RecentActivity tests (MAT-148) — outcome derivation, esp. draws.
 */

import React from 'react';
import { screen } from '@testing-library/react';
import renderWithProviders from '../test/render';
import RecentActivity from './RecentActivity';

const completedFight = (overrides) => ({
  id: 1,
  boxer1_id: 360,
  boxer2_id: 368,
  opponent_name: 'Emanuel Beterbiev',
  status: 'completed',
  scheduled_time: '2050-04-02T18:00:00Z',
  end_time: '2050-04-02T19:00:00Z',
  winner_id: 360,
  round: 12,
  data: { method: 'decision' },
  ...overrides,
});

function mockActivityEndpoints({ fights = [], training = [] }) {
  global.fetch.mockImplementation((url) => {
    const u = String(url);
    if (u.includes('/fights-history')) {
      return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve(fights) });
    }
    if (u.includes('/training-history')) {
      return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve(training) });
    }
    return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve([]) });
  });
}

describe('RecentActivity', () => {
  beforeEach(() => {
    global.fetch.mockReset();
  });

  it('renders a win when the boxer is the winner', async () => {
    mockActivityEndpoints({ fights: [completedFight({ winner_id: 360 })] });
    renderWithProviders(<RecentActivity boxerId={360} />);

    expect(await screen.findByText(/Defeated "Emanuel Beterbiev"/i)).toBeInTheDocument();
  });

  it('renders a loss when the boxer is not the winner', async () => {
    mockActivityEndpoints({ fights: [completedFight({ winner_id: 368 })] });
    renderWithProviders(<RecentActivity boxerId={360} />);

    expect(await screen.findByText(/Lost to "Emanuel Beterbiev"/i)).toBeInTheDocument();
  });

  it('renders a draw as "Drew with" when completed with no winner (the draw case)', async () => {
    // A genuine draw: status completed, winner_id null (backend never sets one for draws).
    mockActivityEndpoints({ fights: [completedFight({ winner_id: null, status: 'completed' })] });
    renderWithProviders(<RecentActivity boxerId={360} />);

    expect(await screen.findByText(/Drew with "Emanuel Beterbiev"/i)).toBeInTheDocument();
  });

  it('renders a scheduled fight as upcoming, not as a result', async () => {
    mockActivityEndpoints({
      fights: [completedFight({ status: 'scheduled', winner_id: null, end_time: null })],
    });
    renderWithProviders(<RecentActivity boxerId={360} />);

    expect(await screen.findByText(/vs "Emanuel Beterbiev"/i)).toBeInTheDocument();
  });
});