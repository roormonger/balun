import { Alert, Button, Card, Input, Label, ListBox, Select, Spinner, TextField, toast } from '@heroui/react'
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

function ClientsForm({ view, onView }: { view: ClientsView; onView: (v: ClientsView) => void }) {
  const [url, setUrl] = useState(view.qbit.url)
  const [user, setUser] = useState(view.qbit.username)
  const [pass, setPass] = useState('')
  const [newCat, setNewCat] = useState('')
  const [euser, setEuser] = useState(view.emulated.username)
  const [epass, setEpass] = useState('')
  const [busy, setBusy] = useState('')
  const [rules, setRules] = useState<PathRule[]>(view.qbit.pathMap)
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
  const setRule = (i: number, patch: Partial<PathRule>) => setRules((rs) => rs.map((r, j) => (j === i ? { ...r, ...patch } : r)))
  const mappingDirty = JSON.stringify(rules.filter((r) => r.client || r.app)) !== JSON.stringify(q.pathMap)

  return (
    <div className="flex max-w-2xl flex-col gap-5">
      <h1 className="text-xl font-semibold">Download clients</h1>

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
                run('save', 'Saved. Now pick the category HolyArrs uses.', () =>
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

      {!q.connected && (
        <Card className="opacity-60">
          <Card.Header>
            <Card.Title>2. Category HolyArrs uses</Card.Title>
            <Card.Description>Connect and save qBittorrent above first, then pick the category here.</Card.Description>
          </Card.Header>
        </Card>
      )}

      {q.connected && (
        <Card>
          <Card.Header>
            <Card.Title>2. Category HolyArrs uses</Card.Title>
            <Card.Description>
              Only downloads in this category are tracked and (later) transcoded. Everything else passes through untouched.
            </Card.Description>
          </Card.Header>
          <Card.Content className="flex flex-col gap-3">
            {q.categoryError && <p className="text-sm text-danger">{q.categoryError}</p>}
            {q.categoryMissing && (
              <Alert status="danger">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description>
                    The selected category “{q.category}” no longer exists in qBittorrent. Pick again.
                  </Alert.Description>
                </Alert.Content>
              </Alert>
            )}
            {q.categories.length > 0 ? (
              <Select
                className="max-w-xs"
                variant="secondary"
                placeholder="Choose a category…"
                value={q.category && !q.categoryMissing ? q.category : null}
                onChange={(key) =>
                  run('cat', `Category set to “${String(key)}”. Use the same one on HolyArrs's downloader.`, () =>
                    api<ClientsView>('PUT', '/clients/category', { category: String(key) }),
                  )
                }
              >
                <Label>Category</Label>
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    {q.categories.map((c) => (
                      <ListBox.Item key={c} id={c} textValue={c}>
                        {c}
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                    ))}
                  </ListBox>
                </Select.Popover>
              </Select>
            ) : (
              <p className="text-sm text-muted">qBittorrent has no categories yet. Create one below.</p>
            )}
            <div className="flex items-end gap-2">
              <TextField className="max-w-xs flex-1" value={newCat} onChange={setNewCat}>
                <Label>Or create a new category in qBittorrent</Label>
                <Input variant="secondary" placeholder="holyarrs" />
              </TextField>
              <Button
                variant="secondary"
                isPending={busy === 'create'}
                onPress={() =>
                  run('create', `Created and selected “${newCat.trim()}”.`, () =>
                    api<ClientsView>('POST', '/clients/category', { name: newCat }).then((v) => {
                      setNewCat('')
                      return v
                    }),
                  )
                }
              >
                Create and use
              </Button>
            </div>
          </Card.Content>
        </Card>
      )}

      <Card>
        <Card.Header>
          <Card.Title>3. Folder mapping</Card.Title>
          <Card.Description>
            qBittorrent and this app may mount the same folder at different paths. Each row says: what qBittorrent calls a folder,
            and what this app calls it. With no rows, the paths qBittorrent reports are used as they are.
          </Card.Description>
        </Card.Header>
        <Card.Content className="flex flex-col gap-3">
          {rules.map((r, i) => (
            <div key={i} className="flex flex-wrap items-end gap-2">
              <TextField className="min-w-52 flex-1" value={r.client} onChange={(v) => setRule(i, { client: v })}>
                <Label>qBittorrent sees</Label>
                <Input variant="secondary" placeholder="/data/torrents" />
              </TextField>
              <span className="pb-2 text-muted">→</span>
              <TextField className="min-w-52 flex-1" value={r.app} onChange={(v) => setRule(i, { app: v })}>
                <Label>This app sees</Label>
                <Input variant="secondary" placeholder="/downloads" />
              </TextField>
              <Button variant="ghost" onPress={() => setRules((rs) => rs.filter((_, j) => j !== i))}>
                Remove
              </Button>
            </div>
          ))}
          <div className="flex flex-wrap gap-2">
            <Button variant="secondary" onPress={() => setRules((rs) => [...rs, { client: '', app: '' }])}>
              Add mapping
            </Button>
            <Button
              isPending={busy === 'map'}
              isDisabled={!mappingDirty}
              onPress={() =>
                run('map', 'Folder mapping saved.', () =>
                  api<ClientsView>('PUT', '/clients/pathmap', { rules }).then((v) => {
                    setRules(v.qbit.pathMap)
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
            Add a qBittorrent downloader in HolyArrs pointing at this app, with the same category chosen above, and remove its
            direct connection to the real qBittorrent.
          </Card.Description>
        </Card.Header>
        <Card.Content className="flex flex-col gap-3">
          <p className="text-sm">
            Host <code className="rounded bg-default px-1.5 py-0.5">{view.front.host}</code> · Port{' '}
            <code className="rounded bg-default px-1.5 py-0.5">{view.front.port}</code>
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
        </Card.Content>
      </Card>

      {view.setupDone ? (
        <Alert status="success">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Title>Setup complete</Alert.Title>
            <Alert.Description>The front door is passing requests through.</Alert.Description>
          </Alert.Content>
        </Alert>
      ) : (
        <Alert status="warning">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Title>Setup incomplete</Alert.Title>
            <Alert.Description>Connect qBittorrent, pick a category and set the HolyArrs credentials.</Alert.Description>
          </Alert.Content>
        </Alert>
      )}
    </div>
  )
}
