import { Alert, Button, Card, toast } from '@heroui/react'
import { useState } from 'react'
import { api, errMsg, formatBytes, type ProfilesView, type StatsResponse } from '../api'
import { JobBoard } from '../components/JobBoard'
import { ManualJobModal } from '../components/ManualJobModal'
import { RecentTranscodes } from '../components/RecentTranscodes'
import { usePoll } from '../usePoll'

export default function Dashboard() {
  const { data: pv } = usePoll<ProfilesView>('/profiles')
  const profiles = pv?.profiles ?? []
  const [modal, setModal] = useState({ open: false, key: 0 })
  const [queuedAt, setQueuedAt] = useState(0)
  return (
    <div className="flex flex-col gap-8">
      <h1 className="text-xl font-semibold">Dashboard</h1>
      <div className="grid items-stretch gap-4 lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
        <RecentTranscodes />
        <StatCards canAdd={profiles.length > 0} onAdd={() => setModal((m) => ({ open: true, key: m.key + 1 }))} />
      </div>
      <JobBoard queuedAt={queuedAt} />
      <ManualJobModal
        isOpen={modal.open}
        onClose={() => setModal((m) => ({ ...m, open: false }))}
        profiles={profiles}
        formKey={modal.key}
        onQueued={() => setQueuedAt(Date.now())}
      />
    </div>
  )
}

// App-wide totals since the start. They keep counting when finished jobs are cleared.
function StatCards({ canAdd, onAdd }: { canAdd: boolean; onAdd: () => void }) {
  const { data } = usePoll<StatsResponse>('/stats', 5000)
  const n = (v: number | undefined) => (v === undefined ? '…' : v.toLocaleString())
  const rows: [string, string][] = [
    ['Files processed', n(data?.files)],
    ['Space saved', data ? (data.bytesSaved < 0 ? '−' : '') + formatBytes(Math.abs(data.bytesSaved)) : '…'],
    ['Movies', n(data?.movies)],
    ['TV episodes', n(data?.shows)],
    ['From torrents', n(data?.torrents)],
    ['From Usenet', n(data?.nzbs)],
    ['Audio tracks removed', n(data?.audioRemoved)],
    ['Subtitle tracks removed', n(data?.subsRemoved)],
  ]
  return (
    <Card className="h-full">
      <Card.Content className="flex h-full min-h-[22rem] flex-col gap-4">
        <span className="text-sm text-muted">Controls</span>
        <div className="grid grid-cols-2 items-start gap-x-4 gap-y-5">
          <JobsAtOnce />
          <div className="flex flex-col items-start gap-1">
            <span className="text-sm text-muted">Manual jobs</span>
            <Button isDisabled={!canAdd} onPress={onAdd}>
              Add manual jobs
            </Button>
            {!canAdd && <span className="text-xs text-muted">Add a profile first.</span>}
          </div>
        </div>
        <div className="border-t border-separator" role="separator" />
        <span className="text-sm text-muted">Stats</span>
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-1.5 text-sm">
          {rows.map(([k, v]) => (
            <div key={k} className="contents">
              <dt className="text-muted">{k}</dt>
              <dd className="text-right font-semibold">{v}</dd>
            </div>
          ))}
        </dl>
      </Card.Content>
    </Card>
  )
}

const chevronBtn = 'flex h-5 w-6 items-center justify-center rounded text-muted transition-colors hover:text-foreground disabled:pointer-events-none disabled:opacity-30'

const MIN_JOBS = 1
const MAX_JOBS = 8

// How many jobs run at the same time (encodes and remuxes alike): changed with the chevrons below the number.
function JobsAtOnce() {
  const { data, setData } = usePoll<{ limit: number }>('/queue', 5000)
  const [busy, setBusy] = useState(false)
  const limit = data?.limit

  async function change(by: number) {
    if (limit === undefined) return
    setBusy(true)
    try {
      setData(await api<{ limit: number }>('PUT', '/queue', { limit: limit + by }))
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy(false)
    }
  }

  const chevron = (d: string) => (
    <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d={d} />
    </svg>
  )
  return (
    <div className="flex flex-col items-start gap-1">
      <span className="text-sm text-muted">Jobs at once</span>
      <div className="flex items-center gap-2">
        <span className="text-3xl font-semibold">{limit ?? '…'}</span>
        <div className="flex flex-col">
          <button type="button" aria-label="Run one more job at once" disabled={busy || limit === undefined || limit >= MAX_JOBS} onClick={() => void change(1)} className={chevronBtn}>
            {chevron('m6 15 6-6 6 6')}
          </button>
          <button type="button" aria-label="Run one job fewer at once" disabled={busy || limit === undefined || limit <= MIN_JOBS} onClick={() => void change(-1)} className={chevronBtn}>
            {chevron('m6 9 6 6 6-6')}
          </button>
        </div>
      </div>
    </div>
  )
}

export function ErrorAlert({ text }: { text: string }) {
  return (
    <Alert status="danger">
      <Alert.Indicator />
      <Alert.Content>
        <Alert.Description>{text}</Alert.Description>
      </Alert.Content>
    </Alert>
  )
}
