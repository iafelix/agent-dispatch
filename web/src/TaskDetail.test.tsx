import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createApi } from './api'
import { fakeFetch } from './fake-server'
import { task, version } from './fixtures'
import { TaskDetail } from './TaskDetail'

const apiWith = (versions: ReturnType<typeof version>[]) =>
  createApi('t', fakeFetch({ 'GET /api/tasks/t1': { body: { task: task(), versions } } }))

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
})
