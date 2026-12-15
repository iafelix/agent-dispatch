import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createApi } from './api'
import { fakeFetch } from './fake-server'
import { task, version } from './fixtures'
import { Inbox } from './Inbox'
import { defaultRoles } from './roles'

const noRepositories = { 'GET /api/repos': { body: [] } }

describe('Inbox', () => {
  it('lists what waits for approval with the task title and selects an item', async () => {
    const api = createApi('t', fakeFetch({ ...noRepositories, 'GET /api/approvals': { body: [version({ stage: 'design', version: 2 })] }, 'GET /api/tasks': { body: [task()] } }))
    const onSelect = vi.fn()
    render(<Inbox api={api} refreshKey={0} onSelect={onSelect} />)
    await userEvent.click(await screen.findByRole('button', { name: /design v2 · Add example feature/ }))
    expect(onSelect).toHaveBeenCalledWith('t1', 'design', 2)
  })

  it('falls back to the task id when the title is unknown', async () => {
    const api = createApi('t', fakeFetch({ ...noRepositories, 'GET /api/approvals': { body: [version({ task_id: 'zz' })] }, 'GET /api/tasks': { body: [] } }))
    render(<Inbox api={api} refreshKey={0} onSelect={() => {}} />)
    expect(await screen.findByRole('button', { name: /intake v1 · zz/ })).toBeInTheDocument()
  })

  it('says so when nothing is waiting', async () => {
    const api = createApi('t', fakeFetch({ ...noRepositories, 'GET /api/approvals': { body: [] }, 'GET /api/tasks': { body: [] } }))
    render(<Inbox api={api} refreshKey={0} onSelect={() => {}} />)
    expect(await screen.findByText('Nothing is waiting for you.')).toBeInTheDocument()
  })

  it('shows an error from either request', async () => {
    const api = createApi('t', fakeFetch({ ...noRepositories, 'GET /api/approvals': { status: 500, body: { error: 'database down' } }, 'GET /api/tasks': { body: [] } }))
    render(<Inbox api={api} refreshKey={0} onSelect={() => {}} />)
    expect(await screen.findByRole('alert')).toHaveTextContent('database down')
  })

  it('shows an error from the task request when approvals loaded', async () => {
    const api = createApi('t', fakeFetch({ ...noRepositories, 'GET /api/approvals': { body: [] }, 'GET /api/tasks': { status: 500, body: { error: 'no tasks' } } }))
    render(<Inbox api={api} refreshKey={0} onSelect={() => {}} />)
    expect(await screen.findByRole('alert')).toHaveTextContent('no tasks')
  })

  it('shows an error loading repository role settings', async () => {
    const api = createApi('t', fakeFetch({
      'GET /api/approvals': { body: [] },
      'GET /api/tasks': { body: [] },
      'GET /api/repos': { status: 500, body: { error: 'no repositories' } },
    }))
    render(<Inbox api={api} refreshKey={0} onSelect={() => {}} />)
    expect(await screen.findByRole('alert')).toHaveTextContent('no repositories')
  })

  it('uses the role label and avatar configured for the task repository', async () => {
    const roles = { ...defaultRoles, design: { ...defaultRoles.design, name: 'Planner', avatar: 'freya' } }
    const api = createApi('t', fakeFetch({
      'GET /api/approvals': { body: [version({ actor: 'mimir', stage: 'design' })] },
      'GET /api/tasks': { body: [task()] },
      'GET /api/repos': { body: [{ id: 'example-repo', name: 'example', roles }] },
    }))
    render(<Inbox api={api} refreshKey={0} onSelect={() => {}} />)
    expect(await screen.findByRole('img', { name: 'Planner' })).toBeInTheDocument()
  })
})
