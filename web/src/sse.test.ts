import type { FetchFn } from './api'
import { streamBody } from './fake-server'
import { SseParser, streamEvents } from './sse'

describe('SseParser', () => {
  it('parses events with id, kind and data', () => {
    const events = new SseParser().push('id: 7\nevent: task.state\ndata: {"a":1}\n\n')
    expect(events).toEqual([{ id: '7', kind: 'task.state', data: '{"a":1}' }])
  })

  it('keeps an unfinished line and event for the next chunk', () => {
    const p = new SseParser()
    expect(p.push('id: 1\nevent: run.sta')).toEqual([])
    expect(p.push('rted\ndata: x\n')).toEqual([])
    expect(p.push('\n')).toEqual([{ id: '1', kind: 'run.started', data: 'x' }])
  })

  it('joins several data lines, ignores comments, unknown fields and empty events', () => {
    const p = new SseParser()
    const events = p.push(': ping\n\nretry: 5\ndata: a\ndata: b\n\n\n')
    expect(events).toEqual([{ id: '', kind: 'message', data: 'a\nb' }])
  })

  it('accepts CRLF line endings and fields without a value', () => {
    const events = new SseParser().push('event: x\r\ndata\r\ndata: y\r\n\r\n')
    expect(events).toEqual([{ id: '', kind: 'x', data: '\ny' }])
  })

  it('resets the event kind after each event', () => {
    const events = new SseParser().push('event: a\ndata: 1\n\ndata: 2\n\n')
    expect(events.map((e) => e.kind)).toEqual(['a', 'message'])
  })
})

describe('streamEvents', () => {
  it('sends the token and Last-Event-ID and reports each event until the stream ends', async () => {
    const fetchFn = vi.fn<FetchFn>(async () => new Response(streamBody([': connected\n\nid: 3\nevent: k\nda', 'ta: {}\n\n'])))
    const seen: string[] = []
    await streamEvents('tok', '2', (e) => seen.push(`${e.id}:${e.kind}`), new AbortController().signal, fetchFn)
    expect(seen).toEqual(['3:k'])
    const init = fetchFn.mock.calls[0]?.[1]
    expect(init?.headers).toEqual({ Authorization: 'Bearer tok', 'Last-Event-ID': '2' })
  })

  it('omits Last-Event-ID on the first connection', async () => {
    const fetchFn = vi.fn<FetchFn>(async () => new Response(streamBody([])))
    await streamEvents('tok', '', () => {}, new AbortController().signal, fetchFn)
    expect(fetchFn.mock.calls[0]?.[1]?.headers).toEqual({ Authorization: 'Bearer tok' })
  })

  it('fails when the server refuses the stream or sends no body', async () => {
    const refused = vi.fn(async () => new Response('{}', { status: 401 }))
    await expect(streamEvents('t', '', () => {}, new AbortController().signal, refused)).rejects.toThrow('401')
    const empty = vi.fn(async () => new Response(null, { status: 204 }))
    await expect(streamEvents('t', '', () => {}, new AbortController().signal, empty)).rejects.toThrow('204')
  })

  it('uses the global fetch by default', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(streamBody(['id: 1\ndata: x\n\n']))))
    const seen: string[] = []
    await streamEvents('tok', '', (e) => seen.push(e.data), new AbortController().signal)
    expect(seen).toEqual(['x'])
    vi.unstubAllGlobals()
  })
})
