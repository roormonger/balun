import { Button, Input, Label, Modal, TextField } from '@heroui/react'
import { useState } from 'react'
import type { AudioTrack } from '../api'
import { Num, Pick, Toggle } from './Form'

export const LAYOUTS = [
  { id: '7.1', label: '7.1 surround' },
  { id: '5.1', label: '5.1 surround' },
  { id: 'stereo', label: 'Stereo' },
  { id: 'mono', label: 'Mono' },
]

const CODECS = [
  { id: 'aac', label: 'AAC' },
  { id: 'ac3', label: 'AC3 (Dolby Digital)' },
  { id: 'eac3', label: 'E-AC3 (Dolby Digital Plus)' },
  { id: 'opus', label: 'Opus' },
]

export const codecLabel = (c: string) => CODECS.find((x) => x.id === c)?.label.split(' (')[0] ?? c
export const layoutLabel = (l: string) => LAYOUTS.find((x) => x.id === l)?.label ?? l

// What "automatic" means for a codec and layout. Keep in step with defaultBitrate in
// internal/pipeline/audio.go.
export function autoKbps(codec: string, layout: string): number {
  const table: Record<string, Record<string, number>> = {
    aac: { mono: 96, stereo: 192, '5.1': 384, '7.1': 512 },
    ac3: { mono: 96, stereo: 192, '5.1': 448 },
    eac3: { mono: 96, stereo: 192, '5.1': 640 },
    opus: { mono: 64, stereo: 128, '5.1': 384, '7.1': 512 },
  }
  return table[codec]?.[layout] ?? 192
}

export const newTrack = (): AudioTrack => ({
  layout: '5.1',
  codec: 'ac3',
  bitrateK: 0,
  title: '{language} 5.1 (AC3)',
  default: false,
  useExisting: true,
  downmix: 'dialogue_boost',
  normalize: false,
})

// The dialog for one audio track of the output: `track` is null for a new one.
export function AudioTrackModal({ track, onClose, onSave }: { track: AudioTrack | null; onClose: () => void; onSave: (t: AudioTrack) => void }) {
  return (
    <Modal.Backdrop isOpen={true} onOpenChange={(open) => !open && onClose()} isDismissable={false}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-lg">
          <TrackForm initial={track ?? newTrack()} isNew={track === null} onClose={onClose} onSave={onSave} />
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  )
}

function TrackForm({ initial, isNew, onClose, onSave }: { initial: AudioTrack; isNew: boolean; onClose: () => void; onSave: (t: AudioTrack) => void }) {
  const [t, setT] = useState<AudioTrack>(initial)
  const set = (patch: Partial<AudioTrack>) => setT((c) => ({ ...c, ...patch }))
  // AC3 and E-AC3 cannot carry 7.1.
  const codecs = t.layout === '7.1' ? CODECS.filter((c) => c.id !== 'ac3' && c.id !== 'eac3') : CODECS
  const auto = autoKbps(t.codec, t.layout)
  const surroundOnly = t.layout === 'stereo'

  return (
    <>
      <Modal.CloseTrigger />
      <Modal.Header>
        <Modal.Heading>{isNew ? 'Add audio track' : 'Edit audio track'}</Modal.Heading>
        <p className="mt-1 text-sm text-muted">
          Used for every language you keep. A source track with exactly this layout is used; otherwise the nearest one with more channels is
          mixed down. If the source has nothing at or above it, this track is skipped.
        </p>
      </Modal.Header>
      <Modal.Body className="flex flex-col gap-4 px-6 py-4">
        <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2">
          <Pick
            className="w-full"
            label="Channels"
            value={t.layout}
            options={LAYOUTS}
            onChange={(v) => {
              const codec = v === '7.1' && (t.codec === 'ac3' || t.codec === 'eac3') ? 'aac' : t.codec
              set({ layout: v, codec })
            }}
          />
          <Pick className="w-full" label="Codec" value={t.codec} options={codecs} onChange={(v) => set({ codec: v })} />
          <Num
            className="w-full"
            label="Bitrate (kbps)"
            hint={t.bitrateK === 0 ? `Automatic: ${auto} kbps` : undefined}
            min={0}
            max={t.codec === 'ac3' ? 640 : 1536}
            value={t.bitrateK}
            onChange={(v) => set({ bitrateK: v })}
          />
          <TextField value={t.title} onChange={(v) => set({ title: v })}>
            <Label>Track title</Label>
            <Input variant="secondary" placeholder="{language} 5.1 (AC3)" />
            <p className="mt-1 text-xs text-muted">{'{language}'} becomes English, French, and so on. Blank picks one for you.</p>
          </TextField>
        </div>
        <div className="flex flex-col gap-2.5">
          <Toggle
            label="Use the source track as it is when it already has this layout"
            description="Untouched copy, no re-encoding. Turn off to always encode with the settings above."
            on={t.useExisting}
            onChange={(v) => set({ useExisting: v })}
          />
          <Toggle label="Make it the default track" description="The first track marked default wins." on={t.default} onChange={(v) => set({ default: v })} />
          <Toggle label="Normalize loudness" description="EBU R128 to -16 LUFS, on tracks that are built or re-encoded." on={t.normalize} onChange={(v) => set({ normalize: v })} />
        </div>
        {surroundOnly && (
          <Pick
            className="w-full max-w-xs"
            label="Mix down from surround"
            hint="Dialogue boost lifts the centre channel."
            value={t.downmix}
            options={[
              { id: 'dialogue_boost', label: 'Dialogue boost' },
              { id: 'plain', label: 'Plain' },
            ]}
            onChange={(v) => set({ downmix: v })}
          />
        )}
      </Modal.Body>
      <Modal.Footer>
        <Button slot="close" variant="secondary" onPress={onClose}>
          Cancel
        </Button>
        <Button onPress={() => onSave({ ...t, title: t.title.trim() })}>{isNew ? 'Add track' : 'Save track'}</Button>
      </Modal.Footer>
    </>
  )
}
