import { useEffect, useState } from 'react'

export interface Loaded<T> {
  data: T | null
  error: string | null
}

// useLoad runs load whenever key changes and ignores answers that arrive after the key changed.
export function useLoad<T>(load: () => Promise<T>, key: readonly unknown[]): Loaded<T> {
  const [state, setState] = useState<Loaded<T>>({ data: null, error: null })
  useEffect(() => {
    let current = true
    load().then(
      (data) => current && setState({ data, error: null }),
      (err: Error) => current && setState((s) => ({ data: s.data, error: err.message })),
    )
    return () => {
      current = false
    }
    // The key is the caller's list of inputs; load is rebuilt on every render.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, key)
  return state
}
