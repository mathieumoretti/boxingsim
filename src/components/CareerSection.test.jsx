/**
 * CareerSection tests (MAT-208) — goal line, retirement treatment, persona line.
 */

import React from 'react';
import { screen } from '@testing-library/react';
import renderWithProviders, { mockBoxer } from '../test/render';
import CareerSection, { goalSentence } from './CareerSection';

const mockSummary = {
  peak_rank: 3,
  best_win: null,
  longest_streak: 12,
  career_span: { first: '2026-01-01T00:00:00Z', last: '2027-01-01T00:00:00Z' },
  retired: false,
};

const aiBoxer = {
  ...mockBoxer,
  career_stage: 'rising',
  retired_at: null,
  persona: {
    boxer_id: 1,
    archetype: 'Counterpuncher',
    aggression: 55,
    discipline: 70,
    ambition: 60,
    caution: 40,
    potential: 85,
  },
  active_goals: [
    { id: 1, type: 'rank_target', params: { rank: 5 }, priority: 2, status: 'active' },
    { id: 2, type: 'win_streak_target', params: { streak: 3 }, priority: 1, status: 'active' },
  ],
};

describe('goalSentence', () => {
  it('renders each goal type as a readable sentence', () => {
    expect(goalSentence({ type: 'rank_target', params: { rank: 5 } })).toBe('Reach rank #5');
    expect(goalSentence({ type: 'record_target', params: { wins: 20 } })).toBe('Reach 20 wins');
    expect(goalSentence({ type: 'record_target', params: { knocks: 10 } })).toBe('Land 10 knockouts');
    expect(goalSentence({ type: 'skill_target', params: { stat: 'strength', value: 80 } })).toBe('Raise strength to 80');
    expect(goalSentence({ type: 'win_streak_target', params: { streak: 4 } })).toBe('Win 4 in a row');
    expect(goalSentence({ type: 'rival_challenge', params: {} })).toBe('Defeat your rival');
  });

  it('degrades gracefully for missing or empty params', () => {
    expect(goalSentence({ type: 'rank_target', params: {} })).toBe('Active goal');
    expect(goalSentence({ type: 'skill_target' })).toBe('Active goal');
    expect(goalSentence({ type: 'unknown_type', params: { x: 1 } })).toBe('Active goal');
    expect(goalSentence(null)).toBeNull();
  });
});

describe('CareerSection', () => {
  it('exposes the section as a labelled landmark (a11y)', () => {
    renderWithProviders(<CareerSection boxer={aiBoxer} />);
    const region = screen.getByRole('region', { name: 'Career direction' });
    expect(region.getAttribute('aria-label')).toBe('Career direction');
  });

  it('exposes the section as a labelled landmark (a11y)', () => {
    renderWithProviders(<CareerSection boxer={aiBoxer} />);
    expect(screen.getByRole('region', { name: 'Career direction' })).toBeTruthy();
  });

  it('renders the highest-priority goal for an AI boxer', () => {
    renderWithProviders(<CareerSection boxer={aiBoxer} />);
    expect(screen.getByText('Reach rank #5')).toBeTruthy();
    // Lower-priority streak goal must not render.
    expect(screen.queryByText('Win 3 in a row')).toBeNull();
  });

  it('renders the retirement treatment and no goal line when retired', () => {
    const retired = { ...aiBoxer, retired_at: '2027-01-01T00:00:00Z' };
    renderWithProviders(<CareerSection boxer={retired} />);
    expect(screen.getByText('Retired')).toBeTruthy();
    expect(screen.queryByText('Reach rank #5')).toBeNull();
  });

  it('renders the persona style descriptor line for AI boxers', () => {
    renderWithProviders(<CareerSection boxer={aiBoxer} />);
    expect(screen.getByText(/Patient hunter who waits for the mistake/)).toBeTruthy();
  });

  it('renders nothing for a player boxer with no goals and no persona', () => {
    const { container } = renderWithProviders(
      <CareerSection boxer={{ ...mockBoxer, persona: null, active_goals: [], retired_at: null }} />
    );
    expect(container.innerHTML).toBe('');
  });

  it('renders nothing when boxer is null', () => {
    const { container } = renderWithProviders(<CareerSection boxer={null} />);
    expect(container.innerHTML).toBe('');
  });

  it('shows retirement treatment when the summary flag says retired (review finding 3)', () => {
    renderWithProviders(
      <CareerSection boxer={aiBoxer} summary={{ ...mockSummary, retired: true }} />
    );
    expect(screen.getByText('Retired')).toBeTruthy();
    expect(screen.queryByText('Reach rank #5')).toBeNull();
  });

  it('falls back to "Active goal" for a goal with empty params instead of crashing', () => {
    const oddGoalBoxer = {
      ...aiBoxer,
      active_goals: [{ id: 9, type: 'rank_target', params: {}, priority: 1, status: 'active' }],
    };
    renderWithProviders(<CareerSection boxer={oddGoalBoxer} />);
    expect(screen.getByText('Active goal')).toBeTruthy();
  });
});