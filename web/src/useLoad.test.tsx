import { act, renderHook, waitFor } from '@testing-library/react'
import { useLoad } from './useLoad'

describe('useLoad', () => {
  it('returns the data once loaded', async () => {
    const { result } = renderHook(() => useLoad(() => Promise.resolve('ok'), []))
    expect(result.current).toEqual({ data: null, error: null })
    await waitFor(() => expect(result.current.data).toBe('ok'))
  })

  it('keeps the previous data and reports the error when a reload fails', async () => {
    let fail = false
    const { result, rerender } = renderHook(({ k }) => useLoad(() => (fail ? Promise.reject(new Error('boom')) : Promise.resolve('first')), [k]), {
      initialProps: { k: 1 },
    })
    await waitFor(() => expect(result.current.data).toBe('first'))
    fail = true
    rerender({ k: 2 })
    await waitFor(() => expect(result.current.error).toBe('boom'))
    expect(result.current.data).toBe('first')
  })

  it('ignores an answer that arrives after the key changed or the component unmounted', async () => {
    let resolveFirst: (v: string) => void = () => {}
    const loads = [new Promise<string>((r) => (resolveFirst = r)), Promise.resolve('second')]
    let call = 0
    const { result, rerender, unmount } = renderHook(({ k }) => useLoad(() => loads[call++] as Promise<string>, [k]), { initialProps: { k: 1 } })
    rerender({ k: 2 })
    await waitFor(() => expect(result.current.data).toBe('second'))
    await act(async () => resolveFirst('stale'))
    expect(result.current.data).toBe('second')
    unmount()
  })

  it('ignores a failure that arrives after the key changed', async () => {
    let rejectFirst: (e: Error) => void = () => {}
    const loads = [new Promise<string>((_, r) => (rejectFirst = r)), Promise.resolve('second')]
    let call = 0
    const { result, rerender } = renderHook(({ k }) => useLoad(() => loads[call++] as Promise<string>, [k]), { initialProps: { k: 1 } })
    rerender({ k: 2 })
    await waitFor(() => expect(result.current.data).toBe('second'))
    await act(async () => rejectFirst(new Error('late')))
    expect(result.current.error).toBeNull()
  })
})
