/**
 * CareerStatTrio tests (MAT-208) — peak rank, streak, best win cells.
 */

import React from 'react';
import { screen } from '@testing-library/react';
import renderWithProviders from '../test/render';
import CareerStatTrio from './CareerStatTrio';

const fullSummary = {
  peak_rank: 3,
  best_win: { opponent_id: 42, opponent_name: 'Viktor Kane', fight_id: 88 },
  longest_streak: 12,
  career_span: { first: '2026-01-01T00:00:00Z', last: '2027-01-01T00:00:00Z' },
  retired: false,
};

describe('CareerStatTrio', () => {
  it('exposes the block as a labelled landmark (a11y)', () => {
    renderWithProviders(<CareerStatTrio summary={fullSummary} />);
    expect(screen.getByRole('region', { name: 'Career highlights' })).toBeTruthy();
  });

  it('keeps the best-win link keyboard-reachable with a focus-visible ring', () => {
    renderWithProviders(<CareerStatTrio summary={fullSummary} />);
    const link = screen.getByRole('link', { name: /Viktor Kane/i });
    expect(link.tabIndex).toBeGreaterThanOrEqual(0);
    expect(link.className).toContain('focus-visible:outline');
  });

  it('renders populated peak rank, streak, and best win with a fight link', () => {
    renderWithProviders(<CareerStatTrio summary={fullSummary} />);

    expect(screen.getByText('#3')).toBeTruthy();
    expect(screen.getByText('12')).toBeTruthy();

    // The trophy emoji lives in the same link text node as the name.
    const link = screen.getByRole('link', { name: /Viktor Kane/i });
    expect(link.textContent).toContain('Viktor Kane');
    expect(link.getAttribute('href')).toBe('/fight/88');
  });

  it('shows an em dash for peak_rank 0 (never ranked)', () => {
    renderWithProviders(<CareerStatTrio summary={{ ...fullSummary, peak_rank: 0 }} />);
    expect(screen.getByText('—')).toBeTruthy();
    expect(screen.queryByText('#0')).toBeNull();
  });

  it('shows "No scalp yet" when best_win is null', () => {
    renderWithProviders(<CareerStatTrio summary={{ ...fullSummary, best_win: null }} />);
    expect(screen.getByText('No scalp yet')).toBeTruthy();
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('renders nothing when summary is null or undefined', () => {
    const { container, unmount } = renderWithProviders(<CareerStatTrio summary={null} />);
    expect(container.innerHTML).toBe('');
    unmount();
    const second = renderWithProviders(<CareerStatTrio />);
    expect(second.container.innerHTML).toBe('');
  });

  it('renders nothing for an all-zero summary (fresh boxer)', () => {
    const { container } = renderWithProviders(
      <CareerStatTrio summary={{ peak_rank: 0, best_win: null, longest_streak: 0 }} />
    );
    expect(container.innerHTML).toBe('');
  });
});