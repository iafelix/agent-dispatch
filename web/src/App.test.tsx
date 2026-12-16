import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import App, { TOKEN_KEY } from './App'
import { fakeFetch } from './fake-server'
import { diffResult, task, version } from './fixtures'
import type { ServerEvent } from './sse'
import { defaultRoles } from './roles'

vi.mock('./sse', () => ({ streamEvents: vi.fn(() => new Promise(() => {})) }))
import { streamEvents } from './sse'

const routes = () => ({
  'GET /api/repos': { body: [] },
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
  it('creates a previewed task and opens its execution details', async () => {
    sessionStorage.setItem(TOKEN_KEY, 'stored')
    const repo = { id: 'r1', name: 'example', path: '/example/repo', base: 'main', model: '', review_model: 'review-model', roles: defaultRoles, verify: ['true'], local_runs: true, publish: false }
    const input = { repo_id: 'r1', title: 'New example', description: '', model: '', review_model: 'review-model' }
    stubFetch({
      'GET /api/repos': { body: [repo] },
      'POST /api/tasks/preview': { body: { input, repository: repo } },
      'POST /api/tasks': { body: { id: 't1' } },
      'GET /api/tasks/t1': { body: { task: { ...task(), managed: true }, versions: [version()] } },
      'GET /api/tasks/t1/execution': { body: { execution: { status: 'failed', stage: 'design', error: 'Agent unavailable' }, totals: { runs: 1, tokens: 0, nano_aiu: 0, estimated: false } } },
      'POST /api/tasks/t1/retry': { body: {} },
    })
    render(<App />)
    await userEvent.click(screen.getByRole('button', { name: 'New task' }))
    await screen.findByRole('option', { name: 'example' })
    await userEvent.selectOptions(screen.getByLabelText('Repository'), 'r1')
    await userEvent.type(screen.getByLabelText('Task title'), input.title)
    await userEvent.click(screen.getByRole('button', { name: 'Preview task' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Create local task' }))
    expect(await screen.findByRole('heading', { name: 'Add example feature' })).toBeInTheDocument()
    await userEvent.click(await screen.findByRole('button', { name: 'Retry stage' }))
    expect(await screen.findByText(/Execution: failed/)).toBeInTheDocument()
  })
  it('opens agent settings from the Agents tab', async () => {
    sessionStorage.setItem(TOKEN_KEY, 'stored')
    stubFetch({ 'GET /api/repos': { body: [] } })
    render(<App />)
    await userEvent.click(screen.getByRole('button', { name: 'Agents' }))
    expect(await screen.findByLabelText('Design role name')).toHaveValue('Mimir')
  })
  it('shows an error when agent settings cannot load', async () => {
    sessionStorage.setItem(TOKEN_KEY, 'stored')
    stubFetch({ 'GET /api/repos': { status: 500, body: { error: 'Repos failed' } } })
    render(<App />)
    await userEvent.click(screen.getByRole('button', { name: 'Agents' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Repos failed')
  })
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
    expect(await screen.findByRole('heading', { name: /intake v1/ })).toBeInTheDocument()
  })

  it('opens a task from the list, then one of its versions', async () => {
    sessionStorage.setItem(TOKEN_KEY, 't')
    stubFetch()
    render(<App />)
    await userEvent.click(screen.getByRole('button', { name: 'Tasks' }))
    await userEvent.click(await screen.findByRole('button', { name: /Add example feature/ }))
    await userEvent.click(await screen.findByRole('button', { name: /intake v1/ }))
    expect(await screen.findByRole('heading', { name: /intake v1/ })).toBeInTheDocument()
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
    await act(async () => push({ id: '9', kind: 'version.created', data: '{}' }))
    await waitFor(() => expect(fetchFn.mock.calls.length).toBeGreaterThan(before))
  })
})
