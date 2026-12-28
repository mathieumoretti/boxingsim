/**
 * FightCalendarPage (MAT-196)
 *
 * The world fight calendar: upcoming fights across the shared AI-vs-AI circuit
 * and player bookings, grouped by game day along a time rail. Data comes from
 * GET /world/fights; nothing is invented client-side. Navy-forward per
 * DESIGN.md: the calendar is premium world content, not an operational pane.
 *
 * Polling mirrors the Dashboard's world-time cadence (5s). Fights refetch only
 * while the clock runs; a paused world freezes the schedule and says so.
 */

import React, { useState, useEffect, useCallback, useRef } from 'react';
import { Link } from 'react-router-dom';
import { fetchWorldFights, fetchWorldTime } from '../api/world';
import TopBar from './TopBar';
import LoadingSpinner from './ui/LoadingSpinner';
import Badge from './ui/Badge';
import { ErrorDisplay } from './ErrorDisplay';
import { SkipLink } from './SkipLink';

const POLL_INTERVAL_MS = 5000;
const WINDOW_OPTIONS = [14, 30, 60];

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
        className={`flex items-center justify-between gap-4 w-full p-4 rounded-lg bg-navy-overlay border border-white/10 transition-all duration-200 hover:bg-white/10 hover:-translate-y-0.5 hover:shadow-elevated focus-visible:outline-2 focus-visible:outline-yellow-400 focus-visible:outline-offset-2 ${
          fight.player_involved ? 'border-l-4 border-l-primary shadow-glow-blue' : ''
        }`}
      >
        <span className="flex flex-col min-w-0">
          <span className="text-sm md:text-base font-semibold text-text-bright truncate">
            {fight.boxer1_name} <span className="font-normal text-gray-400">vs</span> {fight.boxer2_name}
          </span>
          {(fight.boxer1_nickname || fight.boxer2_nickname) && (
            <span className="text-xs text-gray-500 truncate">
              {[fight.boxer1_nickname, fight.boxer2_nickname].filter(Boolean).join(' · ')}
            </span>
          )}
          <span className="text-xs text-gray-400 mt-0.5">
            Round {fight.round} · {time} UTC
          </span>
        </span>
        <span className="flex items-center gap-2 flex-shrink-0">
          {fight.player_involved && (
            <Badge variant="level" size="sm">Your fight</Badge>
          )}
          <Badge variant={badge.variant} icon={badge.icon} size="sm">{badge.label}</Badge>
        </span>
      </Link>
    </li>
  );
}

function WindowControl({ value, onChange }) {
  return (
    <div className="flex gap-1 p-1 rounded-lg bg-white/5 border border-white/10" role="group" aria-label="Calendar window">
      {WINDOW_OPTIONS.map((days) => (
        <button
          key={days}
          type="button"
          onClick={() => onChange(days)}
          aria-pressed={value === days}
          className={`px-3 py-1.5 rounded-md text-xs font-semibold transition-all duration-150 focus-visible:outline-2 focus-visible:outline-yellow-400 focus-visible:outline-offset-2 ${
            value === days
              ? 'bg-primary text-white'
              : 'text-gray-400 hover:text-text-bright hover:bg-white/10'
          }`}
        >
          {days} days
        </button>
      ))}
    </div>
  );
}

const FightCalendarPage = ({ user, onLogout }) => {
  const [calendar, setCalendar] = useState(null);
  const [isLoading, setIsLoading] = useState(true);
  const [error, setError] = useState('');
  const [clockRunning, setClockRunning] = useState(true);
  const [gameTime, setGameTime] = useState(null);
  const [windowDays, setWindowDays] = useState(WINDOW_OPTIONS[0]);
  // Refs so the polling interval reads fresh values without re-subscribing.
  const clockRunningRef = useRef(true);
  const gameNowRef = useRef(null);
  const inFlightRef = useRef(false);

  const loadFights = useCallback(async () => {
    if (inFlightRef.current) return; // skip tick while a request is pending
    inFlightRef.current = true;
    setIsLoading(true);
    setError('');
    try {
      let params = {};
      if (windowDays !== WINDOW_OPTIONS[0] && gameNowRef.current) {
        const from = new Date(gameNowRef.current);
        const to = new Date(from.getTime() + windowDays * 24 * 60 * 60 * 1000);
        params = { from: from.toISOString(), to: to.toISOString() };
      }
      const data = await fetchWorldFights(params);
      setCalendar(data.data || { fights: [] });
    } catch (err) {
      setError(err.message || 'Failed to load the fight calendar');
    } finally {
      inFlightRef.current = false;
      setIsLoading(false);
    }
  }, [windowDays]);

  useEffect(() => {
    loadFights();
  }, [loadFights]);

  // World-clock tick: refresh game time always; refetch fights only while running.
  useEffect(() => {
    const tick = async () => {
      try {
        const world = await fetchWorldTime();
        setClockRunning(Boolean(world.clock_running));
        clockRunningRef.current = Boolean(world.clock_running);
        if (world.current_game_time) {
          setGameTime(world.current_game_time);
          gameNowRef.current = world.current_game_time;
        }
      } catch {
        // A failed clock read keeps the last known state; next tick retries.
      }
      if (clockRunningRef.current) {
        loadFights();
      }
    };

    tick();
    const interval = setInterval(tick, POLL_INTERVAL_MS);
    return () => clearInterval(interval);
  }, [loadFights]);

  const groups = groupByGameDay(calendar?.fights || []);

  return (
    <main className="min-h-screen bg-gradient-to-br from-navy-dark to-navy-medium">
      <SkipLink />
      <TopBar currentUser={user} onLogout={onLogout} />
      <div className="pt-[calc(64px+24px)] px-4 md:px-8 pb-12 max-w-3xl mx-auto">
        <div className="flex flex-col md:flex-row md:items-end md:justify-between gap-4 mb-8">
          <div>
            <h1 className="text-xxl font-bold text-white mb-1">World Fight Calendar</h1>
            <p className="text-sm text-gray-400">
              {gameTime
                ? `Game time ${new Date(gameTime).toLocaleString('en-US', { timeZone: 'UTC' })} UTC`
                : 'The shared circuit, scheduled by the world.'}
            </p>
          </div>
          <WindowControl value={windowDays} onChange={setWindowDays} />
        </div>

        {!clockRunning && (
          <div
            role="status"
            className="flex items-center gap-2 p-3 mb-6 rounded-lg bg-warning/15 text-warning border border-warning/30 text-sm font-medium"
          >
            <span className="w-2 h-2 rounded-full bg-warning" aria-hidden="true"></span>
            World paused — the schedule is frozen until the clock resumes.
          </div>
        )}

        {isLoading && !calendar && <LoadingSpinner />}

        {!isLoading && error && (
          <ErrorDisplay error={error} onRetry={loadFights} title="Calendar unavailable" />
        )}

        {!isLoading && !error && groups.length === 0 && (
          <div className="text-center py-16">
            <p className="text-text-bright font-medium mb-2">No fights scheduled in the next {windowDays} days</p>
            <p className="text-sm text-gray-400 mb-6">The circuit is quiet — try a wider window or check back after the next scheduling run.</p>
            {windowDays < WINDOW_OPTIONS[WINDOW_OPTIONS.length - 1] && (
              <button
                type="button"
                onClick={() => setWindowDays(WINDOW_OPTIONS[WINDOW_OPTIONS.indexOf(windowDays) + 1])}
                className="px-4 py-2 rounded-lg bg-primary text-white text-sm font-semibold hover:brightness-110 transition-all duration-150 focus-visible:outline-2 focus-visible:outline-yellow-400 focus-visible:outline-offset-2"
              >
                Widen to {WINDOW_OPTIONS[WINDOW_OPTIONS.indexOf(windowDays) + 1]} days
              </button>
            )}
          </div>
        )}

        {!isLoading && !error && groups.length > 0 && (
          <>
            {calendar.fights.length >= 200 && (
              <p className="mb-6 text-sm text-warning" role="status">
                Showing first 200 fights — narrow the window or check back for updates.
              </p>
            )}
            <div className={`flex flex-col gap-10 ${isLoading ? 'opacity-60 transition-opacity duration-200' : ''}`}>
              {groups.map((group) => (
                <section key={group.dayKey} aria-label={`Fights on ${group.dateLabel}`}>
                  <h3 className="sticky top-[calc(64px+8px)] z-10 text-lg font-semibold text-text-bright mb-4 bg-navy-dark/95 backdrop-blur-sm py-2 -my-2 px-2 rounded-md">{group.dateLabel}</h3>
                  <ol className="relative flex flex-col gap-3 border-l border-white/10 ml-1">
                    {group.fights.map((fight) => (
                      <FightRow key={fight.id} fight={fight} />
                    ))}
                  </ol>
                </section>
              ))}
            </div>
          </>
        )}
      </div>
    </main>
  );
};

export default FightCalendarPage;