import type { Profile } from './api'

// Copying, exporting and importing profiles. A profile's categories belong to this setup and each
// can be used by one profile only, so a copy or an import has none, and is a manual profile until you flip it to automatic and pick them.

const FORMAT = 'balun-profile'

// "Movies" -> "Movies (2)", "Movies (2)" -> "Movies (3)": the first name nobody has.
export function copyName(name: string, taken: string[]): string {
  const base = name.replace(/\s*\(\d+\)$/, '')
  const used = new Set(taken.map((n) => n.trim().toLowerCase()))
  for (let n = 2; ; n++) {
    const candidate = `${base} (${n})`
    if (!used.has(candidate.toLowerCase())) return candidate
  }
}

// A copy of a profile that is not saved yet (the server gives it its id): a new name, no id, no categories.
export function copyOf(p: Profile, taken: string[]): Profile {
  return { ...structuredClone(p), id: '', name: copyName(p.name, taken), category: '', sabCategory: '', mode: 'manual', disabled: false }
}

// Saves a profile as a .json file for sharing.
export function exportProfile(p: Profile) {
  const { id: _id, category: _c, sabCategory: _s, ...settings } = p
  void _id, _c, _s
  const text = JSON.stringify({ format: FORMAT, version: 1, profile: settings }, null, 2)
  const url = URL.createObjectURL(new Blob([text], { type: 'application/json' }))
  const a = document.createElement('a')
  a.href = url
  a.download = `${p.name.replace(/[^\w.-]+/g, '_') || 'profile'}.balun-profile.json`
  a.click()
  URL.revokeObjectURL(url)
}

const isObj = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)

// Takes the settings from `from` that `base` has (objects are merged, anything else replaces), so
// a file from an older or newer version still gives a complete profile.
function merge<T>(base: T, from: unknown): T {
  if (!isObj(base) || !isObj(from)) return (from === undefined || typeof from !== typeof base ? base : from) as T
  const out: Record<string, unknown> = { ...base }
  for (const k of Object.keys(base)) if (k in from) out[k] = merge(base[k as keyof typeof base], from[k])
  return out as T
}

// Reads an exported file into a profile to save, or throws a message to show.
export async function readProfileFile(file: File, defaults: Profile, taken: string[]): Promise<Profile> {
  let doc: unknown
  try {
    doc = JSON.parse(await file.text())
  } catch {
    throw new Error('That file is not valid JSON.')
  }
  if (!isObj(doc) || doc.format !== FORMAT || !isObj(doc.profile)) throw new Error('That is not an exported Balun profile.')
  if (typeof doc.version === 'number' && doc.version > 1) throw new Error('That profile was exported by a newer version of Balun.')
  const p = merge(defaults, doc.profile)
  p.id = ''
  p.category = ''
  p.sabCategory = ''
  p.mode = 'manual'
  p.disabled = false
  if (!p.name.trim() || taken.some((n) => n.trim().toLowerCase() === p.name.trim().toLowerCase())) p.name = copyName(p.name.trim() || 'Imported profile', taken)
  return p
}
