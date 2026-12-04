import { Button, Card, Input, Label, Spinner, TextField, toast } from '@heroui/react'
import { useState } from 'react'
import { api, errMsg, type AuthStatus, type LogSettingsView, type SecretKeyStatus } from '../../api'
import { Num, Section, Toggle } from '../../components/Form'
import { usePoll } from '../../usePoll'
import { ErrorAlert } from '../Dashboard'
import { Health } from './Health'
import { Heading, Mono, useRevealed } from './shared'

export function SecurityCard({ onAuthChange }: { onAuthChange: () => void }) {
  const { data, setData } = usePoll<AuthStatus>('/auth/status')
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [again, setAgain] = useState('')
  const [busy, setBusy] = useState('')
  if (!data) return <Spinner />

  const has = data.required
  const tooShort = next.length > 0 && next.length < 8
  const mismatch = again.length > 0 && next !== again
  const ready = next.length >= 8 && next === again && (!has || current !== '')

  async function call(name: string, method: string, path: string, body: unknown, done: string) {
    setBusy(name)
    try {
      setData(await api<AuthStatus>(method, path, body))
      setCurrent('')
      setNext('')
      setAgain('')
      toast.success(done)
      onAuthChange()
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy('')
    }
  }

  return (
    <Card>
      <Card.Header>
        <Card.Title>Security</Card.Title>
        <Card.Description>
          {has
            ? data.source === 'env'
              ? 'Password set by GUI_PASSWORD (change it there).'
              : 'The GUI is password protected.'
            : 'No password: anyone who can reach this port can change settings.'}
        </Card.Description>
      </Card.Header>
      <Card.Content className="flex flex-col gap-4">
        {data.canChange && (
          <>
            {has && (
              <TextField value={current} onChange={setCurrent} type="password">
                <Label>Current password</Label>
                <Input variant="secondary" autoComplete="current-password" />
              </TextField>
            )}
            <TextField value={next} onChange={setNext} type="password">
              <Label>{has ? 'New password' : 'Password'}</Label>
              <Input variant="secondary" autoComplete="new-password" />
              {tooShort && <p className="text-xs text-danger">At least 8 characters.</p>}
            </TextField>
            <TextField value={again} onChange={setAgain} type="password">
              <Label>Type it again</Label>
              <Input variant="secondary" autoComplete="new-password" />
              {mismatch && <p className="text-xs text-danger">The two do not match.</p>}
            </TextField>
            <div className="flex flex-wrap gap-2">
              <Button
                isPending={busy === 'set'}
                isDisabled={!ready}
                onPress={() => call('set', 'PUT', '/auth/password', { current, password: next }, has ? 'Password changed.' : 'Password set.')}
              >
                {has ? 'Change password' : 'Set password'}
              </Button>
              {has && (
                <Button
                  variant="ghost"
                  isPending={busy === 'remove'}
                  isDisabled={current === ''}
                  onPress={() => call('remove', 'POST', '/auth/password/remove', { current }, 'Password removed. The GUI is open to anyone who can reach it.')}
                >
                  Remove password
                </Button>
              )}
            </div>
            {has && <p className="text-xs text-muted">Forgot it? Set GUI_PASSWORD and restart.</p>}
          </>
        )}
        <EncryptionKeySection />
      </Card.Content>
    </Card>
  )
}

// Where the key that encrypts the saved passwords and API keys comes from, and how to move it to
// an environment variable (a secret or .env file) so it is kept outside the data folder.
function EncryptionKeySection() {
  const { data } = usePoll<SecretKeyStatus>('/secrets')
  const revealedKey = useRevealed()?.encryptionKey
  const [password, setPassword] = useState('')
  const [shown, setShown] = useState('')
  const [busy, setBusy] = useState(false)
  // With "Reveal keys" on, the key is shown as well (it is shown by its own password prompt otherwise).
  const line = shown || (revealedKey ? 'SECRET_KEY=' + revealedKey : '')
  const setLine = setShown
  if (!data) return null

  async function reveal() {
    setBusy(true)
    try {
      const r = await api<{ line: string }>('POST', '/secrets/reveal', { password })
      setLine(r.line)
      setPassword('')
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy(false)
    }
  }

  async function copy() {
    try {
      await navigator.clipboard.writeText(line)
      toast.success('Copied.')
    } catch {
      toast.danger('Could not copy. Select the text and copy it by hand.')
    }
  }

  return (
    <div className="flex flex-col gap-3 border-t border-separator pt-5">
      <Heading>Encryption key</Heading>
      {data.source === '' && <p className="text-xs text-danger">Saved credentials are not encrypted (no key).</p>}
      {data.source === 'env' && <p className="text-xs text-muted">Encrypted with SECRET_KEY. Keep that value safe.</p>}
      {data.source === 'file' && (
        <>
          <p className="text-xs text-muted">
            Key file: <Mono>{data.keyFile ?? 'secret.key'}</Mono>. Put the key in SECRET_KEY to keep it outside the data folder.
          </p>
          {line ? (
            <div className="flex flex-col gap-2">
              <code className="rounded bg-default p-2 text-xs break-all">{line}</code>
              <div className="flex gap-2">
                <Button size="sm" variant="secondary" onPress={copy}>
                  Copy
                </Button>
                <Button size="sm" variant="ghost" onPress={() => setLine('')}>
                  Hide
                </Button>
              </div>
              <p className="text-xs text-muted">With this key, a copy of the database can be read. Keep it private.</p>
            </div>
          ) : data.canReveal ? (
            <div className="flex flex-wrap items-end gap-2">
              <TextField className="min-w-44 flex-1" value={password} onChange={setPassword} type="password">
                <Label>GUI password, to show the key</Label>
                <Input variant="secondary" autoComplete="current-password" />
              </TextField>
              <Button variant="secondary" isPending={busy} isDisabled={password === ''} onPress={reveal}>
                Show the key
              </Button>
            </div>
          ) : (
            <p className="text-xs text-muted">
              Set a GUI password to show it here, or read the file: <Mono>{`docker exec <container> cat ${data.keyFile ?? '/data/secret.key'}`}</Mono>
            </p>
          )}
        </>
      )}
    </div>
  )
}

export function LogsCard() {
  const { data, error, setData } = usePoll<LogSettingsView>('/logs/settings')
  if (!data) return error ? <ErrorAlert text={error} /> : <Spinner />
  return <LogsForm key={JSON.stringify(data.settings)} view={data} onView={setData} />
}

function LogsForm({ view, onView }: { view: LogSettingsView; onView: (v: LogSettingsView) => void }) {
  const [items, setItems] = useState(view.settings.maxItems)
  const [days, setDays] = useState(view.settings.maxAgeDays)
  const [busy, setBusy] = useState('')
  const dirty = items !== view.settings.maxItems || days !== view.settings.maxAgeDays

  async function call(name: string, method: string, path: string, body?: unknown) {
    setBusy(name)
    try {
      const v = await api<LogSettingsView>(method, path, body)
      onView(v)
      toast.success(v.purged > 0 ? `Saved. Deleted ${v.purged} old job log${v.purged === 1 ? '' : 's'}.` : name === 'purge' ? 'Nothing to purge.' : 'Saved.')
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy('')
    }
  }

  return (
    <Card>
      <Card.Header>
        <Card.Title>Logs</Card.Title>
        <Card.Description>Old job logs are deleted automatically, oldest first.</Card.Description>
      </Card.Header>
      <Card.Content className="flex flex-col gap-5">
        <Num
          label="Job logs to keep"
          hint="Newest N jobs. Default 500; 0 = no limit."
          min={0}
          max={100000}
          value={items}
          onChange={setItems}
        />
        <Num
          label="Delete logs older than (days)"
          hint="From last activity. 0 = never."
          min={0}
          max={3650}
          value={days}
          onChange={setDays}
        />
        <div className="flex flex-wrap gap-2">
          <Button isPending={busy === 'save'} isDisabled={!dirty} onPress={() => call('save', 'PUT', '/logs/settings', { maxItems: items, maxAgeDays: days })}>
            Save
          </Button>
          <Button variant="secondary" isDisabled={dirty || busy !== ''} isPending={busy === 'purge'} onPress={() => call('purge', 'POST', '/logs/purge')}>
            Purge now
          </Button>
          <Button
            variant="ghost"
            isDisabled={busy !== ''}
            onPress={() => {
              setItems(view.defaults.maxItems)
              setDays(view.defaults.maxAgeDays)
            }}
          >
            Reset to defaults
          </Button>
        </div>
        <p className="text-xs text-muted">
          Stored: {view.stats.jobs} job log{view.stats.jobs === 1 ? '' : 's'} ({view.stats.lines} lines).
        </p>
      </Card.Content>
    </Card>
  )
}

// What Sonarr and Radarr see in the progress bar of a download that is being transcoded.
function ProgressCard() {
  const { data, setData } = usePoll<{ downloadShare: number }>('/progress')
  const [pct, setPct] = useState<number | null>(null)
  const [busy, setBusy] = useState(false)
  if (!data) return <Spinner />
  const saved = Math.round(data.downloadShare * 100)
  const value = pct ?? saved

  async function save() {
    setBusy(true)
    try {
      setData(await api<{ downloadShare: number }>('PUT', '/progress', { downloadShare: value / 100 }))
      setPct(null)
      toast.success('Progress bar split saved.')
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Card>
      <Card.Header>
        <Card.Title>Progress bar</Card.Title>
        <Card.Description>How Sonarr and Radarr see a download that is being transcoded: the real download fills the first part, the transcode the rest.</Card.Description>
      </Card.Header>
      <Card.Content className="flex flex-col gap-4">
        <Num
          label="Share for the real download (%)"
          hint="50 to 98. At 90, the download fills the bar to 90% and the encode fills the last 10%."
          min={50}
          max={98}
          value={value}
          onChange={setPct}
        />
        <div>
          <Button isPending={busy} isDisabled={value === saved} onPress={() => void save()}>
            Save
          </Button>
        </div>
      </Card.Content>
    </Card>
  )
}

// Whether downloads nobody sent to Balun are processed.
function ScopeCard() {
  const { data, setData } = usePoll<{ onlyArrDownloads: boolean }>('/scope')
  if (!data) return <Spinner />

  async function set(on: boolean) {
    try {
      setData(await api<{ onlyArrDownloads: boolean }>('PUT', '/scope', { onlyArrDownloads: on }))
      toast.success(on ? 'Only downloads an app sent are processed.' : 'Every finished download in a watched category is processed.')
    } catch (e) {
      toast.danger(errMsg(e))
    }
  }

  return (
    <Section title="Which downloads" description="Automatic processing looks at every finished download in a watched category.">
      <Toggle
        label="Only process downloads an app sent"
        description="A finished download that HolyArrs, Sonarr or Radarr does not know is left alone, after waiting 10 minutes for the app to list it. Needs a connected app on the Connection tab."
        on={data.onlyArrDownloads}
        onChange={(v) => void set(v)}
      />
    </Section>
  )
}

// Whether transcoded files are deleted once they are in the library.
function CleanupCard() {
  const { data, setData } = usePoll<{ removeImported: boolean }>('/cleanup')
  if (!data) return <Spinner />

  async function set(on: boolean) {
    try {
      setData(await api<{ removeImported: boolean }>('PUT', '/cleanup', { removeImported: on }))
      toast.success(on ? 'Imported files are deleted from the output folder.' : 'Transcoded files are kept in the output folder.')
    } catch (e) {
      toast.danger(errMsg(e))
    }
  }

  return (
    <Section title="After import" description="An app that copies on import leaves the transcoded file behind.">
      <Toggle
        label="Delete imported files"
        description="A transcoded file is deleted once HolyArrs, Sonarr or Radarr says it imported it. Files it skipped, refused or never imported stay. Needs a connected app on the Connection tab."
        on={data.removeImported}
        onChange={(v) => void set(v)}
      />
    </Section>
  )
}

// Logs, the GUI's own security and the progress bar, then the health of the setup across the full width.
export function System({ onAuthChange }: { onAuthChange: () => void }) {
  return (
    <div className="flex flex-col gap-4">
      <div className="grid items-start gap-4 [grid-template-columns:repeat(auto-fit,minmax(min(100%,24rem),1fr))]">
        <LogsCard />
        <SecurityCard onAuthChange={onAuthChange} />
        <ProgressCard />
        <ScopeCard />
        <CleanupCard />
      </div>
      <Health />
    </div>
  )
}
