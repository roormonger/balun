import { Alert, Button, Card, Input, Label, Spinner, TextField, toast } from '@heroui/react'
import { useState } from 'react'
import { api, errMsg, type ClientsView, type PathRule, type PathsReport } from '../api'
import { MappingResult } from '../components/PathChecks'
import { usePoll } from '../usePoll'
import { ErrorAlert } from './Jobs'

export default function Clients() {
  const { data, error, setData } = usePoll<ClientsView>('/clients')
  if (!data) return error ? <ErrorAlert text={error} /> : <Spinner />
  return <ClientsForm view={data} onView={setData} />
}

const cleaned = (rs: PathRule[]) => rs.filter((r) => r.client || r.app)

// A random key for the emulated SABnzbd (letters and digits only, so it is URL-safe).
function generateKey(): string {
  const b = new Uint8Array(16)
  crypto.getRandomValues(b)
  return Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('')
}

function Mono({ children }: { children: string }) {
  return <code className="rounded bg-default px-1.5 py-0.5">{children}</code>
}

function MapRows({
  title,
  clientLabel,
  placeholder,
  rules,
  onChange,
}: {
  title: string
  clientLabel: string
  placeholder: string
  rules: PathRule[]
  onChange: (rs: PathRule[]) => void
}) {
  const setRule = (i: number, patch: Partial<PathRule>) => onChange(rules.map((r, j) => (j === i ? { ...r, ...patch } : r)))
  return (
    <div className="flex flex-col gap-3">
      <div className="font-medium">{title}</div>
      {rules.length === 0 && <p className="text-sm text-muted">No rows: the paths {clientLabel} reports are used as they are.</p>}
      {rules.map((r, i) => (
        <div key={i} className="flex flex-wrap items-end gap-2">
          <TextField className="min-w-52 flex-1" value={r.client} onChange={(v) => setRule(i, { client: v })}>
            <Label>{clientLabel} sees</Label>
            <Input variant="secondary" placeholder={placeholder} />
          </TextField>
          <span className="pb-2 text-muted">→</span>
          <TextField className="min-w-52 flex-1" value={r.app} onChange={(v) => setRule(i, { app: v })}>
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

function ClientsForm({ view, onView }: { view: ClientsView; onView: (v: ClientsView) => void }) {
  const [url, setUrl] = useState(view.qbit.url)
  const [user, setUser] = useState(view.qbit.username)
  const [pass, setPass] = useState('')
  const [surl, setSurl] = useState(view.sab.url)
  const [skey, setSkey] = useState('')
  const [euser, setEuser] = useState(view.emulated.username)
  const [epass, setEpass] = useState('')
  const [ekey, setEkey] = useState('')
  const [busy, setBusy] = useState('')
  const [qRules, setQRules] = useState<PathRule[]>(view.qbit.pathMap)
  const [sRules, setSRules] = useState<PathRule[]>(view.sab.pathMap)
  const [report, setReport] = useState<PathsReport | null>(null)

  // Runs an API call, shows a toast, and stores the refreshed view the server returns.
  async function run(name: string, okMsg: string, fn: () => Promise<ClientsView | string | void>) {
    setBusy(name)
    try {
      const res = await fn()
      if (res && typeof res === 'object') onView(res)
      toast.success(typeof res === 'string' ? res : okMsg)
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy('')
    }
  }

  const q = view.qbit
  const sb = view.sab
  const qDirty = JSON.stringify(cleaned(qRules)) !== JSON.stringify(q.pathMap)
  const sDirty = JSON.stringify(cleaned(sRules)) !== JSON.stringify(sb.pathMap)
  const mappingDirty = qDirty || sDirty

  async function saveMapping() {
    await run('map', 'Folder mapping saved.', async () => {
      let v: ClientsView | undefined
      if (qDirty) v = await api<ClientsView>('PUT', '/clients/pathmap', { client: 'qbit', rules: qRules })
      if (sDirty) v = await api<ClientsView>('PUT', '/clients/pathmap', { client: 'sab', rules: sRules })
      if (v) {
        setQRules(v.qbit.pathMap)
        setSRules(v.sab.pathMap)
      }
      setReport(null)
      return v
    })
  }

  return (
    <div className="flex max-w-2xl flex-col gap-5">
      <h1 className="text-xl font-semibold">Download clients</h1>
      <p className="-mt-3 text-sm text-muted">
        Connect qBittorrent for torrents, SABnzbd for usenet, or both. HolyArrs connects to this app instead of to them.
      </p>

      <Card>
        <Card.Header>
          <Card.Title>1. Your real qBittorrent</Card.Title>
          <Card.Description>The URL must be reachable from this app (in Docker, use the container name).</Card.Description>
        </Card.Header>
        <Card.Content className="flex flex-col gap-3">
          <TextField value={url} onChange={setUrl}>
            <Label>URL</Label>
            <Input variant="secondary" placeholder="http://qbittorrent:8080" />
          </TextField>
          <TextField value={user} onChange={setUser}>
            <Label>Username</Label>
            <Input variant="secondary" autoComplete="off" />
          </TextField>
          <TextField value={pass} onChange={setPass} type="password">
            <Label>Password {q.hasPassword && <span className="text-muted">(saved; leave blank to keep it)</span>}</Label>
            <Input variant="secondary" autoComplete="new-password" />
          </TextField>
          <div className="flex gap-2">
            <Button
              isPending={busy === 'save'}
              onPress={() =>
                run('save', 'Saved.', () =>
                  api<ClientsView>('PUT', '/clients/qbit', { url, username: user, password: pass }).then((v) => {
                    setPass('')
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
                  api<{ version: string }>('POST', '/clients/qbit/test', { url, username: user, password: pass }).then(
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
        </Card.Content>
      </Card>

      <Card>
        <Card.Header>
          <Card.Title>2. Your real SABnzbd</Card.Title>
          <Card.Description>
            The URL must be reachable from this app. The API key is under Config &gt; General in SABnzbd. Leave this empty if you only use
            torrents.
          </Card.Description>
        </Card.Header>
        <Card.Content className="flex flex-col gap-3">
          <TextField value={surl} onChange={setSurl}>
            <Label>URL</Label>
            <Input variant="secondary" placeholder="http://sabnzbd:8080" />
          </TextField>
          <TextField value={skey} onChange={setSkey} type="password">
            <Label>API key {sb.hasKey && <span className="text-muted">(saved; leave blank to keep it)</span>}</Label>
            <Input variant="secondary" autoComplete="new-password" />
          </TextField>
          <div className="flex gap-2">
            <Button
              isPending={busy === 'ssave'}
              onPress={() =>
                run('ssave', 'Saved.', () =>
                  api<ClientsView>('PUT', '/clients/sab', { url: surl, apiKey: skey }).then((v) => {
                    setSkey('')
                    return v
                  }),
                )
              }
            >
              Save
            </Button>
            <Button
              variant="secondary"
              isPending={busy === 'stest'}
              onPress={() =>
                run('stest', '', () =>
                  api<{ version: string }>('POST', '/clients/sab/test', { url: surl, apiKey: skey }).then(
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
        </Card.Content>
      </Card>

      <Card>
        <Card.Header>
          <Card.Title>3. Folder mapping</Card.Title>
          <Card.Description>
            A download client and this app may mount the same folder at different paths. Each row says: what the client calls a folder,
            and what this app calls it.
          </Card.Description>
        </Card.Header>
        <Card.Content className="flex flex-col gap-5">
          <MapRows title="qBittorrent" clientLabel="qBittorrent" placeholder="/data/torrents" rules={qRules} onChange={setQRules} />
          <MapRows title="SABnzbd" clientLabel="SABnzbd" placeholder="/downloads/complete" rules={sRules} onChange={setSRules} />
          <div className="flex flex-wrap gap-2">
            <Button isPending={busy === 'map'} isDisabled={!mappingDirty} onPress={saveMapping}>
              Save mapping
            </Button>
            <Button
              variant="secondary"
              isPending={busy === 'check'}
              isDisabled={mappingDirty}
              onPress={() => {
                setBusy('check')
                api<PathsReport>('POST', '/paths/check')
                  .then(setReport)
                  .catch((e) => toast.danger(errMsg(e)))
                  .finally(() => setBusy(''))
              }}
            >
              Check mapping
            </Button>
          </div>
          {mappingDirty && <p className="text-sm text-muted">Save the mapping before checking it.</p>}
          {report && <MappingResult report={report} />}
        </Card.Content>
      </Card>

      <Card>
        <Card.Header>
          <Card.Title>4. What HolyArrs connects to</Card.Title>
          <Card.Description>
            Add a downloader in HolyArrs pointing at this app (qBittorrent for torrents, SABnzbd for usenet), using the category of one of
            your profiles, and remove its direct connection to the real client.
          </Card.Description>
        </Card.Header>
        <Card.Content className="flex flex-col gap-5">
          <div className="flex flex-col gap-3">
            <div className="font-medium">qBittorrent</div>
            <p className="text-sm">
              Host <Mono>{view.front.host}</Mono> · Port <Mono>{view.front.port}</Mono>
              <span className="text-muted"> (in Docker, use this container's name instead of the host)</span>
            </p>
            <TextField value={euser} onChange={setEuser}>
              <Label>Username for HolyArrs</Label>
              <Input variant="secondary" autoComplete="off" />
            </TextField>
            <TextField value={epass} onChange={setEpass} type="password">
              <Label>
                Password for HolyArrs {view.emulated.hasPassword && <span className="text-muted">(saved; leave blank to keep it)</span>}
              </Label>
              <Input variant="secondary" autoComplete="new-password" />
            </TextField>
            <div>
              <Button
                isPending={busy === 'emu'}
                onPress={() =>
                  run('emu', 'Saved the credentials HolyArrs will use.', () =>
                    api<ClientsView>('PUT', '/clients/emulated', { username: euser, password: epass }).then((v) => {
                      setEpass('')
                      return v
                    }),
                  )
                }
              >
                Save
              </Button>
            </div>
          </div>

          <div className="flex flex-col gap-3 border-t border-separator pt-5">
            <div className="font-medium">SABnzbd</div>
            <p className="text-sm">
              Host <Mono>{view.front.host}</Mono> · Port <Mono>{view.front.sabPort}</Mono>
              <span className="text-muted"> (in Docker, use this container's name instead of the host)</span>
            </p>
            <TextField value={ekey} onChange={setEkey}>
              <Label>API key for HolyArrs {view.emulatedSab.hasKey && <span className="text-muted">(saved; leave blank to keep it)</span>}</Label>
              <Input variant="secondary" autoComplete="off" />
            </TextField>
            <div className="flex gap-2">
              <Button
                isPending={busy === 'esab'}
                onPress={() =>
                  run('esab', 'Saved the API key HolyArrs will use.', () =>
                    api<ClientsView>('PUT', '/clients/emulated-sab', { apiKey: ekey }).then((v) => {
                      setEkey('')
                      return v
                    }),
                  )
                }
              >
                Save
              </Button>
              <Button variant="secondary" onPress={() => setEkey(generateKey())}>
                Generate
              </Button>
            </div>
            {ekey && <p className="text-sm text-muted">Press Save, then copy this key into HolyArrs: it is not shown again afterwards.</p>}
          </div>
        </Card.Content>
      </Card>

      {view.setupDone ? (
        <Alert status="success">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Title>Setup complete</Alert.Title>
            <Alert.Description>The front doors are passing requests through.</Alert.Description>
          </Alert.Content>
        </Alert>
      ) : (
        <Alert status="warning">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Title>Setup incomplete</Alert.Title>
            <Alert.Description>Connect a download client, add a profile and set the credentials HolyArrs will use for it.</Alert.Description>
          </Alert.Content>
        </Alert>
      )}
    </div>
  )
}
