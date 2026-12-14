import type { FetchFn } from './api'

export interface ServerEvent {
  id: string
  kind: string
  data: string
}

// SseParser turns chunks of a text/event-stream body into events. A chunk may end in the
// middle of a line or an event, so the unfinished part is kept for the next chunk.
export class SseParser {
  private buffer = ''
  private id = ''
  private kind = 'message'
  private data: string[] = []

  push(chunk: string): ServerEvent[] {
    this.buffer += chunk
    const lines = this.buffer.split('\n')
    // split always returns at least one element, so pop never yields undefined
    this.buffer = lines.pop() as string
    const events: ServerEvent[] = []
    for (const raw of lines) {
      const line = raw.replace(/\r$/, '')
      if (line === '') {
        if (this.data.length > 0) events.push({ id: this.id, kind: this.kind, data: this.data.join('\n') })
        this.kind = 'message'
        this.data = []
      } else if (!line.startsWith(':')) {
        const colon = line.indexOf(':')
        const field = colon === -1 ? line : line.slice(0, colon)
        const value = colon === -1 ? '' : line.slice(colon + 1).replace(/^ /, '')
        if (field === 'id') this.id = value
        else if (field === 'event') this.kind = value
        else if (field === 'data') this.data.push(value)
      }
    }
    return events
  }
}

// streamEvents reads /api/events until the stream ends or the signal aborts. EventSource
// cannot send an Authorization header, so the stream is read with fetch.
export async function streamEvents(
  token: string,
  lastId: string,
  onEvent: (e: ServerEvent) => void,
  signal: AbortSignal,
  fetchFn: FetchFn = (input, init) => fetch(input, init),
): Promise<void> {
  const headers: Record<string, string> = { Authorization: `Bearer ${token}` }
  if (lastId !== '') headers['Last-Event-ID'] = lastId
  const res = await fetchFn('/api/events', { headers, signal })
  if (!res.ok || res.body === null) throw new Error(`events stream failed: ${res.status}`)
  const reader = res.body.getReader()
  const decoder = new TextDecoder()
  const parser = new SseParser()
  for (;;) {
    const { done, value } = await reader.read()
    if (done) return
    for (const e of parser.push(decoder.decode(value, { stream: true }))) onEvent(e)
  }
}
