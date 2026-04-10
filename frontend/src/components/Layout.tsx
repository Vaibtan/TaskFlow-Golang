import type { PropsWithChildren } from 'react'
import { Link, useLocation, useNavigate } from 'react-router-dom'

import { useSession } from '../features/auth/session'
import { useTheme } from '../app/theme'

export function Layout({ children }: PropsWithChildren) {
  const { user, logout } = useSession()
  const { theme, toggleTheme } = useTheme()
  const navigate = useNavigate()
  const location = useLocation()

  function handleLogout() {
    logout()
    navigate('/login')
  }

  return (
    <div className="min-h-screen bg-[var(--bg)] text-[var(--text)]">
      <div className="mx-auto flex min-h-screen max-w-7xl flex-col px-4 py-5 sm:px-6 lg:px-8">
        <header className="mb-6 rounded-[28px] border border-[var(--border)] bg-[var(--surface)] px-5 py-4 shadow-lg shadow-slate-950/5">
          <div className="flex flex-col gap-4 md:flex-row md:items-center md:justify-between">
            <div>
              <Link to="/projects" className="font-display text-2xl font-semibold text-[var(--text-strong)]">
                TaskFlow
              </Link>
              <p className="text-sm text-[var(--text-muted)]">
                Clean task operations with real permissions and visible system state.
              </p>
            </div>
            <div className="flex flex-wrap items-center gap-3">
              <span className="rounded-full bg-[var(--accent-soft)] px-3 py-1 text-sm text-[var(--text-strong)]">
                {user?.name}
              </span>
              <button type="button" className="button-secondary" onClick={toggleTheme}>
                {theme === 'light' ? 'Dark mode' : 'Light mode'}
              </button>
              <button type="button" className="button-secondary" onClick={handleLogout}>
                Logout
              </button>
            </div>
          </div>
          <div className="mt-4 flex gap-3 text-sm">
            <Link
              to="/projects"
              className={`rounded-full px-3 py-1.5 transition ${
                location.pathname.startsWith('/projects')
                  ? 'bg-[var(--accent)] text-white'
                  : 'bg-[var(--panel)] text-[var(--text-muted)] hover:text-[var(--text-strong)]'
              }`}
            >
              Projects
            </Link>
          </div>
        </header>
        <main className="flex-1">{children}</main>
      </div>
    </div>
  )
}
