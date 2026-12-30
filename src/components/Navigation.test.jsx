/**
 * Navigation unread-indicator tests (MAT-203)
 */

import React from 'react';
import { screen, waitFor } from '@testing-library/react';
import renderWithProviders from '../test/render';
import Navigation from './Navigation';

const USER = { id: 42, username: 'tester' };

function mockFetch({ items = [], boxers = [{ id: 5 }] } = {}) {
  global.fetch.mockImplementation((url) => {
    const u = String(url);
    if (u.includes('/users/') && u.includes('/boxers')) {
      return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve(boxers) });
    }
    if (u.includes('/news')) {
      return Promise.resolve({
        ok: true,
        status: 200,
        json: () => Promise.resolve({ success: true, data: { items, pagination: { page: 1, limit: 1, has_next: false } } }),
      });
    }
    return Promise.resolve({ ok: false, status: 404, json: () => Promise.resolve({}) });
  });
}

describe('Navigation news unread dot (MAT-203)', () => {
  beforeEach(() => {
    global.fetch.mockReset();
    localStorage.clear();
    localStorage.setItem('user', JSON.stringify(USER));
  });

  it('shows the dot on the News item when unread news exists', async () => {
    mockFetch({ items: [{ id: 1, headline: 'Fresh', occurred_at: '2030-01-02T00:00:00Z' }] });

    renderWithProviders(<Navigation />);

    expect(await screen.findByTestId('news-unread-dot')).toBeInTheDocument();
  });

  it('hides the dot when all news predates the last-seen marker', async () => {
    localStorage.setItem('mat:lastSeenNews', '2030-01-05T00:00:00Z');
    mockFetch({ items: [{ id: 1, headline: 'Old', occurred_at: '2030-01-01T00:00:00Z' }] });

    renderWithProviders(<Navigation />);

    // Let the fetch settle, then assert absence.
    await waitFor(() => expect(global.fetch).toHaveBeenCalled());
    await waitFor(() => expect(screen.queryByTestId('news-unread-dot')).not.toBeInTheDocument());
  });

  it('shows no dot when nobody is logged in', async () => {
    localStorage.removeItem('user');
    mockFetch({ items: [{ id: 1, headline: 'Fresh', occurred_at: '2030-01-02T00:00:00Z' }] });

    renderWithProviders(<Navigation />);

    await waitFor(() => expect(global.fetch).not.toHaveBeenCalled());
    expect(screen.queryByTestId('news-unread-dot')).not.toBeInTheDocument();
  });
});