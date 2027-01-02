/**
 * CareerTimeline tests (MAT-208) — spine rendering, type badges, day labels,
 * load-more pagination, empty state.
 */

import React from 'react';
import { screen, fireEvent, waitFor } from '@testing-library/react';
import renderWithProviders from '../test/render';
import CareerTimeline, { gameDayLabel, TIMELINE_TYPE_STYLES } from './CareerTimeline';

jest.mock('../api/career', () => ({
  fetchCareerTimeline: jest.fn(),
}));

// eslint-disable-next-line import/namespace
const { fetchCareerTimeline } = require('../api/career');

const item = (overrides) => ({
  occurred_at: '2026-01-15T12:00:00Z',
  type: 'fight',
  label: 'Defeated opponent by decision',
  importance: 1,
  ...overrides,
});

const pageResponse = (items, hasNext = false, page = 1) => ({
  items,
  summary: {},
  pagination: { page, limit: 30, has_next: hasNext },
});

describe('gameDayLabel', () => {
  it('computes Day N from the career-span anchor', () => {
    expect(gameDayLabel(item({ occurred_at: '2026-01-15T12:00:00Z' }), '2026-01-01T00:00:00Z'))
      .toBe('Day 14');
  });

  it('computes Day 0 for an item on the anchor day', () => {
    expect(gameDayLabel(item({ occurred_at: '2026-01-01T23:00:00Z' }), '2026-01-01T00:00:00Z'))
      .toBe('Day 0');
  });

  it('falls back to a formatted UTC date when there is no anchor', () => {
    expect(gameDayLabel(item({ occurred_at: '2026-03-05T08:00:00Z' }), null)).toBe('Mar 5');
  });

  it('falls back gracefully for a missing timestamp (never "Day NaN")', () => {
    expect(gameDayLabel(item({ occurred_at: null }), '2026-01-01T00:00:00Z')).toBe('');
  });
});

describe('TIMELINE_TYPE_STYLES', () => {
  it('covers every curated item type from the API', () => {
    for (const type of ['fight', 'upset', 'milestone', 'goal', 'setback', 'retirement', 'rivalry']) {
      expect(TIMELINE_TYPE_STYLES[type]).toBeTruthy();
    }
  });
});

describe('CareerTimeline', () => {
  beforeEach(() => {
    fetchCareerTimeline.mockReset();
  });

  it('renders items with labels and type badges', async () => {
    fetchCareerTimeline.mockResolvedValue(pageResponse([
      item({ type: 'upset', label: 'Stunned the favored contender' }),
      item({ type: 'milestone', label: 'Entered the world top 10' }),
    ]));

    renderWithProviders(<CareerTimeline boxerId={7} />);

    await waitFor(() => expect(screen.getByText('Stunned the favored contender')).toBeTruthy());
    expect(screen.getByText('Entered the world top 10')).toBeTruthy();
    expect(screen.getAllByText(/Upset|Milestone/i).length).toBeGreaterThan(0);
  });

  it('renders a fight link when an item carries fight_id', async () => {
    fetchCareerTimeline.mockResolvedValue(pageResponse([
      item({ type: 'fight', label: 'Won by unanimous decision', fight_id: 92 }),
    ]));

    renderWithProviders(<CareerTimeline boxerId={7} />);

    await waitFor(() => expect(fetchCareerTimeline).toHaveBeenCalled());
    const link = await screen.findByRole('link', { name: /view fight/i });
    expect(link.getAttribute('href')).toBe('/fight/92');
  });

  it('exposes the section as a labelled landmark in every state (a11y)', async () => {
    fetchCareerTimeline.mockResolvedValue(pageResponse([item({ label: 'An event' })]));
    const { unmount } = renderWithProviders(<CareerTimeline boxerId={7} />);
    await waitFor(() => expect(screen.getByRole('region', { name: 'Career timeline' })).toBeTruthy());

    // Skeleton (loading) state keeps the landmark queryable too.
    unmount();
    fetchCareerTimeline.mockReturnValue(new Promise(() => {}));
    renderWithProviders(<CareerTimeline boxerId={7} />);
    expect(screen.getByRole('region', { name: 'Career timeline' })).toBeTruthy();
  });

  it('keeps the load-more button and fight link keyboard-reachable', async () => {
    fetchCareerTimeline
      .mockResolvedValueOnce(pageResponse([item({ label: 'First event', fight_id: 5 })], true, 1))
      .mockResolvedValueOnce(pageResponse([item({ label: 'Second event' })], false, 2));

    renderWithProviders(<CareerTimeline boxerId={7} />);

    const link = await screen.findByRole('link', { name: /view fight/i });
    expect(link.tabIndex).toBeGreaterThanOrEqual(0);
    expect(link.className).toContain('focus-visible:outline');

    const button = await screen.findByRole('button', { name: /load more/i });
    expect(button.tabIndex).toBeGreaterThanOrEqual(0);
    expect(button.className).toContain('focus-visible:outline');
  });

  it('shows the empty state when there are no items', async () => {
    fetchCareerTimeline.mockResolvedValue(pageResponse([]));

    renderWithProviders(<CareerTimeline boxerId={7} />);

    await waitFor(() =>
      expect(screen.getByText(/No notable events yet/i)).toBeTruthy()
    );
  });

  it('load-more fetches the next page and appends its items', async () => {
    fetchCareerTimeline
      .mockResolvedValueOnce(pageResponse([item({ label: 'First event', occurred_at: '2026-01-15T12:00:00Z' })], true, 1))
      .mockResolvedValueOnce(pageResponse([item({ label: 'Second event', occurred_at: '2026-01-10T09:00:00Z' })], false, 2));

    renderWithProviders(<CareerTimeline boxerId={7} />);

    const button = await screen.findByRole('button', { name: /load more/i });
    fireEvent.click(button);

    await waitFor(() => expect(fetchCareerTimeline).toHaveBeenLastCalledWith(7, { page: 2, limit: 30 }));
    await waitFor(() => expect(screen.getByText('Second event')).toBeTruthy());
    expect(screen.getByText('First event')).toBeTruthy();
  });

  it('keeps the pagination cursor after a refresh merge so load-more advances (review finding 2)', async () => {
    fetchCareerTimeline
      .mockResolvedValueOnce(pageResponse([item({ label: 'First event', occurred_at: '2026-01-15T12:00:00Z' })], true, 1))
      .mockResolvedValueOnce(pageResponse([item({ label: 'Second event', occurred_at: '2026-01-10T09:00:00Z' })], false, 2));

    const { rerender } = renderWithProviders(<CareerTimeline boxerId={7} />);

    const button = await screen.findByRole('button', { name: /load more/i });
    fireEvent.click(button);
    await waitFor(() => expect(screen.getByText('Second event')).toBeTruthy());

    // World clock ticks while pages 1-2 are loaded.
    fetchCareerTimeline.mockResolvedValue(pageResponse([item({ label: 'Fresh event', occurred_at: '2026-01-20T12:00:00Z' })], true, 1));
    rerender(<CareerTimeline boxerId={7} refreshTick="t1" />);
    await waitFor(() => expect(screen.getByText('Fresh event')).toBeTruthy());

    // Load more must request page 3, not re-fetch page 2.
    fireEvent.click(screen.getByRole('button', { name: /load more/i }));
    await waitFor(() => expect(fetchCareerTimeline).toHaveBeenLastCalledWith(7, { page: 3, limit: 30 }));
  });

  it('keeps twin items distinct when they differ only by fight id or opponent (review finding 1)', async () => {
    fetchCareerTimeline.mockResolvedValue(pageResponse([
      item({ type: 'setback', label: 'Setback and comeback', occurred_at: '2026-01-15T12:00:00Z', fight_id: 1 }),
      item({ type: 'setback', label: 'Setback and comeback', occurred_at: '2026-01-15T12:00:00Z', fight_id: 2 }),
    ]));

    const { rerender } = renderWithProviders(<CareerTimeline boxerId={7} />);
    await waitFor(() => expect(screen.getAllByText('Setback and comeback')).toHaveLength(2));

    // A refresh that returns the same twins must not collapse them to one.
    fetchCareerTimeline.mockResolvedValue(pageResponse([
      item({ type: 'setback', label: 'Setback and comeback', occurred_at: '2026-01-15T12:00:00Z', fight_id: 1 }),
      item({ type: 'setback', label: 'Setback and comeback', occurred_at: '2026-01-15T12:00:00Z', fight_id: 2 }),
    ]));
    rerender(<CareerTimeline boxerId={7} refreshTick="t1" />);

    await waitFor(() => expect(fetchCareerTimeline).toHaveBeenCalledTimes(2));
    expect(screen.getAllByText('Setback and comeback')).toHaveLength(2);
  });

  it('keeps twin items distinct when they differ only by opponent (review finding 1)', async () => {
    fetchCareerTimeline.mockResolvedValue(pageResponse([
      item({ type: 'setback', label: 'Setback and comeback', occurred_at: '2026-01-15T12:00:00Z', opponent: { id: 7, name: 'Viktor Kane' } }),
      item({ type: 'setback', label: 'Setback and comeback', occurred_at: '2026-01-15T12:00:00Z', opponent: { id: 9, name: 'Andre Boyd' } }),
    ]));

    const { rerender } = renderWithProviders(<CareerTimeline boxerId={7} />);
    await waitFor(() => expect(screen.getAllByText('Setback and comeback')).toHaveLength(2));

    fetchCareerTimeline.mockResolvedValue(pageResponse([
      item({ type: 'setback', label: 'Setback and comeback', occurred_at: '2026-01-15T12:00:00Z', opponent: { id: 7, name: 'Viktor Kane' } }),
      item({ type: 'setback', label: 'Setback and comeback', occurred_at: '2026-01-15T12:00:00Z', opponent: { id: 9, name: 'Andre Boyd' } }),
    ]));
    rerender(<CareerTimeline boxerId={7} refreshTick="t1" />);

    await waitFor(() => expect(fetchCareerTimeline).toHaveBeenCalledTimes(2));
    expect(screen.getAllByText('Setback and comeback')).toHaveLength(2);
  });

  it('refreshes page 1 on refreshTick change and merges without duplicating', async () => {
    fetchCareerTimeline.mockResolvedValue(pageResponse([item({ label: 'First event', occurred_at: '2026-01-15T12:00:00Z' })]));

    const { rerender } = renderWithProviders(<CareerTimeline boxerId={7} refreshTick="t0" />);
    await waitFor(() => expect(screen.getByText('First event')).toBeTruthy());

    fetchCareerTimeline.mockResolvedValue(pageResponse([
      item({ label: 'Fresh event', occurred_at: '2026-01-20T12:00:00Z' }),
      item({ label: 'First event', occurred_at: '2026-01-15T12:00:00Z' }),
    ]));

    rerender(<CareerTimeline boxerId={7} refreshTick="t1" />);

    await waitFor(() => expect(fetchCareerTimeline).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.getByText('Fresh event')).toBeTruthy());
    // Deduped merge: the pre-existing "First event" must not appear twice.
    expect(screen.getAllByText('First event')).toHaveLength(1);
  });

  it('shows a retry affordance when the fetch fails', async () => {
    fetchCareerTimeline.mockRejectedValue(new Error('network down'));

    renderWithProviders(<CareerTimeline boxerId={7} />);

    const button = await screen.findByRole('button', { name: /retry/i });
    expect(button).toBeTruthy();
  });
});