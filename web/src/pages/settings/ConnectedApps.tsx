import { Button, Chip, Input, Label, Modal, Spinner, TextField, toast } from '@heroui/react'
import { useState } from 'react'
import { api, errMsg, type AppKind, type ClientsView, type HolyArrsReport, type HolyArrsView } from '../../api'
import { AppIcon } from '../../components/AppIcon'
import { APP_LABEL, InstallDialog } from '../../components/InstallDialog'
import { usePoll } from '../../usePoll'
import { ErrorAlert } from '../Dashboard'
import { useRevealed, useSecretField } from './shared'
import { ConfirmRemove, Empty, ListCard, Row, TypePicker } from './ui'

const KINDS: { id: AppKind; note: string; placeholder: string; keyHelp: string }[] = [
  { id: 'sonarr', note: 'TV shows. Add one for each Sonarr you run.', placeholder: 'http://sonarr:8989', keyHelp: 'Settings > General in Sonarr.' },
  { id: 'radarr', note: 'Movies. Add one for each Radarr you run.', placeholder: 'http://radarr:7878', keyHelp: 'Settings > General in Radarr.' },
  { id: 'holyarrs', note: 'Movies and TV in one app. Read scope to look; write scope too to install the download client.', placeholder: 'http://192.168.1.10:6262', keyHelp: 'Settings > API in HolyArrs.' },
]
const kindInfo = (k: AppKind) => KINDS.find((x) => x.id === k)!
const ORDER: AppKind[] = ['sonarr', 'radarr', 'holyarrs']

// The one address the apps use for the emulated clients: the backend port, no path.
const backendUrl = (f: { host: string; port: string }) => `${window.location.protocol}//${f.host}:${f.port}`

type Ref = { kind: AppKind; id: string }

export function ConnectedApps({ clients }: { clients: ClientsView }) {
  const { data, error, setData } = usePoll<{ apps: HolyArrsView[] }>('/apps')
  const [editing, setEditing] = useState<Ref | 'new' | null>(null)
  const [installing, setInstalling] = useState<HolyArrsView | null>(null)
  const [removing, setRemoving] = useState<HolyArrsView | null>(null)
  const [busy, setBusy] = useState('')
  if (!data) return error ? <ErrorAlert text={error} /> : <Spinner />

  const apps = data.apps
  const same = (a: Ref, b: Ref) => a.kind === b.kind && a.id === b.id
  // Replaces an app, or adds it, keeping Sonarrs, then Radarrs, then HolyArrs.
  const put = (v: HolyArrsView) => {
    const rest = apps.filter((a) => !same(a, v))
    const next = apps.some((a) => same(a, v)) ? apps.map((a) => (same(a, v) ? v : a)) : [...rest, v]
    setData({ apps: next.sort((a, b) => ORDER.indexOf(a.kind) - ORDER.indexOf(b.kind)) })
  }
  const configured = apps.filter((a) => a.configured)
  const holyTaken = configured.some((a) => a.kind === 'holyarrs')
  const key = (a: Ref) => a.kind + '-' + a.id

  async function test(a: HolyArrsView) {
    setBusy('test-' + key(a))
    try {
      const r = await api<HolyArrsReport>('POST', `/apps/${a.kind}/test`, { id: a.id, url: a.url, apiKey: '' })
      if (r.connected) toast.success(`Connected to ${a.name}${r.version ? ' ' + r.version : ''}.`)
      else toast.danger(r.error ?? 'Could not connect.')
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy('')
    }
  }

  async function remove(a: HolyArrsView) {
    setBusy('rm')
    try {
      const v = await api<HolyArrsView | { removed: string }>('DELETE', `/apps/${a.kind}/${a.id}`)
      if (a.kind === 'holyarrs') put(v as HolyArrsView)
      else setData({ apps: apps.filter((x) => !same(x, a)) })
      toast.success(`${a.name} removed.`)
      setRemoving(null)
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy('')
    }
  }

  return (
    <>
      <ListCard
        title="Connected apps"
        description="Your Sonarrs, Radarrs and HolyArrs. Connect each with its address and API key so Balun can check them and install itself as their download client."
        action={<Button onPress={() => setEditing('new')}>Add app</Button>}
      >
        {configured.length === 0 && <Empty>No app connected yet. Balun still works without: point the app&apos;s download client at it by hand.</Empty>}
        {configured.map((a) => (
          <Row
            key={key(a)}
            icon={a.kind}
            title={a.name}
            status={
              a.connected ? (
                <Chip size="sm" color="success">
                  Connected{a.version ? ` · ${a.version}` : ''}
                </Chip>
              ) : (
                <Chip size="sm" color="danger">
                  Not connected
                </Chip>
              )
            }
            subtitle={
              <>
                {APP_LABEL[a.kind]} · {a.url}
                {!a.connected && a.error && <span className="block text-danger">{a.error}</span>}
              </>
            }
            actions={
              <>
                {a.connected && (
                  <Button size="sm" onPress={() => setInstalling(a)}>
                    Install as download client
                  </Button>
                )}
                <Button size="sm" variant="secondary" onPress={() => setEditing({ kind: a.kind, id: a.id })}>
                  Edit
                </Button>
                <Button size="sm" variant="secondary" isPending={busy === 'test-' + key(a)} onPress={() => test(a)}>
                  Test
                </Button>
                <Button size="sm" variant="ghost" onPress={() => setRemoving(a)}>
                  Remove
                </Button>
              </>
            }
          />
        ))}
      </ListCard>

      {editing && (
        <AppModal
          key={editing === 'new' ? 'new' : key(editing)}
          start={editing}
          apps={apps}
          holyTaken={holyTaken}
          onSaved={put}
          onClose={() => setEditing(null)}
        />
      )}
      {installing && <InstallDialog app={installing} clients={clients} defaultUrl={backendUrl(clients.front)} onClose={() => setInstalling(null)} />}
      {removing && (
        <ConfirmRemove
          title={`Remove ${removing.name}?`}
          text="Balun forgets its address and API key. Anything already installed in it stays there."
          busy={busy === 'rm'}
          onClose={() => setRemoving(null)}
          onConfirm={() => void remove(removing)}
        />
      )}
    </>
  )
}

function AppModal({
  start,
  apps,
  holyTaken,
  onSaved,
  onClose,
}: {
  start: Ref | 'new'
  apps: HolyArrsView[]
  holyTaken: boolean
  onSaved: (v: HolyArrsView) => void
  onClose: () => void
}) {
  const [kind, setKind] = useState<AppKind | ''>(start === 'new' ? '' : start.kind)
  const existing = start === 'new' ? undefined : apps.find((a) => a.kind === start.kind && a.id === start.id)
  return (
    <Modal.Backdrop isOpen onOpenChange={(open) => !open && onClose()}>
      <Modal.Container scroll="outside">
        <Modal.Dialog className="sm:max-w-xl">
          <Modal.CloseTrigger />
          <Modal.Header>
            <Modal.Heading className="flex items-center gap-2">
              {kind && <AppIcon kind={kind} size={28} />}
              {existing ? `Edit ${existing.name}` : 'Add an app'}
            </Modal.Heading>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-5 p-6">
            {start === 'new' && (
              <TypePicker
                value={kind}
                onChange={setKind}
                options={KINDS.map((k) => {
                  const taken = k.id === 'holyarrs' && holyTaken
                  return { id: k.id, label: APP_LABEL[k.id], note: taken ? 'Already added.' : k.note, icon: k.id, disabled: taken }
                })}
              />
            )}
            {kind && (
              <AppForm
                key={kind}
                kind={kind}
                app={existing}
                onSaved={(v) => {
                  onSaved(v)
                  onClose()
                }}
              />
            )}
          </Modal.Body>
          <Modal.Footer>
            <Button slot="close" variant="secondary">
              Cancel
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  )
}

function AppForm({ kind, app, onSaved }: { kind: AppKind; app?: HolyArrsView; onSaved: (v: HolyArrsView) => void }) {
  const info = kindInfo(kind)
  const label = APP_LABEL[kind]
  const r = useRevealed()
  const revealed = !app ? undefined : kind === 'sonarr' ? r?.sonarr?.[app.id] : kind === 'radarr' ? r?.radarr?.[app.id] : r?.holyarrsApiKey
  const keyF = useSecretField(revealed)
  const [name, setName] = useState(app?.name ?? '')
  const [url, setUrl] = useState(app?.url ?? '')
  const [busy, setBusy] = useState('')
  const [report, setReport] = useState<HolyArrsReport | null>(null)
  const id = app?.id ?? 'new'

  async function save() {
    setBusy('save')
    try {
      const v = await api<HolyArrsView>('PUT', `/apps/${kind}/${id}`, { name, url, apiKey: keyF.value })
      keyF.afterSave()
      toast.success(v.connected ? `Saved. Connected to ${v.name}.` : 'Saved.')
      onSaved(v)
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy('')
    }
  }

  async function test() {
    setBusy('test')
    try {
      setReport(await api<HolyArrsReport>('POST', `/apps/${kind}/test`, { id: app?.id ?? '', name, url, apiKey: keyF.value }))
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy('')
    }
  }

  return (
    <div className="flex flex-col gap-3">
      {kind !== 'holyarrs' && (
        <TextField value={name} onChange={setName}>
          <Label>Name</Label>
          <Input variant="secondary" placeholder={label} autoComplete="off" />
          <p className="text-xs text-muted">Tells your {label}s apart, such as &ldquo;{label} 4K&rdquo;. Leave it blank to use &ldquo;{label}&rdquo;.</p>
        </TextField>
      )}
      <TextField value={url} onChange={setUrl}>
        <Label>Address</Label>
        <Input variant="secondary" placeholder={info.placeholder} />
        <p className="text-xs text-muted">Add its URL base if it has one, such as {info.placeholder}/{kind}.</p>
      </TextField>
      <TextField value={keyF.value} onChange={keyF.setValue} type={keyF.type}>
        <Label>API key {app?.hasKey && keyF.hint && <span className="text-muted">(saved; blank keeps it)</span>}</Label>
        <Input variant="secondary" autoComplete="new-password" />
        <p className="text-xs text-muted">{info.keyHelp}</p>
      </TextField>
      <div className="flex flex-wrap gap-2">
        <Button isPending={busy === 'save'} isDisabled={url.trim() === ''} onPress={save}>
          Save
        </Button>
        <Button variant="secondary" isPending={busy === 'test'} isDisabled={url.trim() === ''} onPress={test}>
          Test connection
        </Button>
      </div>
      {report && (
        <div className="flex flex-col gap-2 rounded-lg border border-separator p-3 text-sm">
          {report.error && <p className="text-danger">{report.error}</p>}
          {report.connected && (
            <p className="text-success">
              {label} answered{report.version ? ` (version ${report.version})` : ''}.{report.probes.length > 0 ? ' What this key may read:' : ''}
            </p>
          )}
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
