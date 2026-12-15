import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createApi } from './api'
import { fakeFetch } from './fake-server'
import { ExecutionSummary } from './ExecutionSummary'

it('shows failed execution, usage, and an explicit retry', async () => {
  const changed = vi.fn()
  const api = createApi('t', fakeFetch({
    'GET /api/tasks/t1/execution': { body: { execution: { status: 'failed', stage: 'code', error: 'Verification failed' }, totals: { runs: 2, tokens: 120, nano_aiu: 1000000000, estimated: false } } },
    'POST /api/tasks/t1/retry': { body: {} },
  }))
  render(<ExecutionSummary api={api} taskId="t1" refreshKey={0} onChanged={changed} />)
  expect(await screen.findByRole('alert')).toHaveTextContent('Verification failed')
  expect(screen.getByText(/120 tokens/)).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Retry stage' }))
  expect(changed).toHaveBeenCalled()
})

it('reports loading and retry errors for an interrupted stage and labels estimated usage', async () => {
  const api = createApi('t', fakeFetch({
    'GET /api/tasks/t1/execution': { body: { execution: { status: 'interrupted', stage: 'code', error: '' }, totals: { runs: 1, tokens: 12, nano_aiu: 0, estimated: true } } },
    'POST /api/tasks/t1/retry': { status: 409, body: { error: 'Retry refused' } },
  }))
  render(<ExecutionSummary api={api} taskId="t1" refreshKey={0} onChanged={vi.fn()} />)
  expect(screen.getByText('Loading execution…')).toBeInTheDocument()
  await userEvent.click(await screen.findByRole('button', { name: 'Retry stage' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('Retry refused')
  expect(screen.getByText(/estimated usage/)).toBeInTheDocument()
})

it('shows successful execution without offering a retry', async () => {
  const api = createApi('t', fakeFetch({ 'GET /api/tasks/t1/execution': { body: { execution: { status: 'done', stage: 'code', error: '' }, totals: { runs: 2, tokens: 10, nano_aiu: 0, estimated: false } } } }))
  render(<ExecutionSummary api={api} taskId="t1" refreshKey={0} onChanged={vi.fn()} />)
  expect(await screen.findByText(/Execution: done/)).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Retry stage' })).toBeNull()
})

it.each(['waiting', 'done'])('explains the separate code gate while review is %s', async (status) => {
  const api = createApi('t', fakeFetch({ 'GET /api/tasks/t1/execution': { body: {
    execution: { status, stage: 'review', error: '' }, totals: { runs: 2, tokens: 10, nano_aiu: 0, estimated: false },
  } } }))
  render(<ExecutionSummary api={api} taskId="t1" refreshKey={0} onChanged={vi.fn()} />)
  await screen.findByText(/Stage: review/)
  expect(screen.queryByText(/Approve the latest code output/)).toBe(status === 'waiting' ? screen.getByText(/Approve the latest code output/) : null)
})

it('surfaces execution fetch failures', async () => {
  const api = createApi('t', fakeFetch({ 'GET /api/tasks/t1/execution': { status: 404, body: { error: 'Missing task' } } }))
  render(<ExecutionSummary api={api} taskId="t1" refreshKey={0} onChanged={vi.fn()} />)
  expect(await screen.findByRole('alert')).toHaveTextContent('Missing task')
})
