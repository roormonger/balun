import { Button, Spinner } from '@heroui/react'
import { useCallback, useEffect, useState } from 'react'
import { Link, Navigate, NavLink, Route, Routes } from 'react-router'
import { api, AUTH_REQUIRED_EVENT, type AuthStatus } from './api'
import Health from './pages/Health'
import Dashboard from './pages/Dashboard'
import logo from './assets/logo.png'
import Login from './pages/Login'
import Profiles from './pages/Profiles'
import RequestLog from './pages/RequestLog'
import Settings from './pages/Settings'

const links = [
  { to: '/', label: 'Dashboard', end: true },
  { to: '/profiles', label: 'Profiles' },
  { to: '/log', label: 'Request log' },
  { to: '/health', label: 'Health' },
  { to: '/settings', label: 'Settings' },
]

// Asks the server whether a sign-in is needed, and notices when a session ends.
function useAuth() {
  const [status, setStatus] = useState<AuthStatus | null>(null)
  const refresh = useCallback(async () => {
    try {
      setStatus(await api<AuthStatus>('GET', '/auth/status'))
    } catch {
      // the server is not answering: keep what we know
    }
  }, [])
  useEffect(() => {
    void refresh()
    const onEnded = () => void refresh()
    window.addEventListener(AUTH_REQUIRED_EVENT, onEnded)
    return () => window.removeEventListener(AUTH_REQUIRED_EVENT, onEnded)
  }, [refresh])
  return { status, setStatus, refresh }
}

export default function App() {
  const { status, setStatus, refresh } = useAuth()

  if (!status) {
    return (
      <div className="p-6">
        <Spinner />
      </div>
    )
  }
  if (status.required && !status.authenticated) return <Login onSignedIn={setStatus} />

  async function logout() {
    await api('POST', '/auth/logout').catch(() => undefined)
    await refresh()
  }

  return (
    <div className="min-h-screen">
      <header className="border-b border-separator bg-surface">
        <div className="flex h-14 items-center gap-8 px-6">
          <span className="flex items-center gap-2 text-base font-semibold">
            <img src={logo} alt="" className="size-8" />
            Balun
          </span>
          <nav className="flex gap-1">
            {links.map((l) => (
              <NavLink
                key={l.to}
                to={l.to}
                end={l.end}
                className={({ isActive }) =>
                  'rounded-lg px-3 py-1.5 text-sm transition-colors ' +
                  (isActive ? 'bg-default text-foreground' : 'text-muted hover:text-foreground')
                }
              >
                {l.label}
              </NavLink>
            ))}
          </nav>
          {status.required && (
            <Button className="ml-auto" size="sm" variant="ghost" onPress={logout}>
              Sign out
            </Button>
          )}
        </div>
      </header>
      {!status.required && (
        <div className="border-b border-warning bg-warning/10 px-6 py-2 text-sm">
          The GUI has no password: anyone who can reach this port can change settings and replace files.{' '}
          <Link className="text-accent underline" to="/settings">
            Set a password in Settings
          </Link>
          .
        </div>
      )}
      <main className="px-6 py-6">
        <Routes>
          <Route path="/" element={<Dashboard />} />
          <Route path="/profiles" element={<Profiles />} />
          <Route path="/settings" element={<Settings onAuthChange={refresh} authRequired={status.required} />} />
          <Route path="/clients" element={<Navigate to="/settings" replace />} />
          <Route path="/log" element={<RequestLog />} />
          <Route path="/health" element={<Health />} />
          <Route path="*" element={<p className="text-muted">Page not found.</p>} />
        </Routes>
      </main>
    </div>
  )
}
