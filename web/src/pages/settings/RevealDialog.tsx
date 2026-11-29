import { Button, Input, Label, Modal, TextField } from '@heroui/react'
import { useState, type FormEvent } from 'react'
import { api, errMsg, type RevealedSecrets } from '../../api'

// The dialog that asks for the GUI password before every stored key and password is shown.
export function RevealDialog({ isOpen, onClose, onRevealed }: { isOpen: boolean; onClose: () => void; onRevealed: (r: RevealedSecrets) => void }) {
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const r = await api<RevealedSecrets>('POST', '/secrets/reveal-all', { password })
      setPassword('')
      onRevealed(r)
    } catch (err) {
      setError(errMsg(err))
      setPassword('')
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal.Backdrop
      isOpen={isOpen}
      onOpenChange={(open) => {
        if (!open) {
          setPassword('')
          setError('')
          onClose()
        }
      }}
    >
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-sm">
          <Modal.CloseTrigger />
          <form onSubmit={submit}>
            <Modal.Header>
              <Modal.Heading>Reveal keys</Modal.Heading>
              <p className="mt-1 text-sm text-muted">
                Enter the GUI password to show every saved password and API key on this page. They stay shown until you leave the page.
              </p>
            </Modal.Header>
            <Modal.Body className="flex flex-col gap-3 p-6">
              <TextField value={password} onChange={setPassword} type="password" autoFocus>
                <Label>GUI password</Label>
                <Input variant="secondary" autoComplete="current-password" />
              </TextField>
              {error && <p className="text-sm text-danger">{error}</p>}
            </Modal.Body>
            <Modal.Footer>
              <Button slot="close" variant="secondary" type="button">
                Cancel
              </Button>
              <Button type="submit" isPending={busy} isDisabled={password === ''}>
                Reveal
              </Button>
            </Modal.Footer>
          </form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  )
}
