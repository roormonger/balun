import { Button, Card, Chip, Spinner, Switch, toast } from '@heroui/react'
import { videoSummary } from '../encoders'
import { useRef, useState } from 'react'
import { Link } from 'react-router'
import { api, errMsg, type Profile, type ProfilesView } from '../api'
import { ProfileModal } from '../components/ProfileModal'
import { copyOf, exportProfile, readProfileFile } from '../profileShare'
import { usePoll } from '../usePoll'
import { ErrorAlert } from './Dashboard'

export default function Profiles() {
  const { data, error, setData } = usePoll<ProfilesView>('/profiles')
  // The add/edit dialog: `profile` null means a new one. formKey remounts the form on each open.
  const [modal, setModal] = useState<{
    open: boolean
    profile: Profile | null
    key: number
  }>({ open: false, profile: null, key: 0 })
  const openModal = (profile: Profile | null) => setModal((m) => ({ open: true, profile, key: m.key + 1 }))
  const fileInput = useRef<HTMLInputElement>(null)
  const [confirming, setConfirming] = useState('')
  const [busy, setBusy] = useState('')

  if (!data) return error ? <ErrorAlert text={error} /> : <Spinner />

  const names = data.profiles.map((p) => p.name)

  // A copy or an import is saved without categories (each belongs to one profile, and to this setup):
  // it does nothing until they are chosen, and its card says so.
  async function add(make: () => Promise<Profile> | Profile, what: string) {
    try {
      const p = await make()
      setData(await api<ProfilesView>('POST', '/profiles', p))
      toast.success(`${what} as “${p.name}”. Choose its categories to start using it.`)
    } catch (e) {
      toast.danger(errMsg(e))
    }
  }
  const copy = (p: Profile) => add(() => copyOf(p, names), 'Copied')
  const importFile = (file: File | undefined) => {
    if (file && data) void add(() => readProfileFile(file, data.defaultProfile, names), 'Imported')
  }

  // Turning a profile on checks it (complete, no clash, its categories and folder exist); off is always allowed.
  async function setEnabled(p: Profile, on: boolean) {
    setBusy('e' + p.id)
    try {
      setData(
        await api<ProfilesView>('PUT', `/profiles/${p.id}/enabled`, {
          enabled: on,
        }),
      )
      toast.success(on ? `Profile “${p.name}” is on.` : `Profile “${p.name}” is off: its downloads are left alone.`)
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy('')
    }
  }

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
            A profile is a set of transcode settings. An automatic profile watches a download category (a torrent one, a usenet one, or both) and transcodes
            what finishes there; a manual one is only used for jobs you start yourself.
          </p>
        </div>
        <div className="flex shrink-0 gap-2">
          <input
            ref={fileInput}
            type="file"
            accept=".json,application/json"
            className="hidden"
            onChange={(e) => {
              void importFile(e.target.files?.[0])
              e.target.value = ''
            }}
          />
          <Button variant="secondary" onPress={() => fileInput.current?.click()}>
            Import
          </Button>
          <Button onPress={() => openModal(null)}>Add profile</Button>
        </div>
      </div>

      <div className="grid items-start gap-5 [grid-template-columns:repeat(auto-fill,minmax(26rem,1fr))]">
        {data.profiles.length === 0 && (
          <Card>
            <Card.Header>
              <Card.Title>No profiles yet</Card.Title>
              <Card.Description>
                Add a profile to choose how files are transcoded. Try it on a manual job first, then make it automatic and pick a category.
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
          const auto = p.mode === 'auto'
          const problems = data.problems[p.id] ?? []
          const missing =
            (p.category !== '' && data.connected && !data.categories.includes(p.category)) ||
            (p.sabCategory !== '' && data.sabConnected && !data.sabCategories.includes(p.sabCategory))
          return (
            <Card key={p.id} className={auto && p.disabled ? 'opacity-80' : ''}>
              <Card.Header>
                <div className="flex items-start justify-between gap-3">
                  <div className="flex flex-wrap items-center gap-2">
                    {(problems.length > 0 || missing) && (
                      <span
                        role="img"
                        aria-label={missing ? 'A category is missing in a download client' : 'Not complete'}
                        title={missing ? 'A category of this profile does not exist in a download client.' : problems.join(' ')}
                        className={'size-2.5 shrink-0 animate-pulse rounded-full ' + (missing ? 'bg-danger' : 'bg-warning')}
                      />
                    )}
                    <Card.Title>{p.name}</Card.Title>
                    {!auto && <Chip size="sm">manual</Chip>}
                    {p.category && <Chip size="sm">torrent: {p.category}</Chip>}
                    {p.sabCategory && <Chip size="sm">usenet: {p.sabCategory}</Chip>}
                    {missing && (
                      <Chip size="sm" color="danger">
                        category missing in a download client
                      </Chip>
                    )}
                  </div>
                  {auto && (
                    <Switch
                      aria-label={`Profile ${p.name} on or off`}
                      isSelected={!p.disabled}
                      isDisabled={busy === 'e' + p.id || (p.disabled && problems.length > 0)}
                      onChange={(on) => void setEnabled(p, on)}
                    >
                      <Switch.Content>
                        <Switch.Control>
                          <Switch.Thumb />
                        </Switch.Control>
                      </Switch.Content>
                    </Switch>
                  )}
                </div>
                <Card.Description>{summary(p)}</Card.Description>
                {problems.length > 0 && (
                  <ul className="mt-1 flex list-disc flex-col gap-0.5 pl-4 text-xs text-warning">
                    {problems.map((t) => (
                      <li key={t}>{t}</li>
                    ))}
                  </ul>
                )}
                {problems.length > 0 && p.disabled && <p className="mt-1 text-xs text-muted">Off until that is sorted out; the switch works then.</p>}
              </Card.Header>
              <Card.Footer className="flex gap-2">
                <Button variant="secondary" onPress={() => openModal(p)}>
                  Edit
                </Button>
                <Button variant="secondary" onPress={() => copy(p)}>
                  Copy
                </Button>
                <Button variant="secondary" onPress={() => exportProfile(p)}>
                  Export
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
