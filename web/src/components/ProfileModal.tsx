import { Button, Description, Input, Label, ListBox, Modal, Select, TextField, toast } from '@heroui/react'
import { useState, type ReactNode } from 'react'
import { api, errMsg, type Profile, type ProfilesView } from '../api'
import { AudioTrackModal, autoKbps, codecLabel, layoutLabel } from './AudioTrackModal'
import { CODEC_NAMES, MODE_LABELS, MODE_SHORT, TUNE_LABELS, encoderDefaults, presetHint } from '../encoders'
import { Num, Pick, Toggle } from './Form'

const list = (s: string) => s.split(/[,\s]+/).filter(Boolean)

// The add/edit dialog. `profile` is null for a new profile (it starts from the defaults).
// The form is remounted (via `key` in the parent) each time the dialog opens, so it
// always starts from the saved values.
export function ProfileModal({
  view,
  onView,
  isOpen,
  onClose,
  profile,
  formKey,
}: {
  view: ProfilesView
  onView: (v: ProfilesView) => void
  isOpen: boolean
  onClose: () => void
  profile: Profile | null
  formKey: number
}) {
  return (
    <Modal.Backdrop isOpen={isOpen} onOpenChange={(open) => !open && onClose()} isDismissable={false}>
      <Modal.Container scroll="inside">
        <Modal.Dialog className="sm:max-w-5xl">
          <Form key={formKey} view={view} onView={onView} onClose={onClose} initial={profile ?? view.defaultProfile} isNew={profile === null} />
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  )
}

const NONE = '__none'

// A dropdown over a client's own categories, with "None" to leave this client out.
function CategoryPick({
  label,
  hint,
  value,
  categories,
  usedBy,
  error,
  onChange,
}: {
  label: string
  hint: string
  value: string
  categories: string[]
  usedBy: Map<string, string>
  error?: string
  onChange: (v: string) => void
}) {
  const known = categories.includes(value)
  const options = value && !known ? [value, ...categories] : categories
  return (
    <div className="flex flex-col gap-1">
      {options.length > 0 ? (
        <Select
          className="w-full"
          variant="secondary"
          placeholder="None"
          value={value || NONE}
          onChange={(k) => onChange(String(k) === NONE ? '' : String(k))}
        >
          <Label>{label}</Label>
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Description>{hint}</Description>
          <Select.Popover>
            <ListBox>
              <ListBox.Item id={NONE} textValue="None">
                None
                <ListBox.ItemIndicator />
              </ListBox.Item>
              {options.map((c) => (
                <ListBox.Item key={c} id={c} textValue={c}>
                  {c}
                  {usedBy.has(c) && <span className="text-warning"> (also watched by {usedBy.get(c)}: this profile stays off)</span>}
                  {value === c && !known && <span className="text-danger"> (no longer there)</span>}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </ListBox>
          </Select.Popover>
        </Select>
      ) : (
        <>
          <span className="text-sm font-medium">{label}</span>
          <p className="text-sm text-muted">{hint}</p>
        </>
      )}
      {error && options.length === 0 && <p className="text-sm text-danger">{error}</p>}
    </div>
  )
}

function Form({ view, onView, onClose, initial, isNew }: { view: ProfilesView; onView: (v: ProfilesView) => void; onClose: () => void; initial: Profile; isNew: boolean }) {
  const [p, setP] = useState<Profile>(() => structuredClone(initial))
  // The two list fields are edited as text and only split when saved.
  const [exts, setExts] = useState(initial.files.extensions.join(', '))
  const [langs, setLangs] = useState(initial.languages.keep.join(', '))
  const [newCat, setNewCat] = useState('')
  const [busy, setBusy] = useState('')
  // The audio track list: which row is being dragged / hovered, and the track dialog.
  const [drag, setDrag] = useState<number | null>(null)
  const [over, setOver] = useState<number | null>(null)
  const [editing, setEditing] = useState<{ index: number | null } | null>(null)

  const edit = (fn: (c: Profile) => void) =>
    setP((prev) => {
      const next = structuredClone(prev)
      fn(next)
      return next
    })

  // The chosen encoder decides which video settings exist. An unknown id (from a newer
  // server) falls back to the first one so the form still renders.
  const enc = view.encoders.find((e) => e.id === p.video.encoder) ?? view.encoders[0]
  const unavailable = !view.availableEncoders.includes(enc.id)
  const codec = CODEC_NAMES[enc.codec]

  const moveTrack = (from: number, to: number) => {
    if (from === to || to < 0 || to >= p.audio.tracks.length) return
    edit((c) => {
      const [t] = c.audio.tracks.splice(from, 1)
      c.audio.tracks.splice(to, 0, t)
    })
  }

  const current = (): Profile => ({ ...p, files: { extensions: list(exts) }, languages: { ...p.languages, keep: list(langs) } })

  // A category another profile that is on already watches can be chosen, but this profile then stays off.
  const others = view.profiles.filter((o) => o.id !== initial.id && !o.disabled && o.mode === 'auto')
  const usedBy = new Map(others.filter((o) => o.category).map((o) => [o.category, o.name]))
  const sabUsedBy = new Map(others.filter((o) => o.sabCategory).map((o) => [o.sabCategory, o.name]))

  async function save() {
    setBusy('save')
    try {
      const body = current()
      const v = isNew ? await api<ProfilesView>('POST', '/profiles', body) : await api<ProfilesView>('PUT', `/profiles/${initial.id}`, body)
      onView(v)
      const saved = v.profiles.find((o) => (isNew ? o.name === body.name.trim() : o.id === initial.id))
      const why = saved ? v.problems[saved.id]?.[0] : undefined
      if (saved && saved.disabled && !body.disabled && why) toast.warning(`Profile “${body.name.trim()}” saved, but it is off: ${why}`)
      else toast.success(`Profile “${body.name.trim()}” saved.`)
      onClose()
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy('')
    }
  }

  async function createCategory() {
    const name = newCat.trim()
    setBusy('cat')
    try {
      const v = await api<ProfilesView>('POST', '/categories', { name })
      onView(v)
      edit((c) => (c.category = name))
      setNewCat('')
      toast.success(`Created “${name}” in qBittorrent and selected it.`)
    } catch (e) {
      toast.danger(errMsg(e))
    } finally {
      setBusy('')
    }
  }

  function resetToDefaults() {
    const d = structuredClone(view.defaultProfile)
    setP((c) => ({ ...d, id: c.id, name: c.name, category: c.category, sabCategory: c.sabCategory, mode: c.mode, disabled: c.disabled, paths: c.paths }))
    setExts(d.files.extensions.join(', '))
    setLangs(d.languages.keep.join(', '))
  }

  return (
    <>
      <Modal.CloseTrigger />
      <Modal.Header className="pb-0">
        <Modal.Heading>{isNew ? 'New profile' : `Edit profile: ${initial.name}`}</Modal.Heading>
        <p className="mt-1 text-sm text-muted">
          An automatic profile transcodes the downloads in its categories as they finish. A manual one is only used for jobs you start yourself: try it
          out that way, then switch it to automatic and pick a category.
        </p>
      </Modal.Header>
      <Modal.Body className="flex flex-col gap-4 px-6 py-4">
        <Box title="Profile">
        <div className="grid gap-x-4 gap-y-3 md:grid-cols-2 lg:grid-cols-3">
          <TextField value={p.name} onChange={(v) => edit((c) => (c.name = v))}>
            <Label>Name</Label>
            <Input variant="secondary" placeholder="Movies" />
          </TextField>
          <div className="flex flex-col justify-end">
            <Toggle
              label="Automatic processing"
              description={p.mode === 'auto' ? 'Needs a torrent or usenet category, or both.' : 'Off: only jobs you start by hand use this profile.'}
              on={p.mode === 'auto'}
              onChange={(v) => edit((c) => (c.mode = v ? 'auto' : 'manual'))}
            />
          </div>
          {p.mode === 'auto' && (
          <div className="flex flex-col gap-2">
            <CategoryPick
              label="Torrent category (qBittorrent)"
              hint="Same category as on the app's download client."
              value={p.category}
              categories={view.categories}
              usedBy={usedBy}
              error={view.categoriesError}
              onChange={(v) => edit((c) => (c.category = v))}
            />
            {view.connected && (
              <div className="flex items-end gap-2">
                <TextField className="flex-1" value={newCat} onChange={setNewCat} aria-label="New qBittorrent category">
                  <Input variant="secondary" placeholder="or create: movies" />
                </TextField>
                <Button size="sm" variant="secondary" isPending={busy === 'cat'} isDisabled={!newCat.trim()} onPress={createCategory}>
                  Create
                </Button>
              </div>
            )}
          </div>
          )}
          {p.mode === 'auto' && (
          <CategoryPick
            label="Usenet category (SABnzbd)"
            hint="Create it in SABnzbd first. An automatic profile needs a torrent or usenet category, or both."
            value={p.sabCategory}
            categories={view.sabCategories}
            usedBy={sabUsedBy}
            error={view.sabCategoriesError}
            onChange={(v) => edit((c) => (c.sabCategory = v))}
          />
          )}
        </div>
        </Box>

        <div className="grid gap-4 lg:grid-cols-2">
          <Box title="Video" wide>
            <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2 lg:grid-cols-4">
              <div className="lg:col-span-2">
                <Pick
                  className="w-full"
                  label="Video encoder"
                  hint={
                    unavailable
                      ? 'This ffmpeg does not have that encoder: jobs with this profile will fail.'
                      : enc.hardware
                        ? 'Runs on the NVIDIA graphics card.'
                        : 'Runs on the CPU, Intel and AMD alike. Slower than the GPU.'
                  }
                  value={p.video.encoder}
                  options={view.encoders.map((e) => ({ id: e.id, label: e.label + (view.availableEncoders.includes(e.id) ? '' : ' (not in this ffmpeg)') }))}
                  onChange={(id) => {
                    const e = view.encoders.find((x) => x.id === id)
                    if (e) edit((c) => Object.assign(c.video, encoderDefaults(e)))
                  }}
                />
              </div>
              <Pick
                className="w-full"
                label="Container"
                hint={p.video.container === 'mp4' ? 'Text subtitles only; no fonts.' : 'Keeps every kind of track.'}
                value={p.video.container}
                options={[
                  { id: 'mkv', label: 'MKV (Matroska)' },
                  { id: 'mp4', label: 'MP4' },
                ]}
                onChange={(v) => edit((c) => (c.video.container = v))}
              />
              <Pick
                className="w-full"
                label="Rate control"
                value={p.video.rateControl}
                options={enc.modes.map((m) => ({ id: m, label: MODE_LABELS[m] ?? m }))}
                onChange={(v) =>
                  edit((c) => {
                    c.video.rateControl = v
                    if (v === 'bitrate' && c.video.bitrateK < 200) c.video.bitrateK = 4000
                  })
                }
              />
            </div>
            <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2 lg:grid-cols-4">
              {p.video.rateControl === 'bitrate' ? (
                <Num className="w-full" label="Video bitrate (kbps)" hint="Average; the encoder aims for it." min={200} max={200000} value={p.video.bitrateK} onChange={(v) => edit((c) => (c.video.bitrateK = v))} />
              ) : (
                <Num
                  className="w-full"
                  label={`Quality (${MODE_SHORT[p.video.rateControl] ?? 'Q'})`}
                  hint="Lower = better, bigger."
                  min={10}
                  max={enc.maxQuality}
                  value={p.video.quality}
                  onChange={(v) => edit((c) => (c.video.quality = v))}
                />
              )}
              <Pick
                className="w-full"
                label="Encoder preset"
                hint={presetHint(enc)}
                value={p.video.preset}
                options={enc.presets.map((x) => ({ id: x, label: x }))}
                onChange={(v) => edit((c) => (c.video.preset = v))}
              />
              {enc.tunes.length > 0 && (
                <Pick
                  className="w-full"
                  label="Tuning"
                  hint="For the kind of picture."
                  value={p.video.tune || NONE}
                  options={[{ id: NONE, label: 'None' }, ...enc.tunes.map((t) => ({ id: t, label: TUNE_LABELS[t] ?? t }))]}
                  onChange={(v) => edit((c) => (c.video.tune = v === NONE ? '' : v))}
                />
              )}
              {enc.hardware && (
                <Toggle label="Adaptive quantization" description="Spends bits where the eye notices. Slightly slower." on={p.video.aq} onChange={(v) => edit((c) => (c.video.aq = v))} />
              )}
            </div>
            <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2 lg:grid-cols-4">
              <Pick
                className="w-full"
                label="Limit height to"
                hint="Never enlarges."
                value={String(p.video.maxHeight)}
                options={[
                  { id: '0', label: 'No limit' },
                  { id: '2160', label: '2160p (4K)' },
                  { id: '1440', label: '1440p' },
                  { id: '1080', label: '1080p' },
                  { id: '720', label: '720p' },
                  { id: '576', label: '576p' },
                  { id: '480', label: '480p' },
                ]}
                onChange={(v) => edit((c) => (c.video.maxHeight = Number(v)))}
              />
              <Pick
                className="w-full"
                label={`Files that are already ${codec}`}
                value={p.video.hevcSource}
                options={[
                  { id: 'copy', label: 'Copy video, apply other changes' },
                  { id: 'skip', label: 'Skip them entirely' },
                ]}
                onChange={(v) => edit((c) => (c.video.hevcSource = v))}
              />
              <Num
                className="w-full"
                label={`Re-encode ${codec} above (Mbps)`}
                hint="0 = never."
                min={0}
                max={500}
                value={p.video.hevcReencodeAboveMbps}
                onChange={(v) => edit((c) => (c.video.hevcReencodeAboveMbps = v))}
              />
            </div>
            <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2 lg:grid-cols-4">
              <Pick
                className="w-full"
                label="HDR video"
                hint={
                  !enc.tenBit
                    ? `${codec} is 8-bit, so HDR is always converted to SDR.`
                    : p.video.hdrMode === 'tonemap'
                      ? 'Converted to SDR; always re-encoded.'
                      : 'HDR10 / HLG stays HDR (10-bit).'
                }
                value={enc.tenBit ? p.video.hdrMode : 'tonemap'}
                options={enc.tenBit ? [{ id: 'keep', label: 'Keep HDR' }, { id: 'tonemap', label: 'Tone-map to SDR' }] : [{ id: 'tonemap', label: 'Tone-map to SDR' }]}
                onChange={(v) => edit((c) => (c.video.hdrMode = v))}
              />
              {(p.video.hdrMode === 'tonemap' || !enc.tenBit) && (
                <Pick
                  className="w-full"
                  label="Tone-mapping curve"
                  hint="Hable suits most films."
                  value={p.video.tonemapper}
                  options={[
                    { id: 'hable', label: 'Hable (filmic)' },
                    { id: 'mobius', label: 'Mobius (keeps colours)' },
                    { id: 'reinhard', label: 'Reinhard (soft)' },
                  ]}
                  onChange={(v) => edit((c) => (c.video.tonemapper = v))}
                />
              )}
              <div className="flex flex-col gap-2.5">
                <Toggle label="Crop black bars" description="Samples the picture first. Encoded files only." on={p.video.cropBars} onChange={(v) => edit((c) => (c.video.cropBars = v))} />
                <Toggle label="Deinterlace" description="Only sources flagged as interlaced." on={p.video.deinterlace} onChange={(v) => edit((c) => (c.video.deinterlace = v))} />
                {enc.tenBit && (
                  <Toggle label="10-bit for SDR too" description="Less banding. HDR is always 10-bit." on={p.video.tenBitSdr} onChange={(v) => edit((c) => (c.video.tenBitSdr = v))} />
                )}
              </div>
            </div>
            <p className="text-xs text-muted">Dolby Vision files are skipped and imported as they are.</p>
          </Box>

          <Box title="Audio" wide>
            <p className="text-xs text-muted">
              For each language you keep, the file gets these tracks in this order. A source track with the same channels is used; otherwise the next
              one up is mixed down. A layout the source cannot supply is skipped; nothing is ever upmixed.
            </p>
            <div className="flex flex-col gap-1.5">
              {p.audio.tracks.length === 0 && (
                <p className="rounded-lg border border-dashed border-separator p-3 text-center text-sm text-muted">No tracks listed yet.</p>
              )}
              {p.audio.tracks.map((t, i) => (
                <div
                  key={i}
                  draggable
                  onDragStart={(e) => {
                    setDrag(i)
                    e.dataTransfer.effectAllowed = 'move'
                  }}
                  onDragOver={(e) => {
                    e.preventDefault()
                    setOver(i)
                  }}
                  onDrop={(e) => {
                    e.preventDefault()
                    if (drag !== null) moveTrack(drag, i)
                    setDrag(null)
                    setOver(null)
                  }}
                  onDragEnd={() => {
                    setDrag(null)
                    setOver(null)
                  }}
                  className={`flex items-center gap-2 rounded-lg border bg-surface px-2 py-1.5 ${
                    over === i && drag !== null && drag !== i ? 'border-accent' : 'border-separator'
                  } ${drag === i ? 'opacity-50' : ''}`}
                >
                  <span className="cursor-grab select-none px-1 text-muted" title="Drag to reorder" aria-hidden>
                    ⋮⋮
                  </span>
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-sm font-medium">
                      {layoutLabel(t.layout)} · {codecLabel(t.codec)} {t.bitrateK || autoKbps(t.codec, t.layout)}k{t.bitrateK === 0 && ' (auto)'}
                    </p>
                    <p className="truncate text-xs text-muted">
                      {[t.title || 'automatic title', t.useExisting ? 'source copied if it matches' : 'always encoded', t.default && 'default', t.normalize && 'normalized']
                        .filter(Boolean)
                        .join(' · ')}
                    </p>
                  </div>
                  <Button size="sm" variant="ghost" isIconOnly aria-label="Move up" isDisabled={i === 0} onPress={() => moveTrack(i, i - 1)}>
                    ↑
                  </Button>
                  <Button size="sm" variant="ghost" isIconOnly aria-label="Move down" isDisabled={i === p.audio.tracks.length - 1} onPress={() => moveTrack(i, i + 1)}>
                    ↓
                  </Button>
                  <Button size="sm" variant="secondary" onPress={() => setEditing({ index: i })}>
                    Edit
                  </Button>
                  <Button size="sm" variant="ghost" onPress={() => edit((c) => c.audio.tracks.splice(i, 1))}>
                    Remove
                  </Button>
                </div>
              ))}
            </div>
            <div>
              <Button size="sm" variant="secondary" isDisabled={p.audio.tracks.length >= 8} onPress={() => setEditing({ index: null })}>
                Add audio track
              </Button>
            </div>
            <Toggle
              label="Also keep other original tracks"
              description="Source tracks in your languages that no entry above used, added after the listed ones."
              on={p.audio.keepOthers}
              onChange={(v) => edit((c) => (c.audio.keepOthers = v))}
            />
          </Box>

          <Box title="Files and tracks">
            <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2">
              <TextField value={exts} onChange={setExts}>
                <Label>File types to process</Label>
                <Input variant="secondary" placeholder="mkv, mp4, avi" />
                <Description>Other files are left alone.</Description>
              </TextField>
              <TextField value={langs} onChange={setLangs}>
                <Label>Languages to keep</Label>
                <Input variant="secondary" placeholder="eng, und" />
                <Description>Three-letter codes; “und” = untagged.</Description>
              </TextField>
              <Pick
                className="w-full"
                label="Subtitles"
                value={p.subtitles.mode}
                options={[
                  { id: 'keep', label: 'Keep matching tracks' },
                  { id: 'text_only', label: 'Text only (drop PGS / VobSub)' },
                  { id: 'none', label: 'Remove all' },
                ]}
                onChange={(v) => edit((c) => (c.subtitles.mode = v))}
              />
              <Pick
                className="w-full"
                label="Subtitle files next to the video"
                hint="Files such as Movie.en.srt, or in a Subs folder. Only the languages above are used; the language and forced / SDH flags are read from the file name."
                value={p.subtitles.external}
                options={[
                  { id: 'keep', label: 'Keep: copy them beside the result' },
                  { id: 'embed', label: 'Embed text ones in the result (others are kept as files)' },
                  { id: 'ignore', label: 'Ignore them' },
                ]}
                onChange={(v) => edit((c) => (c.subtitles.external = v))}
              />
            </div>
            <div className="grid gap-x-4 gap-y-2.5 sm:grid-cols-2">
              <Toggle
                label="If no track matches, keep all"
                description="A foreign film is not left silent."
                on={p.languages.keepAllIfNoMatch}
                onChange={(v) => edit((c) => (c.languages.keepAllIfNoMatch = v))}
              />
              <Toggle label="Drop commentary tracks" description="Only when another audio track remains." on={p.audio.dropCommentary} onChange={(v) => edit((c) => (c.audio.dropCommentary = v))} />
            </div>
          </Box>

          <Box title="Output and safety">
            <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2">
              <TextField value={p.paths.outputDir} onChange={(v) => edit((c) => (c.paths.outputDir = v))}>
                <Label>Output folder</Label>
                <Input variant="secondary" placeholder="/transcoded/movies" />
                <Description>As this container sees it. Keep it on your library's drive so Sonarr and Radarr can hardlink.</Description>
              </TextField>
              <TextField value={p.paths.reportedOutputDir} onChange={(v) => edit((c) => (c.paths.reportedOutputDir = v))}>
                <Label>Output folder as Sonarr or Radarr sees it</Label>
                <Input variant="secondary" placeholder="same as the output folder" />
                <Description>Blank when both mount it at the same path.</Description>
              </TextField>
              <Pick
                className="w-full"
                label="Check the output by decoding it"
                value={p.verify.fullDecode}
                options={[
                  { id: 'full', label: 'Full decode' },
                  { id: 'sample', label: 'Sample three short windows' },
                  { id: 'off', label: 'Off' },
                ]}
                onChange={(v) => edit((c) => (c.verify.fullDecode = v))}
              />
              <Pick
                className="w-full"
                label="If the result is not smaller than the original"
                hint="Re-encoding does not always save space. Keep the result when you want one codec for everything."
                value={p.verify.ifLarger}
                options={[
                  { id: 'fail', label: 'Treat it as a failed job' },
                  { id: 'keep', label: 'Keep the result (up to a limit)' },
                  { id: 'original', label: 'Use the original file instead' },
                ]}
                onChange={(v) => edit((c) => (c.verify.ifLarger = v))}
              />
              <Pick
                className="w-full"
                label="If a transcode fails"
                hint="For automatic processing: what Sonarr and Radarr get when a download cannot be transcoded."
                value={p.onFailure}
                options={[
                  { id: 'fail_open', label: 'Import the original file anyway (recommended)' },
                  { id: 'fail_closed', label: 'Hold the download and show an error' },
                ]}
                onChange={(v) => edit((c) => (c.onFailure = v as Profile['onFailure']))}
              />
              {p.verify.ifLarger === 'keep' && (
                <Num
                  label="Keep it only if it is at most this much larger (%)"
                  hint="0 keeps it however large. A result larger than the limit is dropped and the original is used."
                  min={0}
                  max={1000}
                  value={p.verify.largerLimit}
                  onChange={(v) => edit((c) => (c.verify.largerLimit = v))}
                />
              )}
              <div className="flex flex-col gap-2.5">
                <Toggle label="Repair timestamps" description="Regenerates broken ones (old AVI / TS)." on={p.tidy.fixTimestamps} onChange={(v) => edit((c) => (c.tidy.fixTimestamps = v))} />
                <Toggle label="Remove chapters" on={p.tidy.dropChapters} onChange={(v) => edit((c) => (c.tidy.dropChapters = v))} />
              </div>
            </div>
          </Box>
        </div>
      </Modal.Body>
      {editing && (
        <AudioTrackModal
          track={editing.index === null ? null : p.audio.tracks[editing.index]}
          onClose={() => setEditing(null)}
          onSave={(t) => {
            edit((c) => {
              if (editing.index === null) c.audio.tracks.push(t)
              else c.audio.tracks[editing.index] = t
            })
            setEditing(null)
          }}
        />
      )}
      <Modal.Footer>
        <Button variant="ghost" className="mr-auto" isDisabled={busy !== ''} onPress={resetToDefaults}>
          Reset settings to defaults
        </Button>
        <Button slot="close" variant="secondary" isDisabled={busy === 'save'}>
          Cancel
        </Button>
        <Button isPending={busy === 'save'} onPress={save}>
          {isNew ? 'Add profile' : 'Save changes'}
        </Button>
      </Modal.Footer>
    </>
  )
}

// One bordered container for a group of related settings.
function Box({ title, wide, children }: { title: string; wide?: boolean; children: ReactNode }) {
  return (
    <section className={`flex flex-col gap-3 rounded-xl border border-separator bg-default/20 p-4 ${wide ? 'lg:col-span-2' : ''}`}>
      <h3 className="text-sm font-semibold">{title}</h3>
      {children}
    </section>
  )
}
