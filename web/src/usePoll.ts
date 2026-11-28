import { useCallback, useEffect, useRef, useState } from 'react'
import { api, errMsg } from './api'

// Fetches `path` now and then every `intervalMs` (0 = once). Pauses while the tab is hidden.
export function usePoll<T>(path: string, intervalMs = 0) {
  const [data, setData] = useState<T | null>(null)
  const [error, setError] = useState('')
  const alive = useRef(true)

  const load = useCallback(async () => {
    try {
      const d = await api<T>('GET', path)
      if (alive.current) {
        setData(d)
        setError('')
      }
    } catch (e) {
      if (alive.current) setError(errMsg(e))
    }
  }, [path])

  useEffect(() => {
    alive.current = true
    void load()
    if (!intervalMs) return () => { alive.current = false }
    const id = setInterval(() => {
      if (!document.hidden) void load()
    }, intervalMs)
    return () => {
      alive.current = false
      clearInterval(id)
    }
  }, [load, intervalMs])

  return { data, error, reload: load, setData }
}
