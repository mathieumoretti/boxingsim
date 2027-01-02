/**
 * CareerSection - Goal line, stage/retirement treatment, and persona style
 * descriptor (MAT-208, Direction B "Tale of the Tape").
 *
 * Pure presentational block: everything derives from the boxer record returned
 * by GET /boxers/{id} (active_goals, persona, career_stage, retired_at). No
 * invented narrative — goal sentences and the persona descriptor are
 * deterministic mappings.
 */

import React from 'react';
import { personaStyleDescriptor } from '../utils/personaStyles';

// Career stage pill treatments (local to this page; the shared Badge component
// is untouched — MAT-208 builder call).
const STAGE_STYLES = {
  rookie: 'bg-gradient-to-br from-gray-400 to-gray-500 text-white',
  rising: 'bg-gradient-to-br from-warning-bright to-warning text-slate-800',
  contender: 'bg-gradient-to-br from-primary-light to-primary text-white',
  established: 'bg-gradient-to-br from-accent-purple to-accent-purple-dark text-white',
  veteran: 'bg-gradient-to-br from-victory-gold to-warning text-slate-800',
};

/**
 * Renders one active goal as a readable sentence, or null when the goal is
 * missing/unusable. Degrades to 'Active goal' when params are incomplete.
 * @param {Object|null} goal - { type, params }
 * @returns {string|null}
 */
export function goalSentence(goal) {
  if (!goal) return null;
  const params = goal.params || {};

  switch (goal.type) {
    case 'rank_target':
      return params.rank > 0 ? `Reach rank #${params.rank}` : 'Active goal';
    case 'record_target':
      if (params.wins > 0) return `Reach ${params.wins} wins`;
      if (params.knocks > 0) return `Land ${params.knocks} knockouts`;
      return 'Active goal';
    case 'skill_target':
      return params.stat && params.value > 0 ? `Raise ${params.stat} to ${params.value}` : 'Active goal';
    case 'win_streak_target':
      return params.streak > 0 ? `Win ${params.streak} in a row` : 'Active goal';
    case 'rival_challenge':
      return 'Defeat your rival';
    default:
      return 'Active goal';
  }
}

/** Highest-priority active goal, or null. */
function currentGoal(boxer) {
  const goals = (boxer.active_goals || []).filter((g) => g.status === 'active');
  if (!goals.length) return null;
  return goals.reduce((best, g) => ((g.priority || 0) > (best.priority || 0) ? g : best), goals[0]);
}

const CareerSection = ({ boxer, summary }) => {
  if (!boxer) return null;

  // The timeline summary's retired flag is authoritative when present (MAT-187
  // retires AI boxers on a worker path that may stamp retirement without the
  // boxer record's retired_at being set).
  const retired = Boolean(boxer.retired_at || (summary && summary.retired));
  const goal = retired ? null : currentGoal(boxer);
  const sentence = goalSentence(goal);
  const descriptor = personaStyleDescriptor(boxer.persona);

  // Nothing to say: player boxer with no goals and no persona.
  if (!retired && !sentence && !descriptor) return null;

  return (
    <section aria-label="Career direction" className="mb-6">
      {/* Goal / retirement line */}
      {retired ? (
        <div className="flex items-center gap-3 bg-navy-overlay border border-white/10 rounded-lg px-4 py-3">
          <span className="inline-flex items-center px-3 py-1 rounded-full text-xs font-bold uppercase tracking-wider bg-gradient-to-br from-gray-500 to-gray-600 text-white">
            Retired
          </span>
          <span className="text-sm text-white/60 italic font-serif-display">
            The gloves are hung up — a career complete.
          </span>
        </div>
      ) : (
        sentence && (
          <div className="flex items-center gap-3 bg-navy-overlay border border-white/10 border-l-4 border-l-victory-gold rounded-lg px-4 py-3">
            <span className="text-[0.6rem] font-bold uppercase tracking-widest text-white/40 font-serif-display whitespace-nowrap">
              Current Goal
            </span>
            <span className="text-sm font-semibold text-white">{sentence}</span>
          </div>
        )
      )}

      {/* Stage pill + persona style line */}
      {(boxer.career_stage || descriptor) && (
        <div className="flex flex-wrap items-center gap-2 mt-3 px-1">
          {boxer.career_stage && (
            <span
              className={`inline-flex items-center px-2.5 py-0.5 rounded-full text-[0.6rem] font-bold uppercase tracking-widest ${STAGE_STYLES[boxer.career_stage] || STAGE_STYLES.rookie}`}
            >
              {boxer.career_stage}
            </span>
          )}
          {descriptor && (
            <span className="text-xs text-white/60 italic font-serif-display">"{descriptor}"</span>
          )}
        </div>
      )}
    </section>
  );
};

export default CareerSection;