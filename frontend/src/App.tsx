// SPDX-License-Identifier: AGPL-3.0-only

import type { ReactElement } from 'react'
import { BrowserRouter, Routes, Route, Navigate, useLocation } from 'react-router-dom'
import { AuthProvider, useAuth } from '@/hooks/useAuth'
import AppShell from '@/components/layout/AppShell'
import LoginPage from '@/pages/LoginPage'
import ChangePasswordPage from '@/pages/ChangePasswordPage'
import DashboardPage from '@/pages/DashboardPage'
import DatabasesPage from '@/pages/DatabasesPage'
import SchemaManagerPage from '@/pages/SchemaManagerPage'
import DiffTimelinePage from '@/pages/DiffTimelinePage'
import DriftViewPage from '@/pages/DriftViewPage'
import SystemHealthPage from '@/pages/SystemHealthPage'
import AuditLogPage from '@/pages/AuditLogPage'
import DataIntegrityPage from '@/pages/DataIntegrityPage'
import StatisticsPage from '@/pages/StatisticsPage'
import SettingsPage from '@/pages/SettingsPage'
import AboutPage from '@/pages/AboutPage'
import DumpsPage from '@/pages/DumpsPage'
import SharedDumpPage from '@/pages/SharedDumpPage'
import ShareRequestsPage from '@/pages/ShareRequestsPage'
import NotFoundPage from '@/pages/NotFoundPage'

function RequireAuth({ children }: { children: ReactElement }) {
  const { user, loading, expired } = useAuth()
  const location = useLocation()
  if (loading) return null
  // After an expired session, signing in again returns to the same page.
  if (!user) return <Navigate to="/login" replace state={expired ? { from: location.pathname + location.search } : undefined} />
  // A temporary (admin-issued) password must be replaced before anything
  // else in the app is reachable.
  if (user.must_change_password && location.pathname !== '/change-password') {
    return <Navigate to="/change-password" replace />
  }
  return children
}

function LoginRoute() {
  const { user, loading } = useAuth()
  const from = (useLocation().state as { from?: string } | null)?.from ?? '/'
  if (loading) return null
  return user ? <Navigate to={from} replace /> : <LoginPage />
}

function Routed() {
  return (
    <Routes>
      {/* Public: opened by people without an account; the link itself is the credential. */}
      <Route path="/shared/:token" element={<SharedDumpPage />} />
      <Route path="/login" element={<LoginRoute />} />
      <Route
        path="/change-password"
        element={
          <RequireAuthNoForceCheck>
            <ChangePasswordPage />
          </RequireAuthNoForceCheck>
        }
      />
      <Route
        element={
          <RequireAuth>
            <AppShell />
          </RequireAuth>
        }
      >
        <Route path="/" element={<DashboardPage />} />
        <Route path="/databases" element={<DatabasesPage />} />
        <Route path="/schema-manager" element={<SchemaManagerPage />} />
        <Route path="/diff-timeline" element={<DiffTimelinePage />} />
        <Route path="/drift-view" element={<DriftViewPage />} />
        <Route path="/system-health" element={<SystemHealthPage />} />
        <Route path="/audit-log" element={<AuditLogPage />} />
        <Route path="/data-integrity" element={<DataIntegrityPage />} />
        <Route path="/statistics" element={<StatisticsPage />} />
        <Route path="/dumps" element={<DumpsPage />} />
        <Route path="/share-requests" element={<ShareRequestsPage />} />
        <Route path="/settings" element={<SettingsPage />} />
        <Route path="/about" element={<AboutPage />} />
        <Route path="*" element={<NotFoundPage />} />
      </Route>
    </Routes>
  )
}

// The change-password route must be reachable precisely when RequireAuth
// would otherwise redirect to it — a plain RequireAuth would loop.
function RequireAuthNoForceCheck({ children }: { children: ReactElement }) {
  const { user, loading } = useAuth()
  if (loading) return null
  if (!user) return <Navigate to="/login" replace />
  return children
}

export default function App() {
  return (
    <BrowserRouter>
      <AuthProvider>
        <Routed />
      </AuthProvider>
    </BrowserRouter>
  )
}
