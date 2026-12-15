import '@testing-library/jest-dom/vitest'
import { cleanup } from '@testing-library/react'
import { ReadableStream as NodeReadableStream } from 'node:stream/web'
import { afterEach } from 'vitest'

if (typeof globalThis.ReadableStream === 'undefined') {
  Object.defineProperty(globalThis, 'ReadableStream', { configurable: true, value: NodeReadableStream })
}

afterEach(() => {
  cleanup()
  sessionStorage.clear()
})
