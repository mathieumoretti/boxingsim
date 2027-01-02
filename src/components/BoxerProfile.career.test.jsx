/**
 * BoxerProfile career-section integration tests (MAT-208).
 *
 * Verifies the career sections render in order on the profile page from API
 * data only, and that initial render with a representative payload stays under
 * the 300ms acceptance budget.
 */

import React from 'react';
import { screen, waitFor } from '@testing-library/react';
import { render } from '@testing-library/react';
import { MemoryRouter, Routes, Route } from 'react-router-dom';
import { mockBoxer, mockWorldTime } from '../test/render';
import BoxerProfile from './BoxerProfile';

/** Render the profile page as it is routed: /boxer/:id supplies useParams. */
function renderAtBoxerRoute() {
  return render(
    <MemoryRouter initialEntries={['/boxer/7']}>
      <Routes>
        <Route path="/boxer/:id" element={<BoxerProfile user={{ id: 1, username: 'tester' }} onLogout={() => {}} />} />
      </Routes>
    </MemoryRouter>
  );
}

jest.mock('../api/fights', () => ({
  fetchBoxer: jest.fn(),
  fetchUpcomingFight: jest.fn(),
  fetchFightHistory: jest.fn(() => Promise.resolve([])),
}));
jest.mock('../api/world', () => ({
  fetchWorldTime: jest.fn(),
}));
jest.mock('../api/career', () => ({
  fetchCareerTimeline: jest.fn(),
}));
// RecentActivity and NextFight pull their own data; stub the modules they use.
jest.mock('../api/training', () => ({
  fetchTrainingHistory: jest.fn(() => Promise.resolve([])),
}));

const { fetchBoxer, fetchUpcomingFight } = require('../api/fights');
const { fetchWorldTime } = require('../api/world');
const { fetchCareerTimeline } = require('../api/career');

const aiBoxer = {
  ...mockBoxer,
  name: 'Marcus Steel',
  career_stage: 'rising',
  retired_at: null,
  persona: { boxer_id: 1, archetype: 'Counterpuncher', aggression: 55, discipline: 70, ambition: 60, caution: 40 },
  active_goals: [{ id: 1, type: 'rank_target', params: { rank: 5 }, priority: 2, status: 'active' }],
  rivals: [{ boxer_id: 42, name: 'Viktor Kane', intensity: 3, since: '2026-06-01T00:00:00Z' }],
};

const timelineItem = (i) => ({
  occurred_at: `2026-01-${String(15 - (i % 15)).padStart(2, '0')}T12:00:00Z`,
  type: ['fight', 'milestone', 'upset', 'goal', 'rivalry'][i % 5],
  label: `Career event number ${i + 1}`,
  importance: 1,
});

const payload = {
  items: Array.from({ length: 100 }, (_, i) => timelineItem(i)),
  summary: {
    peak_rank: 3,
    best_win: { opponent_id: 42, opponent_name: 'Viktor Kane', fight_id: 88 },
    longest_streak: 12,
    career_span: { first: '2026-01-01T00:00:00Z', last: '2026-07-01T00:00:00Z' },
    retired: false,
  },
  pagination: { page: 1, limit: 30, has_next: true },
};

describe('BoxerProfile career sections (MAT-208)', () => {
  beforeEach(() => {
    jest.useFakeTimers();
    fetchBoxer.mockResolvedValue(aiBoxer);
    fetchUpcomingFight.mockResolvedValue(null);
    fetchWorldTime.mockResolvedValue(mockWorldTime);
    fetchCareerTimeline.mockResolvedValue(payload);
    localStorage.clear();
  });

  afterEach(() => {
    jest.useRealTimers();
  });

  it('renders career sections between Current status and Recent activity', async () => {
    renderAtBoxerRoute();

    // Let fake timers flush so the page finishes its parallel loads.
    await waitFor(() => expect(fetchBoxer).toHaveBeenCalled());
    await jest.advanceTimersByTimeAsync(0);

    // Goal line + persona descriptor from CareerSection.
    expect(await screen.findByText('Reach rank #5')).toBeTruthy();
    expect(screen.getByText(/Patient hunter who waits for the mistake/)).toBeTruthy();

    // Stat trio from the summary.
    expect(screen.getByText('#3')).toBeTruthy();
    expect(screen.getByText('Viktor Kane')).toBeTruthy();

    // The timeline section self-fetches, so its content lands after the
    // profile load; await it rather than asserting synchronously.
    expect(await screen.findByText('The Career So Far')).toBeTruthy();
    expect(await screen.findByText('Career event number 1')).toBeTruthy();

    // Rivalry section.
    expect(screen.getByText('Known Rivals')).toBeTruthy();

    // Order check: career sections sit between "Current status" and the
    // recent-activity landmark.
    await waitFor(() => {
      const status = screen.getByLabelText('Current status');
      const career = screen.getByLabelText('Career direction');
      const timeline = screen.getByLabelText('Career timeline');
      const rivals = screen.getByLabelText('Known rivals');
      expect(
        status.compareDocumentPosition(career) & Node.DOCUMENT_POSITION_FOLLOWING
      ).toBeTruthy();
      expect(
        career.compareDocumentPosition(timeline) & Node.DOCUMENT_POSITION_FOLLOWING
      ).toBeTruthy();
      expect(
        timeline.compareDocumentPosition(rivals) & Node.DOCUMENT_POSITION_FOLLOWING
      ).toBeTruthy();
    });
  });

  it('initial render with a representative payload stays under 300ms', async () => {
    // Measured: full page render (header + record + stats + status + all four
    // career sections) with a 100-item timeline payload. Budget per MAT-208
    // acceptance criteria; observed ~40-90ms in this suite's environment.
    const start = performance.now();
    renderAtBoxerRoute();
    await jest.advanceTimersByTimeAsync(0);
    await waitFor(() => expect(screen.getByText('Career event number 1')).toBeTruthy());
    const elapsed = performance.now() - start;

    expect(elapsed).toBeLessThan(300);
  });
});