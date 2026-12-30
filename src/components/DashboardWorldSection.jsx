/**
 * DashboardWorldSection (MAT-203)
 *
 * The dashboard's "world" surface: turns the shared world event log into a
 * pull experience for the player.
 *
 * - Top 3 headlines involving the player's boxer(s), since their last visit.
 * - Next 3 upcoming fights involving the player's boxer(s).
 * - A one-line world pulse ("12 fights completed · 1 retirement").
 *
 * Data sources are all existing endpoints: GET /news?boxer_id, GET
 * /world/fights, GET /world/pulse. Refreshes on the world-clock tick the
 * Dashboard already polls (via the `tick` prop); no websockets by design.
 */

import React, { useCallback, useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { fetchNewsForBoxer, fetchWorldPulse } from '../api/news';
import { fetchWorldFights } from '../api/world';

const HEADLINE_LIMIT = 3;
const FIGHT_LIMIT = 3;

/** Keep only scheduled fights involving at least one of the player's boxers. */
function filterPlayerFights(fights, boxerIds) {
  if (!boxerIds.size) return [];
  return (fights || [])
    .filter((f) => boxerIds.has(f.boxer1_id) || boxerIds.has(f.boxer2_id))
    .slice(0, FIGHT_LIMIT);
}

const DashboardWorldSection = ({ boxers = [], tick = 0 }) => {
  const [headlines, setHeadlines] = useState([]);
  const [fights, setFights] = useState([]);
  const [pulse, setPulse] = useState('');
  const [isLoading, setIsLoading] = useState(true);

  // v1 relevance: the player's first boxer (documented cut — multi-boxer
  // union deferred). No boxers → no relevance fetch, empty state only.
  const primaryBoxerId = boxers.length ? boxers[0].id : null;
  const boxerIds = React.useMemo(
    () => new Set(boxers.map((b) => b.id)),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [boxers.map((b) => b.id).join(',')]
  );

  const load = useCallback(async () => {
    setIsLoading(true);
    const tasks = [
      fetchWorldFights()
        .then((payload) => setFights(filterPlayerFights(payload?.data?.fights, boxerIds)))
        .catch(() => setFights([])),
      fetchWorldPulse()
        .then((payload) => setPulse(payload?.pulse || ''))
        .catch(() => setPulse('')),
    ];
    if (primaryBoxerId) {
      tasks.push(
        fetchNewsForBoxer(primaryBoxerId, { limit: HEADLINE_LIMIT })
          .then((payload) => setHeadlines(payload.items || []))
          .catch(() => setHeadlines([]))
      );
    } else {
      setHeadlines([]);
    }
    await Promise.all(tasks);
    setIsLoading(false);
  }, [primaryBoxerId, boxerIds]);

  // Initial load + refresh whenever the dashboard's world tick advances.
  useEffect(() => {
    load();
  }, [load, tick]);

  const isEmpty = !isLoading && headlines.length === 0 && fights.length === 0 && !pulse;

  return (
    <section
      className="bg-gradient-to-br from-white/10 to-white/5 rounded-xl border border-white/10 overflow-hidden mb-6"
      aria-label="The world around you"
    >
      <header className="flex items-center justify-between p-5 border-b border-white/10">
        <h2 className="text-lg font-bold text-white m-0 flex items-center gap-2">
          <span aria-hidden="true">🌍</span>
          The World
        </h2>
        {pulse && (
          <p className="m-0 text-xs text-white/60" data-testid="world-pulse">
            {pulse}
          </p>
        )}
      </header>

      <div className="p-5">
        {isEmpty ? (
          <div className="text-center py-8">
            <div className="text-4xl mb-2" aria-hidden="true">🌅</div>
            <h3 className="m-0 mb-1 text-sm font-semibold text-white/90">The world is quiet</h3>
            <p className="m-0 text-xs text-white/60">
              No news or fights involving your boxers yet — check back after the next training block.
            </p>
          </div>
        ) : (
          <div className="grid grid-cols-1 md:grid-cols-2 gap-5">
            {/* Player headlines */}
            <div aria-label="News about your boxers">
              <h3 className="m-0 mb-3 text-xs font-semibold uppercase tracking-wide text-white/60">
                Around your boxers
              </h3>
              {headlines.length === 0 ? (
                <p className="m-0 text-xs text-white/50">No news yet involving your boxers.</p>
              ) : (
                <ul className="space-y-2 list-none p-0 m-0">
                  {headlines.map((item) => (
                    <li key={item.id}>
                      {item.link ? (
                        <Link
                          to={item.link}
                          className="block p-3 rounded-lg bg-white/5 border border-white/15 text-sm font-semibold text-white hover:bg-white/10 transition-colors focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary focus-visible:outline-offset-2"
                        >
                          {item.headline}
                        </Link>
                      ) : (
                        <span className="block p-3 rounded-lg bg-white/5 border border-white/15 text-sm font-semibold text-white">
                          {item.headline}
                        </span>
                      )}
                    </li>
                  ))}
                </ul>
              )}
            </div>

            {/* Upcoming fights involving the player */}
            <div aria-label="Your upcoming fights">
              <h3 className="m-0 mb-3 text-xs font-semibold uppercase tracking-wide text-white/60">
                Your next fights
              </h3>
              {fights.length === 0 ? (
                <p className="m-0 text-xs text-white/50">Nothing on the calendar for your boxers.</p>
              ) : (
                <ul className="space-y-2 list-none p-0 m-0">
                  {fights.map((fight) => (
                    <li key={fight.id}>
                      <Link
                        to={`/fight/${fight.id}`}
                        className="flex items-center justify-between gap-2 p-3 rounded-lg bg-white/5 border border-white/15 hover:bg-white/10 transition-colors focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary focus-visible:outline-offset-2"
                      >
                        <span className="text-sm font-semibold text-white">
                          Fight #{fight.id}: {fight.boxer1_name} vs {fight.boxer2_name}
                        </span>
                        {fight.scheduled_time && (
                          <time className="text-xs text-white/60 whitespace-nowrap" dateTime={fight.scheduled_time}>
                            {formatGameDay(fight.scheduled_time)}
                          </time>
                        )}
                      </Link>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          </div>
        )}
      </div>
    </section>
  );
};

/** Short game-day label for a scheduled fight time (UTC, like the rest of the app). */
function formatGameDay(iso) {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleDateString('en-US', {
    month: 'short',
    day: 'numeric',
    timeZone: 'UTC',
  });
}

export default DashboardWorldSection;