/**
 * CareerStatTrio - Peak rank, longest streak, and best win cells from the
 * career timeline summary block (MAT-208, Direction B "Tale of the Tape").
 *
 * Three gold-tinted navy cards with glow value text. Pure presentational;
 * renders nothing when there is no summary or the whole block is zeroed
 * (a boxer with no history).
 */

import React from 'react';
import { Link } from 'react-router-dom';

const CELL_CLASS =
  'flex-1 bg-navy-overlay border border-victory-gold/25 rounded-xl px-4 py-3 text-center ' +
  'bg-gradient-to-b from-victory-gold/5 to-transparent min-w-0';

const VALUE_CLASS =
  'text-xl font-extrabold text-victory-gold [text-shadow:0_0_10px_rgba(255,215,0,0.35)] truncate';

const LABEL_CLASS =
  'mt-1 text-[0.6rem] font-semibold uppercase tracking-widest text-white/40';

function Cell({ value, label, children }) {
  return (
    <div className={CELL_CLASS}>
      {children || <div className={VALUE_CLASS}>{value}</div>}
      <div className={LABEL_CLASS}>{label}</div>
    </div>
  );
}

const CareerStatTrio = ({ summary }) => {
  if (!summary) return null;

  const { peak_rank: peakRank, best_win: bestWin, longest_streak: streak } = summary;

  // Fresh boxer: nothing computed yet — hide the block entirely.
  if (!peakRank && !bestWin && !streak) return null;

  return (
    <section aria-label="Career highlights" className="flex flex-col sm:flex-row gap-3 mb-6">
      <Cell value={peakRank > 0 ? `#${peakRank}` : '—'} label="Peak Rank" />
      <Cell value={streak > 0 ? String(streak) : '—'} label="Best Streak" />
      {bestWin ? (
        <Cell label="Top Scalp">
          <div className="min-w-0">
            <Link
              to={`/fight/${bestWin.fight_id}`}
              className="block text-sm font-bold text-victory-gold [text-shadow:0_0_10px_rgba(255,215,0,0.35)] truncate hover:text-victory-light focus-visible:outline focus-visible:outline-2 focus-visible:outline-victory-gold focus-visible:outline-offset-2"
            >
              🏆 {bestWin.opponent_name}
            </Link>
            <div className="text-[0.6rem] text-white/40 truncate">Fight #{bestWin.fight_id}</div>
          </div>
        </Cell>
      ) : (
        <Cell value="No scalp yet" label="Top Scalp" />
      )}
    </section>
  );
};

export default CareerStatTrio;