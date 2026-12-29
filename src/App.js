import React, { useState, useEffect } from 'react';
//import './App.css';
import Login from './components/Login';
import Register from './components/Register';
import Dashboard from './components/Dashboard';
import CreateBoxer from './components/CreateBoxer';
import FightDetails from './components/FightDetails';
import Rankings from './components/Rankings';
import FightHistoryPage from './components/FightHistoryPage';
import FightBookingPage from './components/FightBookingPage';
import TrainingPage from './components/TrainingPage';
import BoxerProfile from './components/BoxerProfile';
import BoxersList from './pages/BoxersList'; // MAT-122: New boxer list page
import FightCalendarPage from './components/FightCalendarPage'; // MAT-196: World fight calendar
import NewsPage from './components/NewsPage'; // MAT-202: World news page
import { BrowserRouter, Routes, Route, Navigate } from 'react-router-dom';
import { getToken, setToken, clearToken, getUser } from './utils/auth';

function App() {
  const [currentUser, setCurrentUser] = useState(null);
  const [token, setTokenState] = useState(null);
  const [isLoading, setIsLoading] = useState(true);

  useEffect(() => {
    // Check if user is already logged in
    const storedToken = getToken();
    const storedUser = getUser();
    if (storedToken && storedUser) {
      setTokenState(storedToken);
      setCurrentUser(storedUser);
    }
    setIsLoading(false);
  }, []);

  const handleLogin = (userData, tokenData) => {
    setCurrentUser(userData);
    setTokenState(tokenData);
    // Store token and user using the centralized helper
    setToken(tokenData, userData);
    // Redirect to dashboard after successful login
    window.location.replace('/dashboard');
  };

  const handleLogout = () => {
    setCurrentUser(null);
    setTokenState(null);
    // Clear token and user using the centralized helper
    clearToken();
    window.location.replace('/login');
  };

  const ProtectedRoute = ({ children }) => {
    return currentUser ? children : <Navigate to="/login" replace />;
  };

  if (isLoading) {
    return <div className="loading">Loading...</div>;
  }

  return (
    <div className="app">
      <Routes>
        <Route path="/login" element={<Login onLogin={handleLogin} />} />
        <Route path="/register" element={<Register />} />

        <Route
          path="/dashboard"
          element={
            <ProtectedRoute>
              <Dashboard user={currentUser} onLogout={handleLogout} />
            </ProtectedRoute>
          }
        />

        <Route
          path="/create-boxer"
          element={
            <ProtectedRoute>
              <CreateBoxer user={currentUser} onLogout={handleLogout} />
            </ProtectedRoute>
          }
        />

        {/* Fight Details Page - Theater Mode (no TopBar) */}
        <Route
          path="/fight/:id"
          element={
            <ProtectedRoute>
              <FightDetails />
            </ProtectedRoute>
          }
        />

        {/* Rankings Page (MAT-105) */}
        <Route
          path="/rankings"
          element={
            <ProtectedRoute>
              <Rankings user={currentUser} onLogout={handleLogout} />
            </ProtectedRoute>
          }
        />

        {/* Boxer Profile Page (MAT-148) */}
        <Route
          path="/boxer/:id"
          element={
            <ProtectedRoute>
              <BoxerProfile user={currentUser} onLogout={handleLogout} />
            </ProtectedRoute>
          }
        />

        {/* Fight History Page (MAT-121 quick-win) */}
        <Route
          path="/boxer/:id/fights"
          element={
            <ProtectedRoute>
              <FightHistoryPage user={currentUser} onLogout={handleLogout} />
            </ProtectedRoute>
          }
        />

        {/* Fight Booking Page (MAT-145) */}
        <Route
          path="/boxer/:id/book-fight"
          element={
            <ProtectedRoute>
              <FightBookingPage user={currentUser} onLogout={handleLogout} />
            </ProtectedRoute>
          }
        />

        {/* Training Page (MAT-147) */}
        <Route
          path="/boxer/:id/train"
          element={
            <ProtectedRoute>
              <TrainingPage user={currentUser} onLogout={handleLogout} />
            </ProtectedRoute>
          }
        />

        {/* World Fight Calendar (MAT-196) */}
        <Route
          path="/calendar"
          element={
            <ProtectedRoute>
              <FightCalendarPage user={currentUser} onLogout={handleLogout} />
            </ProtectedRoute>
          }
        />

        {/* World News Page (MAT-202) */}
        <Route
          path="/news"
          element={
            <ProtectedRoute>
              <NewsPage user={currentUser} onLogout={handleLogout} />
            </ProtectedRoute>
          }
        />

        {/* MAT-122: Dedicated Boxers List Page */}
        <Route
          path="/boxers"
          element={
            <ProtectedRoute>
              <BoxersList user={currentUser} onLogout={handleLogout} />
            </ProtectedRoute>
          }
        />

        <Route path="/" element={<Navigate to="/dashboard" replace />} />
      </Routes>
    </div>
  );
}

export default App;
