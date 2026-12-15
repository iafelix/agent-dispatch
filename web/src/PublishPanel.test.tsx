import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createApi, type Publication, type PublishPreview } from './api'
import { fakeFetch } from './fake-server'
import { PublishPanel } from './PublishPanel'

const preview = (publication?: Publication): PublishPreview => ({
  task_id: 't1',
  code_version: 2,
  branch: 'task/abc',
  base: 'main',
  title: 'Add example feature',
  body: 'Draft body',
  files: ['a.go', 'b.go'],
  publication,
})

const publication = (over: Partial<Publication>): Publication => ({ task_id: 't1', code_version: 2, branch: 'task/abc', title: 'x', status: 'running', ...over })

describe('PublishPanel', () => {
  it('stays closed until opened and shows why a task cannot be published', async () => {
    const fetch = fakeFetch({ 'GET /api/tasks/t1/publish': { status: 409, body: { error: 'the latest code is not approved' } } })
    render(<PublishPanel api={createApi('t', fetch)} taskId="t1" refreshKey={0} />)
    expect(fetch).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: 'Pull request' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('the latest code is not approved')
    await userEvent.click(screen.getByRole('button', { name: 'Pull request' }))
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('sends the reviewed title and description pinned to the previewed code version', async () => {
    const publish = vi.fn(() => ({ status: 202, body: publication({}) }))
    const api = createApi('t', fakeFetch({ 'GET /api/tasks/t1/publish': { body: preview() }, 'POST /api/tasks/t1/publish': publish }))
    render(<PublishPanel api={api} taskId="t1" refreshKey={0} />)
    await userEvent.click(screen.getByRole('button', { name: 'Pull request' }))
    expect(await screen.findByText(/Pushes task\/abc to origin and opens a pull request against main: a.go, b.go/)).toBeInTheDocument()
    await userEvent.clear(screen.getByLabelText('Pull request title'))
    await userEvent.type(screen.getByLabelText('Pull request title'), 'Better title')
    await userEvent.type(screen.getByLabelText('Pull request description'), '!')
    await userEvent.click(screen.getByRole('button', { name: 'Create pull request' }))
    expect(publish).toHaveBeenCalledWith({ code_version: 2, title: 'Better title', body: 'Draft body!' })
  })

  it('reports a refused publish', async () => {
    const api = createApi('t', fakeFetch({ 'GET /api/tasks/t1/publish': { body: preview() }, 'POST /api/tasks/t1/publish': { status: 409, body: { error: 'already published' } } }))
    render(<PublishPanel api={api} taskId="t1" refreshKey={0} />)
    await userEvent.click(screen.getByRole('button', { name: 'Pull request' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Create pull request' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('already published')
  })

  it('shows a running publication and blocks a second submit', async () => {
    const api = createApi('t', fakeFetch({ 'GET /api/tasks/t1/publish': { body: preview(publication({})) } }))
    render(<PublishPanel api={api} taskId="t1" refreshKey={0} />)
    await userEvent.click(screen.getByRole('button', { name: 'Pull request' }))
    expect(await screen.findByText('Publishing…')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Create pull request' })).toBeDisabled()
  })

  it('shows a failed publication and allows another attempt', async () => {
    const api = createApi('t', fakeFetch({ 'GET /api/tasks/t1/publish': { body: preview(publication({ status: 'failed', error: 'push rejected' })) } }))
    render(<PublishPanel api={api} taskId="t1" refreshKey={0} />)
    await userEvent.click(screen.getByRole('button', { name: 'Pull request' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('push rejected')
    expect(screen.getByRole('button', { name: 'Create pull request' })).toBeEnabled()
  })

  it('links the created pull request', async () => {
    const url = 'https://github.example/example-org/example-repo/pull/1'
    const api = createApi('t', fakeFetch({ 'GET /api/tasks/t1/publish': { body: preview(publication({ status: 'done', url })) } }))
    render(<PublishPanel api={api} taskId="t1" refreshKey={0} />)
    await userEvent.click(screen.getByRole('button', { name: 'Pull request' }))
    expect(await screen.findByRole('link', { name: url })).toHaveAttribute('href', url)
  })
})
