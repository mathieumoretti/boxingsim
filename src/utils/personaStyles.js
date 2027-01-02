/**
 * Persona style descriptors (MAT-208)
 *
 * Deterministic one-line style descriptor derived from a persona record:
 * the seeded archetype maps to a fixed phrase; unknown or missing archetypes
 * fall back to the dominant trait. No freeform text — every output string is
 * one of the fixed values below, so the UI never invents narrative (MAT-208
 * acceptance criterion).
 */

// Archetype phrases — keyed by the exact names in internal/seeding/archetypes.go.
const ARCHETYPE_PHRASES = {
  'Brawler': 'Devastating puncher who lives in the pocket',
  'Technician': 'Precision boxer who out-thinks everyone',
  'Tank': 'Immovable wall who breaks them first',
  'Glass Cannon': 'All-out attacker with nothing to lose',
  'All-Rounder': 'Complete fighter with no weak side',
  'Counterpuncher': 'Patient hunter who waits for the mistake',
  'Speedster': 'Blistering hands and feet in equal measure',
  'Warrior': 'Fights with heart and finishes everything',
  'Defensive Specialist': 'Elusive master of the sweet science',
  'Pressure Fighter': 'Relentless force who never stops coming',
};

// Trait-dominance fallback phrases, checked in this order when the highest
// trait wins ties.
const TRAIT_PHRASES = [
  ['aggression', 'Aggressive style'],
  ['discipline', 'Disciplined style'],
  ['ambition', 'Ambitious style'],
  ['caution', 'Cautious style'],
];

/**
 * Returns the deterministic style descriptor for a persona record.
 * @param {Object|null} persona - { archetype, aggression, discipline, ambition, caution }
 * @returns {string} Fixed phrase; '' when the persona is null/undefined.
 */
export function personaStyleDescriptor(persona) {
  if (!persona) return '';

  const phrase = ARCHETYPE_PHRASES[persona.archetype];
  if (phrase) return phrase;

  // Unknown/missing archetype: pick the highest trait (ties resolve by
  // TRAIT_PHRASES order). Missing traits count as zero.
  let bestTrait = TRAIT_PHRASES[0][0];
  for (const [trait] of TRAIT_PHRASES) {
    if ((persona[trait] || 0) > (persona[bestTrait] || 0)) {
      bestTrait = trait;
    }
  }
  return TRAIT_PHRASES.find(([trait]) => trait === bestTrait)[1];
}

export default personaStyleDescriptor;