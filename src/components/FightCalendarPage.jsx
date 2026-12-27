/**
 * FightCalendarPage (MAT-196)
 *
 * The world fight calendar: upcoming fights across the shared AI-vs-AI circuit
 * and player bookings, grouped by game day along a time rail. Data comes from
 * GET /world/fights; nothing is invented client-side. Navy-forward per
 * DESIGN.md: the calendar is premium world content, not an operational pane.
 */

import React, { useState, useEffect, useCallback } from 'react';
import { Link } from 'react-router-dom';
import { fetchWorldFights } from '../api/world';
import LoadingSpinner from './ui/LoadingSpinner';
import Badge from './ui/Badge';
import { ErrorDisplay } from './ErrorDisplay';
import { SkipLink } from './SkipLink';

/**
 * Group fights by calendar day, preserving server order within each day and
 * ordering groups by their earliest fight. Input is expected ASC by
 * scheduled_time (the API's guarantee); this re-sorts defensively.
 *
 * @param {Array<Object>} fights - WorldCalendarFight entries
 * @returns {Array<{dayKey: string, dateLabel: string, fights: Array<Object>}>}
 */
export function groupByGameDay(fights) {
  const sorted = [...fights].sort((a, b) =>
    new Date(a.scheduled_time) - new Date(b.scheduled_time)
  );

  const groups = [];
  let current = null;
  for (const fight of sorted) {
    const when = new Date(fight.scheduled_time);
    const dayKey = `${when.getUTCFullYear()}-${String(when.getUTCMonth() + 1).padStart(2, '0')}-${String(when.getUTCDate()).padStart(2, '0')}`;
    if (!current || current.dayKey !== dayKey) {
      current = {
        dayKey,
        dateLabel: when.toLocaleDateString('en-US', {
          weekday: 'short',
          month: 'long',
          day: 'numeric',
          year: 'numeric',
          timeZone: 'UTC',
        }),
        fights: [],
      };
      groups.push(current);
    }
    current.fights.push(fight);
  }
  return groups;
}

const STATUS_BADGES = {
  scheduled: { variant: 'fight-status-scheduled', icon: '📅', label: 'Scheduled' },
  in_progress: { variant: 'winner', icon: '🥊', label: 'In Progress' },
  completed: { variant: 'fight-status-completed', icon: '✅', label: 'Completed' },
  canceled: { variant: 'fight-status-cancelled', icon: '❌', label: 'Canceled' },
  cancelled: { variant: 'fight-status-cancelled', icon: '❌', label: 'Canceled' },
};

function FightRow({ fight }) {
  const badge = STATUS_BADGES[fight.status] || STATUS_BADGES.scheduled;
  const time = new Date(fight.scheduled_time).toLocaleTimeString('en-US', {
    hour: 'numeric',
    minute: '2-digit',
    timeZone: 'UTC',
  });

  return (
    <li className="relative pl-10">
      {/* Time tick on the rail */}
      <span
        className="absolute left-0 top-1/2 -translate-y-1/2 w-8 text-right text-xs font-semibold text-gray-400 tabular-nums"
        aria-hidden="true"
      >
        {time}
      </span>
      <span
        className="absolute left-[calc(0.5rem)] top-1/2 -translate-y-1/2 w-2 h-2 rounded-full bg-primary shadow-glow-blue"
        aria-hidden="true"
      />
      <Link
        to={`/fight/${fight.id}`}
        className="flex items-center justify-between gap-4 w-full p-4 rounded-lg bg-navy-overlay border border-white/10 transition-all duration-200 hover:bg-white/10 hover:-translate-y-0.5 hover:shadow-elevated focus-visible:outline-2 focus-visible:outline-yellow-400 focus-visible:outline-offset-2"
      >
        <span className="flex flex-col min-w-0">
          <span className="text-sm md:text-base font-semibold text-text-bright truncate">
            {fight.boxer1_name} <span className="font-normal text-gray-400">vs</span> {fight.boxer2_name}
          </span>
          <span className="text-xs text-gray-400 mt-0.5">
            Round {fight.round} · {time} UTC
          </span>
        </span>
        <Badge variant={badge.variant} icon={badge.icon} size="sm">{badge.label}</Badge>
      </Link>
    </li>
  );
}

const FightCalendarPage = () => {
  const [calendar, setCalendar] = useState(null);
  const [isLoading, setIsLoading] = useState(true);
  const [error, setError] = useState('');

  const load = useCallback(async () => {
    setIsLoading(true);
    setError('');
    try {
      const data = await fetchWorldFights();
      setCalendar(data.data || { fights: [] });
    } catch (err) {
      setError(err.message || 'Failed to load the fight calendar');
    } finally {
      setIsLoading(false);
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const groups = groupByGameDay(calendar?.fights || []);

  return (
    <main className="min-h-screen bg-gradient-to-br from-navy-dark to-navy-medium">
      <SkipLink />
      <div className="pt-[calc(64px+24px)] px-4 md:px-8 pb-12 max-w-3xl mx-auto">
        <h1 className="text-xxl font-bold text-white mb-1">World Fight Calendar</h1>
        <p className="text-sm text-gray-400 mb-8">
          Upcoming fights across the world circuit{calendar ? `, ${calendar.from?.slice(0, 10)} → ${calendar.to?.slice(0, 10)}` : ''}.
        </p>

        {isLoading && <LoadingSpinner />}

        {!isLoading && error && (
          <ErrorDisplay error={error} onRetry={load} title="Calendar unavailable" />
        )}

        {!isLoading && !error && groups.length === 0 && (
          <div className="text-center py-16">
            <p className="text-text-bright font-medium mb-2">No fights scheduled in this window</p>
            <p className="text-sm text-gray-400">The circuit is quiet — check back after the next scheduling run.</p>
          </div>
        )}

        {!isLoading && !error && groups.length > 0 && (
          <div className="flex flex-col gap-10">
            {groups.map((group) => (
              <section key={group.dayKey} aria-label={`Fights on ${group.dateLabel}`}>
                <h2 className="text-lg font-semibold text-text-bright mb-4">{group.dateLabel}</h2>
                <ol className="relative flex flex-col gap-3 border-l border-white/10 ml-1">
                  {group.fights.map((fight) => (
                    <FightRow key={fight.id} fight={fight} />
                  ))}
                </ol>
              </section>
            ))}
          </div>
        )}
      </div>
    </main>
  );
};

export default FightCalendarPage;