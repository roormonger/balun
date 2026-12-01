import { Card } from '@heroui/react'
import { useEffect, useRef, useState } from 'react'
import { api, formatBytes, type ManualJob, type ManualJobsResponse, type Media, type MediaSummary, parseArr } from '../api'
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
  const at = n ? ((index % n) + n) % n : 0

  useEffect(() => {
    if (paused || n < 2) return
    const id = setTimeout(() => setIndex(at + 1), AUTO_MS)
    return () => clearTimeout(id)
  }, [paused, n, at])

  const go = (i: number) => setIndex(i)
  // Each slide sits at its distance from the one on show, the nearest way round, so the gallery always
  // moves on in the same direction and the last slide is followed by the first without sliding back.
  // A slide only animates while it is next to the visible one; one that wraps round jumps unseen.
  const half = Math.floor(n / 2)
  const offset = (i: number) => ((((i - at + half) % n) + n) % n) - half

  return (
    <Card className="h-full" onMouseEnter={() => setPaused(true)} onMouseLeave={() => setPaused(false)} onFocus={() => setPaused(true)} onBlur={() => setPaused(false)}>
      <Card.Content className="flex h-full min-h-[22rem] flex-col gap-4">
        <span className="text-sm text-muted">Recent transcodes</span>
        {n === 0 ? (
          <div className="flex flex-1 items-center justify-center text-sm text-muted">{data ? 'Nothing has been transcoded yet.' : 'Loading…'}</div>
        ) : (
          <>
            <div className="relative flex-1 overflow-hidden" aria-roledescription="carousel" aria-live={paused ? 'polite' : 'off'}>
              <div className="grid h-full">
                {done.map((j, i) => {
                  const o = offset(i)
                  return (
                    <div
                      key={j.id}
                      className={`[grid-area:1/1] motion-reduce:transition-none ${Math.abs(o) <= 1 ? 'transition-transform duration-500 ease-out' : ''}`}
                      style={{ transform: `translateX(${o * 100}%)` }}
                    >
                      <Slide job={j} active={i === at} />
                    </div>
                  )
                })}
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
  const media = useMedia(job.id, active)
  const saved = job.srcSize - job.outSize
  const pct = job.srcSize > 0 ? Math.round((Math.abs(saved) / job.srcSize) * 100) : 0
  return (
    <div className="flex h-full w-full shrink-0 gap-5 pr-1" aria-hidden={!active}>
      <div className="flex w-[170px] shrink-0 flex-col items-center gap-2">
        <Poster arr={arr} width={170} />
        <div className="flex flex-col items-center leading-tight">
          <span className="text-xs text-muted">{saved >= 0 ? 'Saved' : 'Larger by'}</span>
          <span className="text-sm font-semibold">{formatBytes(Math.abs(saved))} ({pct}%)</span>
        </div>
      </div>
      <div className="flex min-w-0 flex-1 flex-col gap-2">
        <div>
          <h2 className="truncate text-xl font-semibold" title={title}>{title}</h2>
          <p className="text-sm text-muted">{[arr?.year, arr?.episodes?.length ? arr.episodes.slice(0, 2).join(', ') + (arr.episodes.length > 2 ? '…' : '') : ''].filter(Boolean).join(' · ') || ' '}</p>
        </div>
        <p className="line-clamp-3 text-sm leading-relaxed text-muted">{summary || (arr ? '' : 'No summary: this file did not come from a connected app.')}</p>
        <div className="mt-auto grid grid-cols-2 gap-x-6 border-t border-separator pt-3">
          <MediaColumn heading="Before" size={job.srcSize} m={media?.before} loaded={!!media} />
          <MediaColumn heading="After" size={job.outSize} m={media?.after} loaded={!!media} />
        </div>
      </div>
    </div>
  )
}

function bitrate(bps?: number) {
  if (!bps || bps <= 0) return ''
  return bps >= 1_000_000 ? `${(bps / 1_000_000).toFixed(1)} Mb/s` : `${Math.round(bps / 1000)} kb/s`
}

function channels(n?: number) {
  if (!n) return ''
  return ({ 1: '1.0', 2: '2.0', 6: '5.1', 7: '6.1', 8: '7.1' } as Record<number, string>)[n] ?? `${n}ch`
}

function videoText(m: MediaSummary) {
  if (!m.videoCodec) return '—'
  return [m.videoCodec.toUpperCase(), m.height ? `${m.height}p` : '', m.bitDepth && m.bitDepth > 8 ? `${m.bitDepth}-bit` : '', m.hdr ?? ''].filter(Boolean).join(' ')
}

function audioText(a: MediaSummary['audio'][number]) {
  return [a.lang && a.lang !== 'und' ? a.lang.toUpperCase() : '', a.codec.toUpperCase(), channels(a.channels), bitrate(a.bitRate)].filter(Boolean).join(' ')
}

const MAX_AUDIO = 3

// One side of the comparison: what the file held before the transcode, or what it holds now.
function MediaColumn({ heading, size, m, loaded }: { heading: string; size: number; m?: MediaSummary | null; loaded: boolean }) {
  const rows: [string, string][] = [['Size', formatBytes(size)]]
  if (m) {
    rows.push(['Container', m.container.toUpperCase() || '—'], ['Video', videoText(m)])
    const vb = bitrate(m.videoBitRate) || bitrate(m.bitRate)
    rows.push(['Bitrate', vb ? vb + (m.videoBitRate ? '' : ' overall') : '—'])
    rows.push(['Subtitles', String(m.subtitles)])
  } else {
    rows.push(['Details', loaded ? 'No longer on disk' : 'Loading…'])
  }
  const audio = m?.audio ?? []
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <span className="text-xs font-semibold uppercase tracking-wide text-muted">{heading}</span>
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5 text-sm">
        {rows.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-muted">{k}</dt>
            <dd className="truncate font-medium" title={v}>{v}</dd>
          </div>
        ))}
        {m && (
          <>
            <dt className="text-muted">Audio</dt>
            <dd className="flex min-w-0 flex-col font-medium">
              {audio.length === 0 && '—'}
              {audio.slice(0, MAX_AUDIO).map((a, i) => (
                <span key={i} className="truncate" title={audioText(a)}>{audioText(a)}</span>
              ))}
              {audio.length > MAX_AUDIO && <span className="text-muted">+{audio.length - MAX_AUDIO} more</span>}
            </dd>
          </>
        )}
      </dl>
    </div>
  )
}

// What a job's original and result hold, fetched when its slide first shows and kept after.
const medias = new Map<number, Media>()
function useMedia(id: number, active: boolean): Media | null {
  const [media, setMedia] = useState<Media | null>(() => medias.get(id) ?? null)
  const asked = useRef(false)
  useEffect(() => {
    if (!active || asked.current || medias.has(id)) return
    asked.current = true
    api<Media>('GET', `/manual/jobs/${id}/media`)
      .then((r) => {
        medias.set(id, r)
        setMedia(r)
      })
      .catch(() => {})
  }, [id, active])
  return media ?? medias.get(id) ?? null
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
