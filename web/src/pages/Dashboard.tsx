import { Alert, Card } from '@heroui/react'
import { formatBytes, type ProfilesView, type StatsResponse } from '../api'
import { JobBoard } from '../components/JobBoard'
import { usePoll } from '../usePoll'

export default function Dashboard() {
  const { data: pv } = usePoll<ProfilesView>('/profiles')
  return (
    <div className="flex flex-col gap-8">
      <h1 className="text-xl font-semibold">Dashboard</h1>
      <StatCards />
      <JobBoard profiles={pv?.profiles ?? []} />
    </div>
  )
}

// App-wide totals since the start. They keep counting when finished jobs are cleared.
function StatCards() {
  const { data } = usePoll<StatsResponse>('/stats', 5000)
  const n = (v: number | undefined) => (v === undefined ? '…' : v.toLocaleString())
  const cards = [
    { label: 'Files processed', value: n(data?.files) },
    { label: 'Space saved', value: data ? (data.bytesSaved < 0 ? '−' : '') + formatBytes(Math.abs(data.bytesSaved)) : '…' },
    { label: 'Audio tracks removed', value: n(data?.audioRemoved) },
    { label: 'Subtitle tracks removed', value: n(data?.subsRemoved) },
  ]
  return (
    <div className="grid gap-4 [grid-template-columns:repeat(auto-fit,minmax(min(100%,13rem),1fr))]">
      {cards.map((c) => (
        <Card key={c.label}>
          <Card.Content className="flex flex-col gap-1">
            <span className="text-sm text-muted">{c.label}</span>
            <span className="text-3xl font-semibold">{c.value}</span>
          </Card.Content>
        </Card>
      ))}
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
