import React, { useState, useEffect, useRef } from 'react';
import { useParams, useNavigate } from 'react-router-dom';
import TopBar from './TopBar';
import { SkipLink } from './SkipLink';
import OpponentList from './OpponentList.jsx';
import PageLayout from './PageLayout';
import { Badge } from './ui';
import { fetchBestMatch } from '../api/opponents';
import { bookFight } from '../api/fights';
import { ErrorDisplay } from './ErrorDisplay';
import { getUserErrorMessage } from '../utils/errorMessages';
import { getAvatarEmoji, getLevelTier } from '../utils/boxerDisplay';
import { API_BASE_URL, authenticatedFetch, getUser } from '../utils/auth';

/**
 * FightBookingPage - Dedicated page for booking fights (MAT-145)
 *
 * Migrates FightBooking from modal to dedicated page at /boxer/:id/book-fight.
 * "Tale of the Tape" confirm flow: selecting an opponent arms a sticky VS
 * bar so Book Fight is always one tap away, never buried below the fold.
 * Booking success morphs into the boxer profile via the View Transitions API
 * (graceful fallback: instant navigation).
 */

const LEVEL_TIER_STYLES = {
  1: 'from-slate-400 to-slate-500',
  2: 'from-blue-400 to-blue-600',
  3: 'from-primary to-primary-dark',
  4: 'from-victory-gold to-warning',
  5: 'from-yellow-300 via-warning to-orange-500',
};

/** One corner of the tale-of-the-tape: avatar, name, level, combat stats. */
const TaleCorner = ({ boxer, side, score }) => {
  const tier = getLevelTier(boxer?.level);
  const stats = [
    { label: 'STR', value: boxer?.strength ?? 0, color: 'text-strength' },
    { label: 'DEF', value: boxer?.defense ?? 0, color: 'text-defense' },
    { label: 'AGI', value: boxer?.agility ?? 0, color: 'text-agility' },
  ];

  return (
    <div className={`flex items-center gap-3 min-w-0 ${side === 'right' ? 'flex-row-reverse text-right' : ''}`}>
      <div className="relative flex-shrink-0">
        <div className={`w-12 h-12 rounded-full bg-gradient-to-br ${LEVEL_TIER_STYLES[tier]} flex items-center justify-center text-xl shadow-[0_2px_10px_rgba(0,0,0,0.4)]`} aria-hidden="true">
          {getAvatarEmoji(boxer?.name)}
        </div>
        {score != null && (
          <div className={`absolute -bottom-1 left-1/2 -translate-x-1/2 px-1.5 py-px rounded-full text-[0.6rem] font-bold leading-tight ${side === 'left' ? 'bg-primary text-white' : 'bg-victory-gold text-black'}`}>
            {Math.round(score * 100)}%
          </div>
        )}
      </div>
      <div className="min-w-0">
        <p className="m-0 text-sm font-bold text-white truncate max-w-[11rem]">{boxer?.name || '—'}</p>
        <div className={`flex gap-2 mt-0.5 ${side === 'right' ? 'justify-end' : ''}`}>
          {stats.map((s) => (
            <span key={s.label} className="text-[0.65rem] font-semibold text-white/60">
              <span className={s.color}>{s.label}</span> {Math.round(s.value)}
            </span>
          ))}
        </div>
      </div>
    </div>
  );
};

const FightBookingPage = ({ user, onLogout }) => {
  const { id } = useParams(); // boxerId from URL
  const navigate = useNavigate();

  const [boxer, setBoxer] = useState(null);
  const [isLoadingBoxer, setIsLoadingBoxer] = useState(true);
  const [boxerError, setBoxerError] = useState(null);

  const [selectedOpponent, setSelectedOpponent] = useState(null);
  const [filters, setFilters] = useState({
    levelRange: 3, // ±3 levels by default
    aiOnly: false,
    minHealth: 30,
    limit: 50
  });
  const [isBooking, setIsBooking] = useState(false);
  const [bookingError, setBookingError] = useState('');
  const [matchValidation, setMatchValidation] = useState(null);
  const [currentUser, setCurrentUser] = useState(null);
  const confirmBarRef = useRef(null);

  // Load boxer data
  useEffect(() => {
    if (id) {
      loadBoxer();
    }

    // Get user from props or localStorage
    const currentUserData = user || getUser();
    setCurrentUser(currentUserData);
  }, [id, user]);

  // Load best match recommendation on mount
  useEffect(() => {
    if (boxer?.id) {
      loadBestMatch();
    }
  }, [boxer]);

  const loadBoxer = async () => {
    setIsLoadingBoxer(true);
    setBoxerError(null);

    try {
      const response = await authenticatedFetch(`${API_BASE_URL}/boxers/${id}`, { method: 'GET' });

      if (!response.ok) {
        const errorData = await response.json();
        throw new Error(errorData.error || 'Failed to load boxer');
      }

      const data = await response.json();
      setBoxer(data);
    } catch (err) {
      console.error('[FightBookingPage] Error loading boxer:', err);
      setBoxerError(err.message || 'Failed to load boxer details');
    } finally {
      setIsLoadingBoxer(false);
    }
  };

  const loadBestMatch = async () => {
    try {
      const data = await fetchBestMatch(boxer.id);
      // Pre-select the best match if available — arms the confirm bar immediately
      if (data) {
        setSelectedOpponent({
          opponent: data.opponent,
          score: data.score,
          reasoning: data.score?.reasoning || ''
        });
      }
    } catch (err) {
      // Silently fail - best match is optional enhancement
    }
  };

  const handleSelectOpponent = (opportunity) => {
    setSelectedOpponent(opportunity);
    setBookingError('');
    validateMatch(opportunity.opponent.boxer.id);
  };

  const validateMatch = async (opponentId) => {
    try {
      // Validation is optional - don't block booking
      // Using bookFight API which does validation internally
    } catch (err) {
      // Validation is optional - don't block booking
    }
  };

  const handleBookFight = async () => {
    if (!selectedOpponent || !boxer || isBooking) return;

    setIsBooking(true);
    setBookingError('');

    const goToList = () => navigate(id ? `/boxer/${id}` : '/boxers');

    // View Transitions morph into the profile when supported; instant nav otherwise.
    const transitionToProfile = () => {
      if (typeof document !== 'undefined' && document.startViewTransition) {
        document.startViewTransition(() => {
          navigate(id ? `/boxer/${id}` : '/boxers');
        });
      } else {
        goToList();
      }
    };

    try {
      await bookFight(boxer.id, {
        opponent_id: selectedOpponent.opponent.boxer.id
      });

      transitionToProfile();
    } catch (err) {
      // Surface the failure IN the confirm bar — right where the user clicked.
      const errorMessage = getUserErrorMessage(err, 'fightBooking', {
        boxerName: boxer.name,
        opponentName: selectedOpponent.opponent.boxer.name
      });
      console.error('[FightBookingPage] Error booking fight:', err);
      setBookingError(errorMessage);
      // Nudge attention to the bar (it may be below the fold on small screens)
      confirmBarRef.current?.scrollIntoView({ behavior: 'smooth', block: 'end' });
    } finally {
      setIsBooking(false);
    }
  };

  const handleFilterChange = (filterKey, value) => {
    setFilters(prev => ({ ...prev, [filterKey]: value }));
    // Reset selection when filters change
    setSelectedOpponent(null);
    setMatchValidation(null);
  };

  const getLevelRangeMin = () => boxer && Math.max(1, boxer.level - filters.levelRange);
  const getLevelRangeMax = () => boxer && (boxer.level + filters.levelRange);

  const hasWarnings = matchValidation && (
    matchValidation.warnings && matchValidation.warnings.length > 0
  );

  // Loading state for boxer data
  if (isLoadingBoxer) {
    return (
      <>
        <SkipLink targetId="booking-content" />
        <TopBar currentUser={user} onLogout={onLogout} />
        <PageLayout
          onBack={() => navigate('/dashboard')}
          backButtonLabel="← Back to Dashboard"
        >
          <main id="booking-content" className="max-w-6xl mx-auto px-4 sm:px-6 lg:px-8 py-8 focus:outline-none" tabIndex="-1">
            <div className="flex flex-col items-center justify-center py-20">
              <div className="w-12 h-12 border-4 border-primary/30 border-t-primary rounded-full animate-spin mb-4"></div>
              <p className="text-base text-white/60">Loading boxer details...</p>
            </div>
          </main>
        </PageLayout>
      </>
    );
  }

  // Error state for boxer data
  if (boxerError || !boxer) {
    return (
      <>
        <SkipLink targetId="booking-content" />
        <TopBar currentUser={user} onLogout={onLogout} />
        <PageLayout
          onBack={() => navigate('/dashboard')}
          backButtonLabel="← Back to Dashboard"
        >
          <main id="booking-content" className="max-w-6xl mx-auto px-4 sm:px-6 lg:px-8 py-8 focus:outline-none" tabIndex="-1">
            <ErrorDisplay
              error={boxerError || 'Boxer not found'}
              onRetry={loadBoxer}
              title="Failed to Load Boxer"
              icon={true}
            />
          </main>
        </PageLayout>
      </>
    );
  }

  const opponentBoxer = selectedOpponent?.opponent?.boxer || null;
  const matchScore = selectedOpponent?.score?.overall_score ?? null;

  return (
    <>
      <SkipLink targetId="booking-content" />
      <TopBar currentUser={user} onLogout={onLogout} />
      <PageLayout
        variant="fight-booking-page"
        onBack={() => navigate(id ? `/boxer/${id}` : '/boxers')}
        backButtonLabel="← Back to Profile"
      >
        {/* Main Content — bottom padding reserves room for the sticky confirm bar */}
        <main id="booking-content" className="max-w-6xl mx-auto px-4 sm:px-6 lg:px-8 py-8 pb-36 focus:outline-none" tabIndex="-1">
          {/* Boxer Summary (Header Info) */}
          <header className="bg-gradient-to-br from-white/10 to-white/5 border border-white/10 rounded-xl p-6 mb-6 text-white" aria-label="Fighter information">
            <h1 className="text-3xl font-bold m-0">{boxer.name}</h1>
            <div className="flex flex-wrap items-center gap-4 mt-3">
              {/* Migrated to Badge component (MAT-154) */}
              <Badge variant="level" size="md">Level {boxer.level}</Badge>
              <div className="flex items-center gap-3 text-sm font-semibold">
                <span className="text-strength" title="Strength">STR {Math.round(boxer.strength || 0)}</span>
                <span className="text-defense" title="Defense">DEF {Math.round(boxer.defense || 0)}</span>
                <span className="text-agility" title="Agility">AGI {Math.round(boxer.agility || 0)}</span>
              </div>
              <span className="text-sm font-semibold text-white/60">
                Record {boxer.wins || 0}-{boxer.losses || 0}-{boxer.draws || 0}
              </span>
            </div>
          </header>

        {/* Filter Controls */}
        <section aria-label="Opponent filters" className="bg-gradient-to-br from-white/10 to-white/5 rounded-xl p-6 border border-white/10 mb-6">
          <fieldset className="mb-5 pb-5 border-b border-white/10">
            <legend className="text-sm font-semibold text-white/80 mb-3">Level Range: {getLevelRangeMin()}-{getLevelRangeMax()}</legend>
            <input
              type="range"
              min="0"
              max="10"
              value={filters.levelRange}
              onChange={(e) => handleFilterChange('levelRange', parseInt(e.target.value))}
              className="w-full h-2 bg-white/15 rounded-lg appearance-none cursor-pointer accent-primary-light"
              aria-label="Set level range for opponent matching"
            />
            <div className="flex justify-between mt-2 text-xs font-semibold text-white/50">
              <span>0</span>
              <span>5</span>
              <span>10+</span>
            </div>
          </fieldset>

          <div className="flex flex-wrap gap-4" role="group" aria-label="Filter options">
            <label className="inline-flex items-center gap-2 cursor-pointer group">
              <input
                type="checkbox"
                checked={filters.aiOnly}
                onChange={(e) => handleFilterChange('aiOnly', e.target.checked)}
                className="w-4 h-4 accent-primary-light cursor-pointer"
              />
              <span className="text-sm font-semibold text-white/80 group-hover:text-white transition-colors">AI Fighters Only</span>
            </label>

            <label className="inline-flex items-center gap-2 cursor-pointer group">
              <input
                type="checkbox"
                checked={filters.minHealth >= 80}
                onChange={(e) => handleFilterChange('minHealth', e.target.checked ? 80 : 30)}
                className="w-4 h-4 accent-primary-light cursor-pointer"
              />
              <span className="text-sm font-semibold text-white/80 group-hover:text-white transition-colors">Excellent Health Only</span>
            </label>
          </div>
        </section>

        {/* Match Validation Warnings */}
        {hasWarnings && matchValidation && (
          <div role="alert" className="bg-amber-500/10 border border-amber-400/30 rounded-lg p-4 mb-6">
            <h4 className="m-0 mb-2 text-base font-semibold text-amber-200">⚠️ Match Concerns:</h4>
            <ul className="m-0 space-y-1 list-disc list-inside text-sm text-amber-200/90">
              {matchValidation.warnings.map((warning, idx) => (
                <li key={idx}>{warning}</li>
              ))}
            </ul>
          </div>
        )}

        {/* Opponent Selection */}
        <section aria-label="Opponent selection" className="mb-6">
          <OpponentList
            boxerId={boxer.id}
            boxer={boxer}
            filters={filters}
            onSelectOpponent={handleSelectOpponent}
            selectedOpponentId={opponentBoxer?.id}
          />
        </section>
        </main>

        {/* ── Sticky Tale of the Tape confirm bar ───────────────────────────
            Always within reach: shows the live matchup once an opponent is
            selected (best match auto-arms it), and surfaces booking errors
            right where the user clicked. */}
        <div
          ref={confirmBarRef}
          className="fixed bottom-0 inset-x-0 z-30 border-t border-white/10 bg-navy-dark/95 backdrop-blur-md shadow-[0_-8px_30px_rgba(0,0,0,0.5)]"
          role="region"
          aria-label="Fight confirmation"
        >
          <div className="max-w-6xl mx-auto px-4 sm:px-6 lg:px-8 py-4">
            {bookingError && (
              <div className="mb-3" role="alert">
                <ErrorDisplay error={bookingError} variant="compact" icon={true} />
              </div>
            )}

            <div className="flex flex-col sm:flex-row items-stretch sm:items-center gap-4">
              {/* Tale of the tape */}
              <div className="flex-1 flex items-center justify-between gap-3 min-w-0">
                {opponentBoxer ? (
                  <>
                    <TaleCorner boxer={boxer} side="left" />
                    <span className="flex-shrink-0 text-victory-gold font-black text-lg italic tracking-tight select-none" aria-hidden="true">VS</span>
                    <TaleCorner boxer={opponentBoxer} side="right" score={matchScore} />
                  </>
                ) : (
                  <p className="m-0 text-sm font-semibold text-white/50 w-full text-center sm:text-left">
                    Select an opponent to arm the confirm bar — your best match is one tap away.
                  </p>
                )}
              </div>

              {/* Confirm */}
              <button
                className={`flex-shrink-0 w-full sm:w-auto py-3 px-8 text-base font-bold rounded-lg border-none transition-all duration-150 focus-visible:outline focus-visible:outline-2 focus-visible:outline-victory-gold focus-visible:outline-offset-2 ${
                  !opponentBoxer || isBooking
                    ? 'bg-white/10 text-white/40 cursor-not-allowed'
                    : 'bg-gradient-to-br from-danger-bright to-danger text-white cursor-pointer hover:from-danger hover:to-danger-dark hover:-translate-y-0.5 hover:shadow-[0_4px_16px_rgba(239,68,68,0.45)] active:translate-y-0'
                }`}
                onClick={handleBookFight}
                disabled={!opponentBoxer || isBooking}
              >
                {isBooking ? (
                  <span className="flex items-center justify-center gap-2">
                    <span className="w-4 h-4 border-2 border-white/30 border-t-white rounded-full animate-spin"></span>
                    Booking...
                  </span>
                ) : (
                  `Book Fight${opponentBoxer ? ` vs ${opponentBoxer.name}` : ''}`
                )}
              </button>
            </div>
          </div>
        </div>
      </PageLayout>
    </>
  );
};

export default FightBookingPage;