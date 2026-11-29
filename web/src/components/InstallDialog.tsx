import { Button, Input, Label, Modal, TextField } from '@heroui/react'
import { useState } from 'react'
import { api, errMsg, type AppKind, type ClientsView, type InstallResult, type ProfilesView } from '../api'
import { usePoll } from '../usePoll'
import { Pick } from './Form'

export const APP_LABEL: Record<AppKind, string> = { sonarr: 'Sonarr', radarr: 'Radarr', holyarrs: 'HolyArrs' }

type Kind = 'qbit' | 'sab'

// Adds this app to Sonarr, Radarr or HolyArrs as a download client, or updates it if it is already
// there. First shows what would be sent (never a secret), and sends it only after a second press.
export function InstallDialog({
  app,
  clients,
  defaultUrl,
  onClose,
}: {
  app: { kind: AppKind; id: string; name: string }
  clients: ClientsView
  defaultUrl: string
  onClose: () => void
}) {
  const label = app.name
  const profiles = usePoll<ProfilesView>('/profiles')
  const [kind, setKind] = useState<Kind>('qbit')
  // Which of Balun's download clients of this type the app should use.
  const mine = clients.clients.filter((c) => c.kind === kind && c.enabled)
  const [clientId, setClientId] = useState('')
  const chosenClient = mine.some((c) => c.id === clientId) ? clientId : (mine[0]?.id ?? '')
  const cats = Array.from(
    new Set((profiles.data?.profiles ?? []).map((p) => (kind === 'qbit' ? p.category : p.sabCategory)).filter((c) => c !== '')),
  )
  const [url, setUrl] = useState(defaultUrl)
  const [category, setCategory] = useState('')
  const [plan, setPlan] = useState<InstallResult | null>(null)
  const [done, setDone] = useState<InstallResult | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const chosen = category && (cats.length === 0 || cats.includes(category)) ? category : cats[0] || ''

  async function call(apply: boolean) {
    setBusy(true)
    setError('')
    try {
      const r = await api<InstallResult>('POST', `/apps/${app.kind}/${app.id}/downloader`, { kind, clientId: chosenClient, url, category: chosen, apply })
      if (apply) setDone(r)
      else setPlan(r)
    } catch (e) {
      setError(errMsg(e))
    } finally {
      setBusy(false)
    }
  }
  // Changing a field drops the review: what is sent must be what was shown.
  const edit = (f: () => void) => {
    f()
    setPlan(null)
    setDone(null)
    setError('')
  }

  return (
    <Modal.Backdrop isOpen onOpenChange={(open) => !open && onClose()}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-lg">
          <Modal.CloseTrigger />
          <Modal.Header>
            <Modal.Heading>Install in {label}</Modal.Heading>
            <p className="mt-1 text-sm text-muted">Adds Balun to {label} as a download client, or updates it if it is already there.</p>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-4 p-6">
            <Pick
              label="Download client type"
              value={kind}
              options={[
                { id: 'qbit', label: 'qBittorrent (torrents)' },
                { id: 'sab', label: 'SABnzbd (usenet)' },
              ]}
              onChange={(v) => edit(() => setKind(v as Kind))}
            />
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
            <TextField value={url} onChange={(v) => edit(() => setUrl(v))}>
              <Label>Address {label} uses to reach Balun</Label>
              <Input variant="secondary" />
              <p className="text-xs text-muted">From {label}&apos;s side, not your browser&apos;s: in Docker, the container name (http://balun:8081).</p>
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
            {plan && !done && (
              <div className="flex flex-col gap-1 rounded-lg bg-default p-3 text-sm">
                <span className="font-medium">
                  {plan.action === 'update' ? 'Will update the download client' : 'Will add a download client'} “{plan.sent.name}”
                </span>
                <span className="text-muted">
                  {plan.sent.url} · category {plan.sent.category} · priority {plan.sent.priority}
                </span>
                <span className="text-muted">
                  Signs in with {plan.sent.signIn}
                  {plan.sent.extra && ` · ${plan.sent.extra}`}
                </span>
                {plan.existing && (
                  <span className="text-muted">
                    Now in {label}: {plan.existing.url} · category {plan.existing.category || 'none'}
                  </span>
                )}
              </div>
            )}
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
            {!done && !plan && (
              <Button isPending={busy} isDisabled={!url || !chosen} onPress={() => call(false)}>
                Review
              </Button>
            )}
            {!done && plan && (
              <Button isPending={busy} onPress={() => call(true)}>
                {plan.action === 'update' ? `Update in ${label}` : `Add to ${label}`}
              </Button>
            )}
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  )
}
