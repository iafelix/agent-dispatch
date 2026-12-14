import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createApi } from './api'
import { fakeFetch } from './fake-server'
import { task } from './fixtures'
import { TaskList } from './TaskList'

describe('TaskList', () => {
  it('lists tasks with their state and selects one', async () => {
    const api = createApi('t', fakeFetch({ 'GET /api/tasks': { body: [task({ state: 'blocked' })] } }))
    const onSelect = vi.fn()
    render(<TaskList api={api} refreshKey={0} onSelect={onSelect} />)
    await userEvent.click(await screen.findByRole('button', { name: /Add example feature blocked/ }))
    expect(onSelect).toHaveBeenCalledWith('t1')
  })

  it('says so when there are no tasks', async () => {
    render(<TaskList api={createApi('t', fakeFetch({ 'GET /api/tasks': { body: [] } }))} refreshKey={0} onSelect={() => {}} />)
    expect(await screen.findByText('No tasks yet.')).toBeInTheDocument()
  })

  it('shows an error', async () => {
    render(<TaskList api={createApi('t', fakeFetch({ 'GET /api/tasks': { status: 500, body: { error: 'nope' } } }))} refreshKey={0} onSelect={() => {}} />)
    expect(await screen.findByRole('alert')).toHaveTextContent('nope')
  })
})
