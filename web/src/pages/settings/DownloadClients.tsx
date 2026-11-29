import { Button, Chip, Input, Label, Modal, TextField } from '@heroui/react'
import { useState } from 'react'
import { api, type ClientsView } from '../../api'
import { Pick } from '../../components/Form'
import { MappingSection } from './Mapping'
import { useRevealed, useRun, useSecretField, Heading } from './shared'
import { ConfirmRemove, Empty, ListCard, Row, TypePicker } from './ui'

type Kind = 'qbit' | 'sab'

const KINDS: { id: Kind; label: string; note: string }[] = [
  { id: 'qbit', label: 'qBittorrent', note: 'Torrents. Version 4.1 or newer.' },
  { id: 'sab', label: 'SABnzbd', note: 'Usenet. Version 3.0 or newer.' },
]
const LABEL: Record<Kind, string> = { qbit: 'qBittorrent', sab: 'SABnzbd' }

// The saved clients, as the list shows them (a client is "added" when it has an address).
function added(view: ClientsView): Kind[] {
  const out: Kind[] = []
  if (view.qbit.url) out.push('qbit')
  if (view.sab.url) out.push('sab')
  return out
}

export function DownloadClients({ view, onView }: { view: ClientsView; onView: (v: ClientsView) => void }) {
  // null: closed. A kind: editing that client. 'new': adding one.
  const [editing, setEditing] = useState<Kind | 'new' | null>(null)
  const [removing, setRemoving] = useState<Kind | null>(null)
  const { busy, run } = useRun(onView)
  const have = added(view)
  const canAdd = have.length < KINDS.length

  return (
    <>
      <ListCard
        title="Download clients"
        description="The real clients that do the downloading. Balun waits for their downloads to finish, then transcodes them. Supported: qBittorrent 4.1+ (an API key needs 5.2+) and SABnzbd 3.0+."
        action={
          <Button isDisabled={!canAdd} onPress={() => setEditing('new')}>
            Add download client
          </Button>
        }
      >
        {have.length === 0 && <Empty>No download client yet. Add qBittorrent or SABnzbd to get started.</Empty>}
        {have.map((k) => {
          const c = view[k]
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
          return (
            <Row
              key={k}
              title={LABEL[k]}
              status={status}
              subtitle={
                <>
                  {c.url}
                  {c.enabled && !c.connected && c.connError && <span className="block text-danger">{c.connError}</span>}
                  {c.enabled && c.versionNote && <span className="block text-warning">{c.versionNote}</span>}
                </>
              }
              actions={
                <>
                  <Button size="sm" variant="secondary" onPress={() => setEditing(k)}>
                    Edit
                  </Button>
                  <Button
                    size="sm"
                    variant="secondary"
                    isPending={busy === 'on-' + k}
                    onPress={() => run('on-' + k, c.enabled ? `${LABEL[k]} disabled.` : `${LABEL[k]} enabled.`, () => api<ClientsView>('PUT', `/clients/${k}/enabled`, { enabled: !c.enabled }))}
                  >
                    {c.enabled ? 'Disable' : 'Enable'}
                  </Button>
                  <Button
                    size="sm"
                    variant="secondary"
                    isPending={busy === 'test-' + k}
                    onPress={() =>
                      run('test-' + k, '', () =>
                        api<{ version: string }>('POST', `/clients/${k}/test`, k === 'qbit' ? { url: view.qbit.url, method: view.qbit.method, username: view.qbit.username } : { url: view.sab.url }).then(
                          (r) => `Connected to ${LABEL[k]} ${r.version}.`,
                        ),
                      )
                    }
                  >
                    Test
                  </Button>
                  <Button size="sm" variant="ghost" onPress={() => setRemoving(k)}>
                    Remove
                  </Button>
                </>
              }
            />
          )
        })}
      </ListCard>

      {editing && <ClientModal key={editing} start={editing} view={view} onView={onView} onClose={() => setEditing(null)} />}
      {removing && (
        <ConfirmRemove
          title={`Remove ${LABEL[removing]}?`}
          text="Its address, credentials and folder mapping are forgotten. Profiles that use its categories stop being processed until you add it again."
          busy={busy === 'rm'}
          onClose={() => setRemoving(null)}
          onConfirm={() =>
            void run('rm', `${LABEL[removing]} removed.`, () => api<ClientsView>('DELETE', `/clients/${removing}`)).then(() => setRemoving(null))
          }
        />
      )}
    </>
  )
}

// Add or edit a download client: choose the type (when adding), then its settings.
function ClientModal({ start, view, onView, onClose }: { start: Kind | 'new'; view: ClientsView; onView: (v: ClientsView) => void; onClose: () => void }) {
  const [kind, setKind] = useState<Kind | ''>(start === 'new' ? '' : start)
  // Once saved, the client exists: from then on the modal also shows the folder mapping.
  const [saved, setSaved] = useState(start !== 'new')
  const have = added(view)
  return (
    <Modal.Backdrop isOpen onOpenChange={(open) => !open && onClose()}>
      <Modal.Container scroll="outside">
        <Modal.Dialog className="sm:max-w-xl">
          <Modal.CloseTrigger />
          <Modal.Header>
            <Modal.Heading>{saved && kind ? `Edit ${LABEL[kind]}` : 'Add a download client'}</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-5 p-6">
            {!saved && (
              <TypePicker
                value={kind}
                onChange={setKind}
                options={KINDS.map((k) => ({ ...k, disabled: have.includes(k.id), note: have.includes(k.id) ? 'Already added.' : k.note }))}
              />
            )}
            {kind === 'qbit' && <QbitForm view={view} onView={onView} onSaved={() => setSaved(true)} saved={saved} />}
            {kind === 'sab' && <SabForm view={view} onView={onView} onSaved={() => setSaved(true)} saved={saved} />}
          </Modal.Body>
          <Modal.Footer>
            <Button slot="close" variant="secondary">
              {saved ? 'Done' : 'Cancel'}
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  )
}

function Status({ connected, version, error, note }: { connected: boolean; version: string; error: string; note: string }) {
  return (
    <>
      {connected && <p className="text-sm text-success">Connected: {version}</p>}
      {!connected && error && <p className="text-sm text-danger">{error}</p>}
      {note && <p className="text-sm text-warning">{note}</p>}
    </>
  )
}

function QbitForm({ view, onView, onSaved, saved }: { view: ClientsView; onView: (v: ClientsView) => void; onSaved: () => void; saved: boolean }) {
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
    <div className="flex flex-col gap-5">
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
              <Label>Password {q.hasPassword && passF.hint && <span className="text-muted">(saved; blank keeps it)</span>}</Label>
              <Input variant="secondary" autoComplete="new-password" />
            </TextField>
          </>
        ) : (
          <TextField value={keyF.value} onChange={keyF.setValue} type={keyF.type}>
            <Label>API key {q.hasApiKey && keyF.hint && <span className="text-muted">(saved; blank keeps it)</span>}</Label>
            <Input variant="secondary" autoComplete="new-password" />
            <p className="text-xs text-muted">Options &gt; Web UI in qBittorrent.</p>
          </TextField>
        )}
        <div className="flex gap-2">
          <Button
            isPending={busy === 'save'}
            isDisabled={url.trim() === ''}
            onPress={() =>
              run('save', 'qBittorrent saved.', () =>
                api<ClientsView>('PUT', '/clients/qbit', body).then((v) => {
                  passF.afterSave()
                  keyF.afterSave()
                  onSaved()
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
                api<{ version: string }>('POST', '/clients/qbit/test', body).then((r) => `Connected to qBittorrent ${r.version} (press Save to keep these settings).`),
              )
            }
          >
            Test connection
          </Button>
        </div>
        {saved && <Status connected={q.connected} version={'qBittorrent ' + q.version} error={q.connError} note={q.versionNote} />}
      </div>
      {saved && <MappingSection clientKey="qbit" clientLabel="qBittorrent" placeholder="/data/torrents" saved={q.pathMap} onView={onView} />}
    </div>
  )
}

function SabForm({ view, onView, onSaved, saved }: { view: ClientsView; onView: (v: ClientsView) => void; onSaved: () => void; saved: boolean }) {
  const sb = view.sab
  const { busy, run } = useRun(onView)
  const [url, setUrl] = useState(sb.url)
  const keyF = useSecretField(useRevealed()?.sabApiKey)
  return (
    <div className="flex flex-col gap-5">
      <div className="flex flex-col gap-3">
        <Heading>Connection</Heading>
        <TextField value={url} onChange={setUrl}>
          <Label>URL</Label>
          <Input variant="secondary" placeholder="http://sabnzbd:8080" />
        </TextField>
        <TextField value={keyF.value} onChange={keyF.setValue} type={keyF.type}>
          <Label>API key {sb.hasKey && keyF.hint && <span className="text-muted">(saved; blank keeps it)</span>}</Label>
          <Input variant="secondary" autoComplete="new-password" />
          <p className="text-xs text-muted">Config &gt; General in SABnzbd.</p>
        </TextField>
        <div className="flex gap-2">
          <Button
            isPending={busy === 'save'}
            isDisabled={url.trim() === ''}
            onPress={() =>
              run('save', 'SABnzbd saved.', () =>
                api<ClientsView>('PUT', '/clients/sab', { url, apiKey: keyF.value }).then((v) => {
                  keyF.afterSave()
                  onSaved()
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
                api<{ version: string }>('POST', '/clients/sab/test', { url, apiKey: keyF.value }).then((r) => `Connected to SABnzbd ${r.version} (press Save to keep these settings).`),
              )
            }
          >
            Test connection
          </Button>
        </div>
        {saved && <Status connected={sb.connected} version={'SABnzbd ' + sb.version} error={sb.connError} note={sb.versionNote} />}
      </div>
      {saved && <MappingSection clientKey="sab" clientLabel="SABnzbd" placeholder="/downloads/complete" saved={sb.pathMap} onView={onView} />}
    </div>
  )
}
