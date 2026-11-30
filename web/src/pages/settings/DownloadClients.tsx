import { Button, Chip, Input, Label, Modal, TextField } from '@heroui/react'
import { useState } from 'react'
import { api, type ClientsView, type ClientView } from '../../api'
import { Pick } from '../../components/Form'
import { MappingSection } from './Mapping'
import { useRevealed, useRun, useSecretField, Heading } from './shared'
import { AppIcon } from '../../components/AppIcon'
import { ConfirmRemove, Empty, ListCard, Row, TypePicker } from './ui'

type Kind = 'qbit' | 'sab'

const KINDS: { id: Kind; label: string; note: string; icon: Kind }[] = [
  { id: 'qbit', label: 'qBittorrent', note: 'Torrents. Version 4.1 or newer.', icon: 'qbit' },
  { id: 'sab', label: 'SABnzbd', note: 'Usenet. Version 3.0 or newer.', icon: 'sab' },
]
const LABEL: Record<Kind, string> = { qbit: 'qBittorrent', sab: 'SABnzbd' }

// Where the connected apps reach one particular client through Balun.
const reachAt = (view: ClientsView, c: { base: string }) => `${window.location.protocol}//${view.front.host}:${view.front.port}${c.base}`

export function DownloadClients({ view, onView }: { view: ClientsView; onView: (v: ClientsView) => void }) {
  // null: closed. A client: editing it. 'new': adding one.
  const [editing, setEditing] = useState<{ kind: Kind; id: string } | 'new' | null>(null)
  const [removing, setRemoving] = useState<ClientView | null>(null)
  const { busy, run } = useRun(onView)
  const several = view.clients.filter((c) => c.enabled).length > 1

  return (
    <>
      <ListCard
        title="Download clients"
        description="The real clients that do the downloading. Balun waits for their downloads to finish, then transcodes them. Add as many qBittorrents and SABnzbds as you use. Supported: qBittorrent 4.1+ (an API key needs 5.2+) and SABnzbd 3.0+."
        action={<Button onPress={() => setEditing('new')}>Add download client</Button>}
      >
        {view.clients.length === 0 && <Empty>No download client yet. Add qBittorrent or SABnzbd to get started.</Empty>}
        {view.clients.map((c) => {
          const status = !c.enabled ? (
            <Chip size="sm">Disabled</Chip>
          ) : c.connected ? (
            <Chip size="sm" color="success">
              Connected · {c.version}
            </Chip>
          ) : (
            <Chip size="sm" color="danger">
              Not connected
            </Chip>
          )
          const key = c.kind + '-' + c.id
          return (
            <Row
              key={key}
              icon={c.kind}
              title={c.name}
              status={status}
              subtitle={
                <>
                  {LABEL[c.kind]} · {c.url}
                  {c.enabled && !c.connected && c.connError && <span className="block text-danger">{c.connError}</span>}
                  {c.enabled && c.versionNote && <span className="block text-warning">{c.versionNote}</span>}
                </>
              }
              actions={
                <>
                  <Button size="sm" variant="secondary" onPress={() => setEditing({ kind: c.kind, id: c.id })}>
                    Edit
                  </Button>
                  <Button
                    size="sm"
                    variant="secondary"
                    isPending={busy === 'on-' + key}
                    onPress={() =>
                      run('on-' + key, c.enabled ? `${c.name} disabled.` : `${c.name} enabled.`, () =>
                        api<ClientsView>('PUT', `/clients/${c.kind}/${c.id}/enabled`, { enabled: !c.enabled }),
                      )
                    }
                  >
                    {c.enabled ? 'Disable' : 'Enable'}
                  </Button>
                  <Button
                    size="sm"
                    variant="secondary"
                    isPending={busy === 'test-' + key}
                    onPress={() =>
                      run('test-' + key, '', () =>
                        api<{ version: string }>('POST', `/clients/${c.kind}/test`, { id: c.id, url: c.url, method: c.method, username: c.username }).then(
                          (r) => `Connected to ${c.name} ${r.version}.`,
                        ),
                      )
                    }
                  >
                    Test
                  </Button>
                  <Button size="sm" variant="ghost" onPress={() => setRemoving(c)}>
                    Remove
                  </Button>
                </>
              }
            />
          )
        })}
      </ListCard>
      {several && (
        <p className="text-xs text-muted">
          With more than one client, the connected apps use the first enabled one unless you add Balun to them with the client&apos;s own address (the &ldquo;Install as download client&rdquo; button does).
        </p>
      )}

      {editing && (
        <ClientModal
          key={editing === 'new' ? 'new' : editing.kind + editing.id}
          start={editing}
          view={view}
          onView={onView}
          onClose={() => setEditing(null)}
        />
      )}
      {removing && (
        <ConfirmRemove
          title={`Remove ${removing.name}?`}
          text="Its address, credentials and folder mapping are forgotten. Profiles that use its categories stop being processed from it until you add it again."
          busy={busy === 'rm'}
          onClose={() => setRemoving(null)}
          onConfirm={() => void run('rm', `${removing.name} removed.`, () => api<ClientsView>('DELETE', `/clients/${removing.kind}/${removing.id}`)).then(() => setRemoving(null))}
        />
      )}
    </>
  )
}

// Add or edit a download client: choose the type (when adding), then its settings.
function ClientModal({
  start,
  view,
  onView,
  onClose,
}: {
  start: { kind: Kind; id: string } | 'new'
  view: ClientsView
  onView: (v: ClientsView) => void
  onClose: () => void
}) {
  const [kind, setKind] = useState<Kind | ''>(start === 'new' ? '' : start.kind)
  // Once saved, the client exists: from then on the modal also shows the folder mapping.
  const [savedId, setSavedId] = useState(start === 'new' ? '' : start.id)
  const client = savedId && kind ? view.clients.find((c) => c.kind === kind && c.id === savedId) : undefined
  return (
    <Modal.Backdrop isOpen onOpenChange={(open) => !open && onClose()}>
      <Modal.Container scroll="outside">
        <Modal.Dialog className="sm:max-w-xl">
          <Modal.CloseTrigger />
          <Modal.Header>
            <Modal.Heading className="flex items-center gap-2">
              {kind && <AppIcon kind={kind} size={28} />}
              {client ? `Edit ${client.name}` : 'Add a download client'}
            </Modal.Heading>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-5 p-6">
            {!client && <TypePicker value={kind} onChange={setKind} options={KINDS} />}
            {kind === 'qbit' && <QbitForm key="qbit" view={view} client={client} onView={onView} onSaved={setSavedId} />}
            {kind === 'sab' && <SabForm key="sab" view={view} client={client} onView={onView} onSaved={setSavedId} />}
          </Modal.Body>
          <Modal.Footer>
            <Button slot="close" variant="secondary">
              {client ? 'Done' : 'Cancel'}
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  )
}

function Status({ client }: { client: ClientView }) {
  return (
    <>
      {client.connected && (
        <p className="text-sm text-success">
          Connected: {LABEL[client.kind]} {client.version}
        </p>
      )}
      {!client.connected && client.enabled && client.connError && <p className="text-sm text-danger">{client.connError}</p>}
      {client.versionNote && <p className="text-sm text-warning">{client.versionNote}</p>}
    </>
  )
}

function NameField({ value, onChange, placeholder, client, view }: { value: string; onChange: (v: string) => void; placeholder: string; client?: ClientView; view: ClientsView }) {
  return (
    <TextField value={value} onChange={onChange}>
      <Label>Name</Label>
      <Input variant="secondary" placeholder={placeholder} autoComplete="off" />
      <p className="text-xs text-muted">
        {client ? (
          <>
            Apps that should use this one in particular connect to <code>{reachAt(view, client)}</code>. Without a path they use the first enabled client.
          </>
        ) : (
          'Shown in the lists. Leave it blank to use the type name.'
        )}
      </p>
    </TextField>
  )
}

function QbitForm({ view, client, onView, onSaved }: { view: ClientsView; client?: ClientView; onView: (v: ClientsView) => void; onSaved: (id: string) => void }) {
  const { busy, run } = useRun(onView)
  const [name, setName] = useState(client?.name ?? '')
  const [url, setUrl] = useState(client?.url ?? '')
  const [method, setMethod] = useState<'password' | 'key'>(client?.method ?? 'password')
  const [user, setUser] = useState(client?.username ?? '')
  const r = useRevealed()
  const passF = useSecretField(client ? r?.qbit?.[client.id]?.password : undefined)
  const keyF = useSecretField(client ? r?.qbit?.[client.id]?.apiKey : undefined)
  const body = { name, url, method, username: user, password: passF.value, apiKey: keyF.value }
  return (
    <div className="flex flex-col gap-5">
      <div className="flex flex-col gap-3">
        <Heading>Connection</Heading>
        <NameField value={name} onChange={setName} placeholder="qBittorrent" client={client} view={view} />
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
              <Label>Password {client?.hasPassword && passF.hint && <span className="text-muted">(saved; blank keeps it)</span>}</Label>
              <Input variant="secondary" autoComplete="new-password" />
            </TextField>
          </>
        ) : (
          <TextField value={keyF.value} onChange={keyF.setValue} type={keyF.type}>
            <Label>API key {client?.hasApiKey && keyF.hint && <span className="text-muted">(saved; blank keeps it)</span>}</Label>
            <Input variant="secondary" autoComplete="new-password" />
            <p className="text-xs text-muted">Options &gt; Web UI in qBittorrent.</p>
          </TextField>
        )}
        <div className="flex gap-2">
          <Button
            isPending={busy === 'save'}
            isDisabled={url.trim() === ''}
            onPress={() =>
              run('save', `${name.trim() || 'qBittorrent'} saved.`, () =>
                api<ClientsView>('PUT', `/clients/qbit/${client?.id ?? 'new'}`, body).then((v) => {
                  passF.afterSave()
                  keyF.afterSave()
                  if (v.savedId) onSaved(v.savedId)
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
            isDisabled={url.trim() === ''}
            onPress={() =>
              run('test', '', () =>
                api<{ version: string }>('POST', '/clients/qbit/test', { ...body, id: client?.id ?? '' }).then(
                  (res) => `Connected to qBittorrent ${res.version} (press Save to keep these settings).`,
                ),
              )
            }
          >
            Test connection
          </Button>
        </div>
        {client && <Status client={client} />}
      </div>
      {client && <MappingSection client={client} placeholder="/data/torrents" onView={onView} />}
    </div>
  )
}

function SabForm({ view, client, onView, onSaved }: { view: ClientsView; client?: ClientView; onView: (v: ClientsView) => void; onSaved: (id: string) => void }) {
  const { busy, run } = useRun(onView)
  const [name, setName] = useState(client?.name ?? '')
  const [url, setUrl] = useState(client?.url ?? '')
  const r = useRevealed()
  const keyF = useSecretField(client ? r?.sab?.[client.id] : undefined)
  return (
    <div className="flex flex-col gap-5">
      <div className="flex flex-col gap-3">
        <Heading>Connection</Heading>
        <NameField value={name} onChange={setName} placeholder="SABnzbd" client={client} view={view} />
        <TextField value={url} onChange={setUrl}>
          <Label>URL</Label>
          <Input variant="secondary" placeholder="http://sabnzbd:8080" />
        </TextField>
        <TextField value={keyF.value} onChange={keyF.setValue} type={keyF.type}>
          <Label>API key {client?.hasKey && keyF.hint && <span className="text-muted">(saved; blank keeps it)</span>}</Label>
          <Input variant="secondary" autoComplete="new-password" />
          <p className="text-xs text-muted">Config &gt; General in SABnzbd.</p>
        </TextField>
        <div className="flex gap-2">
          <Button
            isPending={busy === 'save'}
            isDisabled={url.trim() === ''}
            onPress={() =>
              run('save', `${name.trim() || 'SABnzbd'} saved.`, () =>
                api<ClientsView>('PUT', `/clients/sab/${client?.id ?? 'new'}`, { name, url, apiKey: keyF.value }).then((v) => {
                  keyF.afterSave()
                  if (v.savedId) onSaved(v.savedId)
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
            isDisabled={url.trim() === ''}
            onPress={() =>
              run('test', '', () =>
                api<{ version: string }>('POST', '/clients/sab/test', { id: client?.id ?? '', url, apiKey: keyF.value }).then(
                  (res) => `Connected to SABnzbd ${res.version} (press Save to keep these settings).`,
                ),
              )
            }
          >
            Test connection
          </Button>
        </div>
        {client && <Status client={client} />}
      </div>
      {client && <MappingSection client={client} placeholder="/downloads/complete" onView={onView} />}
    </div>
  )
}
