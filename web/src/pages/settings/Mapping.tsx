import { Button, Input, Label, TextField } from '@heroui/react'
import { useState } from 'react'
import { api, type ClientsView, type PathRule, type PathsReport } from '../../api'
import { MappingResult } from '../../components/PathChecks'
import { cleaned, Heading, useRun } from './shared'

function MapRows({
  clientLabel,
  placeholder,
  rules,
  onChange,
}: {
  clientLabel: string
  placeholder: string
  rules: PathRule[]
  onChange: (rs: PathRule[]) => void
}) {
  const setRule = (i: number, patch: Partial<PathRule>) => onChange(rules.map((r, j) => (j === i ? { ...r, ...patch } : r)))
  return (
    <div className="flex flex-col gap-3">
      {rules.length === 0 && <p className="text-xs text-muted">No rows: paths are used as {clientLabel} reports them.</p>}
      {rules.map((r, i) => (
        <div key={i} className="flex flex-wrap items-end gap-2">
          <TextField className="min-w-44 flex-1" value={r.client} onChange={(v) => setRule(i, { client: v })}>
            <Label>{clientLabel} sees</Label>
            <Input variant="secondary" placeholder={placeholder} />
          </TextField>
          <span className="pb-2 text-muted">→</span>
          <TextField className="min-w-44 flex-1" value={r.app} onChange={(v) => setRule(i, { app: v })}>
            <Label>This app sees</Label>
            <Input variant="secondary" placeholder="/downloads" />
          </TextField>
          <Button variant="ghost" onPress={() => onChange(rules.filter((_, j) => j !== i))}>
            Remove
          </Button>
        </div>
      ))}
      <div>
        <Button variant="secondary" onPress={() => onChange([...rules, { client: '', app: '' }])}>
          Add mapping
        </Button>
      </div>
    </div>
  )
}

// The folder-mapping part of a client's card: its rows, Save, and a check against real jobs.
export function MappingSection({
  clientKey,
  clientLabel,
  placeholder,
  saved,
  onView,
}: {
  clientKey: 'qbit' | 'sab'
  clientLabel: string
  placeholder: string
  saved: PathRule[]
  onView: (v: ClientsView) => void
}) {
  const { busy, run } = useRun(onView)
  const [rules, setRules] = useState<PathRule[]>(saved)
  const [report, setReport] = useState<PathsReport | null>(null)
  const dirty = JSON.stringify(cleaned(rules)) !== JSON.stringify(saved)

  return (
    <div className="flex flex-col gap-3 border-t border-separator pt-5">
      <Heading>Folder mapping</Heading>
      <p className="text-xs text-muted">If {clientLabel} sees a folder under another path than this app does, map it.</p>
      <MapRows clientLabel={clientLabel} placeholder={placeholder} rules={rules} onChange={setRules} />
      <div className="flex flex-wrap gap-2">
        <Button
          isPending={busy === 'map'}
          isDisabled={!dirty}
          onPress={() =>
            run('map', 'Folder mapping saved.', () =>
              api<ClientsView>('PUT', '/clients/pathmap', { client: clientKey, rules }).then((v) => {
                setRules(clientKey === 'qbit' ? v.qbit.pathMap : v.sab.pathMap)
                setReport(null)
                return v
              }),
            )
          }
        >
          Save mapping
        </Button>
        <Button
          variant="secondary"
          isPending={busy === 'check'}
          isDisabled={dirty}
          onPress={() => {
            void run('check', '', async () => {
              setReport(await api<PathsReport>('POST', '/paths/check'))
            })
          }}
        >
          Check mapping
        </Button>
      </div>
      {dirty && <p className="text-sm text-muted">Save the mapping before checking it.</p>}
      {report && <MappingResult report={report} source={clientLabel} />}
    </div>
  )
}
