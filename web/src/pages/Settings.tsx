import { Button, Chip, Spinner, Tabs } from '@heroui/react'
import { useState } from 'react'
import { useSearchParams } from 'react-router'
import { type ClientsView, type RevealedSecrets } from '../api'
import { usePoll } from '../usePoll'
import { ErrorAlert } from './Dashboard'
import { ConnectedApps } from './settings/ConnectedApps'
import { Connection } from './settings/Connection'
import { DownloadClients } from './settings/DownloadClients'
import { RevealDialog } from './settings/RevealDialog'
import { RevealContext } from './settings/shared'
import { System } from './settings/System'

const TABS = [
  { id: 'clients', label: 'Download clients' },
  { id: 'apps', label: 'Connected apps' },
  { id: 'connection', label: 'Connection' },
  { id: 'system', label: 'System' },
]

export default function Settings({ onAuthChange, authRequired }: { onAuthChange: () => void; authRequired: boolean }) {
  const { data, error, setData } = usePoll<ClientsView>('/clients')
  if (!data) return error ? <ErrorAlert text={error} /> : <Spinner />
  return <SettingsPage view={data} onView={setData} onAuthChange={onAuthChange} authRequired={authRequired} />
}

function SettingsPage({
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
  // The open tab lives in the address (?tab=apps), so a reload or a link keeps it.
  const [params, setParams] = useSearchParams()
  const tab = TABS.some((t) => t.id === params.get('tab')) ? params.get('tab')! : 'clients'

  return (
    <RevealContext.Provider value={revealed}>
      <div className="flex flex-col gap-5">
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="text-xl font-semibold">Settings</h1>
          {view.setupDone ? (
            <Chip color="success">Setup complete</Chip>
          ) : (
            <>
              <Chip color="warning">Setup incomplete</Chip>
              <span className="text-xs text-muted">Connect a download client, add a profile, set the connection credentials.</span>
            </>
          )}
          <div className="ml-auto flex flex-wrap items-center gap-3">
            {revealed ? (
              <>
                <span className="text-xs text-warning">Shown until you leave this page.</span>
                <Button variant="secondary" onPress={() => setRevealed(null)}>
                  Hide keys
                </Button>
              </>
            ) : authRequired ? (
              <Button variant="secondary" onPress={() => setAsking(true)}>
                Reveal keys
              </Button>
            ) : (
              <>
                <span className="text-xs text-muted">Set a GUI password first (System tab).</span>
                <Button variant="secondary" isDisabled>
                  Reveal keys
                </Button>
              </>
            )}
          </div>
        </div>
        <RevealDialog
          isOpen={asking}
          onClose={() => setAsking(false)}
          onRevealed={(r) => {
            setRevealed(r)
            setAsking(false)
          }}
        />

        <Tabs selectedKey={tab} onSelectionChange={(k) => setParams({ tab: String(k) }, { replace: true })}>
          <Tabs.ListContainer>
            <Tabs.List aria-label="Settings sections">
              {TABS.map((t) => (
                <Tabs.Tab key={t.id} id={t.id}>
                  {t.label}
                  <Tabs.Indicator />
                </Tabs.Tab>
              ))}
            </Tabs.List>
          </Tabs.ListContainer>
          <Tabs.Panel className="pt-5" id="clients">
            <DownloadClients view={view} onView={onView} />
          </Tabs.Panel>
          <Tabs.Panel className="pt-5" id="apps">
            <ConnectedApps clients={view} />
          </Tabs.Panel>
          <Tabs.Panel className="pt-5" id="connection">
            <Connection view={view} onView={onView} />
          </Tabs.Panel>
          <Tabs.Panel className="pt-5" id="system">
            <System onAuthChange={onAuthChange} />
          </Tabs.Panel>
        </Tabs>
      </div>
    </RevealContext.Provider>
  )
}
