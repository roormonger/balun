import { NavLink, Route, Routes } from 'react-router'
import Clients from './pages/Clients'
import Jobs from './pages/Jobs'
import ProfileEditor from './pages/ProfileEditor'
import Profiles from './pages/Profiles'
import Health from './pages/Health'
import RequestLog from './pages/RequestLog'

const links = [
  { to: '/', label: 'Jobs', end: true },
  { to: '/profiles', label: 'Profiles' },
  { to: '/clients', label: 'Download clients' },
  { to: '/log', label: 'Request log' },
  { to: '/health', label: 'Health' },
]

export default function App() {
  return (
    <div className="min-h-screen">
      <header className="border-b border-separator bg-surface">
        <div className="mx-auto flex h-14 max-w-6xl items-center gap-8 px-5">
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
      <main className="mx-auto max-w-6xl px-5 py-6">
        <Routes>
          <Route path="/" element={<Jobs />} />
          <Route path="/profiles" element={<Profiles />} />
          <Route path="/profiles/:id" element={<ProfileEditor />} />
          <Route path="/clients" element={<Clients />} />
          <Route path="/log" element={<RequestLog />} />
          <Route path="/health" element={<Health />} />
          <Route path="*" element={<p className="text-muted">Page not found.</p>} />
        </Routes>
      </main>
    </div>
  )
}
