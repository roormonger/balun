import { Button, Chip, Input, Label, Modal, Spinner, TextField, toast } from '@heroui/react'
import { useState } from 'react'
import { api, errMsg, type AppKind, type ClientsView, type HolyArrsReport, type HolyArrsView } from '../../api'
import { APP_LABEL, InstallDialog } from '../../components/InstallDialog'
import { usePoll } from '../../usePoll'
import { ErrorAlert } from '../Jobs'
import { useRevealed, useSecretField } from './shared'
import { ConfirmRemove, Empty, ListCard, Row, TypePicker } from './ui'

const KINDS: { id: AppKind; note: string; placeholder: string; keyHelp: string }[] = [
  { id: 'sonarr', note: 'TV shows.', placeholder: 'http://sonarr:8989', keyHelp: 'Settings > General in Sonarr.' },
  { id: 'radarr', note: 'Movies.', placeholder: 'http://radarr:7878', keyHelp: 'Settings > General in Radarr.' },
  { id: 'holyarrs', note: 'Movies and TV in one app. Read scope to look; write scope too to install the download client.', placeholder: 'http://192.168.1.10:6262', keyHelp: 'Settings > API in HolyArrs.' },
]
const kindInfo = (k: AppKind) => KINDS.find((x) => x.id === k)!

// The one address the apps use for both emulated clients: the backend port, no path.
const backendUrl = (f: { host: string; port: string }) => `${window.location.protocol}//${f.host}:${f.port}`

export function ConnectedApps({ clients }: { clients: ClientsView }) {
  const { data, error, setData } = usePoll<{ apps: HolyArrsView[] }>('/apps')
  const [editing, setEditing] = useState<AppKind | 'new' | null>(null)
  const [installing, setInstalling] = useState<AppKind | null>(null)
  const [removing, setRemoving] = useState<AppKind | null>(null)
  const [busy, setBusy] = useState('')
  if (!data) return error ? <ErrorAlert text={error} /> : <Spinner />

  const apps = data.apps
  const put = (v: HolyArrsView) => setData({ apps: apps.map((a) => (a.kind === v.kind ? v : a)) })
  const configured = apps.filter((a) => a.configured)

  async function test(a: HolyArrsView) {
    setBusy('test-' + a.kind)
    try {
      const r = await api<HolyArrsReport>('POST', `/apps/${a.kind}/test`, { url: a.url, apiKey: '' })
      if (r.connected) toast.success(`Connected to ${APP_LABEL[a.kind]}${r.version ? ' ' + r.version : ''}.`)
      else toast.danger(r.error ?? 'Could not connect.')
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy('')
    }
  }

  async function remove(kind: AppKind) {
    setBusy('rm')
    try {
      put(await api<HolyArrsView>('DELETE', `/apps/${kind}`))
      toast.success(`${APP_LABEL[kind]} removed.`)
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
        description="Sonarr, Radarr or HolyArrs. Connect them with their address and API key so Balun can check them and install itself as their download client."
        action={
          <Button isDisabled={configured.length === KINDS.length} onPress={() => setEditing('new')}>
            Add app
          </Button>
        }
      >
        {configured.length === 0 && <Empty>No app connected yet. Balun still works without: point the app&apos;s download client at it by hand.</Empty>}
        {configured.map((a) => (
          <Row
            key={a.kind}
            title={APP_LABEL[a.kind]}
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
                {a.url}
                {!a.connected && a.error && <span className="block text-danger">{a.error}</span>}
              </>
            }
            actions={
              <>
                {a.connected && (
                  <Button size="sm" onPress={() => setInstalling(a.kind)}>
                    Install as download client
                  </Button>
                )}
                <Button size="sm" variant="secondary" onPress={() => setEditing(a.kind)}>
                  Edit
                </Button>
                <Button size="sm" variant="secondary" isPending={busy === 'test-' + a.kind} onPress={() => test(a)}>
                  Test
                </Button>
                <Button size="sm" variant="ghost" onPress={() => setRemoving(a.kind)}>
                  Remove
                </Button>
              </>
            }
          />
        ))}
      </ListCard>

      {editing && <AppModal key={editing} start={editing} apps={apps} onSaved={put} onClose={() => setEditing(null)} />}
      {installing && <InstallDialog app={installing} defaultUrl={backendUrl(clients.front)} onClose={() => setInstalling(null)} />}
      {removing && (
        <ConfirmRemove
          title={`Remove ${APP_LABEL[removing]}?`}
          text="Balun forgets its address and API key. Anything already installed in it stays there."
          busy={busy === 'rm'}
          onClose={() => setRemoving(null)}
          onConfirm={() => void remove(removing)}
        />
      )}
    </>
  )
}

function AppModal({ start, apps, onSaved, onClose }: { start: AppKind | 'new'; apps: HolyArrsView[]; onSaved: (v: HolyArrsView) => void; onClose: () => void }) {
  const [kind, setKind] = useState<AppKind | ''>(start === 'new' ? '' : start)
  const existing = kind ? apps.find((a) => a.kind === kind) : undefined
  return (
    <Modal.Backdrop isOpen onOpenChange={(open) => !open && onClose()}>
      <Modal.Container scroll="outside">
        <Modal.Dialog className="sm:max-w-xl">
          <Modal.CloseTrigger />
          <Modal.Header>
            <Modal.Heading>{start === 'new' ? 'Add an app' : `Edit ${APP_LABEL[start]}`}</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-5 p-6">
            {start === 'new' && (
              <TypePicker
                value={kind}
                onChange={setKind}
                options={KINDS.map((k) => {
                  const taken = apps.some((a) => a.kind === k.id && a.configured)
                  return { id: k.id, label: APP_LABEL[k.id], note: taken ? 'Already added.' : k.note, disabled: taken }
                })}
              />
            )}
            {kind && existing && <AppForm key={kind} kind={kind} view={existing} onSaved={(v) => { onSaved(v); onClose() }} />}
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

function AppForm({ kind, view, onSaved }: { kind: AppKind; view: HolyArrsView; onSaved: (v: HolyArrsView) => void }) {
  const info = kindInfo(kind)
  const label = APP_LABEL[kind]
  const r = useRevealed()
  const revealed = kind === 'sonarr' ? r?.sonarrApiKey : kind === 'radarr' ? r?.radarrApiKey : r?.holyarrsApiKey
  const keyF = useSecretField(revealed)
  const [url, setUrl] = useState(view.url)
  const [busy, setBusy] = useState('')
  const [report, setReport] = useState<HolyArrsReport | null>(null)

  async function save() {
    setBusy('save')
    try {
      const v = await api<HolyArrsView>('PUT', `/apps/${kind}`, { url, apiKey: keyF.value })
      keyF.afterSave()
      toast.success(v.connected ? `Saved. Connected to ${label}.` : 'Saved.')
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
      setReport(await api<HolyArrsReport>('POST', `/apps/${kind}/test`, { url, apiKey: keyF.value }))
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy('')
    }
  }

  return (
    <div className="flex flex-col gap-3">
      <TextField value={url} onChange={setUrl}>
        <Label>Address</Label>
        <Input variant="secondary" placeholder={info.placeholder} />
        <p className="text-xs text-muted">Add its URL base if it has one, such as {info.placeholder}/{kind}.</p>
      </TextField>
      <TextField value={keyF.value} onChange={keyF.setValue} type={keyF.type}>
        <Label>API key {view.hasKey && keyF.hint && <span className="text-muted">(saved; blank keeps it)</span>}</Label>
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
