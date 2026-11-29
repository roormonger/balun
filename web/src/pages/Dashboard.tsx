import { Alert, Card, ProgressBar, Spinner, Table } from '@heroui/react'
import { Link } from 'react-router'
import { formatBytes, type JobsResponse, type ProfilesView, type StatsResponse } from '../api'
import { JobBoard } from '../components/JobBoard'
import { usePoll } from '../usePoll'

function Setup({ title, text, to, link }: { title: string; text: string; to: string; link: string }) {
  return (
    <Card>
      <Card.Header>
        <Card.Title>{title}</Card.Title>
        <Card.Description>
          {text}{' '}
          <Link className="text-accent underline" to={to}>
            {link}
          </Link>
          .
        </Card.Description>
      </Card.Header>
    </Card>
  )
}

export default function Dashboard() {
  const { data: pv } = usePoll<ProfilesView>('/profiles')
  return (
    <div className="flex flex-col gap-8">
      <h1 className="text-xl font-semibold">Dashboard</h1>
      <StatCards />
      <JobBoard profiles={pv?.profiles ?? []} between={<DownloadJobs />} />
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

const reportedText: Record<string, string> = {
  passthrough: 'Same as the real one',
  downloading: 'Downloading',
  transcoding: 'Waiting for or running the transcode',
  ready: 'Complete: the transcoded files are ready to import',
  failed: 'Held: the transcode failed',
  removed: 'Removed by the app',
}

// The downloads of the profiles' categories, as the download clients report them.
function DownloadJobs() {
  const { data, error } = usePoll<JobsResponse>('/jobs', 3000)

  if (!data) {
    return error ? <ErrorAlert text={error} /> : <Spinner />
  }
  if (!data.configured) {
    return <Setup title="No download client connected yet" text="Connect your real qBittorrent or SABnzbd in the settings to follow downloads here." to="/settings" link="Go to Settings" />
  }
  if (data.profiles === 0) {
    return <Setup title="No profiles yet" text="Add a profile to choose which category to watch and transcode." to="/profiles" link="Go to Profiles" />
  }

  return (
    <div className="flex flex-col gap-3">
      <div>
        <h2 className="text-lg font-semibold">Downloads</h2>
        <p className="text-sm text-muted">
          Watching the categories of your {data.profiles} profile{data.profiles === 1 ? '' : 's'}. Anything else in your download clients is ignored.
        </p>
      </div>
      {data.error && <ErrorAlert text={`Could not read a download client: ${data.error}`} />}
      <Table>
        <Table.ScrollContainer>
          <Table.Content aria-label="Downloads" className="min-w-[1000px]">
            <Table.Header>
              <Table.Column isRowHeader>Name</Table.Column>
              <Table.Column>Client</Table.Column>
              <Table.Column>Profile</Table.Column>
              <Table.Column>State</Table.Column>
              <Table.Column>Real progress</Table.Column>
              <Table.Column>Reported to Sonarr / Radarr</Table.Column>
              <Table.Column>Size</Table.Column>
            </Table.Header>
            <Table.Body renderEmptyState={() => <span className="text-muted">No downloads right now.</span>}>
              {data.jobs.map((t) => (
                <Table.Row key={t.clientId + t.hash} id={t.clientId + t.hash}>
                  <Table.Cell className="break-all">{t.name}</Table.Cell>
                  <Table.Cell>{t.clientName || (t.client === 'sab' ? 'SABnzbd' : 'qBittorrent')}</Table.Cell>
                  <Table.Cell>{t.profile}</Table.Cell>
                  <Table.Cell>{t.state}</Table.Cell>
                  <Table.Cell>
                    <ProgressBar aria-label={`${t.name} progress`} className="w-36" size="sm" value={t.progress * 100}>
                      <ProgressBar.Output />
                      <ProgressBar.Track>
                        <ProgressBar.Fill />
                      </ProgressBar.Track>
                    </ProgressBar>
                  </Table.Cell>
                  <Table.Cell>
                    {t.reported !== null ? (
                      <div className="flex flex-col gap-1">
                        <ProgressBar aria-label={`${t.name} reported progress`} className="w-36" size="sm" value={t.reported * 100}>
                          <ProgressBar.Output />
                          <ProgressBar.Track>
                            <ProgressBar.Fill />
                          </ProgressBar.Track>
                        </ProgressBar>
                        <span className="text-xs text-muted">{reportedText[t.reportedState]}</span>
                      </div>
                    ) : (
                      <span className="text-sm text-muted">{reportedText[t.reportedState]}</span>
                    )}
                  </Table.Cell>
                  <Table.Cell>{formatBytes(t.size)}</Table.Cell>
                </Table.Row>
              ))}
            </Table.Body>
          </Table.Content>
        </Table.ScrollContainer>
      </Table>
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
