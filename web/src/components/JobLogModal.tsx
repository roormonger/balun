import { Button, Modal, Spinner, toast } from '@heroui/react'
import { useEffect, useRef, useState } from 'react'
import { api, errMsg, type JobEvent, type ManualJob } from '../api'

const baseName = (p: string) => p.split(/[\\/]/).pop() || p

const levelClass: Record<string, string> = {
  info: 'text-foreground',
  warn: 'text-warning',
  error: 'text-danger',
}

const clock = (ts: number) => new Date(ts).toLocaleTimeString([], { hour12: false })

function since(ts: number, first: number): string {
  const s = Math.max(0, Math.round((ts - first) / 1000))
  return `+${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`
}

// The processing flow of one job, line by line. It refreshes while the dialog is open,
// so a running job can be followed.
export function JobLogModal({ job, onClose }: { job: ManualJob | null; onClose: () => void }) {
  const [events, setEvents] = useState<JobEvent[] | null>(null)
  const [error, setError] = useState('')
  const lastId = useRef<number | null>(null)
  const bottom = useRef<HTMLDivElement>(null)
  // Keep showing the last job while the dialog animates closed.
  const [shown, setShown] = useState<ManualJob | null>(job)
  if (job && job !== shown && job.id !== shown?.id) setShown(job)

  const id = job?.id
  useEffect(() => {
    if (id === undefined) return
    let alive = true
    setEvents(null)
    setError('')
    lastId.current = null
    const load = async () => {
      try {
        const r = await api<{ events: JobEvent[] }>('GET', `/manual/jobs/${id}/log`)
        if (alive) {
          setEvents(r.events)
          setError('')
        }
      } catch (e) {
        if (alive) setError(errMsg(e))
      }
    }
    void load()
    const t = setInterval(load, 1500)
    return () => {
      alive = false
      clearInterval(t)
    }
  }, [id])

  // Follow the end of the log when new lines arrive.
  useEffect(() => {
    const last = events?.length ? events[events.length - 1].id : null
    if (last !== null && last !== lastId.current) {
      lastId.current = last
      bottom.current?.scrollIntoView({ block: 'end' })
    }
  }, [events])

  async function copy() {
    const text = (events ?? []).map((e) => `${clock(e.ts)} [${e.stage}] ${e.level === 'info' ? '' : e.level.toUpperCase() + ': '}${e.message}`).join('\n')
    try {
      await navigator.clipboard.writeText(`${shown?.srcPath ?? ''}\n${text}`)
      toast.success('Log copied.')
    } catch {
      toast.danger('Could not copy. Select the text and copy it by hand.')
    }
  }

  const first = events?.[0]?.ts ?? 0
  return (
    <Modal.Backdrop isOpen={job !== null} onOpenChange={(open) => !open && onClose()}>
      <Modal.Container scroll="inside">
        <Modal.Dialog className="sm:max-w-3xl">
          <Modal.CloseTrigger />
          <Modal.Header>
            <Modal.Heading>Processing log</Modal.Heading>
            <p className="mt-1 text-sm break-all text-muted">{shown ? baseName(shown.srcPath) : ''}</p>
          </Modal.Header>
          <Modal.Body className="p-6">
            {error && <p className="text-sm text-danger">{error}</p>}
            {!events && !error && <Spinner />}
            {events && events.length === 0 && (
              <p className="text-sm text-muted">
                {shown && (shown.status === 'queued' || shown.status === 'running')
                  ? 'Nothing logged for this job yet.'
                  : 'There is no log for this job: it was deleted by the log settings (Settings > Logs).'}
              </p>
            )}
            {events && events.length > 0 && (
              <div className="flex max-h-[55vh] flex-col gap-1 overflow-y-auto rounded-lg bg-default p-3 font-mono text-xs">
                {events.map((e) => (
                  <div key={e.id} className={'flex gap-2 ' + (levelClass[e.level] ?? '')}>
                    <span className="shrink-0 text-muted" title={clock(e.ts)}>
                      {since(e.ts, first)}
                    </span>
                    <span className="w-14 shrink-0 text-muted">{e.stage}</span>
                    <span className="min-w-0 break-words whitespace-pre-wrap">{e.message}</span>
                  </div>
                ))}
                <div ref={bottom} />
              </div>
            )}
          </Modal.Body>
          <Modal.Footer>
            <Button variant="secondary" isDisabled={!events?.length} onPress={copy}>
              Copy log
            </Button>
            <Button slot="close">Close</Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  )
}
