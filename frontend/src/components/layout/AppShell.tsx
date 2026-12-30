// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { NavLink, Outlet, useLocation, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { LayoutDashboard, Database, Table2, History, GitCompare, Activity, ScrollText, ShieldCheck, Settings, Info, LogOut, Sparkles, Menu, X, DatabaseBackup, Share2, Gauge } from 'lucide-react'
import { useAuth } from '@/hooks/useAuth'
import { hasRole } from '@/lib/roles'
import { useOnboarding } from '@/hooks/useOnboarding'
import { cn } from '@/lib/utils'
import { useMediaQuery } from '@/lib/useMediaQuery'
import CopilotDrawer from '@/components/ai-copilot/CopilotDrawer'
import OnboardingTour from '@/components/onboarding/OnboardingTour'
import LanguageSwitcher from '@/components/layout/LanguageSwitcher'
import ThemeSwitcher from '@/components/layout/ThemeSwitcher'
import UntickedColumnsNotice from '@/components/layout/UntickedColumnsNotice'
import UpdateBanner from '@/components/layout/UpdateBanner'
import { useVersion } from '@/hooks/useVersion'

export default function AppShell() {
  const { t } = useTranslation()
  const { user, logout } = useAuth()
  const navigate = useNavigate()
  const [copilotOpen, setCopilotOpen] = useState(false)
  // Below md the sidebar becomes an off-canvas menu behind a top bar.
  const isDesktop = useMediaQuery('(min-width: 768px)')
  const [menuOpen, setMenuOpen] = useState(false)
  const location = useLocation()
  // key, not pathname: pressing the entry of the page that is already open closes the menu too.
  useEffect(() => setMenuOpen(false), [location.key])
  useEffect(() => {
    if (!menuOpen) return
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && setMenuOpen(false)
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [menuOpen])
  const navHidden = !isDesktop && !menuOpen
  const { status: version } = useVersion()
  const { show: showOnboarding, complete: completeOnboarding } = useOnboarding(user?.username)

  const NAV_ITEMS = [
    { to: '/', label: t('nav.dashboard'), icon: LayoutDashboard, end: true },
    { to: '/databases', label: t('nav.databases'), icon: Database },
    { to: '/schema-manager', label: t('nav.schemaManager'), icon: Table2 },
    { to: '/diff-timeline', label: t('nav.diffTimeline'), icon: History },
    { to: '/drift-view', label: t('nav.driftView'), icon: GitCompare },
    { to: '/system-health', label: t('nav.systemHealth'), icon: Activity },
    ...(hasRole(user, 'admin') ? [{ to: '/audit-log', label: t('nav.auditLog'), icon: ScrollText }] : []),
    { to: '/data-integrity', label: t('nav.dataIntegrity'), icon: ShieldCheck },
    { to: '/statistics', label: t('nav.statistics'), icon: Gauge },
    ...(hasRole(user, 'admin') ? [{ to: '/dumps', label: t('nav.dumps'), icon: DatabaseBackup }] : []),
    // Editors cannot see dumps, but may ask an administrator to share one; admins decide on the Dumps page.
    ...(hasRole(user, 'editor') && !hasRole(user, 'admin') ? [{ to: '/share-requests', label: t('nav.shareRequests'), icon: Share2 }] : []),
    { to: '/settings', label: t('nav.settings'), icon: Settings },
    { to: '/about', label: t('nav.about'), icon: Info },
  ]

  async function handleLogout() {
    await logout()
    navigate('/login', { replace: true })
  }

  return (
    <div className="flex min-h-screen bg-background text-foreground">
      <a
        href="#main-content"
        className="sr-only z-[200] rounded-md bg-primary px-3 py-2 text-sm font-medium text-primary-foreground focus:not-sr-only focus:fixed focus:left-2 focus:top-2"
      >
        {t('a11y.skipToContent')}
      </a>

      {/* Phone/tablet top bar */}
      <header className="fixed inset-x-0 top-0 z-30 flex h-12 items-center gap-3 border-b border-border bg-card px-3 md:hidden">
        <button
          onClick={() => setMenuOpen(true)}
          aria-label={t('a11y.openMenu')}
          aria-expanded={menuOpen}
          aria-controls="app-sidebar"
          className="rounded-md p-1.5 text-foreground hover:bg-muted"
        >
          <Menu size={18} />
        </button>
        <span className="text-sm font-semibold tracking-tight">FinDiff</span>
        <button
          onClick={() => setCopilotOpen(true)}
          aria-label="AI Copilot"
          className="ml-auto rounded-md p-1.5 text-muted-foreground hover:bg-muted hover:text-primary"
        >
          <Sparkles size={18} />
        </button>
      </header>

      {!isDesktop && menuOpen && <div className="fixed inset-0 z-40 bg-black/40 md:hidden" onClick={() => setMenuOpen(false)} aria-hidden="true" />}

      <aside
        id="app-sidebar"
        // Hidden on small screens = off-screen AND inert, so its links are not in the tab order.
        inert={navHidden}
        className={cn(
          'flex w-64 shrink-0 flex-col overflow-y-auto border-r border-border bg-card transition-transform md:sticky md:top-0 md:h-screen md:w-60 md:translate-x-0',
          'fixed inset-y-0 left-0 z-50 md:z-auto',
          navHidden ? '-translate-x-full' : 'translate-x-0',
        )}
      >
        <div className="flex items-center justify-between px-5 py-5">
          <div className="flex items-center gap-2">
            <div className="flex items-center gap-1" aria-hidden="true">
              <span className="h-2 w-2 rounded-full bg-diff-insert" />
              <span className="h-2 w-2 rounded-full bg-diff-update" />
              <span className="h-2 w-2 rounded-full bg-diff-delete" />
            </div>
            <span className="text-sm font-semibold tracking-tight">FinDiff</span>
          </div>
          <button
            onClick={() => setMenuOpen(false)}
            aria-label={t('a11y.closeMenu')}
            className="rounded-md p-1 text-muted-foreground hover:bg-muted md:hidden"
          >
            <X size={16} />
          </button>
          <button
            onClick={() => setCopilotOpen(true)}
            aria-label="AI Copilot"
            title="AI Copilot"
            className="rounded-md p-1 text-muted-foreground hover:bg-muted hover:text-primary"
          >
            <Sparkles size={16} />
          </button>
        </div>

        <nav aria-label={t('a11y.navigation')} className="flex-1 space-y-0.5 px-3">
          {NAV_ITEMS.map(({ to, label, icon: Icon, end }) => (
            <NavLink
              key={to}
              to={to}
              end={end}
              className={({ isActive }) =>
                cn(
                  'flex items-center gap-2.5 rounded-md px-3 py-2 text-sm transition-colors',
                  isActive
                    ? 'bg-primary/10 font-medium text-primary'
                    : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                )
              }
            >
              <Icon size={16} strokeWidth={2} />
              {label}
            </NavLink>
          ))}
        </nav>

        <div className="border-t border-border px-3 py-3">
          <div className="mb-2 flex items-center justify-between gap-2">
            <LanguageSwitcher />
            <ThemeSwitcher />
          </div>
          <div className="mb-2 flex items-center justify-between gap-2 px-3 text-xs text-muted-foreground">
            <span className="truncate">{user?.username}</span>
            {version && version.current && (
              <NavLink to="/about#update" className="shrink-0 hover:text-foreground" title={t('update.versionTitle')}>
                {version.current === 'dev' ? 'dev' : `v${version.current}`}
              </NavLink>
            )}
          </div>
          {version?.update_available && (
            <NavLink to="/about#update" className="mb-2 flex items-center gap-1.5 rounded-md bg-primary/10 px-3 py-1.5 text-xs font-medium text-primary hover:bg-primary/15">
              <Sparkles size={12} aria-hidden="true" />
              {t('update.sidebar', { latest: version.latest })}
            </NavLink>
          )}
          <button
            onClick={handleLogout}
            className="flex w-full items-center gap-2.5 rounded-md px-3 py-2 text-sm text-muted-foreground hover:bg-muted hover:text-foreground"
          >
            <LogOut size={16} strokeWidth={2} />
            {t('nav.signOut')}
          </button>
        </div>
      </aside>

      <main id="main-content" tabIndex={-1} className="min-w-0 flex-1 pt-12 outline-none md:pt-0">
        {version?.update_available && hasRole(user, 'admin') && <UpdateBanner key={version.latest} status={version} />}
        {hasRole(user, 'editor') && <UntickedColumnsNotice />}
        <Outlet />
      </main>

      <CopilotDrawer open={copilotOpen} onClose={() => setCopilotOpen(false)} />

      {showOnboarding && <OnboardingTour onDone={completeOnboarding} />}
    </div>
  )
}
