import { Button, Spinner } from '@heroui/react'
import { useCallback, useEffect, useState } from 'react'
import { api, errMsg, formatBytes, type FsListing } from '../api'

// An in-app file and folder browser over the server's filesystem (what this app can see,
// which in Docker is its mounts). 'files' mode adds files and folders to a list; 'folder'
// mode picks one folder.
export function FilePicker({
  mode,
  startPath,
  onPick,
  isPicked,
}: {
  mode: 'files' | 'folder'
  startPath?: string
  onPick: (path: string) => void
  isPicked?: (path: string) => boolean
}) {
  const [listing, setListing] = useState<FsListing | null>(null)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)

  const open = useCallback(async (path: string) => {
    setLoading(true)
    try {
      setListing(await api<FsListing>('GET', '/fs/list?path=' + encodeURIComponent(path)))
      setError('')
    } catch (e) {
      setError(errMsg(e))
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void open(startPath ?? '')
  }, [open, startPath])

  const atTop = !listing || listing.path === ''
  const entries = listing?.entries ?? []

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <Button size="sm" variant="secondary" isDisabled={atTop || loading} onPress={() => open(listing?.parent ?? '')}>
          Up
        </Button>
        <code className="min-w-0 flex-1 rounded bg-default px-2 py-1 text-sm break-all">{atTop ? 'This computer' : listing?.path}</code>
        {!atTop && listing && (
          <Button size="sm" variant={mode === 'folder' ? 'primary' : 'secondary'} onPress={() => onPick(listing.path)}>
            {mode === 'folder' ? 'Use this folder' : 'Add this whole folder'}
          </Button>
        )}
      </div>

      {error && <p className="text-sm text-danger">{error}</p>}

      <div className="max-h-[45vh] overflow-y-auto rounded-lg border border-separator">
        {loading && !listing && (
          <div className="p-4">
            <Spinner />
          </div>
        )}
        {listing && entries.length === 0 && !error && (
          <p className="p-4 text-sm text-muted">{mode === 'folder' ? 'No folders here.' : 'No folders or video files here.'}</p>
        )}
        {entries.map((e) => {
          const picked = isPicked?.(e.path) ?? false
          return (
            <div key={e.path} className="flex items-center gap-2 border-b border-separator px-3 py-1.5 last:border-b-0">
              {e.isDir ? (
                <button type="button" className="min-w-0 flex-1 truncate text-left hover:underline" onClick={() => open(e.path)}>
                  <span aria-hidden>📁 </span>
                  {e.name}
                </button>
              ) : (
                <span className={'min-w-0 flex-1 truncate ' + (mode === 'folder' ? 'text-muted' : '')}>
                  <span aria-hidden>🎞 </span>
                  {e.name}
                </span>
              )}
              {!e.isDir && <span className="shrink-0 text-xs text-muted">{formatBytes(e.size)}</span>}
              {mode === 'files' && (
                <Button size="sm" variant="ghost" isDisabled={picked} onPress={() => onPick(e.path)}>
                  {picked ? 'Added' : e.isDir ? 'Add folder' : 'Add'}
                </Button>
              )}
            </div>
          )
        })}
      </div>
    </div>
  )
}
