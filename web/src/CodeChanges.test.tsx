import { render, screen } from '@testing-library/react'
import { createApi } from './api'
import { CodeChanges } from './CodeChanges'
import { fakeFetch } from './fake-server'

const apiWith = (body: unknown, status = 200) => createApi('t', fakeFetch({ 'GET /api/tasks/t1/diff': { status, body } }))

describe('CodeChanges', () => {
  it('lists the changed files and shows the patch', async () => {
    const api = apiWith({ branch: 'task/x', files: ['a.go', 'b.go'], patch: '+a', truncated: false })
    render(<CodeChanges api={api} taskId="t1" refreshKey={0} />)
    expect(await screen.findByText(/2 files changed: a.go, b.go/)).toBeInTheDocument()
    expect(screen.getByLabelText('Code changes')).toHaveTextContent('+a')
    expect(screen.queryByText(/only the first part/)).toBeNull()
  })

  it('says one file and warns when the patch was cut', async () => {
    const api = apiWith({ branch: 'task/x', files: ['a.go'], patch: '+a', truncated: true })
    render(<CodeChanges api={api} taskId="t1" refreshKey={0} />)
    expect(await screen.findByText(/1 file changed: a.go/)).toBeInTheDocument()
    expect(screen.getByText(/only the first part is shown/)).toBeInTheDocument()
  })

  it('says so when nothing changed', async () => {
    render(<CodeChanges api={apiWith({ branch: 'b', files: [], patch: '', truncated: false })} taskId="t1" refreshKey={0} />)
    expect(await screen.findByText('The agent has not changed any file.')).toBeInTheDocument()
  })

  it('shows loading and then an error', async () => {
    render(<CodeChanges api={apiWith({ error: 'not found' }, 404)} taskId="t1" refreshKey={0} />)
    expect(screen.getByText('Loading…')).toBeInTheDocument()
    expect(await screen.findByRole('alert')).toHaveTextContent('not found')
  })
})
