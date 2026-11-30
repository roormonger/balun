import { Button, Card, Chip, Label, SearchField, Spinner, Table } from '@heroui/react'
import { useState } from 'react'
import type { RequestsResponse } from '../api'
import { usePoll } from '../usePoll'
import { ErrorAlert } from './Dashboard'

const clock = (iso: string) => new Date(iso).toLocaleTimeString()
const ago = (iso: string) => {
  const s = Math.max(0, Math.round((Date.now() - new Date(iso).getTime()) / 1000))
  if (s < 60) return `${s}s ago`
  if (s < 3600) return `${Math.floor(s / 60)}m ago`
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`
  return `${Math.floor(s / 86400)}d ago`
}

function Status({ code }: { code: number }) {
  const color = code >= 500 ? 'danger' : code >= 400 ? 'warning' : 'success'
  return <Chip color={color} size="sm">{code}</Chip>
}

export default function RequestLog() {
  const [source, setSource] = useState<'qbit' | 'sab'>('qbit')
  const { data, error } = usePoll<RequestsResponse>(`/requests?source=${source}`, 3000)
  const label = source === 'qbit' ? 'qBittorrent' : 'SABnzbd'

  return (
    <div className="flex flex-col gap-5">
      <div className="flex items-center justify-between gap-4">
        <h1 className="text-xl font-semibold">Request log</h1>
        <div className="flex gap-2">
          <Button size="sm" variant={source === 'qbit' ? 'primary' : 'secondary'} onPress={() => setSource('qbit')}>
            qBittorrent
          </Button>
          <Button size="sm" variant={source === 'sab' ? 'primary' : 'secondary'} onPress={() => setSource('sab')}>
            SABnzbd
          </Button>
        </div>
      </div>
      {!data ? (error ? <ErrorAlert text={error} /> : <Spinner />) : <Logs data={data} label={label} />}
    </div>
  )
}

const shownRows = 300

function Logs({ data, label }: { data: RequestsResponse; label: string }) {
  const [filter, setFilter] = useState('')
  const words = filter.toLowerCase().split(/\s+/).filter(Boolean)
  const matching = data.requests.filter((r) => {
    const text = `${r.method} ${r.path} ${r.query} ${r.detail} ${r.note} ${r.status}`.toLowerCase()
    return words.every((w) => text.includes(w))
  })
  const rows = matching.slice(0, shownRows)
  return (
    <>

      <Card>
        <Card.Header>
          <Card.Title>Endpoints the manager has called</Card.Title>
          <Card.Description>
            This is how we find out which parts of the {label} API need real emulation in later phases.
          </Card.Description>
        </Card.Header>
        <Card.Content>
          <Table>
            <Table.ScrollContainer>
              <Table.Content aria-label="Endpoints" className="min-w-[640px]">
                <Table.Header>
                  <Table.Column>Method</Table.Column>
                  <Table.Column isRowHeader>Path</Table.Column>
                  <Table.Column>Calls</Table.Column>
                  <Table.Column>Status</Table.Column>
                  <Table.Column>Last seen</Table.Column>
                </Table.Header>
                <Table.Body renderEmptyState={() => <span className="text-muted">Nothing yet. Point Sonarr or Radarr at the emulated client.</span>}>
                  {data.endpoints.map((e) => (
                    <Table.Row key={e.method + e.path} id={e.method + e.path}>
                      <Table.Cell>{e.method}</Table.Cell>
                      <Table.Cell className="font-mono text-sm break-all">{e.path}</Table.Cell>
                      <Table.Cell>{e.count}</Table.Cell>
                      <Table.Cell>{e.minStatus === e.maxStatus ? e.minStatus : `${e.minStatus}–${e.maxStatus}`}</Table.Cell>
                      <Table.Cell className="text-muted">{ago(e.lastSeen)}</Table.Cell>
                    </Table.Row>
                  ))}
                </Table.Body>
              </Table.Content>
            </Table.ScrollContainer>
          </Table>
        </Card.Content>
      </Card>

      <Card>
        <Card.Header>
          <Card.Title>Latest requests</Card.Title>
          <Card.Description>
            {words.length > 0
              ? `${matching.length} of ${data.requests.length} kept requests match${matching.length > shownRows ? `, the newest ${shownRows} shown` : ''}.`
              : `The newest ${Math.min(shownRows, data.requests.length)} of ${data.requests.length} kept requests.`}
          </Card.Description>
          <SearchField value={filter} onChange={setFilter} name="filter" aria-label="Filter requests">
            <Label>Filter</Label>
            <SearchField.Group>
              <SearchField.SearchIcon />
              <SearchField.Input className="w-[320px]" placeholder="e.g. delete, 404, history" />
              <SearchField.ClearButton />
            </SearchField.Group>
          </SearchField>
        </Card.Header>
        <Card.Content>
          <Table>
            <Table.ScrollContainer>
              <Table.Content aria-label="Latest requests" className="min-w-[760px]">
                <Table.Header>
                  <Table.Column>Time</Table.Column>
                  <Table.Column>Method</Table.Column>
                  <Table.Column isRowHeader>Path</Table.Column>
                  <Table.Column>Status</Table.Column>
                  <Table.Column>ms</Table.Column>
                  <Table.Column>Note</Table.Column>
                </Table.Header>
                <Table.Body renderEmptyState={() => <span className="text-muted">No requests yet.</span>}>
                  {rows.map((r) => (
                    <Table.Row key={r.id} id={String(r.id)}>
                      <Table.Cell className="text-muted">{clock(r.ts)}</Table.Cell>
                      <Table.Cell>{r.method}</Table.Cell>
                      <Table.Cell className="font-mono text-sm break-all">
                        {r.path}
                        {r.query && <span className="text-muted">?{r.query}</span>}
                        {r.detail && <div className="text-muted">{r.detail}</div>}
                      </Table.Cell>
                      <Table.Cell><Status code={r.status} /></Table.Cell>
                      <Table.Cell>{r.ms}</Table.Cell>
                      <Table.Cell className="text-muted">{r.note}</Table.Cell>
                    </Table.Row>
                  ))}
                </Table.Body>
              </Table.Content>
            </Table.ScrollContainer>
          </Table>
        </Card.Content>
      </Card>
    </>
  )
}
