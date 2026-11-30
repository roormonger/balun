import { Button, Input, Label, Modal, TextField } from '@heroui/react'
import { useState } from 'react'
import { api, errMsg, type AppKind, type ClientsView, type InstallResult, type ProfilesView } from '../api'
import { usePoll } from '../usePoll'
import { AppIcon } from './AppIcon'
import { Pick } from './Form'

export const APP_LABEL: Record<AppKind, string> = { sonarr: 'Sonarr', radarr: 'Radarr', holyarrs: 'HolyArrs' }

export type Kind = 'qbit' | 'sab'

// Adds this app to Sonarr, Radarr or HolyArrs as a download client, or updates it if it is already
// there. Everything that is sent (except the key) is a field here, and one press sends it.
const addressKey = 'balun.installAddress'

export function InstallDialog({
  app,
  kind,
  clients,
  defaultUrl,
  onClose,
}: {
  app: { kind: AppKind; id: string; name: string }
  // Which of Balun's emulated clients is being installed.
  kind: Kind
  clients: ClientsView
  defaultUrl: string
  onClose: () => void
}) {
  const label = app.name
  const profiles = usePoll<ProfilesView>('/profiles')
  // Which of Balun's download clients of this type the app should use.
  const mine = clients.clients.filter((c) => c.kind === kind && c.enabled)
  const [clientId, setClientId] = useState('')
  const chosenClient = mine.some((c) => c.id === clientId) ? clientId : (mine[0]?.id ?? '')
  const chosenName = mine.find((c) => c.id === chosenClient)?.name ?? (kind === 'qbit' ? 'qBittorrent' : 'SABnzbd')
  const cats = Array.from(
    new Set((profiles.data?.profiles ?? []).map((p) => (kind === 'qbit' ? p.category : p.sabCategory)).filter((c) => c !== '')),
  )
  // The address used last time is remembered: the port Docker published cannot be seen from in here.
  const [url, setUrl] = useState(() => localStorage.getItem(addressKey) || defaultUrl)
  const [category, setCategory] = useState('')
  const [name, setName] = useState('')
  const [priority, setPriority] = useState('1')
  // What Balun reports, and the same folder as HolyArrs has it: the usual Docker mounts.
  const [theirPath, setTheirPath] = useState('/transcoded')
  const [ourPath, setOurPath] = useState('/downloads')
  const [done, setDone] = useState<InstallResult | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const chosen = category && (cats.length === 0 || cats.includes(category)) ? category : cats[0] || ''
  const nameText = name || `Balun (${chosenName})`

  async function send() {
    setBusy(true)
    setError('')
    try {
      const r = await api<InstallResult>('POST', `/apps/${app.kind}/${app.id}/downloader`, {
        kind,
        clientId: chosenClient,
        url,
        category: chosen,
        name,
        priority: Number(priority) || 1,
        theirPath,
        ourPath,
        apply: true,
      })
      localStorage.setItem(addressKey, url)
      setDone(r)
    } catch (e) {
      setError(errMsg(e))
    } finally {
      setBusy(false)
    }
  }
  // Changing a field starts over: the result shown is for what was sent.
  const edit = (f: () => void) => {
    f()
    setDone(null)
    setError('')
  }

  return (
    <Modal.Backdrop isOpen onOpenChange={(open) => !open && onClose()}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-lg">
          <Modal.CloseTrigger />
          <Modal.Header>
            <Modal.Heading className="flex items-center gap-2">
              <AppIcon kind={app.kind} size={28} />
              Install {kind === 'qbit' ? 'qBittorrent' : 'SABnzbd'} in {label}
            </Modal.Heading>
            <p className="mt-1 text-sm text-muted">
              Adds Balun to {label} as a {kind === 'qbit' ? 'qBittorrent' : 'SABnzbd'} download client, or updates it if it is already there. The sign-in details are filled in
              for you, and when you change them under Connection they are sent to {label} again.
            </p>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-4 p-6">
            {mine.length > 1 && (
              <Pick
                label={`${kind === 'qbit' ? 'qBittorrent' : 'SABnzbd'} to send downloads to`}
                value={chosenClient}
                options={mine.map((c) => ({ id: c.id, label: c.name }))}
                onChange={(v) => edit(() => setClientId(v))}
              />
            )}
            {mine.length === 0 && (
              <p className="text-xs text-warning">No {kind === 'qbit' ? 'qBittorrent' : 'SABnzbd'} is set up under Download clients yet. {label} can still be pointed at Balun, but nothing will answer until you add one.</p>
            )}
            <TextField value={name} onChange={(v) => edit(() => setName(v))}>
              <Label>Name in {label}</Label>
              <Input variant="secondary" placeholder={nameText} />
            </TextField>
            <TextField value={url} onChange={(v) => edit(() => setUrl(v))}>
              <Label>Address {label} uses to reach Balun</Label>
              <Input variant="secondary" />
              <p className="text-xs text-muted">
                From {label}&apos;s side, not your browser&apos;s. On the same Docker network that is the container name and the port inside it
                (http://balun:8081); from outside it is this machine and the port Docker published for 8081, which Balun cannot see.
              </p>
            </TextField>
            {cats.length > 0 ? (
              <Pick label="Category" value={chosen} options={cats.map((c) => ({ id: c, label: c }))} onChange={(v) => edit(() => setCategory(v))} />
            ) : (
              <TextField value={category} onChange={(v) => edit(() => setCategory(v))}>
                <Label>Category</Label>
                <Input variant="secondary" />
                <p className="text-xs text-muted">No profile has a {kind === 'qbit' ? 'torrent' : 'usenet'} category yet. Type the one {label} should use.</p>
              </TextField>
            )}
            <div className="grid grid-cols-2 gap-3">
              <TextField value={theirPath} onChange={(v) => edit(() => setTheirPath(v))}>
                <Label>Balun&apos;s folder</Label>
                <Input variant="secondary" placeholder="/transcoded" />
              </TextField>
              <TextField value={ourPath} onChange={(v) => edit(() => setOurPath(v))}>
                <Label>{label}&apos;s folder</Label>
                <Input variant="secondary" placeholder="/downloads" />
              </TextField>
              <p className="col-span-2 -mt-1 text-xs text-muted">
                The same folder as each app sees it, so {label} finds the transcoded files. Leave both empty if the paths already match.
              </p>
            </div>
            <TextField value={priority} onChange={(v) => edit(() => setPriority(v))} className="w-28">
              <Label>Priority</Label>
              <Input variant="secondary" inputMode="numeric" />
            </TextField>
            {done && (
              <p className={'text-sm ' + (done.testOk ? 'text-success' : 'text-warning')}>
                {done.action === 'update' ? 'Updated' : 'Added'} in {label}.{' '}
                {done.testOk ? `${label} connected to it.` : `${label} could not connect yet${done.testMsg ? ': ' + done.testMsg : '.'}`}
              </p>
            )}
            {error && <p className="text-sm text-danger">{error}</p>}
          </Modal.Body>
          <Modal.Footer>
            <Button slot="close" variant="secondary">
              {done ? 'Close' : 'Cancel'}
            </Button>
            {!done && (
              <Button isPending={busy} isDisabled={!url || !chosen} onPress={() => void send()}>
                Install in {label}
              </Button>
            )}
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  )
}
