import { Button, Description, Input, Label, Modal, Select, ListBox, TextField, toast, Checkbox } from '@heroui/react'
import { useEffect, useState } from 'react'
import { api, errMsg, formatBytes, type EnqueueResult, type Profile, type ScanResult } from '../api'
import { FilePicker } from './FilePicker'

type View = 'form' | 'source' | 'output'

// The dialog for queuing one-off jobs: pick files or folders, a profile, and where the
// results go. Everything found is previewed before anything is queued.
export function ManualJobModal({
  isOpen,
  onClose,
  profiles,
  onQueued,
  formKey,
}: {
  isOpen: boolean
  onClose: () => void
  profiles: Profile[]
  onQueued: () => void
  formKey: number
}) {
  return (
    <Modal.Backdrop isOpen={isOpen} onOpenChange={(open) => !open && onClose()} isDismissable={false}>
      <Modal.Container scroll="inside">
        <Modal.Dialog className="sm:max-w-2xl">
          <Form key={formKey} onClose={onClose} profiles={profiles} onQueued={onQueued} />
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  )
}

const baseName = (p: string) => p.replace(/[\\/]+$/, '').split(/[\\/]/).pop() || p

function Form({ onClose, profiles, onQueued }: { onClose: () => void; profiles: Profile[]; onQueued: () => void }) {
  const [view, setView] = useState<View>('form')
  const [paths, setPaths] = useState<string[]>([])
  const [profileId, setProfileId] = useState(profiles[0]?.id ?? '')
  const [mode, setMode] = useState<'output' | 'replace'>('output')
  const [outDir, setOutDir] = useState('')
  const [confirmReplace, setConfirmReplace] = useState(false)
  const [scan, setScan] = useState<ScanResult | null>(null)
  const [scanError, setScanError] = useState('')
  const [scanning, setScanning] = useState(false)
  const [busy, setBusy] = useState(false)

  const profile = profiles.find((p) => p.id === profileId)

  // Suggest the profile's output folder until the user picks their own.
  useEffect(() => {
    if (mode === 'output' && !outDir && profile) setOutDir(profile.paths.outputDir)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [profileId, mode])

  // Preview what the picked paths hold, for the chosen profile.
  useEffect(() => {
    if (paths.length === 0 || !profileId) {
      setScan(null)
      setScanError('')
      return
    }
    let stale = false
    setScanning(true)
    api<ScanResult>('POST', '/manual/scan', { paths, profileId })
      .then((r) => {
        if (!stale) {
          setScan(r)
          setScanError('')
        }
      })
      .catch((e) => {
        if (!stale) {
          setScan(null)
          setScanError(errMsg(e))
        }
      })
      .finally(() => {
        if (!stale) setScanning(false)
      })
    return () => {
      stale = true
    }
  }, [paths, profileId])

  const addPath = (p: string) => setPaths((cur) => (cur.includes(p) ? cur : [...cur, p]))

  const found = scan?.files.length ?? 0
  const canQueue = found > 0 && !scanning && !busy && (mode === 'output' ? outDir.trim() !== '' : confirmReplace)

  async function queue() {
    setBusy(true)
    try {
      const r = await api<EnqueueResult>('POST', '/manual/jobs', { paths, profileId, mode, outDir, confirmReplace })
      toast.success(`Queued ${r.queued} job${r.queued === 1 ? '' : 's'}.` + (r.skipped.length ? ` ${r.skipped.length} skipped.` : ''))
      onQueued()
      onClose()
    } catch (e) {
      toast.danger(errMsg(e))
      setBusy(false)
    }
  }

  if (view === 'source' || view === 'output') {
    const forSource = view === 'source'
    return (
      <>
        <Modal.Header>
          <Modal.Heading>{forSource ? 'Choose files or folders' : 'Choose the output folder'}</Modal.Heading>
          <p className="mt-1 text-sm text-muted">
            {forSource
              ? 'Add video files, or whole folders (every video inside is processed, in all sub-folders).'
              : 'Results are written here, in the same folder structure they came from.'}
          </p>
        </Modal.Header>
        <Modal.Body className="flex flex-col gap-3 p-6">
          <FilePicker
            mode={forSource ? 'files' : 'folder'}
            startPath={forSource ? undefined : outDir || undefined}
            isPicked={(p) => paths.includes(p)}
            onPick={(p) => {
              if (forSource) addPath(p)
              else {
                setOutDir(p)
                setView('form')
              }
            }}
          />
          {forSource && paths.length > 0 && <p className="text-sm text-muted">{paths.length} chosen so far.</p>}
        </Modal.Body>
        <Modal.Footer>
          <Button onPress={() => setView('form')}>{forSource ? 'Done' : 'Back'}</Button>
        </Modal.Footer>
      </>
    )
  }

  return (
    <>
      <Modal.CloseTrigger />
      <Modal.Header>
        <Modal.Heading>Add manual jobs</Modal.Heading>
        <p className="mt-1 text-sm text-muted">
          One-off jobs use the same job limit as automated ones, and automated jobs go first when a slot frees up.
        </p>
      </Modal.Header>
      <Modal.Body className="flex flex-col gap-5 p-6">
        <div className="flex flex-col gap-2">
          <div className="flex items-center justify-between gap-2">
            <span className="text-sm font-medium">Files and folders</span>
            <Button size="sm" variant="secondary" onPress={() => setView('source')}>
              Browse…
            </Button>
          </div>
          {paths.length === 0 && <p className="text-sm text-muted">Nothing chosen yet.</p>}
          {paths.map((p) => (
            <div key={p} className="flex items-center gap-2 rounded-lg border border-separator px-3 py-1.5">
              <span className="min-w-0 flex-1">
                <span className="font-medium">{baseName(p)}</span>
                <span className="block truncate text-xs text-muted">{p}</span>
              </span>
              <Button size="sm" variant="ghost" onPress={() => setPaths((cur) => cur.filter((x) => x !== p))}>
                Remove
              </Button>
            </div>
          ))}
          {scanning && <p className="text-sm text-muted">Looking for video files…</p>}
          {scanError && <p className="text-sm text-danger">{scanError}</p>}
          {scan && !scanning && (
            <p className="text-sm">
              {found === 0 ? (
                <span className="text-danger">No video files found there.</span>
              ) : (
                <>
                  Found <strong>{found}</strong> video file{found === 1 ? '' : 's'} ({formatBytes(scan.totalBytes)}).
                </>
              )}
              {scan.skipped.length > 0 && <span className="text-muted"> {scan.skipped.length} skipped (samples or unreadable).</span>}
            </p>
          )}
        </div>

        <Select
          className="max-w-md"
          variant="secondary"
          value={profileId || null}
          placeholder="Choose a profile…"
          onChange={(k) => setProfileId(String(k))}
        >
          <Label>Profile</Label>
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Description>The settings used for every file in this batch.</Description>
          <Select.Popover>
            <ListBox>
              {profiles.map((p) => (
                <ListBox.Item key={p.id} id={p.id} textValue={p.name}>
                  {p.name}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </ListBox>
          </Select.Popover>
        </Select>

        <Select
          className="max-w-md"
          variant="secondary"
          value={mode}
          onChange={(k) => setMode(String(k) as 'output' | 'replace')}
        >
          <Label>Where the results go</Label>
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox>
              <ListBox.Item id="output" textValue="Write to an output folder">
                Write to an output folder (originals are kept)
                <ListBox.ItemIndicator />
              </ListBox.Item>
              <ListBox.Item id="replace" textValue="Replace the original files">
                Replace the original files
                <ListBox.ItemIndicator />
              </ListBox.Item>
            </ListBox>
          </Select.Popover>
        </Select>

        {mode === 'output' ? (
          <div className="flex items-end gap-2">
            <TextField className="min-w-0 flex-1" value={outDir} onChange={setOutDir}>
              <Label>Output folder</Label>
              <Input variant="secondary" placeholder="/transcoded/manual" />
              <Description>Files go in the same folder structure they came from, starting with the folder you picked.</Description>
            </TextField>
            <Button variant="secondary" onPress={() => setView('output')}>
              Browse…
            </Button>
          </div>
        ) : (
          <div className="flex flex-col gap-2 rounded-lg border border-warning p-3">
            <p className="text-sm">
              Each original is deleted once its replacement is finished and checked. The new file is an <code>.mkv</code> next to where the
              original was, with the codec in its name changed to x265. Torrents still seeding those files will break.
            </p>
            <Checkbox isSelected={confirmReplace} onChange={setConfirmReplace}>
              <Checkbox.Content>
                <Checkbox.Control>
                  <Checkbox.Indicator />
                </Checkbox.Control>
                I understand the original files will be replaced
              </Checkbox.Content>
            </Checkbox>
          </div>
        )}
      </Modal.Body>
      <Modal.Footer>
        <Button slot="close" variant="secondary" isDisabled={busy}>
          Cancel
        </Button>
        <Button isPending={busy} isDisabled={!canQueue} onPress={queue}>
          {found > 0 ? `Queue ${found} job${found === 1 ? '' : 's'}` : 'Queue jobs'}
        </Button>
      </Modal.Footer>
    </>
  )
}
