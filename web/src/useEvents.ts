import { useEffect } from 'react'
import { streamEvents } from './sse'

export const RECONNECT_DELAY_MS = 2000

// useEvents keeps the live stream open while a token is set and calls onChange for every event.
// It resumes from the last event id after a drop.
export function useEvents(token: string, onChange: () => void): void {
  useEffect(() => {
    const controller = new AbortController()
    let lastId = ''
    let timer: ReturnType<typeof setTimeout> | undefined
    const connect = () => {
      streamEvents(
        token,
        lastId,
        (e) => {
          lastId = e.id
          onChange()
        },
        controller.signal,
      ).then(
        () => schedule(),
        () => schedule(),
      )
    }
    const schedule = () => {
      if (!controller.signal.aborted) timer = setTimeout(connect, RECONNECT_DELAY_MS)
    }
    connect()
    return () => {
      controller.abort()
      clearTimeout(timer)
    }
  }, [token, onChange])
}
