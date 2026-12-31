/**
 * Shared boxer display helpers — avatar emoji + level tier.
 *
 * Extracted from BoxerCard so the fight-booking "Tale of the Tape" card
 * renders the same avatar/tier treatment as roster cards.
 */

/**
 * Generate consistent avatar emoji based on name hash.
 * Same name always yields the same avatar across the app.
 */
export const getAvatarEmoji = (name) => {
  const avatars = ['🥊', '💪', '🏆', '⚡', '🔥', '🛡️', '🎯', '😤'];
  if (!name) return avatars[0];
  let hash = 0;
  for (let i = 0; i < name.length; i++) {
    hash = ((hash << 5) - hash) + name.charCodeAt(i);
    hash |= 0;
  }
  return avatars[Math.abs(hash) % avatars.length];
};

/**
 * Calculate level tier for badge styling (1-5, champion at 5).
 */
export const getLevelTier = (level) => {
  if (!level || level < 1) return 1;
  if (level <= 10) return 1;
  if (level <= 25) return 2;
  if (level <= 50) return 3;
  if (level <= 100) return 4;
  return 5; // Champion tier
};

export default { getAvatarEmoji, getLevelTier };