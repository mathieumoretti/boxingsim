/**
 * RivalrySection tests (MAT-208) — rival cards, intensity flames, empty states.
 */

import React from 'react';
import { screen } from '@testing-library/react';
import renderWithProviders, { mockBoxer } from '../test/render';
import RivalrySection from './RivalrySection';

const aiBoxer = {
  ...mockBoxer,
  persona: { boxer_id: 1, archetype: 'Brawler', aggression: 80, discipline: 40, ambition: 60, caution: 30 },
};

describe('RivalrySection', () => {
  it('renders nothing for a player boxer (no persona, no rivals)', () => {
    const { container } = renderWithProviders(
      <RivalrySection boxer={{ ...mockBoxer, persona: null, rivals: [] }} />
    );
    expect(container.innerHTML).toBe('');
  });

  it('exposes the section as a labelled landmark (a11y)', () => {
    renderWithProviders(<RivalrySection boxer={{ ...aiBoxer, rivals: [] }} />);
    expect(screen.getByRole('region', { name: 'Known rivals' })).toBeTruthy();
  });

  it('keeps rival links keyboard-reachable with a focus-visible ring', () => {
    renderWithProviders(
      <RivalrySection boxer={{ ...aiBoxer, rivals: [{ boxer_id: 42, name: 'Viktor Kane', intensity: 3, since: '2026-06-01T00:00:00Z' }] }} />
    );
    const link = screen.getByRole('link', { name: /Viktor Kane/i });
    expect(link.tabIndex).toBeGreaterThanOrEqual(0);
    expect(link.className).toContain('focus-visible:outline');
  });

  it('renders rival names as profile links with intensity flames', () => {
    const boxer = {
      ...aiBoxer,
      rivals: [
        { boxer_id: 42, name: 'Viktor Kane', intensity: 3, since: '2026-06-01T00:00:00Z' },
        { boxer_id: 43, name: 'Andre Boyd', intensity: 2, since: '2026-07-15T00:00:00Z' },
      ],
    };
    renderWithProviders(<RivalrySection boxer={boxer} />);

    const kaneLink = screen.getByRole('link', { name: /Viktor Kane/i });
    expect(kaneLink.getAttribute('href')).toBe('/boxer/42');
    expect(screen.getByRole('link', { name: /Andre Boyd/i }).getAttribute('href')).toBe('/boxer/43');

    // Intensity pips: aria-label per rival states the intensity.
    const flameGroups = screen.getAllByLabelText(/Intensity \d of 3/i);
    expect(flameGroups).toHaveLength(2);
    expect(flameGroups[0].getAttribute('aria-label')).toBe('Intensity 3 of 3');
    expect(flameGroups[1].getAttribute('aria-label')).toBe('Intensity 2 of 3');

    // "since" dates render as short UTC dates.
    expect(screen.getByText(/Jun 1/)).toBeTruthy();
    expect(screen.getByText(/Jul 15/)).toBeTruthy();
  });

  it('shows the empty state for an AI boxer with no rivals', () => {
    renderWithProviders(<RivalrySection boxer={{ ...aiBoxer, rivals: [] }} />);
    expect(screen.getByText(/No sworn enemies/i)).toBeTruthy();
  });

  it('renders nothing when boxer is null', () => {
    const { container } = renderWithProviders(<RivalrySection boxer={null} />);
    expect(container.innerHTML).toBe('');
  });
});