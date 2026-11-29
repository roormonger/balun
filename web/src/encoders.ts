import type { Profile } from './api'

// The video encoders a profile can use. The list itself (with each encoder's rate-control
// modes, presets and tunings) comes from the server; this holds the wording around it.

export interface EncoderInfo {
  id: string
  label: string
  codec: 'hevc' | 'h264' | 'av1'
  hardware: boolean
  modes: string[]
  defaultMode: string
  defaultQuality: number
  maxQuality: number
  presets: string[]
  defaultPreset: string
  tunes: string[]
  tenBit: boolean
}

export const CODEC_NAMES: Record<string, string> = { hevc: 'HEVC', h264: 'H.264', av1: 'AV1' }

export const MODE_LABELS: Record<string, string> = {
  qp: 'Constant quality (QP)',
  cq: 'Constant quality (CQ)',
  crf: 'Constant quality (CRF)',
  bitrate: 'Target bitrate',
}

export const MODE_SHORT: Record<string, string> = { qp: 'QP', cq: 'CQ', crf: 'CRF' }

export function presetHint(e: EncoderInfo): string {
  if (e.id === 'libsvtav1') return '0 is slowest and smallest, 13 fastest.'
  if (e.hardware) return 'p1 fastest, p7 best quality.'
  return 'Slower presets make smaller files.'
}

export const TUNE_LABELS: Record<string, string> = {
  grain: 'Grain (keeps film grain)',
  animation: 'Animation',
  fastdecode: 'Fast decode (weak devices)',
  film: 'Film',
}

// The encoder-specific settings a profile starts with after switching to encoder e.
export function encoderDefaults(e: EncoderInfo): Pick<Profile['video'], 'encoder' | 'rateControl' | 'quality' | 'bitrateK' | 'preset' | 'tune' | 'aq'> {
  return { encoder: e.id, rateControl: e.defaultMode, quality: e.defaultQuality, bitrateK: 0, preset: e.defaultPreset, tune: '', aq: false }
}

// One line about the video settings, for the profile list.
export function videoSummary(v: Profile['video']): string {
  const enc = v.encoder.replace('_nvenc', '').replace('lib', '')
  const rate = v.rateControl === 'bitrate' ? `${v.bitrateK} kbps` : `${MODE_SHORT[v.rateControl] ?? 'Q'} ${v.quality}`
  return `${enc} ${rate}, preset ${v.preset}${v.container === 'mp4' ? ', mp4' : ''}`
}
