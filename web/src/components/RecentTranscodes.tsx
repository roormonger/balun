import { Card } from '@heroui/react'
import { useEffect, useRef, useState } from 'react'
import { api, formatBytes, type ManualJob, type ManualJobsResponse, parseArr } from '../api'
import { usePoll } from '../usePoll'
import { Poster } from './Poster'

const SLIDES = 10 // how many of the latest finished transcodes the gallery holds
const AUTO_MS = 7000 // how long a slide stays before the gallery moves on

function baseName(p: string) {
  return p.replace(/\\/g, '/').split('/').pop() ?? p
}

// A gallery of the latest finished transcodes: poster, title, year, summary and the size before and after.
// It moves on by itself, and stops while the pointer is over it or the user has picked a slide.
export function RecentTranscodes() {
  const { data } = usePoll<ManualJobsResponse>('/manual/jobs', 10000)
  const done = (data?.jobs ?? [])
    .filter((j) => j.status === 'done' && j.outSize > 0)
    .sort((a, b) => b.finished - a.finished)
    .slice(0, SLIDES)
  const key = done.map((j) => j.id).join(',')

  const [index, setIndex] = useState(0)
  const [paused, setPaused] = useState(false)
  const n = done.length
  const at = n ? Math.min(index, n - 1) : 0

  useEffect(() => {
    if (paused || n < 2) return
    const id = setTimeout(() => setIndex((at + 1) % n), AUTO_MS)
    return () => clearTimeout(id)
  }, [paused, n, at])

  const go = (i: number) => setIndex(n ? (i + n) % n : 0)

  return (
    <Card className="h-full" onMouseEnter={() => setPaused(true)} onMouseLeave={() => setPaused(false)} onFocus={() => setPaused(true)} onBlur={() => setPaused(false)}>
      <Card.Content className="flex h-full min-h-[22rem] flex-col gap-4">
        <span className="text-sm text-muted">Recent transcodes</span>
        {n === 0 ? (
          <div className="flex flex-1 items-center justify-center text-sm text-muted">{data ? 'Nothing has been transcoded yet.' : 'Loading…'}</div>
        ) : (
          <>
            <div className="relative flex-1 overflow-hidden" aria-roledescription="carousel" aria-live={paused ? 'polite' : 'off'}>
              <div className="flex h-full transition-transform duration-500 ease-out motion-reduce:transition-none" style={{ transform: `translateX(-${at * 100}%)` }}>
                {done.map((j, i) => (
                  <Slide key={j.id} job={j} active={i === at} />
                ))}
              </div>
            </div>
            <div className="flex items-center justify-center gap-3" key={key}>
              <ChevronButton label="Previous transcode" d="m15 6-6 6 6 6" onPress={() => go(at - 1)} />
              <div className="flex items-center gap-2">
                {done.map((j, i) => (
                  <button
                    key={j.id}
                    type="button"
                    aria-label={`Show transcode ${i + 1} of ${n}`}
                    aria-current={i === at}
                    onClick={() => go(i)}
                    className={`h-2 rounded-full transition-all ${i === at ? 'w-5 bg-accent' : 'w-2 bg-default hover:bg-muted'}`}
                  />
                ))}
              </div>
              <ChevronButton label="Next transcode" d="m9 6 6 6-6 6" onPress={() => go(at + 1)} />
            </div>
          </>
        )}
      </Card.Content>
    </Card>
  )
}

function ChevronButton({ label, d, onPress }: { label: string; d: string; onPress: () => void }) {
  return (
    <button type="button" aria-label={label} onClick={onPress} className="flex size-8 items-center justify-center rounded-full text-muted transition-colors hover:bg-default hover:text-foreground">
      <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
        <path d={d} />
      </svg>
    </button>
  )
}

function Slide({ job, active }: { job: ManualJob; active: boolean }) {
  const arr = parseArr(job.arr)
  const title = arr?.title || job.itemName || baseName(job.srcPath)
  const summary = useSummary(arr, active)
  const saved = job.srcSize - job.outSize
  const pct = job.srcSize > 0 ? Math.round((Math.abs(saved) / job.srcSize) * 100) : 0
  return (
    <div className="flex h-full w-full shrink-0 gap-5 pr-1" aria-hidden={!active}>
      <Poster arr={arr} width={170} />
      <div className="flex min-w-0 flex-1 flex-col gap-2">
        <div>
          <h2 className="truncate text-xl font-semibold" title={title}>{title}</h2>
          <p className="text-sm text-muted">{[arr?.year, arr?.episodes?.length ? arr.episodes.slice(0, 2).join(', ') + (arr.episodes.length > 2 ? '…' : '') : ''].filter(Boolean).join(' · ') || ' '}</p>
        </div>
        <p className="line-clamp-5 flex-1 text-sm leading-relaxed text-muted">{summary || (arr ? '' : 'No summary: this file did not come from a connected app.')}</p>
        <div className="flex gap-6 border-t border-separator pt-3">
          <Size label="Before" value={formatBytes(job.srcSize)} />
          <Size label="After" value={formatBytes(job.outSize)} />
          <Size label={saved >= 0 ? 'Saved' : 'Larger by'} value={`${formatBytes(Math.abs(saved))} (${pct}%)`} />
        </div>
      </div>
    </div>
  )
}

function Size({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex flex-col">
      <span className="text-xs text-muted">{label}</span>
      <span className="text-sm font-semibold">{value}</span>
    </div>
  )
}

// The summary of a title, fetched when its slide first shows and kept after.
const summaries = new Map<string, string>()
function useSummary(arr: ReturnType<typeof parseArr>, active: boolean): string {
  const k = arr && arr.mediaId > 0 ? `${arr.app}/${encodeURIComponent(arr.appId)}/${arr.mediaId}` : ''
  const [text, setText] = useState(() => summaries.get(k) ?? '')
  const asked = useRef(false)
  useEffect(() => {
    if (!k || !active || asked.current || summaries.has(k)) {
      if (k && summaries.has(k)) setText(summaries.get(k) ?? '')
      return
    }
    asked.current = true
    api<{ overview: string }>('GET', `/overview/${k}`)
      .then((r) => {
        summaries.set(k, r.overview)
        setText(r.overview)
      })
      .catch(() => {})
  }, [k, active])
  return text
}
