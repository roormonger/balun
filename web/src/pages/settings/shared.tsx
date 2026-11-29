import { toast } from '@heroui/react'
import { createContext, useContext, useEffect, useState } from 'react'
import { errMsg, type ClientsView, type PathRule, type RevealedSecrets } from '../../api'

export const cleaned = (rs: PathRule[]) => rs.filter((r) => r.client || r.app)

// "Reveal keys" fills this in (after the GUI password was confirmed). It lives in the Settings page's
// state, so leaving the page forgets it.
export const RevealContext = createContext<RevealedSecrets | null>(null)
export const useRevealed = () => useContext(RevealContext)

// A hidden field: empty (password-style) normally, showing the stored value while keys are revealed.
export function useSecretField(revealed: string | undefined) {
  const [value, setValue] = useState('')
  useEffect(() => setValue(revealed ?? ''), [revealed])
  // After a save: clear what was typed, unless the keys are on show (then the field keeps its value).
  const afterSave = () => {
    if (revealed === undefined) setValue('')
  }
  return { value, setValue, afterSave, type: revealed === undefined ? ('password' as const) : ('text' as const), hint: revealed === undefined }
}

// A random key for the emulated SABnzbd (letters and digits only, so it is URL-safe).
export function generateKey(): string {
  const b = new Uint8Array(16)
  crypto.getRandomValues(b)
  return Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('')
}

export function Mono({ children }: { children: string }) {
  return <code className="rounded bg-default px-1.5 py-0.5">{children}</code>
}

// Runs an API call, shows a toast, and stores the refreshed view the server returns.
export function useRun(onView: (v: ClientsView) => void) {
  const [busy, setBusy] = useState('')
  async function run(name: string, okMsg: string, fn: () => Promise<ClientsView | string | void>) {
    setBusy(name)
    try {
      const res = await fn()
      if (res && typeof res === 'object') onView(res)
      const msg = typeof res === 'string' ? res : okMsg
      if (msg) toast.success(msg)
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy('')
    }
  }
  return { busy, run }
}

export function Heading({ children }: { children: string }) {
  return <h3 className="text-base font-semibold">{children}</h3>
}
