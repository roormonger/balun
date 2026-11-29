import { Button, Card, Chip, Description, Input, Label, Spinner, TextField, toast } from '@heroui/react'
import { videoSummary } from '../encoders'
import { useState } from 'react'
import { Link } from 'react-router'
import { api, errMsg, type Engine, type PathsReport, type Profile, type ProfilesView } from '../api'
import { Num, Pick, Section } from '../components/Form'
import { FoldersResult } from '../components/PathChecks'
import { ProfileModal } from '../components/ProfileModal'
import { usePoll } from '../usePoll'
import { ErrorAlert } from './Dashboard'

export default function Profiles() {
  const { data, error, setData } = usePoll<ProfilesView>('/profiles')
  // The add/edit dialog: `profile` null means a new one. formKey remounts the form on each open.
  const [modal, setModal] = useState<{ open: boolean; profile: Profile | null; key: number }>({ open: false, profile: null, key: 0 })
  const openModal = (profile: Profile | null) => setModal((m) => ({ open: true, profile, key: m.key + 1 }))
  const [confirming, setConfirming] = useState('')
  const [busy, setBusy] = useState('')

  if (!data) return error ? <ErrorAlert text={error} /> : <Spinner />

  async function remove(p: Profile) {
    setBusy(p.id)
    try {
      setData(await api<ProfilesView>('DELETE', `/profiles/${p.id}`))
      toast.success(`Profile “${p.name}” deleted. Downloads in “${p.category}” are no longer processed.`)
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy('')
      setConfirming('')
    }
  }

  return (
    <div className="flex flex-col gap-5">
      <div className="flex items-start justify-between gap-4">
        <div>
          <h1 className="text-xl font-semibold">Profiles</h1>
          <p className="text-sm text-muted">
            A profile is a set of transcode settings tied to a download category (a torrent one, a usenet one, or both). A job is
            processed with the profile of the category it was downloaded with. Nothing uses the settings until the transcode pipeline is built.
          </p>
        </div>
        <Button onPress={() => openModal(null)}>Add profile</Button>
      </div>

      {/* Profile cards fill the width; the shared settings sit beside them on a wide screen. */}
      <div className="grid items-start gap-5 xl:grid-cols-[minmax(0,1fr)_30rem]">
        <div className="grid items-start gap-5 [grid-template-columns:repeat(auto-fill,minmax(26rem,1fr))]">
        {data.profiles.length === 0 && (
          <Card>
            <Card.Header>
              <Card.Title>No profiles yet</Card.Title>
              <Card.Description>
                Add a profile to choose which category gets transcoded and how.
                {!data.connected && !data.sabConnected && (
                  <>
                    {' '}
                    Connect a download client first under{' '}
                    <Link className="text-accent underline" to="/settings">
                      Settings
                    </Link>
                    , so the category can be picked from its list.
                  </>
                )}
              </Card.Description>
            </Card.Header>
          </Card>
        )}

        {data.profiles.map((p) => {
          const missing =
            (p.category !== '' && data.connected && !data.categories.includes(p.category)) ||
            (p.sabCategory !== '' && data.sabConnected && !data.sabCategories.includes(p.sabCategory))
          return (
            <Card key={p.id}>
              <Card.Header>
                <div className="flex flex-wrap items-center gap-2">
                  <Card.Title>{p.name}</Card.Title>
                  {p.category && <Chip size="sm">torrent: {p.category}</Chip>}
                  {p.sabCategory && <Chip size="sm">usenet: {p.sabCategory}</Chip>}
                  {missing && (
                    <Chip size="sm" color="danger">
                      category missing in a download client
                    </Chip>
                  )}
                </div>
                <Card.Description>{summary(p)}</Card.Description>
              </Card.Header>
              <Card.Footer className="flex gap-2">
                <Button variant="secondary" onPress={() => openModal(p)}>
                  Edit
                </Button>
                {confirming === p.id ? (
                  <>
                    <Button variant="danger" isPending={busy === p.id} onPress={() => remove(p)}>
                      Yes, delete
                    </Button>
                    <Button variant="ghost" isDisabled={busy === p.id} onPress={() => setConfirming('')}>
                      Keep it
                    </Button>
                  </>
                ) : (
                  <Button variant="ghost" onPress={() => setConfirming(p.id)}>
                    Delete
                  </Button>
                )}
              </Card.Footer>
            </Card>
          )
        })}
        </div>
        <SharedSettings key={JSON.stringify(data.engine)} view={data} onView={setData} />
      </div>

      <ProfileModal
        view={data}
        onView={setData}
        isOpen={modal.open}
        onClose={() => setModal((m) => ({ ...m, open: false }))}
        profile={modal.profile}
        formKey={modal.key}
      />

    </div>
  )
}

function summary(p: Profile): string {
  const parts = [videoSummary(p.video)]
  parts.push(p.audio.tracks.length > 0 ? `audio ${p.audio.tracks.map((t) => (t.layout === 'stereo' ? 'stereo' : t.layout)).join(' + ')}` : 'original audio')
  parts.push(`languages ${p.languages.keep.join(', ')}`)
  parts.push(`output ${p.paths.outputDir}`)
  return parts.join(' · ')
}

function SharedSettings({ view, onView }: { view: ProfilesView; onView: (v: ProfilesView) => void }) {
  const [e, setE] = useState<Engine>(() => structuredClone(view.engine))
  const [busy, setBusy] = useState(false)
  const [report, setReport] = useState<PathsReport | null>(null)
  const [checking, setChecking] = useState(false)

  const edit = (fn: (c: Engine) => void) =>
    setE((prev) => {
      const next = structuredClone(prev)
      fn(next)
      return next
    })
  const dirty = JSON.stringify(e) !== JSON.stringify(view.engine)

  async function save() {
    setBusy(true)
    try {
      const v = await api<ProfilesView>('PUT', '/engine', e)
      setReport(null)
      onView(v)
      toast.success('Shared settings saved.')
    } catch (err) {
      toast.danger(errMsg(err))
    } finally {
      setBusy(false)
    }
  }

  async function check(create: boolean) {
    setChecking(true)
    try {
      setReport(await api<PathsReport>('POST', '/paths/check', { create }))
    } catch (err) {
      toast.danger(errMsg(err))
    } finally {
      setChecking(false)
    }
  }

  const foldersMissing = report && (!report.work.exists || report.profiles.some((p) => !p.output.exists))

  return (
    <Section title="Shared settings" description="These apply to every profile: there is one GPU, one scratch folder and one queue.">
      <TextField value={e.workDir} onChange={(v) => edit((c) => (c.workDir = v))}>
        <Label>Working folder</Label>
        <Input variant="secondary" placeholder="/work" />
        <Description>
          Scratch space while ffmpeg runs; a fast separate drive is ideal. Inside a profile's output folder, publishing is an instant rename; on
          another drive, each finished file is copied across first.
        </Description>
      </TextField>
      <Num
        label="Jobs at once"
        hint="How many jobs are processed at the same time, encodes and remuxes alike. Two is a good start for one GPU."
        min={1}
        max={8}
        value={e.queue.concurrency}
        onChange={(v) => edit((c) => (c.queue.concurrency = v))}
      />
      <Pick
        label="Finished downloads"
        value={e.autoProcess ? 'on' : 'off'}
        options={[
          { id: 'off', label: 'Leave them alone (off)' },
          { id: 'on', label: 'Transcode them as they finish' },
        ]}
        onChange={(v) => edit((c) => (c.autoProcess = v === 'on'))}
      />
      <p className="-mt-2 text-xs text-muted">
        When on, a download that finishes in a profile&apos;s category is queued for processing and the result goes to the profile&apos;s output folder. Downloads that were already
        finished when a category is first watched are left alone. Sonarr and Radarr see the transcode in the progress bar, then import the new files from the output folder: put it on the same mount as your library, at the same path in both apps.
      </p>
      <Pick
        label="If a transcode fails"
        value={e.queue.failurePolicy}
        options={[
          { id: 'fail_open', label: 'Import the original file anyway (recommended)' },
          { id: 'fail_closed', label: 'Hold the job and show an error' },
        ]}
        onChange={(v) => edit((c) => (c.queue.failurePolicy = v))}
      />
      <Num
        label="Progress bar split (% for the real download)"
        hint="Sonarr or Radarr sees the download fill this much, then the encode fills the rest."
        min={50}
        max={98}
        value={Math.round(e.progress.downloadShare * 100)}
        onChange={(v) => edit((c) => (c.progress.downloadShare = v / 100))}
      />
      <div className="flex flex-wrap items-center gap-2">
        <Button isPending={busy} isDisabled={!dirty} onPress={save}>
          Save shared settings
        </Button>
        <Button variant="secondary" isPending={checking} isDisabled={dirty || view.profiles.length === 0} onPress={() => check(false)}>
          Check folders
        </Button>
        {foldersMissing && (
          <Button variant="secondary" isPending={checking} isDisabled={dirty} onPress={() => check(true)}>
            Create missing folders
          </Button>
        )}
        {dirty && <span className="text-sm text-muted">Save your changes before checking.</span>}
      </div>
      {report && !dirty && <FoldersResult report={report} />}
    </Section>
  )
}
