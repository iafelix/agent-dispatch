import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import App, { TOKEN_KEY } from './App'
import { fakeFetch } from './fake-server'
import { diffResult, task, version } from './fixtures'
import type { ServerEvent } from './sse'

vi.mock('./sse', () => ({ streamEvents: vi.fn(() => new Promise(() => {})) }))
import { streamEvents } from './sse'

const routes = () => ({
  'GET /api/approvals': { body: [version()] },
  'GET /api/tasks': { body: [task()] },
  'GET /api/tasks/t1': { body: { task: task(), versions: [version()] } },
  'GET /api/tasks/t1/stages/intake/versions/1/diff': { body: diffResult() },
})

function stubFetch(extra: Record<string, unknown> = {}) {
  const fetchFn = fakeFetch({ ...routes(), ...extra } as Parameters<typeof fakeFetch>[0])
  vi.stubGlobal('fetch', fetchFn)
  return fetchFn
}

afterEach(() => vi.unstubAllGlobals())

describe('App', () => {
  it('asks for the token first and keeps it for this tab only', async () => {
    stubFetch()
    render(<App />)
    await userEvent.type(screen.getByLabelText('API token'), 'secret')
    await userEvent.click(screen.getByRole('button', { name: 'Continue' }))
    expect(await screen.findByRole('heading', { name: 'Approvals' })).toBeInTheDocument()
    expect(sessionStorage.getItem(TOKEN_KEY)).toBe('secret')
    expect(localStorage.getItem(TOKEN_KEY)).toBeNull()
  })

  it('goes straight to the app with a stored token and sends it on every request', async () => {
    sessionStorage.setItem(TOKEN_KEY, 'stored')
    const fetchFn = stubFetch()
    render(<App />)
    await screen.findByRole('button', { name: /intake v1/ })
    for (const call of fetchFn.mock.calls) {
      expect((call[1]?.headers as Record<string, string>).Authorization).toBe('Bearer stored')
    }
  })

  it('signs out and forgets the token', async () => {
    sessionStorage.setItem(TOKEN_KEY, 'stored')
    stubFetch()
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: 'Sign out' }))
    expect(screen.getByLabelText('API token')).toBeInTheDocument()
    expect(sessionStorage.getItem(TOKEN_KEY)).toBeNull()
  })

  it('signs out when the server rejects the token', async () => {
    sessionStorage.setItem(TOKEN_KEY, 'wrong')
    stubFetch({
      'GET /api/approvals': { status: 401, body: { error: 'missing or invalid token' } },
      'GET /api/tasks': { status: 401, body: { error: 'missing or invalid token' } },
    })
    render(<App />)
    expect(await screen.findByLabelText('API token')).toBeInTheDocument()
    expect(sessionStorage.getItem(TOKEN_KEY)).toBeNull()
  })

  it('opens a stage from the approvals inbox', async () => {
    sessionStorage.setItem(TOKEN_KEY, 't')
    stubFetch()
    render(<App />)
    expect(screen.getByText('Select an item.')).toBeInTheDocument()
    await userEvent.click(await screen.findByRole('button', { name: /intake v1 · Add example feature/ }))
    expect(await screen.findByRole('heading', { name: 'Freya intake v1' })).toBeInTheDocument()
  })

  it('opens a task from the list, then one of its versions', async () => {
    sessionStorage.setItem(TOKEN_KEY, 't')
    stubFetch()
    render(<App />)
    await userEvent.click(screen.getByRole('button', { name: 'Tasks' }))
    await userEvent.click(await screen.findByRole('button', { name: /Add example feature/ }))
    await userEvent.click(await screen.findByRole('button', { name: /intake v1/ }))
    expect(await screen.findByRole('heading', { name: 'Freya intake v1' })).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Approvals' }))
    expect(screen.getByRole('heading', { name: 'Approvals' })).toBeInTheDocument()
  })

  it('reloads when the event stream reports a change', async () => {
    sessionStorage.setItem(TOKEN_KEY, 't')
    let push: (e: ServerEvent) => void = () => {}
    vi.mocked(streamEvents).mockImplementationOnce((_t, _l, onEvent) => {
      push = onEvent
      return new Promise(() => {})
    })
    const fetchFn = stubFetch()
    render(<App />)
    await screen.findByRole('button', { name: /intake v1/ })
    const before = fetchFn.mock.calls.length
    push({ id: '9', kind: 'version.created', data: '{}' })
    await waitFor(() => expect(fetchFn.mock.calls.length).toBeGreaterThan(before))
  })
})
