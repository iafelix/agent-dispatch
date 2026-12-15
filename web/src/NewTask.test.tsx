import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createApi } from './api'
import { fakeFetch } from './fake-server'
import { NewTask } from './NewTask'
import { defaultRoles } from './roles'

const repo = { id: 'r1', name: 'example', path: '/example/repo', base: 'main', model: '', review_model: 'review-model', roles: defaultRoles, verify: ['true'], local_runs: true, publish: false }
const input = { repo_id: 'r1', title: 'Small change', description: 'Write feature.txt', model: '', review_model: 'review-model' }

it('previews a local task before creating it and opening the result', async () => {
  const fetchFn = fakeFetch({
    'GET /api/repos': { body: [repo] },
    'POST /api/tasks/preview': { body: { input, repository: repo } },
    'POST /api/tasks': { body: { id: 't1' } },
  })
  const created = vi.fn()
  render(<NewTask api={createApi('t', fetchFn)} refreshKey={0} onChanged={vi.fn()} onCreated={created} />)
  await screen.findByRole('option', { name: 'example' })
  await userEvent.selectOptions(screen.getByLabelText('Repository'), 'r1')
  await userEvent.type(screen.getByLabelText('Task title'), input.title)
  await userEvent.type(screen.getByLabelText('Task description'), input.description)
  await userEvent.click(screen.getByRole('button', { name: 'Preview task' }))
  expect(await screen.findByRole('heading', { name: 'Task preview' })).toBeInTheDocument()
  expect(created).not.toHaveBeenCalled()
  await userEvent.click(screen.getByRole('button', { name: 'Create local task' }))
  expect(created).toHaveBeenCalledWith('t1')
})

it('requires explicit local-run consent when registering a repository', async () => {
  const fetchFn = fakeFetch({
    'GET /api/repos': { body: [] },
    'POST /api/repos': { body: { ...repo, local_runs: false, publish: false } },
  })
  const changed = vi.fn()
  render(<NewTask api={createApi('t', fetchFn)} refreshKey={0} onChanged={changed} onCreated={vi.fn()} />)
  await userEvent.click(await screen.findByRole('button', { name: 'Manage repositories' }))
  await userEvent.type(screen.getByLabelText('Repository name'), 'example')
  await userEvent.type(screen.getByLabelText('Checkout path'), '/example/repo')
  expect(screen.getByLabelText('Enable local agent runs')).not.toBeChecked()
  await userEvent.click(screen.getByRole('button', { name: 'Preview repository' }))
  expect(await screen.findByRole('heading', { name: 'Repository preview' })).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Confirm repository' }))
  expect(changed).toHaveBeenCalled()
})

it('keeps task edits when going back and surfaces preview and creation failures', async () => {
  let previews = 0
  const api = createApi('t', fakeFetch({
    'GET /api/repos': { body: [repo] },
    'POST /api/tasks/preview': () => ++previews === 1 ? { status: 400, body: { error: 'Preview rejected' } } : { body: { input, repository: repo } },
    'POST /api/tasks': { status: 500, body: { error: 'Create failed' } },
  }))
  render(<NewTask api={api} refreshKey={0} onChanged={vi.fn()} onCreated={vi.fn()} />)
  await screen.findByRole('option', { name: 'example' })
  await userEvent.selectOptions(screen.getByLabelText('Repository'), 'r1')
  await userEvent.type(screen.getByLabelText('Task title'), input.title)
  await userEvent.type(screen.getByLabelText('Task model'), 'example-model')
  await userEvent.type(screen.getByLabelText('Reviewer model'), 'other-model')
  await userEvent.click(screen.getByRole('button', { name: 'Preview task' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('Preview rejected')
  await userEvent.click(screen.getByRole('button', { name: 'Preview task' }))
  await userEvent.click(await screen.findByRole('button', { name: 'Back to editing' }))
  expect(screen.getByLabelText('Task title')).toHaveValue(input.title)
  await userEvent.click(screen.getByRole('button', { name: 'Preview task' }))
  await userEvent.click(await screen.findByRole('button', { name: 'Create local task' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('Create failed')
})

it('reports repository loading failures', async () => {
  render(<NewTask api={createApi('t', fakeFetch({ 'GET /api/repos': { status: 500, body: { error: 'Repos failed' } } }))} refreshKey={0} onChanged={vi.fn()} onCreated={vi.fn()} />)
  expect(screen.getByText('Loading repositories…')).toBeInTheDocument()
  expect(await screen.findByRole('alert')).toHaveTextContent('Repos failed')
})
