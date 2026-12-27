/**
 * FightCalendarPage tests (MAT-196)
 */

import React from 'react';
import { screen } from '@testing-library/react';
import renderWithProviders from '../test/render';
import FightCalendarPage from './FightCalendarPage';

describe('FightCalendarPage scaffold', () => {
  beforeEach(() => {
    global.fetch.mockClear();
    localStorage.clear();
  });

  it('renders the page heading', async () => {
    global.fetch.mockResolvedValue({
      ok: true,
      status: 200,
      json: () => Promise.resolve({ success: true, data: { from: '2026-12-27T00:00:00Z', to: '2027-01-10T00:00:00Z', fights: [] } }),
    });

    renderWithProviders(<FightCalendarPage />);

    expect(await screen.findByRole('heading', { name: /world fight calendar/i })).toBeInTheDocument();
  });
});