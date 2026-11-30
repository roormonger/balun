import { AppIcon } from '../../components/AppIcon'
import { Button, Card, Input, Label, TextField, toast } from '@heroui/react'
import { useState } from 'react'
import { api, type ClientsView } from '../../api'
import { InstallButtons } from '../../components/InstallButtons'
import { generateKey, Mono, useRevealed, useRun, useSecretField } from './shared'

// The one address the apps use for both emulated clients: the backend port, no path.
const backendUrl = (f: { host: string; port: string }) => `${window.location.protocol}//${f.host}:${f.port}`

function Address({ front }: { front: { host: string; port: string } }) {
  return (
    <div className="flex flex-col gap-1 text-sm">
      <span>Address:</span>
      <Mono>{backendUrl(front)}</Mono>
      <span className="text-xs text-muted">The same for qBittorrent and SABnzbd. In Docker, use the container name as the host.</span>
    </div>
  )
}

// Says what became of sending new credentials to the apps this app is installed in.
function announce(v: ClientsView): ClientsView {
  const done = (v.pushed ?? []).filter((p) => p.ok).map((p) => p.app)
  if (done.length > 0) toast.success(`Sent the new credentials to ${done.join(', ')}.`)
  for (const p of (v.pushed ?? []).filter((x) => !x.ok)) toast.warning(`${p.app}: ${p.message ?? 'could not be updated'}`)
  return v
}

// How Sonarr, Radarr and HolyArrs connect to this app: the address, and the credentials they
// sign in with. Balun looks like a qBittorrent and a SABnzbd to them.
export function Connection({ view, onView }: { view: ClientsView; onView: (v: ClientsView) => void }) {
  const { busy, run } = useRun(onView)
  const [user, setUser] = useState(view.emulated.username)
  const r = useRevealed()
  const passF = useSecretField(r?.emulatedPassword)
  const qkeyF = useSecretField(r?.emulatedApiKey)
  const keyF = useSecretField(r?.emulatedSabApiKey)
  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-1">
        <h2 className="text-lg font-semibold">Connection</h2>
        <p className="max-w-2xl text-sm text-muted">
          How Sonarr, Radarr and HolyArrs reach Balun. Add it to them as a qBittorrent and/or SABnzbd download client with the address and credentials below, or use
          the install buttons to do it for you. Where Balun is installed, changing the credentials here sends them on to the app.
        </p>
      </div>
      <div className="grid items-start gap-4 [grid-template-columns:repeat(auto-fit,minmax(min(100%,24rem),1fr))]">
        <Card>
          <Card.Header>
            <Card.Title className="flex items-center gap-2">
              <AppIcon kind="qbit" size={26} />
              As a qBittorrent client
            </Card.Title>
            <Card.Description>For torrent downloads.</Card.Description>
          </Card.Header>
          <Card.Content className="flex flex-col gap-3">
            <Address front={view.front} />
            <TextField value={user} onChange={setUser}>
              <Label>Username</Label>
              <Input variant="secondary" autoComplete="off" />
            </TextField>
            <TextField value={passF.value} onChange={passF.setValue} type={passF.type}>
              <Label>Password {view.emulated.hasPassword && passF.hint && <span className="text-muted">(saved; blank keeps it)</span>}</Label>
              <Input variant="secondary" autoComplete="new-password" />
            </TextField>
            <TextField value={qkeyF.value} onChange={qkeyF.setValue}>
              <Label>API key (optional) {view.emulated.hasApiKey && qkeyF.hint && <span className="text-muted">(saved; blank keeps it)</span>}</Label>
              <Input variant="secondary" autoComplete="off" />
              <p className="text-xs text-muted">Instead of, or as well as, the password. Not every app can sign in with a key.</p>
            </TextField>
            <div className="flex gap-2">
              <Button
                isPending={busy === 'emu'}
                onPress={() =>
                  run('emu', 'Saved the qBittorrent credentials.', () =>
                    api<ClientsView>('PUT', '/clients/emulated', { username: user, password: passF.value, apiKey: qkeyF.value }).then((v) => {
                      passF.afterSave()
                      qkeyF.afterSave()
                      return announce(v)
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
            {qkeyF.value && qkeyF.hint && <p className="text-xs text-muted">Save, then copy it into the app.</p>}
            <InstallButtons client="qbit" view={view} defaultUrl={backendUrl(view.front)} />
          </Card.Content>
        </Card>

        <Card>
          <Card.Header>
            <Card.Title className="flex items-center gap-2">
              <AppIcon kind="sab" size={26} />
              As a SABnzbd client
            </Card.Title>
            <Card.Description>For usenet downloads.</Card.Description>
          </Card.Header>
          <Card.Content className="flex flex-col gap-3">
            <Address front={view.front} />
            <TextField value={keyF.value} onChange={keyF.setValue}>
              <Label>API key {view.emulatedSab.hasKey && keyF.hint && <span className="text-muted">(saved; blank keeps it)</span>}</Label>
              <Input variant="secondary" autoComplete="off" />
            </TextField>
            <div className="flex gap-2">
              <Button
                isPending={busy === 'esab'}
                onPress={() =>
                  run('esab', 'Saved the SABnzbd API key.', () =>
                    api<ClientsView>('PUT', '/clients/emulated-sab', { apiKey: keyF.value }).then((v) => {
                      keyF.afterSave()
                      return announce(v)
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
            {keyF.value && keyF.hint && <p className="text-xs text-muted">Save, then copy it into the app.</p>}
            <InstallButtons client="sab" view={view} defaultUrl={backendUrl(view.front)} />
          </Card.Content>
        </Card>
      </div>
    </div>
  )
}
