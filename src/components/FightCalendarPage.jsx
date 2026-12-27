/**
 * FightCalendarPage (MAT-196)
 *
 * The world fight calendar: upcoming fights across the shared AI-vs-AI circuit
 * and player bookings, grouped by game day. Data comes from GET /world/fights;
 * nothing is invented client-side.
 */

import React from 'react';
import { SkipLink } from './SkipLink';

const FightCalendarPage = () => {
  return (
    <main className="min-h-screen bg-gradient-to-br from-navy-dark to-navy-medium">
      <SkipLink />
      <h1 className="text-xxl font-bold text-white">World Fight Calendar</h1>
    </main>
  );
};

export default FightCalendarPage;