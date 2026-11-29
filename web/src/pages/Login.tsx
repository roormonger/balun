import { Button, Card, Input, Label, TextField } from '@heroui/react'
import { useState, type FormEvent } from 'react'
import { api, errMsg, type AuthStatus } from '../api'
import logo from '../assets/logo.png'

// The sign-in form, shown instead of the app while a password is set and this browser has no session.
export default function Login({ onSignedIn }: { onSignedIn: (s: AuthStatus) => void }) {
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      onSignedIn(await api<AuthStatus>('POST', '/auth/login', { password }))
    } catch (err) {
      setError(errMsg(err))
      setPassword('')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex min-h-screen items-center justify-center p-6">
      <Card className="w-full max-w-sm">
        <Card.Header>
          <img src={logo} alt="" className="mb-2 size-16" />
          <Card.Title>Holy Transcode</Card.Title>
          <Card.Description>Enter the password to continue.</Card.Description>
        </Card.Header>
        <Card.Content>
          <form className="flex flex-col gap-4" onSubmit={submit}>
            <TextField value={password} onChange={setPassword} type="password" autoFocus>
              <Label>Password</Label>
              <Input variant="secondary" autoComplete="current-password" />
            </TextField>
            {error && <p className="text-sm text-danger">{error}</p>}
            <Button type="submit" isPending={busy} isDisabled={password === ''}>
              Sign in
            </Button>
          </form>
        </Card.Content>
      </Card>
    </div>
  )
}
