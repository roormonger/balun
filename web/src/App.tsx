import { Navigate, NavLink, Route, Routes } from 'react-router'
import Settings from './pages/Settings'
import Jobs from './pages/Jobs'
import Profiles from './pages/Profiles'
import Health from './pages/Health'
import RequestLog from './pages/RequestLog'

const links = [
  { to: '/', label: 'Jobs', end: true },
  { to: '/profiles', label: 'Profiles' },
  { to: '/log', label: 'Request log' },
  { to: '/health', label: 'Health' },
  { to: '/settings', label: 'Settings' },
]

export default function App() {
  return (
    <div className="min-h-screen">
      <header className="border-b border-separator bg-surface">
        <div className="flex h-14 items-center gap-8 px-6">
          <span className="text-base font-semibold">Holy Transcode</span>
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
        </div>
      </header>
      <main className="px-6 py-6">
        <Routes>
          <Route path="/" element={<Jobs />} />
          <Route path="/profiles" element={<Profiles />} />
          <Route path="/settings" element={<Settings />} />
          <Route path="/clients" element={<Navigate to="/settings" replace />} />
          <Route path="/log" element={<RequestLog />} />
          <Route path="/health" element={<Health />} />
          <Route path="*" element={<p className="text-muted">Page not found.</p>} />
        </Routes>
      </main>
    </div>
  )
}
