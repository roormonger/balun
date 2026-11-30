import { Button, Modal } from '@heroui/react'
import type { ReactNode } from 'react'
import { AppIcon, type IconKind } from '../../components/AppIcon'

// Small pieces shared by the list-and-modal tabs.

// A titled list: a header with an action on the right, then one row per entry.
export function ListCard({ title, description, action, children }: { title: string; description?: ReactNode; action: ReactNode; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-4">
      <div className="flex flex-wrap items-start gap-3">
        <div className="flex flex-col gap-1">
          <h2 className="text-lg font-semibold">{title}</h2>
          {description && <p className="max-w-2xl text-sm text-muted">{description}</p>}
        </div>
        <div className="ml-auto">{action}</div>
      </div>
      <div className="flex flex-col divide-y divide-separator rounded-xl border border-separator bg-surface">{children}</div>
    </section>
  )
}

// One entry of a list: what it is on the left, its buttons on the right.
export function Row({ icon, title, subtitle, status, actions }: { icon?: IconKind; title: ReactNode; subtitle?: ReactNode; status?: ReactNode; actions: ReactNode }) {
  return (
    <div className="flex flex-wrap items-center gap-3 px-4 py-3">
      {icon && <AppIcon kind={icon} size={36} />}
      <div className="flex min-w-48 flex-1 flex-col gap-0.5">
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-medium">{title}</span>
          {status}
        </div>
        {subtitle && <div className="text-sm text-muted break-all">{subtitle}</div>}
      </div>
      <div className="flex flex-wrap items-center gap-2">{actions}</div>
    </div>
  )
}

export function Empty({ children }: { children: ReactNode }) {
  return <p className="px-4 py-8 text-center text-sm text-muted">{children}</p>
}

// "Are you sure" before something is forgotten.
export function ConfirmRemove({ title, text, onConfirm, onClose, busy }: { title: string; text: string; onConfirm: () => void; onClose: () => void; busy: boolean }) {
  return (
    <Modal.Backdrop isOpen onOpenChange={(open) => !open && onClose()}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-sm">
          <Modal.CloseTrigger />
          <Modal.Header>
            <Modal.Heading>{title}</Modal.Heading>
            <p className="mt-1 text-sm text-muted">{text}</p>
          </Modal.Header>
          <Modal.Footer>
            <Button slot="close" variant="secondary">
              Cancel
            </Button>
            <Button variant="danger" isPending={busy} onPress={onConfirm}>
              Remove
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  )
}

// A choice between a few kinds, shown as large buttons.
export function TypePicker<T extends string>({ value, options, onChange }: { value: T | ''; options: { id: T; label: string; note: string; icon?: IconKind; disabled?: boolean }[]; onChange: (v: T) => void }) {
  return (
    <div className="grid gap-2 sm:grid-cols-2">
      {options.map((o) => (
        <button
          key={o.id}
          type="button"
          disabled={o.disabled}
          onClick={() => onChange(o.id)}
          className={
            'flex flex-col items-start gap-0.5 rounded-xl border p-3 text-left transition-colors disabled:cursor-not-allowed disabled:opacity-50 ' +
            (value === o.id ? 'border-accent bg-accent/10' : 'border-separator hover:bg-default')
          }
        >
          <span className="flex items-center gap-2 font-medium">
            {o.icon && <AppIcon kind={o.icon} size={24} />}
            {o.label}
          </span>
          <span className="text-xs text-muted">{o.note}</span>
        </button>
      ))}
    </div>
  )
}
