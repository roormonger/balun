import { Chip } from '@heroui/react'
import { formatBytes, type DirInfo, type PathsReport } from '../api'

function Ok({ ok, yes, no }: { ok: boolean; yes: string; no: string }) {
  return (
    <Chip color={ok ? 'success' : 'danger'} size="sm">
      {ok ? yes : no}
    </Chip>
  )
}

const mono = 'font-mono text-sm break-all'

// Result of checking the client-to-app folder mapping, using each profile's real jobs.
export function MappingResult({ report, source }: { report: PathsReport; source?: string }) {
  const mappings = report.mappings.filter((m) => !source || m.source === source)
  return (
    <div className="flex flex-col gap-3 rounded-lg border border-separator p-3 text-sm">
      {mappings.map((m) => (
        <div key={m.source + m.client} className="flex flex-wrap items-center gap-2">
          <span className="text-muted">{m.source}</span>
          <span className={mono}>{m.client}</span>
          <span className="text-muted">→</span>
          <span className={mono}>{m.app}</span>
          <Ok ok={m.info.exists && m.info.isDir} yes="folder found" no={m.info.error ?? 'not found'} />
        </div>
      ))}
      {report.profiles.map((p) => (
        <div key={p.id} className="flex flex-col gap-3">
          <div className="font-medium">
            {p.name} <span className="font-normal text-muted">(category {p.category})</span>
          </div>
          {p.samples.filter((s) => !source || s.source === source).map((s) => (
            <div key={s.source + s.clientPath} className="flex flex-col gap-1 pl-3">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{s.name}</span>
                <Ok ok={s.exists} yes="found" no="not found" />
              </div>
              <div className="text-muted">
                {s.source} says <span className={mono}>{s.clientPath}</span>
              </div>
              <div className="text-muted">
                this app looks at <span className={mono}>{s.appPath}</span>
                {!s.mapped && ' (no mapping applied)'}
              </div>
              {s.error && <div className="text-danger">{s.error}</div>}
            </div>
          ))}
          {p.samplesNote && <p className="pl-3 text-muted">{p.samplesNote}</p>}
        </div>
      ))}
      {mappings.length === 0 && report.profiles.length === 0 && <p className="text-muted">Nothing to check yet: add a profile first.</p>}
    </div>
  )
}

function DirRow({ label, d }: { label: string; d: DirInfo }) {
  return (
    <div className="flex flex-col gap-1">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{label}</span>
        <span className={mono}>{d.path}</span>
        <Ok ok={d.exists && d.writable} yes="writable" no={d.exists ? 'not writable' : 'missing'} />
        {d.freeBytes >= 0 && <span className="text-muted">{formatBytes(d.freeBytes)} free</span>}
      </div>
      {d.error && <div className="text-danger">{d.error}</div>}
    </div>
  )
}

// Result of checking the working folder and every profile's output folder.
export function FoldersResult({ report }: { report: PathsReport }) {
  return (
    <div className="flex flex-col gap-3 rounded-lg border border-separator p-3 text-sm">
      <DirRow label="Working" d={report.work} />
      {report.profiles.map((p) => (
        <div key={p.id} className="flex flex-col gap-1 border-t border-separator pt-3">
          <DirRow label={`${p.name} output`} d={p.output} />
          {p.publishMode !== 'unknown' ? (
            <div className="flex flex-wrap items-center gap-2">
              <Chip color={p.publishMode === 'rename' ? 'success' : 'warning'} size="sm">
                {p.publishMode === 'rename' ? 'instant rename' : 'copy on publish'}
              </Chip>
              <span className="text-muted">{p.publishNote}</span>
            </div>
          ) : (
            <p className="text-muted">{p.publishNote}</p>
          )}
          <p className="text-muted">
            Sonarr or Radarr will be told finished files are in <span className={mono}>{p.reportedOutput}</span>.
          </p>
        </div>
      ))}
      {report.profiles.length === 0 && <p className="text-muted">Add a profile to check its output folder.</p>}
    </div>
  )
}
