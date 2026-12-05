import { useEffect, useState } from 'react'
import { messageOf } from './poligon'

export type LoadState<T> = { data?: T; loading: boolean; error?: string }

export function useLoad<T>(load: (signal: AbortSignal) => Promise<T>, revision: number): LoadState<T> {
  const [state, setState] = useState<{ data?: T; error?: string; revision: number }>({ revision: -1 })

  useEffect(() => {
    const controller = new AbortController()
    void load(controller.signal).then(data => {
      if (!controller.signal.aborted) setState({ data, revision })
    }).catch(error => {
      if (!controller.signal.aborted) setState(previous => ({
        data: previous.data, error: messageOf(error), revision,
      }))
    })
    return () => controller.abort()
  }, [load, revision])

  const loading = state.revision !== revision
  return { data: state.data, error: loading ? undefined : state.error, loading }
}
