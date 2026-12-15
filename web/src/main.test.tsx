import { act } from '@testing-library/react'

vi.mock('./App', () => ({ default: () => <p>app</p> }))

describe('main', () => {
  it('mounts the app into the root element', async () => {
    document.body.innerHTML = '<div id="root"></div>'
    await act(async () => {
      await import('./main')
    })
    await vi.waitFor(() => expect(document.getElementById('root')).toHaveTextContent('app'))
  })
})
