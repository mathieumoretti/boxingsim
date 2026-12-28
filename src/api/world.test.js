/**
 * World API tests (MAT-196)
 */

import { fetchWorldFights } from './world';

describe('fetchWorldFights', () => {
  beforeEach(() => {
    global.fetch.mockClear();
    localStorage.clear();
  });

  it('requests the world fights endpoint with the 200-fight limit', async () => {
    global.fetch.mockResolvedValueOnce({
      ok: true,
      status: 200,
      json: () => Promise.resolve({ success: true, data: { from: '2026-12-27T00:00:00Z', to: '2027-01-10T00:00:00Z', fights: [] } }),
    });

    await fetchWorldFights();

    expect(global.fetch).toHaveBeenCalledTimes(1);
    const [url, options] = global.fetch.mock.calls[0];
    expect(url).toBe('/api/world/fights?limit=200');
    expect(options.method).toBe('GET');
  });

  it('resolves the parsed calendar payload', async () => {
    const payload = {
      success: true,
      data: {
        from: '2026-12-27T00:00:00Z',
        to: '2027-01-10T00:00:00Z',
        fights: [{ id: 1, boxer1_name: 'A', boxer2_name: 'B', player_involved: false }],
      },
    };
    global.fetch.mockResolvedValueOnce({
      ok: true,
      status: 200,
      json: () => Promise.resolve(payload),
    });

    const result = await fetchWorldFights();
    expect(result).toEqual(payload);
  });
});