/**
 * DashboardWorldSection tests (MAT-203)
 *
 * Render states: empty (fresh world), populated, and error-tolerant behavior.
 */

import React from 'react';
import { screen } from '@testing-library/react';
import renderWithProviders from '../test/render';
import DashboardWorldSection from './DashboardWorldSection';

const newsResponse = (items) => ({
  ok: true,
  status: 200,
  json: () => Promise.resolve({
    success: true,
    data: { items, pagination: { page: 1, limit: 3, has_next: false } },
  }),
});

const pulseResponse = (pulse) => ({
  ok: true,
  status: 200,
  json: () => Promise.resolve({ success: true, data: { pulse, window_hours: 24 } }),
});

const fightsResponse = (fights) => ({
  ok: true,
  status: 200,
  json: () => Promise.resolve({
    success: true,
    data: { from: '2030-01-01T00:00:00Z', to: '2030-01-15T00:00:00Z', fights },
  }),
});

const newsItem = (overrides) => ({
  id: 1,
  headline: 'Local hero knocks out rival',
  body: 'It lasted seven rounds.',
  event_type: 'fight_result',
  importance: 3,
  occurred_at: '2030-01-02T12:00:00Z',
  boxer_ids: [5],
  link: '/fight/9',
  ...overrides,
});

const scheduledFight = (overrides) => ({
  id: 9,
  boxer1_id: 5,
  boxer2_id: 6,
  boxer1_name: 'Player Boxer',
  boxer2_name: 'Rival',
  status: 'scheduled',
  scheduled_time: '2030-01-05T20:00:00Z',
  round: 10,
  player_involved: true,
  ...overrides,
});

// fetch mock answering /news?boxer_id, /world/fights and /world/pulse.
function mockEndpoints({ items = [], fights = [], pulse = '' } = {}) {
  global.fetch.mockImplementation((url) => {
    const u = String(url);
    if (u.includes('/news')) return Promise.resolve(newsResponse(items));
    if (u.includes('/world/fights')) return Promise.resolve(fightsResponse(fights));
    if (u.includes('/world/pulse')) return Promise.resolve(pulseResponse(pulse));
    return Promise.resolve({ ok: false, status: 404, json: () => Promise.resolve({}) });
  });
}

describe('DashboardWorldSection', () => {
  beforeEach(() => {
    global.fetch.mockReset();
    localStorage.clear();
  });

  it('renders the empty state when there is no news and no fights (fresh world)', async () => {
    mockEndpoints({ items: [], fights: [] });

    renderWithProviders(<DashboardWorldSection boxers={[{ id: 5 }]} />);

    expect(await screen.findByText(/the world is quiet/i)).toBeInTheDocument();
    // The empty state replaces both columns — no per-column placeholders leak.
    expect(screen.queryByText(/no news yet/i)).not.toBeInTheDocument();
  });

  it('renders player headlines and their upcoming fight when populated', async () => {
    mockEndpoints({
      items: [newsItem(), newsItem({ id: 2, headline: 'Second headline', link: null })],
      fights: [scheduledFight()],
      pulse: '12 fights completed · 1 retirement',
    });

    renderWithProviders(<DashboardWorldSection boxers={[{ id: 5 }]} />);

    expect(await screen.findByText('Local hero knocks out rival')).toBeInTheDocument();
    expect(screen.getByText('Second headline')).toBeInTheDocument();
    // Fight row shows both fighters and links to the fight page.
    expect(screen.getByText(/Player Boxer/)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: /fight #9/i })).toHaveAttribute('href', '/fight/9');
    // World pulse line rendered verbatim from the server.
    expect(screen.getByText('12 fights completed · 1 retirement')).toBeInTheDocument();
  });

  it('filters out fights that do not involve the player boxer', async () => {
    mockEndpoints({
      items: [],
      fights: [
        scheduledFight({ id: 1, boxer1_id: 77, boxer2_id: 78, boxer1_name: 'AI A', boxer2_name: 'AI B' }),
        scheduledFight({ id: 9, boxer1_id: 5, boxer2_id: 6 }),
      ],
    });

    renderWithProviders(<DashboardWorldSection boxers={[{ id: 5 }]} />);

    expect(await screen.findByRole('link', { name: /fight #9/i })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /fight #1/i })).not.toBeInTheDocument();
  });

  it('still renders headlines when the pulse endpoint fails (error tolerance)', async () => {
    global.fetch.mockImplementation((url) => {
      const u = String(url);
      if (u.includes('/news')) return Promise.resolve(newsResponse([newsItem()]));
      if (u.includes('/world/fights')) return Promise.resolve(fightsResponse([]));
      return Promise.reject(new Error('pulse down'));
    });

    renderWithProviders(<DashboardWorldSection boxers={[{ id: 5 }]} />);

    expect(await screen.findByText('Local hero knocks out rival')).toBeInTheDocument();
  });

  it('renders nothing news-specific when the player has no boxers', async () => {
    mockEndpoints({ items: [newsItem()], fights: [] });

    renderWithProviders(<DashboardWorldSection boxers={[]} />);

    // No boxer id → no relevance fetch; the section shows its empty state only.
    expect(await screen.findByText(/the world is quiet/i)).toBeInTheDocument();
    expect(screen.queryByText('Local hero knocks out rival')).not.toBeInTheDocument();
  });
});