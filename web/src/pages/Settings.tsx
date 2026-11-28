import { Alert, Button, Card, Chip, Input, Label, Modal, Spinner, TextField, toast } from '@heroui/react'
import { createContext, useContext, useEffect, useState, type FormEvent } from 'react'
import { api, errMsg, type AuthStatus, type ClientsView, type SecretKeyStatus, type HolyArrsReport, type HolyArrsView, type LogSettingsView, type PathRule, type PathsReport, type RevealedSecrets } from '../api'
import { Num, Pick } from '../components/Form'
import { MappingResult } from '../components/PathChecks'
import { usePoll } from '../usePoll'
import { ErrorAlert } from './Jobs'

export default function Settings({ onAuthChange, authRequired }: { onAuthChange: () => void; authRequired: boolean }) {
  const { data, error, setData } = usePoll<ClientsView>('/clients')
  if (!data) return error ? <ErrorAlert text={error} /> : <Spinner />
  return <SettingsForm view={data} onView={setData} onAuthChange={onAuthChange} authRequired={authRequired} />
}

// The dialog that asks for the GUI password before every stored key and password is shown.
function RevealDialog({ isOpen, onClose, onRevealed }: { isOpen: boolean; onClose: () => void; onRevealed: (r: RevealedSecrets) => void }) {
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const r = await api<RevealedSecrets>('POST', '/secrets/reveal-all', { password })
      setPassword('')
      onRevealed(r)
    } catch (err) {
      setError(errMsg(err))
      setPassword('')
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal.Backdrop
      isOpen={isOpen}
      onOpenChange={(open) => {
        if (!open) {
          setPassword('')
          setError('')
          onClose()
        }
      }}
    >
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-sm">
          <Modal.CloseTrigger />
          <form onSubmit={submit}>
            <Modal.Header>
              <Modal.Heading>Reveal keys</Modal.Heading>
              <p className="mt-1 text-sm text-muted">
                Enter the GUI password to show every saved password and API key on this page. They stay shown until you leave the page.
              </p>
            </Modal.Header>
            <Modal.Body className="flex flex-col gap-3 p-6">
              <TextField value={password} onChange={setPassword} type="password" autoFocus>
                <Label>GUI password</Label>
                <Input variant="secondary" autoComplete="current-password" />
              </TextField>
              {error && <p className="text-sm text-danger">{error}</p>}
            </Modal.Body>
            <Modal.Footer>
              <Button slot="close" variant="secondary" type="button">
                Cancel
              </Button>
              <Button type="submit" isPending={busy} isDisabled={password === ''}>
                Reveal
              </Button>
            </Modal.Footer>
          </form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  )
}

const cleaned = (rs: PathRule[]) => rs.filter((r) => r.client || r.app)

// "Reveal keys" fills this in (after the GUI password was confirmed). It lives in the Settings page's
// state, so leaving the page forgets it.
const RevealContext = createContext<RevealedSecrets | null>(null)
const useRevealed = () => useContext(RevealContext)

// A hidden field: empty (password-style) normally, showing the stored value while keys are revealed.
function useSecretField(revealed: string | undefined) {
  const [value, setValue] = useState('')
  useEffect(() => setValue(revealed ?? ''), [revealed])
  // After a save: clear what was typed, unless the keys are on show (then the field keeps its value).
  const afterSave = () => {
    if (revealed === undefined) setValue('')
  }
  return { value, setValue, afterSave, type: revealed === undefined ? ('password' as const) : ('text' as const), hint: revealed === undefined }
}

// A random key for the emulated SABnzbd (letters and digits only, so it is URL-safe).
function generateKey(): string {
  const b = new Uint8Array(16)
  crypto.getRandomValues(b)
  return Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('')
}

function Mono({ children }: { children: string }) {
  return <code className="rounded bg-default px-1.5 py-0.5">{children}</code>
}

// Runs an API call, shows a toast, and stores the refreshed view the server returns.
function useRun(onView: (v: ClientsView) => void) {
  const [busy, setBusy] = useState('')
  async function run(name: string, okMsg: string, fn: () => Promise<ClientsView | string | void>) {
    setBusy(name)
    try {
      const res = await fn()
      if (res && typeof res === 'object') onView(res)
      const msg = typeof res === 'string' ? res : okMsg
      if (msg) toast.success(msg)
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy('')
    }
  }
  return { busy, run }
}

function Heading({ children }: { children: string }) {
  return <h3 className="text-base font-semibold">{children}</h3>
}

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
      {rules.length === 0 && <p className="text-sm text-muted">No rows: the paths {clientLabel} reports are used as they are.</p>}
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
function MappingSection({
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
      <p className="text-sm text-muted">
        {clientLabel} and this app may mount the same folder at different paths. Each row says what {clientLabel} calls a folder and what
        this app calls it.
      </p>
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

function QbitCard({ view, onView }: { view: ClientsView; onView: (v: ClientsView) => void }) {
  const q = view.qbit
  const { busy, run } = useRun(onView)
  const [url, setUrl] = useState(q.url)
  const [method, setMethod] = useState<'password' | 'key'>(q.method)
  const [user, setUser] = useState(q.username)
  const r = useRevealed()
  const passF = useSecretField(r?.qbitPassword)
  const keyF = useSecretField(r?.qbitApiKey)
  const body = { url, method, username: user, password: passF.value, apiKey: keyF.value }
  return (
    <Card>
      <Card.Header>
        <Card.Title>qBittorrent</Card.Title>
        <Card.Description>Your real qBittorrent, for torrents. The URL must be reachable from this app (in Docker, use the container name).</Card.Description>
      </Card.Header>
      <Card.Content className="flex flex-col gap-5">
        <div className="flex flex-col gap-3">
          <Heading>Connection</Heading>
          <TextField value={url} onChange={setUrl}>
            <Label>URL</Label>
            <Input variant="secondary" placeholder="http://qbittorrent:8080" />
          </TextField>
          <Pick
            label="Sign in with"
            value={method}
            options={[
              { id: 'password', label: 'Username and password' },
              { id: 'key', label: 'API key (qBittorrent 5.2 or newer)' },
            ]}
            onChange={(v) => setMethod(v as 'password' | 'key')}
          />
          {method === 'password' ? (
            <>
              <TextField value={user} onChange={setUser}>
                <Label>Username</Label>
                <Input variant="secondary" autoComplete="off" />
              </TextField>
              <TextField value={passF.value} onChange={passF.setValue} type={passF.type}>
                <Label>Password {q.hasPassword && passF.hint && <span className="text-muted">(saved; leave blank to keep it)</span>}</Label>
                <Input variant="secondary" autoComplete="new-password" />
              </TextField>
            </>
          ) : (
            <TextField value={keyF.value} onChange={keyF.setValue} type={keyF.type}>
              <Label>API key {q.hasApiKey && keyF.hint && <span className="text-muted">(saved; leave blank to keep it)</span>}</Label>
              <Input variant="secondary" autoComplete="new-password" />
              <p className="text-xs text-muted">Make one in qBittorrent under Options &gt; Web UI.</p>
            </TextField>
          )}
          <div className="flex gap-2">
            <Button
              isPending={busy === 'save'}
              onPress={() =>
                run('save', 'Saved.', () =>
                  api<ClientsView>('PUT', '/clients/qbit', body).then((v) => {
                    passF.afterSave()
                    keyF.afterSave()
                    return v
                  }),
                )
              }
            >
              Save
            </Button>
            <Button
              variant="secondary"
              isPending={busy === 'test'}
              onPress={() =>
                run('test', '', () =>
                  api<{ version: string }>('POST', '/clients/qbit/test', body).then(
                    (r) => `Connected to qBittorrent ${r.version} (not saved yet; press Save)`,
                  ),
                )
              }
            >
              Test connection
            </Button>
          </div>
          {q.connected && <p className="text-sm text-success">Connected: qBittorrent {q.version}</p>}
          {!q.connected && q.connError && <p className="text-sm text-danger">{q.connError}</p>}
        </div>
        <MappingSection clientKey="qbit" clientLabel="qBittorrent" placeholder="/data/torrents" saved={q.pathMap} onView={onView} />
      </Card.Content>
    </Card>
  )
}

function SabCard({ view, onView }: { view: ClientsView; onView: (v: ClientsView) => void }) {
  const sb = view.sab
  const { busy, run } = useRun(onView)
  const [url, setUrl] = useState(sb.url)
  const keyF = useSecretField(useRevealed()?.sabApiKey)
  return (
    <Card>
      <Card.Header>
        <Card.Title>SABnzbd</Card.Title>
        <Card.Description>
          Your real SABnzbd, for usenet. The API key is under Config &gt; General in SABnzbd. Leave this empty if you only use torrents.
        </Card.Description>
      </Card.Header>
      <Card.Content className="flex flex-col gap-5">
        <div className="flex flex-col gap-3">
          <Heading>Connection</Heading>
          <TextField value={url} onChange={setUrl}>
            <Label>URL</Label>
            <Input variant="secondary" placeholder="http://sabnzbd:8080" />
          </TextField>
          <TextField value={keyF.value} onChange={keyF.setValue} type={keyF.type}>
            <Label>API key {sb.hasKey && keyF.hint && <span className="text-muted">(saved; leave blank to keep it)</span>}</Label>
            <Input variant="secondary" autoComplete="new-password" />
          </TextField>
          <div className="flex gap-2">
            <Button
              isPending={busy === 'save'}
              onPress={() =>
                run('save', 'Saved.', () =>
                  api<ClientsView>('PUT', '/clients/sab', { url, apiKey: keyF.value }).then((v) => {
                    keyF.afterSave()
                    return v
                  }),
                )
              }
            >
              Save
            </Button>
            <Button
              variant="secondary"
              isPending={busy === 'test'}
              onPress={() =>
                run('test', '', () =>
                  api<{ version: string }>('POST', '/clients/sab/test', { url, apiKey: keyF.value }).then(
                    (r) => `Connected to SABnzbd ${r.version} (not saved yet; press Save)`,
                  ),
                )
              }
            >
              Test connection
            </Button>
          </div>
          {sb.connected && <p className="text-sm text-success">Connected: SABnzbd {sb.version}</p>}
          {!sb.connected && sb.connError && <p className="text-sm text-danger">{sb.connError}</p>}
        </div>
        <MappingSection clientKey="sab" clientLabel="SABnzbd" placeholder="/downloads/complete" saved={sb.pathMap} onView={onView} />
      </Card.Content>
    </Card>
  )
}

// The addresses HolyArrs can use for an emulated client. The GUI's own address works with a
// path (so one port is enough); the dedicated port is the fallback if HolyArrs does not
// accept an address with a path.
function Addresses({ paths, port, hostName }: { paths: string[]; port: string; hostName: string }) {
  const here = `${window.location.protocol}//${window.location.host}`
  const items = [...paths.map((p) => here + p), ...(port ? [`${window.location.protocol}//${hostName}:${port}`] : [])]
  return (
    <div className="flex flex-col gap-1 text-sm">
      <span>Address for HolyArrs (any one of these):</span>
      {items.map((a) => (
        <Mono key={a}>{a}</Mono>
      ))}
      <span className="text-muted">
        In Docker, use this container's name instead of the host. The plain address and the dedicated port are the standard shape; if
        HolyArrs does not accept an address with a path, use one of those.
      </span>
    </div>
  )
}

function HolyArrsCard({ view, onView }: { view: ClientsView; onView: (v: ClientsView) => void }) {
  const { busy, run } = useRun(onView)
  const [user, setUser] = useState(view.emulated.username)
  const r = useRevealed()
  const passF = useSecretField(r?.emulatedPassword)
  const qkeyF = useSecretField(r?.emulatedApiKey)
  const keyF = useSecretField(r?.emulatedSabApiKey)
  return (
    <Card>
      <Card.Header>
        <Card.Title>HolyArrs</Card.Title>
        <Card.Description>
          Add a downloader in HolyArrs pointing at this app (qBittorrent for torrents, SABnzbd for usenet), using the category of one of your
          profiles, and remove its direct connection to the real client.
        </Card.Description>
      </Card.Header>
      <Card.Content className="flex flex-col gap-5">
        <div className="flex flex-col gap-3">
          <Heading>qBittorrent downloader</Heading>
          <Addresses paths={['/qbit', '']} port={view.front.port} hostName={view.front.host} />
          <TextField value={user} onChange={setUser}>
            <Label>Username for HolyArrs</Label>
            <Input variant="secondary" autoComplete="off" />
          </TextField>
          <TextField value={passF.value} onChange={passF.setValue} type={passF.type}>
            <Label>
              Password for HolyArrs{' '}
              {view.emulated.hasPassword && passF.hint && <span className="text-muted">(saved; leave blank to keep it)</span>}
            </Label>
            <Input variant="secondary" autoComplete="new-password" />
          </TextField>
          <TextField value={qkeyF.value} onChange={qkeyF.setValue}>
            <Label>
              API key for HolyArrs (optional){' '}
              {view.emulated.hasApiKey && qkeyF.hint && <span className="text-muted">(saved; leave blank to keep it)</span>}
            </Label>
            <Input variant="secondary" autoComplete="off" />
            <p className="text-xs text-muted">
              An alternative to the username and password, the way qBittorrent 5.2 and newer sign in. Fill in either, or both.
            </p>
          </TextField>
          <div className="flex gap-2">
            <Button
              isPending={busy === 'emu'}
              onPress={() =>
                run('emu', 'Saved the credentials HolyArrs will use.', () =>
                  api<ClientsView>('PUT', '/clients/emulated', { username: user, password: passF.value, apiKey: qkeyF.value }).then((v) => {
                    passF.afterSave()
                    qkeyF.afterSave()
                    return v
                  }),
                )
              }
            >
              Save
            </Button>
            <Button variant="secondary" onPress={() => qkeyF.setValue('qbt_' + generateKey())}>
              Generate key
            </Button>
          </div>
          {qkeyF.value && qkeyF.hint && (
            <p className="text-sm text-muted">Press Save, then copy this key into HolyArrs: it is not shown again afterwards (unless you reveal keys).</p>
          )}
        </div>

        <div className="flex flex-col gap-3 border-t border-separator pt-5">
          <Heading>SABnzbd downloader</Heading>
          <Addresses paths={['/sab', '/sabnzbd']} port={view.front.sabPort} hostName={view.front.host} />
          <TextField value={keyF.value} onChange={keyF.setValue}>
            <Label>API key for HolyArrs {view.emulatedSab.hasKey && keyF.hint && <span className="text-muted">(saved; leave blank to keep it)</span>}</Label>
            <Input variant="secondary" autoComplete="off" />
          </TextField>
          <div className="flex gap-2">
            <Button
              isPending={busy === 'esab'}
              onPress={() =>
                run('esab', 'Saved the API key HolyArrs will use.', () =>
                  api<ClientsView>('PUT', '/clients/emulated-sab', { apiKey: keyF.value }).then((v) => {
                    keyF.afterSave()
                    return v
                  }),
                )
              }
            >
              Save
            </Button>
            <Button variant="secondary" onPress={() => keyF.setValue(generateKey())}>
              Generate
            </Button>
          </div>
          {keyF.value && keyF.hint && (
            <p className="text-sm text-muted">Press Save, then copy this key into HolyArrs: it is not shown again afterwards (unless you reveal keys).</p>
          )}
        </div>

        <HolyArrsApiSection />
      </Card.Content>
    </Card>
  )
}

// This app's own read-only access to the HolyArrs API. Optional: it lets the app check the
// HolyArrs setup and explain what happened to an import.
function HolyArrsApiSection() {
  const { data, error, setData } = usePoll<HolyArrsView>('/holyarrs')
  if (!data) return error ? <ErrorAlert text={error} /> : <Spinner />
  return <HolyArrsApiForm key={data.url} view={data} onView={setData} />
}

function HolyArrsApiForm({ view, onView }: { view: HolyArrsView; onView: (v: HolyArrsView) => void }) {
  const [url, setUrl] = useState(view.url)
  const keyF = useSecretField(useRevealed()?.holyarrsApiKey)
  const [busy, setBusy] = useState('')
  const [report, setReport] = useState<HolyArrsReport | null>(null)

  async function save(remove = false) {
    setBusy(remove ? 'remove' : 'save')
    try {
      const v = await api<HolyArrsView>('PUT', '/holyarrs', { url: remove ? '' : url, apiKey: remove ? '' : keyF.value })
      keyF.afterSave()
      setReport(null)
      if (remove) setUrl('')
      onView(v)
      toast.success(remove ? 'Removed the connection to HolyArrs.' : v.connected ? 'Saved. Connected to HolyArrs.' : 'Saved.')
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy('')
    }
  }

  async function test() {
    setBusy('test')
    try {
      setReport(await api<HolyArrsReport>('POST', '/holyarrs/test', { url, apiKey: keyF.value }))
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy('')
    }
  }

  return (
    <div className="flex flex-col gap-3 border-t border-separator pt-5">
      <Heading>HolyArrs API (optional)</Heading>
      <p className="text-sm text-muted">
        Lets this app read what HolyArrs knows (its downloads, imports and settings), to check your setup and explain what happened to an
        import. It only reads. In HolyArrs, make a key under Settings &gt; API with the <strong>read</strong> scope.
      </p>
      <TextField value={url} onChange={setUrl}>
        <Label>HolyArrs address</Label>
        <Input variant="secondary" placeholder="http://192.168.1.10:6262" />
        <p className="text-xs text-muted">If HolyArrs runs under a URL base, add it: http://host:6262/holyarrs</p>
      </TextField>
      <TextField value={keyF.value} onChange={keyF.setValue} type={keyF.type}>
        <Label>API key {view.hasKey && keyF.hint && <span className="text-muted">(saved; leave blank to keep it)</span>}</Label>
        <Input variant="secondary" autoComplete="new-password" />
      </TextField>
      <div className="flex flex-wrap gap-2">
        <Button isPending={busy === 'save'} onPress={() => save()}>
          Save
        </Button>
        <Button variant="secondary" isPending={busy === 'test'} isDisabled={url.trim() === ''} onPress={test}>
          Test connection
        </Button>
        {view.configured && (
          <Button variant="ghost" isPending={busy === 'remove'} onPress={() => save(true)}>
            Remove
          </Button>
        )}
      </div>
      {view.configured && view.connected && (
        <p className="text-sm text-success">Connected{view.version ? `: HolyArrs ${view.version}` : ''}</p>
      )}
      {view.configured && !view.connected && view.error && <p className="text-sm text-danger">{view.error}</p>}
      {report && (
        <div className="flex flex-col gap-2 rounded-lg border border-separator p-3 text-sm">
          {report.error && <p className="text-danger">{report.error}</p>}
          {report.connected && <p className="text-success">HolyArrs answered{report.version ? ` (version ${report.version})` : ''}. What this key may read:</p>}
          {report.probes.map((p) => (
            <div key={p.path} className="flex flex-wrap items-start gap-2">
              <Chip size="sm" color={p.ok ? 'success' : 'danger'}>
                {p.ok ? 'allowed' : 'not allowed'}
              </Chip>
              <span className="font-medium">{p.name}</span>
              {p.detail && <span className="text-muted">{p.detail}</span>}
            </div>
          ))}
        </div>
      )}
    </div>
  )
}

function SecurityCard({ onAuthChange }: { onAuthChange: () => void }) {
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
              ? 'The GUI is protected by the GUI_PASSWORD environment variable. Change or remove it there.'
              : 'The GUI is protected by a password. It is stored as a salted hash, never as typed.'
            : 'The GUI has no password: anyone who can reach this port can change settings and replace files. Set one.'}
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
            {has && <p className="text-xs text-muted">Changing the password signs out every other browser. Forgot it? Set GUI_PASSWORD in the environment and restart.</p>}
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
      {data.source === '' && <p className="text-sm text-danger">Saved passwords and API keys are not encrypted: there is no encryption key.</p>}
      {data.source === 'env' && (
        <p className="text-sm text-muted">
          Saved passwords and API keys are encrypted in the database with the key from the SECRET_KEY environment variable. Keep that value
          in your secrets: without it they cannot be read.
        </p>
      )}
      {data.source === 'file' && (
        <>
          <p className="text-sm text-muted">
            SECRET_KEY is not set, so a random key was generated and saved in <Mono>{data.keyFile ?? 'secret.key'}</Mono>. That keeps saved
            passwords and API keys out of sight in a copy of the database alone. To keep the key outside the data folder too, put it in a
            SECRET_KEY environment variable (a secret or a .env file), restart, and the key file is no longer needed.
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
              <p className="text-xs text-muted">Anyone with this key and a copy of the database can read the saved credentials. Do not paste it anywhere public.</p>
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
              Set a GUI password above to be able to show the key here, or read the file on the host, for example{' '}
              <Mono>{`docker exec <container> cat ${data.keyFile ?? '/data/secret.key'}`}</Mono>.
            </p>
          )}
        </>
      )}
    </div>
  )
}

function LogsCard() {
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
        <Card.Description>
          Every job keeps a processing log. Old logs are deleted automatically, oldest first. A job still waiting or running always keeps its
          log, and a limit of 0 turns that rule off.
        </Card.Description>
      </Card.Header>
      <Card.Content className="flex flex-col gap-5">
        <Num
          label="Job logs to keep"
          hint="The logs of this many newest jobs are kept; older ones are deleted, oldest first. Default 500. 0 means no limit."
          min={0}
          max={100000}
          value={items}
          onChange={setItems}
        />
        <Num
          label="Delete logs older than (days)"
          hint="Counted from a job's last activity. 0 means never."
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
        <p className="text-sm text-muted">
          Stored now: {view.stats.jobs} job log{view.stats.jobs === 1 ? '' : 's'} ({view.stats.lines} lines). The request log of what HolyArrs
          calls keeps its newest 2000 requests on its own.
        </p>
      </Card.Content>
    </Card>
  )
}

function SettingsForm({
  view,
  onView,
  onAuthChange,
  authRequired,
}: {
  view: ClientsView
  onView: (v: ClientsView) => void
  onAuthChange: () => void
  authRequired: boolean
}) {
  // Kept in this component's state only: leaving the Settings page forgets the revealed keys.
  const [revealed, setRevealed] = useState<RevealedSecrets | null>(null)
  const [asking, setAsking] = useState(false)
  return (
    <RevealContext.Provider value={revealed}>
    <div className="flex flex-col gap-5">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="text-xl font-semibold">Settings</h1>
          <p className="text-sm text-muted">
            Connect qBittorrent for torrents, SABnzbd for usenet, or both. HolyArrs connects to this app instead of to them.
          </p>
        </div>
        {view.setupDone ? (
          <Alert status="success" className="max-w-md">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Title>Setup complete</Alert.Title>
              <Alert.Description>The front doors are passing requests through.</Alert.Description>
            </Alert.Content>
          </Alert>
        ) : (
          <Alert status="warning" className="max-w-md">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Title>Setup incomplete</Alert.Title>
              <Alert.Description>Connect a download client, add a profile and set the credentials HolyArrs will use for it.</Alert.Description>
            </Alert.Content>
          </Alert>
        )}
      </div>

      <div className="flex flex-wrap items-center gap-3">
        {revealed ? (
          <>
            <Button variant="secondary" onPress={() => setRevealed(null)}>
              Hide keys
            </Button>
            <span className="text-sm text-warning">Keys and passwords are shown until you leave this page.</span>
          </>
        ) : authRequired ? (
          <Button variant="secondary" onPress={() => setAsking(true)}>
            Reveal keys
          </Button>
        ) : (
          <>
            <Button variant="secondary" isDisabled>
              Reveal keys
            </Button>
            <span className="text-sm text-muted">Set a GUI password (Security, below) first: keys are only shown to a signed-in user who confirms it.</span>
          </>
        )}
      </div>
      <RevealDialog
        isOpen={asking}
        onClose={() => setAsking(false)}
        onRevealed={(r) => {
          setRevealed(r)
          setAsking(false)
        }}
      />

      {/* Two columns on a normal wide screen, all four in a row on an ultrawide one. */}
      <div className="grid grid-cols-1 items-start gap-5 xl:max-ultra:grid-cols-2 ultra:grid-cols-4">
        <QbitCard view={view} onView={onView} />
        <SabCard view={view} onView={onView} />
        <HolyArrsCard view={view} onView={onView} />
        <div className="flex flex-col gap-5">
          <LogsCard />
          <SecurityCard onAuthChange={onAuthChange} />
        </div>
      </div>
    </div>
    </RevealContext.Provider>
  )
}
