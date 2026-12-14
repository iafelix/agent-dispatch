import { vi } from 'vitest'

export interface Reply {
  status?: number
  body?: unknown
}

type Handler = (body: unknown) => Reply | Promise<Reply>

// fakeFetch answers requests from a table keyed "METHOD /path". An unknown request fails the test.
export function fakeFetch(routes: Record<string, Handler | Reply>) {
  return vi.fn(async (input: string, init?: RequestInit) => {
    const key = `${init?.method ?? 'GET'} ${input}`
    const route = routes[key]
    if (route === undefined) throw new Error(`unexpected request: ${key}`)
    const body = init?.body === undefined ? undefined : JSON.parse(init.body as string)
    const reply = typeof route === 'function' ? await route(body) : route
    const status = reply.status ?? 200
    return new Response(JSON.stringify(reply.body ?? {}), { status, headers: { 'Content-Type': 'application/json' } })
  })
}

// streamBody builds a response body that yields the given chunks and then ends.
export function streamBody(chunks: string[]): ReadableStream<Uint8Array> {
  const encoder = new TextEncoder()
  return new ReadableStream({
    start(controller) {
      for (const c of chunks) controller.enqueue(encoder.encode(c))
      controller.close()
    },
  })
}
