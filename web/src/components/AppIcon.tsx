import holyarrs from '../assets/holyarrs.svg'
import qbittorrent from '../assets/qbittorrent.svg'
import radarr from '../assets/radarr.svg'
import sabnzbd from '../assets/sabnzbd.svg'
import sonarr from '../assets/sonarr.svg'

// The logos of the apps Balun talks to: download clients ('qbit', 'sab') and connected apps.
const ICONS = { qbit: qbittorrent, sab: sabnzbd, sonarr, radarr, holyarrs }

export type IconKind = keyof typeof ICONS

export function AppIcon({ kind, size = 28 }: { kind: IconKind; size?: number }) {
  return <img src={ICONS[kind]} alt="" aria-hidden width={size} height={size} className="shrink-0 object-contain" style={{ width: size, height: size }} />
}
