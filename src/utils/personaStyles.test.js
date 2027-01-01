/**
 * Persona style descriptor tests (MAT-208)
 *
 * The descriptor table is the contract: every seeded archetype maps to a fixed
 * phrase; unknown archetypes fall back to a trait-dominance phrase.
 */

import { personaStyleDescriptor } from './personaStyles';

const traits = (aggression, discipline, ambition, caution) => ({
  aggression,
  discipline,
  ambition,
  caution,
});

describe('personaStyleDescriptor', () => {
  it('maps every seeded archetype to its fixed phrase', () => {
    const table = [
      ['Brawler', 'Devastating puncher who lives in the pocket'],
      ['Technician', 'Precision boxer who out-thinks everyone'],
      ['Tank', 'Immovable wall who breaks them first'],
      ['Glass Cannon', 'All-out attacker with nothing to lose'],
      ['All-Rounder', 'Complete fighter with no weak side'],
      ['Counterpuncher', 'Patient hunter who waits for the mistake'],
      ['Speedster', 'Blistering hands and feet in equal measure'],
      ['Warrior', 'Fights with heart and finishes everything'],
      ['Defensive Specialist', 'Elusive master of the sweet science'],
      ['Pressure Fighter', 'Relentless force who never stops coming'],
    ];

    for (const [archetype, phrase] of table) {
      expect(personaStyleDescriptor({ archetype, ...traits(50, 50, 50, 50) })).toBe(phrase);
    }
  });

  it('falls back to a trait-dominance phrase for unknown archetypes', () => {
    expect(personaStyleDescriptor({ archetype: 'Mystic', ...traits(80, 20, 30, 10) }))
      .toBe('Aggressive style');
    expect(personaStyleDescriptor({ archetype: 'Mystic', ...traits(10, 70, 30, 20) }))
      .toBe('Disciplined style');
    expect(personaStyleDescriptor({ archetype: 'Mystic', ...traits(20, 30, 90, 10) }))
      .toBe('Ambitious style');
    expect(personaStyleDescriptor({ archetype: 'Mystic', ...traits(15, 20, 25, 85) }))
      .toBe('Cautious style');
  });

  it('uses trait dominance when the archetype field is missing', () => {
    expect(personaStyleDescriptor({ ...traits(20, 30, 90, 10) })).toBe('Ambitious style');
  });

  it('returns an empty string for a null or missing persona', () => {
    expect(personaStyleDescriptor(null)).toBe('');
    expect(personaStyleDescriptor(undefined)).toBe('');
  });

  it('handles missing trait values without crashing (treats them as zero)', () => {
    expect(personaStyleDescriptor({ archetype: 'Brawler' }))
      .toBe('Devastating puncher who lives in the pocket');
    expect(personaStyleDescriptor({ archetype: 'Mystic' })).toBe('Aggressive style');
  });
});