/**
 * RivalrySection - Rival cards with intensity flames (MAT-208, Direction B
 * "Tale of the Tape").
 *
 * AI boxers only: player boxers carry no rivals and see nothing. Intensity is
 * rendered as 1–3 CSS flame pips (gradient when lit), never emoji spam. Each
 * rival's name links to their profile page.
 */

import React from 'react';
import { Link } from 'react-router-dom';

const MAX_FLAMES = 3;

/** One rivalry-intensity pip row, announced for screen readers. */
function IntensityFlames({ intensity }) {
  const clamped = Math.max(0, Math.min(MAX_FLAMES, Math.round(intensity || 0)));
  return (
    <span
      className="flex items-center gap-1"
      role="img"
      aria-label={`Intensity ${clamped} of ${MAX_FLAMES}`}
      title={`Rivalry intensity ${clamped}/${MAX_FLAMES}`}
    >
      {Array.from({ length: MAX_FLAMES }, (_, i) => (
        <span
          key={i}
          aria-hidden="true"
          className={
            i < clamped
              ? 'w-2 h-3 rounded-full rotate-12 bg-gradient-to-t from-danger to-warning-bright shadow-[0_0_6px_rgba(239,68,68,0.55)]'
              : 'w-2 h-3 rounded-full rotate-12 bg-white/10'
          }
        />
      ))}
    </span>
  );
}

/** Short UTC date for the "since" line (e.g. "Jun 1"). */
function sinceLabel(iso) {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  return d.toLocaleDateString('en-US', { month: 'short', day: 'numeric', timeZone: 'UTC' });
}

const RivalrySection = ({ boxer }) => {
  // AI boxers only — no persona row means a player boxer.
  if (!boxer || !boxer.persona) return null;

  const rivals = boxer.rivals || [];

  return (
    <section aria-label="Known rivals" className="mb-6">
      <h3 className="font-serif-display text-sm font-semibold uppercase tracking-[0.2em] text-victory-gold mb-4">
        Known Rivals
      </h3>

      {!rivals.length ? (
        <div className="bg-navy-overlay border border-white/10 rounded-xl p-5 text-center">
          <p className="text-sm text-white/60 italic font-serif-display">
            No sworn enemies — yet.
          </p>
        </div>
      ) : (
        <ul className="grid grid-cols-1 sm:grid-cols-2 gap-3 list-none m-0 p-0">
          {rivals.map((rival) => (
            <li
              key={rival.boxer_id}
              className="flex items-center gap-3 bg-navy-overlay border border-accent-purple/30 rounded-lg px-4 py-3 bg-gradient-to-br from-accent-purple/10 to-transparent"
            >
              {/* Avatar: first letter of the rival's name */}
              <span
                aria-hidden="true"
                className="flex-shrink-0 w-9 h-9 rounded-full border border-accent-purple-light/40 bg-gradient-to-br from-accent-purple/40 to-accent-purple/15 flex items-center justify-center text-sm font-bold text-purple-200"
              >
                {(rival.name || '?').charAt(0).toUpperCase()}
              </span>

              <span className="min-w-0 flex-1">
                <Link
                  to={`/boxer/${rival.boxer_id}`}
                  className="block text-sm font-semibold text-purple-300 hover:text-purple-200 truncate focus-visible:outline focus-visible:outline-2 focus-visible:outline-accent-purple-light focus-visible:outline-offset-2"
                >
                  {rival.name}
                </Link>
                {rival.since && (
                  <span className="block text-[0.65rem] text-white/40">
                    Since {sinceLabel(rival.since)}
                  </span>
                )}
              </span>

              <IntensityFlames intensity={rival.intensity} />
            </li>
          ))}
        </ul>
      )}
    </section>
  );
};

export default RivalrySection;