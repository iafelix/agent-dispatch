import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createApi } from './api'
import { fakeFetch } from './fake-server'
import { task, version } from './fixtures'
import { TaskDetail } from './TaskDetail'

const apiWith = (versions: ReturnType<typeof version>[], branch?: string, managed = false) =>
  createApi('t', fakeFetch({
    'GET /api/tasks/t1': { body: { task: task({ branch, managed }), versions } },
    'GET /api/tasks/t1/execution': { body: { execution: { status: 'waiting', stage: 'code', error: '' }, totals: { runs: 0, tokens: 0, nano_aiu: 0, estimated: false } } },
    'GET /api/tasks/t1/diff': { body: { branch: branch ?? '', files: ['a.go'], patch: '+a', truncated: false } },
  }))

describe('TaskDetail', () => {
  it('shows the task and each version with its status, and selects one', async () => {
    const api = apiWith([
      version({ version: 1, approved_at: 'x' }),
      version({ version: 2, stage: 'design', stale: true, rejected_at: 'x', changes_comment: 'fix' }),
    ])
    const onSelect = vi.fn()
    render(<TaskDetail api={api} taskId="t1" refreshKey={0} onSelect={onSelect} />)
    expect(await screen.findByRole('heading', { name: 'Add example feature' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /intake v1 · approved/ })).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: /design v2 · stale · rejected · changes requested/ }))
    expect(onSelect).toHaveBeenCalledWith('design', 2)
  })

  it('says so when there is no output yet', async () => {
    render(<TaskDetail api={apiWith([])} taskId="t1" refreshKey={0} onSelect={() => {}} />)
    expect(await screen.findByText('No stage output yet.')).toBeInTheDocument()
  })

  it('shows an error', async () => {
    const api = createApi('t', fakeFetch({ 'GET /api/tasks/t1': { status: 404, body: { error: 'task not found' } } }))
    render(<TaskDetail api={api} taskId="t1" refreshKey={0} onSelect={() => {}} />)
    expect(await screen.findByRole('alert')).toHaveTextContent('task not found')
  })

  it('offers the code changes only when the task has a branch, and toggles them', async () => {
    const { unmount } = render(<TaskDetail api={apiWith([])} taskId="t1" refreshKey={0} onSelect={() => {}} />)
    await screen.findByText('No stage output yet.')
    expect(screen.queryByRole('button', { name: 'Code changes' })).toBeNull()
    unmount()

    render(<TaskDetail api={apiWith([], 'task/abc')} taskId="t1" refreshKey={0} onSelect={() => {}} />)
    expect(await screen.findByText('Branch: task/abc')).toBeInTheDocument()
    const toggle = screen.getByRole('button', { name: 'Code changes' })
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    await userEvent.click(toggle)
    expect(await screen.findByText(/1 file changed: a.go/)).toBeInTheDocument()
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    await userEvent.click(toggle)
    expect(screen.queryByText(/1 file changed/)).toBeNull()
  })

  it('offers publishing only for a managed task with a branch', async () => {
    const { unmount } = render(<TaskDetail api={apiWith([], 'task/abc')} taskId="t1" refreshKey={0} onSelect={() => {}} />)
    await screen.findByText('Branch: task/abc')
    expect(screen.queryByRole('button', { name: 'Pull request' })).toBeNull()
    unmount()
    render(<TaskDetail api={apiWith([], 'task/abc', true)} taskId="t1" refreshKey={0} onSelect={() => {}} />)
    expect(await screen.findByRole('button', { name: 'Pull request' })).toBeInTheDocument()
  })
})
