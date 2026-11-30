import { useState } from 'react'
import type { ArrOrigin } from '../api'

// The poster of the show or movie a download is for, taken from the app that sent it (HolyArrs,
// Sonarr or Radarr). Without one (a manual job, or a download no app knows) a plain frame keeps the rows aligned.
export function Poster({ arr, width = 36 }: { arr?: ArrOrigin | null; width?: number }) {
  const [failed, setFailed] = useState(false)
  const height = Math.round(width * 1.5)
  const src = arr && arr.mediaId > 0 && !failed ? `/api/poster/${arr.app}/${encodeURIComponent(arr.appId)}/${arr.mediaId}` : ''
  const label = arr?.title ? `Poster of ${arr.title}` : ''
  return (
    <div
      className="flex shrink-0 items-center justify-center overflow-hidden rounded-md border border-separator bg-default"
      style={{ width, height }}
      title={arr?.title}
    >
      {src ? (
        <img src={src} alt={label} loading="lazy" className="h-full w-full object-cover" onError={() => setFailed(true)} />
      ) : (
        <svg viewBox="0 0 24 24" width={width * 0.5} height={width * 0.5} fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" className="text-muted" aria-hidden>
          <rect x="3" y="4" width="18" height="16" rx="2" />
          <path d="M7 4v16M17 4v16M3 9h4M17 9h4M3 15h4M17 15h4" />
        </svg>
      )}
    </div>
  )
}
