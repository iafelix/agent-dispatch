import { renderHook } from '@testing-library/react'
import { RECONNECT_DELAY_MS, useEvents } from './useEvents'

vi.mock('./sse', () => ({ streamEvents: vi.fn() }))
import { streamEvents } from './sse'

const stream = vi.mocked(streamEvents)

describe('useEvents', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    stream.mockReset()
  })
  afterEach(() => vi.useRealTimers())

  it('reports each event and reconnects from the last id when the stream ends', async () => {
    stream.mockImplementationOnce(async (_t, _last, onEvent) => onEvent({ id: '5', kind: 'k', data: '{}' }))
    stream.mockImplementationOnce(() => new Promise(() => {}))
    const onChange = vi.fn()
    renderHook(() => useEvents('tok', onChange))
    await vi.advanceTimersByTimeAsync(0)
    expect(onChange).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(RECONNECT_DELAY_MS)
    expect(stream).toHaveBeenCalledTimes(2)
    expect(stream.mock.calls[1]?.[1]).toBe('5')
  })

  it('reconnects after a failure', async () => {
    stream.mockRejectedValueOnce(new Error('down'))
    stream.mockImplementationOnce(() => new Promise(() => {}))
    renderHook(() => useEvents('tok', () => {}))
    await vi.advanceTimersByTimeAsync(RECONNECT_DELAY_MS)
    expect(stream).toHaveBeenCalledTimes(2)
  })

  it('stops and does not reconnect after unmount', async () => {
    stream.mockResolvedValue(undefined)
    const { unmount } = renderHook(() => useEvents('tok', () => {}))
    await vi.advanceTimersByTimeAsync(0)
    unmount()
    await vi.advanceTimersByTimeAsync(RECONNECT_DELAY_MS * 3)
    expect(stream).toHaveBeenCalledTimes(1)
  })

  it('does not schedule a reconnect when the stream ends because it was aborted', async () => {
    let finish: () => void = () => {}
    stream.mockImplementationOnce(() => new Promise<void>((r) => (finish = r)))
    const { unmount } = renderHook(() => useEvents('tok', () => {}))
    unmount()
    finish()
    await vi.advanceTimersByTimeAsync(RECONNECT_DELAY_MS * 2)
    expect(stream).toHaveBeenCalledTimes(1)
  })
})
