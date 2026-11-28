import {
  Alert,
  Button,
  Card,
  Description,
  Input,
  Label,
  ListBox,
  NumberField,
  Select,
  Spinner,
  Switch,
  TextField,
  toast,
} from '@heroui/react'
import { useState, type ReactNode } from 'react'
import { api, errMsg, type PathsReport, type Transcode, type TranscodeView } from '../api'
import { FoldersResult } from '../components/PathChecks'
import { usePoll } from '../usePoll'
import { ErrorAlert } from './Jobs'

export default function TranscodeSettings() {
  const { data, error, setData } = usePoll<TranscodeView>('/transcode')
  if (!data) return error ? <ErrorAlert text={error} /> : <Spinner />
  return <Form view={data} onView={setData} />
}

const list = (s: string) => s.split(/[,\s]+/).filter(Boolean)

function Form({ view, onView }: { view: TranscodeView; onView: (v: TranscodeView) => void }) {
  const [t, setT] = useState<Transcode>(() => structuredClone(view.settings))
  // The two list fields are edited as text and only split when saved.
  const [exts, setExts] = useState(view.settings.files.extensions.join(', '))
  const [langs, setLangs] = useState(view.settings.languages.keep.join(', '))
  const [busy, setBusy] = useState(false)
  const [report, setReport] = useState<PathsReport | null>(null)
  const [checking, setChecking] = useState(false)

  const edit = (fn: (c: Transcode) => void) =>
    setT((prev) => {
      const next = structuredClone(prev)
      fn(next)
      return next
    })

  const current = (): Transcode => ({
    ...t,
    files: { extensions: list(exts) },
    languages: { ...t.languages, keep: list(langs) },
  })
  const dirty = JSON.stringify(current()) !== JSON.stringify(view.settings)
  const pathsDirty = JSON.stringify(t.paths) !== JSON.stringify(view.settings.paths)

  async function check(create: boolean) {
    setChecking(true)
    try {
      setReport(await api<PathsReport>('POST', '/paths/check', { create }))
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setChecking(false)
    }
  }

  async function save() {
    setBusy(true)
    try {
      const v = await api<TranscodeView>('PUT', '/transcode', current())
      onView(v)
      setT(structuredClone(v.settings))
      setExts(v.settings.files.extensions.join(', '))
      setLangs(v.settings.languages.keep.join(', '))
      toast.success('Transcode settings saved.')
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy(false)
    }
  }

  function load(s: Transcode) {
    setT(structuredClone(s))
    setExts(s.files.extensions.join(', '))
    setLangs(s.languages.keep.join(', '))
  }

  return (
    <div className="flex max-w-2xl flex-col gap-5">
      <h1 className="text-xl font-semibold">Transcode settings</h1>

      <Alert status="accent">
        <Alert.Indicator />
        <Alert.Content>
          <Alert.Description>
            One policy for every job. These settings are saved now, but nothing uses them until the transcode pipeline is built.
          </Alert.Description>
        </Alert.Content>
      </Alert>

      <Section title="Files and languages" description="Which files in a job get processed, and which audio and subtitle tracks stay.">
        <TextField value={exts} onChange={setExts}>
          <Label>File types to process</Label>
          <Input variant="secondary" placeholder="mkv, mp4, m4v, avi, ts" />
          <Description>Other files in a job (samples, extras, text files) are left alone.</Description>
        </TextField>
        <TextField value={langs} onChange={setLangs}>
          <Label>Languages to keep</Label>
          <Input variant="secondary" placeholder="eng, und" />
          <Description>Three-letter codes. “und” keeps tracks with no language tag.</Description>
        </TextField>
        <Toggle
          label="If no track matches, keep all tracks"
          description="So a foreign film without an English track is not left silent."
          on={t.languages.keepAllIfNoMatch}
          onChange={(v) => edit((c) => (c.languages.keepAllIfNoMatch = v))}
        />
      </Section>

      <Section
        title="Video"
        description="HEVC through the NVIDIA encoder. SDR is encoded at 8-bit and HDR10 at 10-bit with its colour data kept. Dolby Vision files are skipped and imported as they are."
      >
        <div className="flex flex-wrap gap-4">
          <Num label="Quality (QP)" hint="Lower is better and bigger. 22 is the current setting." min={10} max={40} value={t.video.qp} onChange={(v) => edit((c) => (c.video.qp = v))} />
          <Pick
            label="Encoder preset"
            hint="p1 fastest, p7 best quality."
            value={t.video.preset}
            options={['p1', 'p2', 'p3', 'p4', 'p5', 'p6', 'p7'].map((p) => ({ id: p, label: p }))}
            onChange={(v) => edit((c) => (c.video.preset = v))}
          />
        </div>
        <Pick
          label="Files that are already HEVC"
          hint="Copy keeps the video and still applies the language strip and stereo track."
          value={t.video.hevcSource}
          options={[
            { id: 'copy', label: 'Copy the video, apply the other changes' },
            { id: 'skip', label: 'Skip them entirely' },
          ]}
          onChange={(v) => edit((c) => (c.video.hevcSource = v))}
        />
        <Num
          label="Re-encode HEVC above (Mbps)"
          hint="0 means never. Set it to shrink very large HEVC remuxes."
          min={0}
          max={500}
          value={t.video.hevcReencodeAboveMbps}
          onChange={(v) => edit((c) => (c.video.hevcReencodeAboveMbps = v))}
        />
      </Section>

      <Section title="Stereo audio track" description="An extra English stereo track so clients on stereo systems never make your media server transcode.">
        <Toggle label="Add a stereo AAC track" on={t.stereo.enabled} onChange={(v) => edit((c) => (c.stereo.enabled = v))} />
        {t.stereo.enabled && (
          <>
            <TextField value={t.stereo.title} onChange={(v) => edit((c) => (c.stereo.title = v))}>
              <Label>Track title</Label>
              <Input variant="secondary" />
            </TextField>
            <div className="flex flex-wrap gap-4">
              <Num label="Bitrate (kbps)" min={64} max={640} value={t.stereo.bitrateK} onChange={(v) => edit((c) => (c.stereo.bitrateK = v))} />
              <Pick
                label="Downmix"
                value={t.stereo.downmix}
                options={[
                  { id: 'dialogue_boost', label: 'Dialogue boost' },
                  { id: 'plain', label: 'Plain' },
                ]}
                onChange={(v) => edit((c) => (c.stereo.downmix = v))}
              />
            </div>
            <Toggle
              label="Make it the default track"
              description="Clients that follow the default flag will pick it."
              on={t.stereo.makeDefault}
              onChange={(v) => edit((c) => (c.stereo.makeDefault = v))}
            />
            <Toggle
              label="Put it first in the track list"
              description="Some clients ignore the flag and take the first track."
              on={t.stereo.placeFirst}
              onChange={(v) => edit((c) => (c.stereo.placeFirst = v))}
            />
            <Toggle
              label="Skip if an English stereo track already exists"
              on={t.stereo.skipIfEnglishExists}
              onChange={(v) => edit((c) => (c.stereo.skipIfEnglishExists = v))}
            />
          </>
        )}
      </Section>

      <Section title="Queue and safety">
        <div className="flex flex-wrap gap-4">
          <Num label="Encodes at once" hint="Two is a good start for one GPU." min={1} max={8} value={t.queue.concurrency} onChange={(v) => edit((c) => (c.queue.concurrency = v))} />
          <Num label="Remuxes at once" hint="Fast copy jobs; no GPU slot." min={1} max={8} value={t.queue.remuxConcurrency} onChange={(v) => edit((c) => (c.queue.remuxConcurrency = v))} />
        </div>
        <Pick
          label="If a transcode fails"
          value={t.queue.failurePolicy}
          options={[
            { id: 'fail_open', label: 'Import the original file anyway (recommended)' },
            { id: 'fail_closed', label: 'Hold the job and show an error' },
          ]}
          onChange={(v) => edit((c) => (c.queue.failurePolicy = v))}
        />
        <Pick
          label="Check the output by decoding it"
          hint="A full decode is the most thorough and uses the GPU decoder, so it is fast."
          value={t.verify.fullDecode}
          options={[
            { id: 'full', label: 'Full decode' },
            { id: 'sample', label: 'Sample three short windows' },
            { id: 'off', label: 'Off' },
          ]}
          onChange={(v) => edit((c) => (c.verify.fullDecode = v))}
        />
        <Num
          label="Progress bar split (% for the real download)"
          hint="HolyArrs sees the download fill this much, then the encode fills the rest."
          min={50}
          max={98}
          value={Math.round(t.progress.downloadShare * 100)}
          onChange={(v) => edit((c) => (c.progress.downloadShare = v / 100))}
        />
      </Section>

      <Section
        title="Folders"
        description="Paths as this app's container sees them (mount these in Docker). Finished files go to the output folder, which HolyArrs must also be able to read."
      >
        <TextField value={t.paths.outputDir} onChange={(v) => edit((c) => (c.paths.outputDir = v))}>
          <Label>Output folder</Label>
          <Input variant="secondary" placeholder="/transcoded" />
          <Description>Read-write mount. Keep it on the same drive as your library so HolyArrs can hardlink from it.</Description>
        </TextField>
        <TextField value={t.paths.workDir} onChange={(v) => edit((c) => (c.paths.workDir = v))}>
          <Label>Working folder</Label>
          <Input variant="secondary" placeholder="/work" />
          <Description>
            Scratch space while ffmpeg runs; a fast separate drive is ideal. Inside the output folder, publishing is an instant rename; on another
            drive, each finished file is copied across first.
          </Description>
        </TextField>
        <TextField value={t.paths.reportedOutputDir} onChange={(v) => edit((c) => (c.paths.reportedOutputDir = v))}>
          <Label>Output folder as HolyArrs sees it (optional)</Label>
          <Input variant="secondary" placeholder="same as the output folder" />
          <Description>Leave blank when HolyArrs mounts the output folder at the same path as this app.</Description>
        </TextField>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="secondary" isPending={checking} isDisabled={pathsDirty} onPress={() => check(false)}>
            Check folders
          </Button>
          {report && (!report.output.exists || !report.work.exists) && (
            <Button variant="secondary" isPending={checking} isDisabled={pathsDirty} onPress={() => check(true)}>
              Create missing folders
            </Button>
          )}
          {pathsDirty && <span className="text-sm text-muted">Save your changes before checking.</span>}
        </div>
        {report && !pathsDirty && <FoldersResult report={report} />}
      </Section>

      <div className="sticky bottom-0 flex items-center gap-2 border-t border-separator bg-background py-3">
        <Button isPending={busy} isDisabled={!dirty} onPress={save}>
          Save changes
        </Button>
        <Button variant="secondary" isDisabled={!dirty || busy} onPress={() => load(view.settings)}>
          Discard changes
        </Button>
        <Button variant="ghost" isDisabled={busy} onPress={() => load(view.defaults)}>
          Reset to defaults
        </Button>
        {dirty && <span className="text-sm text-muted">Unsaved changes</span>}
      </div>
    </div>
  )
}

function Section({ title, description, children }: { title: string; description?: string; children: ReactNode }) {
  return (
    <Card>
      <Card.Header>
        <Card.Title>{title}</Card.Title>
        {description && <Card.Description>{description}</Card.Description>}
      </Card.Header>
      <Card.Content className="flex flex-col gap-4">{children}</Card.Content>
    </Card>
  )
}

function Toggle({ label, description, on, onChange }: { label: string; description?: string; on: boolean; onChange: (v: boolean) => void }) {
  return (
    <div className="flex flex-col gap-1">
      <Switch isSelected={on} onChange={onChange}>
        <Switch.Content>
          <Switch.Control>
            <Switch.Thumb />
          </Switch.Control>
          {label}
        </Switch.Content>
      </Switch>
      {description && <p className="ml-12 text-sm text-muted">{description}</p>}
    </div>
  )
}

function Num({ label, hint, min, max, value, onChange }: { label: string; hint?: string; min: number; max: number; value: number; onChange: (v: number) => void }) {
  return (
    <NumberField className="w-48" minValue={min} maxValue={max} value={value} onChange={(v) => onChange(Number.isNaN(v) ? min : v)}>
      <Label>{label}</Label>
      <NumberField.Group>
        <NumberField.DecrementButton />
        <NumberField.Input />
        <NumberField.IncrementButton />
      </NumberField.Group>
      {hint && <Description>{hint}</Description>}
    </NumberField>
  )
}

function Pick({ label, hint, value, options, onChange }: { label: string; hint?: string; value: string; options: { id: string; label: string }[]; onChange: (v: string) => void }) {
  return (
    <Select className="max-w-md" variant="secondary" value={value} onChange={(k) => onChange(String(k))}>
      <Label>{label}</Label>
      <Select.Trigger>
        <Select.Value />
        <Select.Indicator />
      </Select.Trigger>
      {hint && <Description>{hint}</Description>}
      <Select.Popover>
        <ListBox>
          {options.map((o) => (
            <ListBox.Item key={o.id} id={o.id} textValue={o.label}>
              {o.label}
              <ListBox.ItemIndicator />
            </ListBox.Item>
          ))}
        </ListBox>
      </Select.Popover>
    </Select>
  )
}
