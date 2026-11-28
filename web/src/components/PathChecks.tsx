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

// Result of checking the client-to-app folder mapping.
export function MappingResult({ report }: { report: PathsReport }) {
  return (
    <div className="flex flex-col gap-3 rounded-lg border border-separator p-3 text-sm">
      {report.mappings.map((m) => (
        <div key={m.client} className="flex flex-wrap items-center gap-2">
          <span className={mono}>{m.client}</span>
          <span className="text-muted">→</span>
          <span className={mono}>{m.app}</span>
          <Ok ok={m.info.exists && m.info.isDir} yes="folder found" no={m.info.error ?? 'not found'} />
        </div>
      ))}
      {report.samples.map((s) => (
        <div key={s.clientPath} className="flex flex-col gap-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-medium">{s.name}</span>
            <Ok ok={s.exists} yes="found" no="not found" />
          </div>
          <div className="text-muted">
            qBittorrent says <span className={mono}>{s.clientPath}</span>
          </div>
          <div className="text-muted">
            this app looks at <span className={mono}>{s.appPath}</span>
            {!s.mapped && ' (no mapping applied)'}
          </div>
          {s.error && <div className="text-danger">{s.error}</div>}
        </div>
      ))}
      {report.samplesNote && <p className="text-muted">{report.samplesNote}</p>}
      {report.mappings.length === 0 && report.samples.length === 0 && !report.samplesNote && (
        <p className="text-muted">Nothing to check yet.</p>
      )}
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

// Result of checking the output and working folders.
export function FoldersResult({ report }: { report: PathsReport }) {
  return (
    <div className="flex flex-col gap-3 rounded-lg border border-separator p-3 text-sm">
      <DirRow label="Output" d={report.output} />
      <DirRow label="Working" d={report.work} />
      {report.publishMode !== 'unknown' && (
        <div className="flex flex-wrap items-center gap-2">
          <Chip color={report.publishMode === 'rename' ? 'success' : 'warning'} size="sm">
            {report.publishMode === 'rename' ? 'instant rename' : 'copy on publish'}
          </Chip>
          <span className="text-muted">{report.publishNote}</span>
        </div>
      )}
      {report.publishMode === 'unknown' && <p className="text-muted">{report.publishNote}</p>}
      <p className="text-muted">
        HolyArrs will be told finished files are in <span className={mono}>{report.reportedOutput}</span>.
      </p>
    </div>
  )
}
