import { Button, Popover } from '@heroui/react'
import { useState } from 'react'
import type { AppKind, ClientsView, HolyArrsView } from '../api'
import { usePoll } from '../usePoll'
import { AppIcon } from './AppIcon'
import { APP_LABEL, InstallDialog, type Kind } from './InstallDialog'

// The connected apps Balun can be installed in, in the order they are offered.
const KINDS: AppKind[] = ['holyarrs', 'radarr', 'sonarr']

// "Install to HolyArrs / Radarr / Sonarr" for one of the emulated clients. With more than one of an app
// connected, the button opens a small list above it to choose which one.
export function InstallButtons({ client, view, defaultUrl }: { client: Kind; view: ClientsView; defaultUrl: string }) {
  const { data } = usePoll<{ apps: HolyArrsView[] }>('/apps')
  const [target, setTarget] = useState<HolyArrsView | null>(null)
  const apps = (data?.apps ?? []).filter((a) => a.configured)
  return (
    <div className="flex flex-col gap-2 border-t border-separator pt-4">
      <span className="text-sm font-medium">Install in a connected app</span>
      <div className="flex flex-wrap gap-2">
        {KINDS.map((k) => (
          <InstallButton key={k} kind={k} instances={apps.filter((a) => a.kind === k)} onPick={setTarget} />
        ))}
      </div>
      {data && apps.length === 0 && <p className="text-xs text-muted">Connect Sonarr, Radarr or HolyArrs first (Connected apps tab).</p>}
      {target && (
        <InstallDialog key={target.kind + target.id} app={target} kind={client} clients={view} defaultUrl={defaultUrl} onClose={() => setTarget(null)} />
      )}
    </div>
  )
}

function InstallButton({ kind, instances, onPick }: { kind: AppKind; instances: HolyArrsView[]; onPick: (a: HolyArrsView) => void }) {
  const [open, setOpen] = useState(false)
  const label = APP_LABEL[kind]
  const content = (
    <>
      <AppIcon kind={kind} size={20} />
      Install to {label}
    </>
  )
  if (instances.length <= 1) {
    return (
      <Button size="sm" variant="secondary" isDisabled={instances.length === 0} onPress={() => onPick(instances[0])}>
        {content}
      </Button>
    )
  }
  return (
    <Popover isOpen={open} onOpenChange={setOpen}>
      <Button size="sm" variant="secondary">
        {content}
      </Button>
      <Popover.Content placement="top">
        <Popover.Dialog>
          <Popover.Arrow />
          <div className="flex min-w-48 flex-col gap-1">
            <span className="px-1 text-xs text-muted">Which {label}?</span>
            {instances.map((a) => (
              <Button
                key={a.id}
                size="sm"
                variant="ghost"
                className="justify-start"
                onPress={() => {
                  setOpen(false)
                  onPick(a)
                }}
              >
                <AppIcon kind={kind} size={18} />
                {a.name}
              </Button>
            ))}
          </div>
        </Popover.Dialog>
      </Popover.Content>
    </Popover>
  )
}
