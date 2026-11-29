import { Accordion, Button, Description, Input, Label, ListBox, Modal, Select, TextField, toast } from '@heroui/react'
import { useState, type ReactNode } from 'react'
import { api, errMsg, type Profile, type ProfilesView } from '../api'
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
            <ListBox disabledKeys={[...usedBy.keys()]}>
              <ListBox.Item id={NONE} textValue="None">
                None
                <ListBox.ItemIndicator />
              </ListBox.Item>
              {options.map((c) => (
                <ListBox.Item key={c} id={c} textValue={c}>
                  {c}
                  {usedBy.has(c) && <span className="text-muted"> (used by {usedBy.get(c)})</span>}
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

  const edit = (fn: (c: Profile) => void) =>
    setP((prev) => {
      const next = structuredClone(prev)
      fn(next)
      return next
    })

  const current = (): Profile => ({ ...p, files: { extensions: list(exts) }, languages: { ...p.languages, keep: list(langs) } })

  // Categories already taken by another profile cannot be chosen again.
  const others = view.profiles.filter((o) => o.id !== initial.id)
  const usedBy = new Map(others.filter((o) => o.category).map((o) => [o.category, o.name]))
  const sabUsedBy = new Map(others.filter((o) => o.sabCategory).map((o) => [o.sabCategory, o.name]))

  async function save() {
    setBusy('save')
    try {
      const body = current()
      const v = isNew ? await api<ProfilesView>('POST', '/profiles', body) : await api<ProfilesView>('PUT', `/profiles/${initial.id}`, body)
      onView(v)
      toast.success(`Profile “${body.name.trim()}” saved.`)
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
    setP((c) => ({ ...d, id: c.id, name: c.name, category: c.category, paths: c.paths }))
    setExts(d.files.extensions.join(', '))
    setLangs(d.languages.keep.join(', '))
  }

  return (
    <>
      <Modal.CloseTrigger />
      <Modal.Header className="pb-0">
        <Modal.Heading>{isNew ? 'New profile' : `Edit profile: ${initial.name}`}</Modal.Heading>
        <p className="mt-1 text-sm text-muted">A job gets the settings of the profile whose category it was downloaded with. Other downloads are left alone.</p>
      </Modal.Header>
      <Modal.Body className="flex flex-col gap-4 px-6 py-4">
        <div className="grid gap-x-4 gap-y-3 md:grid-cols-2 lg:grid-cols-3">
          <TextField value={p.name} onChange={(v) => edit((c) => (c.name = v))}>
            <Label>Name</Label>
            <Input variant="secondary" placeholder="Movies" />
          </TextField>
          <div className="flex flex-col gap-2">
            <CategoryPick
              label="Torrent category (qBittorrent)"
              hint="Same category as on HolyArrs's downloader."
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
          <CategoryPick
            label="Usenet category (SABnzbd)"
            hint="Create it in SABnzbd first. A profile needs a torrent or usenet category, or both."
            value={p.sabCategory}
            categories={view.sabCategories}
            usedBy={sabUsedBy}
            error={view.sabCategoriesError}
            onChange={(v) => edit((c) => (c.sabCategory = v))}
          />
        </div>

        <Accordion allowsMultipleExpanded defaultExpandedKeys={['video', 'audio']} className="w-full">
          <Panel id="video" title="Video" summary={`HEVC via NVENC · QP ${p.video.qp} · ${p.video.preset}`}>
            <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2 lg:grid-cols-4">
              <Num className="w-full" label="Quality (QP)" hint="Lower = better, bigger." min={10} max={40} value={p.video.qp} onChange={(v) => edit((c) => (c.video.qp = v))} />
              <Pick
                className="w-full"
                label="Encoder preset"
                hint="p1 fastest, p7 best."
                value={p.video.preset}
                options={['p1', 'p2', 'p3', 'p4', 'p5', 'p6', 'p7'].map((x) => ({ id: x, label: x }))}
                onChange={(v) => edit((c) => (c.video.preset = v))}
              />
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
              <Num
                className="w-full"
                label="Re-encode HEVC above (Mbps)"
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
                hint={p.video.hdrMode === 'tonemap' ? 'Converted to SDR; always re-encoded.' : 'HDR10 / HLG stays HDR (10-bit).'}
                value={p.video.hdrMode}
                options={[
                  { id: 'keep', label: 'Keep HDR' },
                  { id: 'tonemap', label: 'Tone-map to SDR' },
                ]}
                onChange={(v) => edit((c) => (c.video.hdrMode = v))}
              />
              {p.video.hdrMode === 'tonemap' && (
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
              <Pick
                className="w-full"
                label="Files that are already HEVC"
                value={p.video.hevcSource}
                options={[
                  { id: 'copy', label: 'Copy video, apply other changes' },
                  { id: 'skip', label: 'Skip them entirely' },
                ]}
                onChange={(v) => edit((c) => (c.video.hevcSource = v))}
              />
              <div className="flex flex-col gap-2.5">
                <Toggle label="Crop black bars" description="Samples the picture first. Encoded files only." on={p.video.cropBars} onChange={(v) => edit((c) => (c.video.cropBars = v))} />
                <Toggle label="Deinterlace" description="Only sources flagged as interlaced." on={p.video.deinterlace} onChange={(v) => edit((c) => (c.video.deinterlace = v))} />
                <Toggle label="10-bit for SDR too" description="Less banding. HDR is always 10-bit." on={p.video.tenBitSdr} onChange={(v) => edit((c) => (c.video.tenBitSdr = v))} />
              </div>
            </div>
            <p className="text-xs text-muted">Dolby Vision files are skipped and imported as they are.</p>
          </Panel>

          <Panel id="audio" title="Audio" summary={p.stereo.enabled ? `keep originals + stereo AAC ${p.stereo.bitrateK} kbps` : 'keep originals'}>
            <div className="rounded-lg bg-default/50 p-3 text-sm">
              <p className="mb-2 font-medium">What the output file gets</p>
              <div className="grid gap-x-6 gap-y-1 text-xs sm:grid-cols-2">
                <p>
                  <span className="font-medium">Source has surround (5.1 or more):</span>{' '}
                  {p.stereo.enabled
                    ? 'two tracks. The original surround track is kept untouched, plus a new stereo AAC track made from it.'
                    : 'the original tracks, untouched.'}
                </p>
                <p>
                  <span className="font-medium">Source is stereo or mono only:</span> the original tracks, untouched. A surround track is never
                  made up from stereo.
                </p>
              </div>
            </div>
            <Toggle
              label="Add a stereo AAC track next to the surround one"
              description="So clients on stereo systems never make your media server transcode. Built from the best English (or untagged) surround track."
              on={p.stereo.enabled}
              onChange={(v) => edit((c) => (c.stereo.enabled = v))}
            />
            {p.stereo.enabled && (
              <>
                <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2 lg:grid-cols-3">
                  <TextField value={p.stereo.title} onChange={(v) => edit((c) => (c.stereo.title = v))}>
                    <Label>Track title</Label>
                    <Input variant="secondary" />
                  </TextField>
                  <Num className="w-full" label="Bitrate (kbps)" min={64} max={640} value={p.stereo.bitrateK} onChange={(v) => edit((c) => (c.stereo.bitrateK = v))} />
                  <Pick
                    className="w-full"
                    label="Downmix"
                    value={p.stereo.downmix}
                    options={[
                      { id: 'dialogue_boost', label: 'Dialogue boost' },
                      { id: 'plain', label: 'Plain' },
                    ]}
                    onChange={(v) => edit((c) => (c.stereo.downmix = v))}
                  />
                </div>
                <div className="grid gap-x-4 gap-y-2.5 sm:grid-cols-2">
                  <Toggle label="Make it the default track" on={p.stereo.makeDefault} onChange={(v) => edit((c) => (c.stereo.makeDefault = v))} />
                  <Toggle label="Put it first in the list" description="Some clients ignore the flag." on={p.stereo.placeFirst} onChange={(v) => edit((c) => (c.stereo.placeFirst = v))} />
                  <Toggle label="Skip if English stereo exists" on={p.stereo.skipIfEnglishExists} onChange={(v) => edit((c) => (c.stereo.skipIfEnglishExists = v))} />
                  <Toggle label="Normalize loudness" description="EBU R128 to -16 LUFS: no more volume jumps." on={p.stereo.normalize} onChange={(v) => edit((c) => (c.stereo.normalize = v))} />
                </div>
              </>
            )}
          </Panel>

          <Panel id="tracks" title="Files and tracks" summary={`${list(exts).join(', ') || 'no types'} · keep ${list(langs).join(', ') || 'no languages'}`}>
            <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2 lg:grid-cols-3">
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
          </Panel>

          <Panel id="output" title="Output and safety" summary={p.paths.outputDir || 'no folder'}>
            <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2">
              <TextField value={p.paths.outputDir} onChange={(v) => edit((c) => (c.paths.outputDir = v))}>
                <Label>Output folder</Label>
                <Input variant="secondary" placeholder="/transcoded/movies" />
                <Description>As this container sees it. Keep it on your library's drive so HolyArrs can hardlink.</Description>
              </TextField>
              <TextField value={p.paths.reportedOutputDir} onChange={(v) => edit((c) => (c.paths.reportedOutputDir = v))}>
                <Label>Output folder as HolyArrs sees it</Label>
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
              <div className="flex flex-col gap-2.5">
                <Toggle label="Repair timestamps" description="Regenerates broken ones (old AVI / TS)." on={p.tidy.fixTimestamps} onChange={(v) => edit((c) => (c.tidy.fixTimestamps = v))} />
                <Toggle label="Remove chapters" on={p.tidy.dropChapters} onChange={(v) => edit((c) => (c.tidy.dropChapters = v))} />
              </div>
            </div>
          </Panel>
        </Accordion>
      </Modal.Body>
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

// One collapsible section: the title with a short summary of its current value.
function Panel({ id, title, summary, children }: { id: string; title: string; summary?: string; children: ReactNode }) {
  return (
    <Accordion.Item id={id}>
      <Accordion.Heading>
        <Accordion.Trigger>
          <span className="font-semibold">{title}</span>
          {summary && <span className="ml-3 truncate text-sm font-normal text-muted">{summary}</span>}
          <Accordion.Indicator />
        </Accordion.Trigger>
      </Accordion.Heading>
      <Accordion.Panel>
        <Accordion.Body className="flex flex-col gap-3">{children}</Accordion.Body>
      </Accordion.Panel>
    </Accordion.Item>
  )
}
