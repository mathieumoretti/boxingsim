/**
 * BoxersList page tests — roster loading contract.
 *
 * Guards the two behaviours behind the "page is slow to load" report:
 * 1. The roster must render as soon as the roster response arrives — the
 *    per-boxer training-session requests (badge enrichment) must not block
 *    first paint.
 * 2. The periodic refresh must update the roster in the background — the
 *    grid must never be replaced by the loading spinner once data exists.
 */

import React from 'react';
import { screen, act } from '@testing-library/react';
import renderWithProviders, { mockBoxer } from '../test/render';
import BoxersList from './BoxersList';

const testUser = { id: 7, username: 'johndoe' };

const boxerA = { ...mockBoxer, id: 11, name: 'Rocky Balboa' };
const boxerB = { ...mockBoxer, id: 12, name: 'Apollo Creed' };

const jsonResponse = (body) => ({
  ok: true,
  status: 200,
  json: () => Promise.resolve(body),
});

/** Flush pending microtasks/promises inside act (needed under fake timers). */
async function flushMicroticks(times = 30) {
  await act(async () => {
    for (let i = 0; i < times; i++) await Promise.resolve();
  });
}

function mockEndpoints({ boxers = [boxerA, boxerB], trainingSessions = [], trainingPending = false, rosterPending = false } = {}) {
  global.fetch.mockImplementation((url) => {
    const u = String(url);
    if (u.includes('/world/time')) {
      return Promise.resolve(jsonResponse({ current_game_time: '2026-12-30T00:00:00Z', clock_running: true }));
    }
    if (u.includes('/fights/active')) return Promise.resolve(jsonResponse([]));
    if (u.includes('/news')) return Promise.resolve(jsonResponse({ items: [] }));
    if (u.includes('/training-sessions')) {
      if (trainingPending) return new Promise(() => {}); // never settles
      return Promise.resolve(jsonResponse(trainingSessions));
    }
    if (u.includes('/users/') && u.includes('/boxers')) {
      if (rosterPending) return new Promise(() => {}); // never settles
      return Promise.resolve(jsonResponse(boxers));
    }
    return Promise.resolve(jsonResponse([]));
  });
}

describe('BoxersList', () => {
  beforeEach(() => {
    global.fetch.mockReset();
    localStorage.clear();
    jest.useRealTimers();
  });

  afterEach(() => {
    jest.useRealTimers();
  });

  it('renders the roster without waiting for per-boxer training sessions', async () => {
    // Training-session requests hang forever; the roster must still render.
    mockEndpoints({ trainingPending: true });
    renderWithProviders(<BoxersList user={testUser} />);

    expect(await screen.findByText('Rocky Balboa')).toBeInTheDocument();
    expect(screen.getByText('Apollo Creed')).toBeInTheDocument();
  });

  it('attaches training badges in the background once sessions resolve', async () => {
    // Gate the training-session responses: the roster must appear first,
    // badges only after the sessions resolve.
    let resolveTraining;
    const trainingGate = new Promise((resolve) => { resolveTraining = resolve; });
    global.fetch.mockImplementation((url) => {
      const u = String(url);
      if (u.includes('/world/time')) {
        return Promise.resolve(jsonResponse({ current_game_time: '2026-12-30T00:00:00Z', clock_running: true }));
      }
      if (u.includes('/fights/active')) return Promise.resolve(jsonResponse([]));
      if (u.includes('/news')) return Promise.resolve(jsonResponse({ items: [] }));
      if (u.includes('/training-sessions')) {
        return trainingGate.then(() => jsonResponse([{ id: 99, status: 'pending', scheduled_completion_time: '2026-12-30T06:00:00Z' }]));
      }
      if (u.includes('/users/') && u.includes('/boxers')) return Promise.resolve(jsonResponse([boxerA, boxerB]));
      return Promise.resolve(jsonResponse([]));
    });

    renderWithProviders(<BoxersList user={testUser} />);

    // Roster is on screen while training responses are still gated.
    expect(await screen.findByText('Rocky Balboa')).toBeInTheDocument();

    // Once sessions resolve, the training badge attaches to the cards.
    await act(async () => { resolveTraining(); });
    const badges = await screen.findAllByRole('status');
    expect(badges.length).toBeGreaterThan(0);
    expect(badges[0].textContent).toMatch(/Training/i);
  });

  it('refreshes in the background without blanking the grid', async () => {
    jest.useFakeTimers();
    mockEndpoints();
    renderWithProviders(<BoxersList user={testUser} />);
    await flushMicroticks();

    expect(screen.getByText('Rocky Balboa')).toBeInTheDocument();

    // Next roster call hangs — simulates a slow refresh cycle mid-flight.
    global.fetch.mockImplementation((url) => {
      const u = String(url);
      if (u.includes('/users/') && u.includes('/boxers')) return new Promise(() => {});
      if (u.includes('/world/time')) {
        return Promise.resolve(jsonResponse({ current_game_time: '2026-12-30T00:00:00Z', clock_running: true }));
      }
      if (u.includes('/fights/active')) return Promise.resolve(jsonResponse([]));
      if (u.includes('/news')) return Promise.resolve(jsonResponse({ items: [] }));
      if (u.includes('/training-sessions')) return Promise.resolve(jsonResponse([]));
      return Promise.resolve(jsonResponse([]));
    });

    // Fire the 15s roster-refresh interval.
    await act(async () => {
      jest.advanceTimersByTime(15000);
      for (let i = 0; i < 10; i++) await Promise.resolve();
    });

    // The roster must stay on screen; no spinner may replace it.
    // (LoadingSpinner exposes role="status" with accessible name "Loading".)
    expect(screen.getByText('Rocky Balboa')).toBeInTheDocument();
    expect(screen.queryByRole('status', { name: /loading/i })).not.toBeInTheDocument();
  });
});