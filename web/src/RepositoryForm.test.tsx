import { fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createApi } from './api'
import { fakeFetch } from './fake-server'
import { RepositoryForm } from './RepositoryForm'

const repo = { id: 'r1', name: 'example', path: '/example/repo', base: 'main', model: '', review_model: '', verify: ['true'], local_runs: false, publish: false }

it('edits an existing registration, explicitly enables runs, previews, and reports save errors', async () => {
  render(<RepositoryForm api={createApi('t', fakeFetch({ 'PUT /api/repos/r1': { status: 409, body: { error: 'Repository busy' } } }))} repositories={[repo]} onChanged={vi.fn()} />)
  await userEvent.selectOptions(screen.getByLabelText('Registration'), 'r1')
  await userEvent.clear(screen.getByLabelText('Base branch'))
  await userEvent.type(screen.getByLabelText('Base branch'), 'development')
  await userEvent.type(screen.getByLabelText('Default model'), 'example-model')
  await userEvent.type(screen.getByLabelText('Default reviewer model'), 'review-model')
  await userEvent.click(screen.getByLabelText('Enable local agent runs'))
  await userEvent.click(screen.getByLabelText('Allow publishing pull requests'))
  await userEvent.click(screen.getByRole('button', { name: 'Preview repository' }))
  expect(screen.getByText(/Local runs: enabled · Pull requests: enabled/)).toBeInTheDocument()
  expect(screen.getByText(/Reviewer: review-model/)).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Edit repository' }))
  await userEvent.click(screen.getByRole('button', { name: 'Preview repository' }))
  await userEvent.click(screen.getByRole('button', { name: 'Confirm repository' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('Repository busy')
  await userEvent.click(screen.getByRole('button', { name: 'Edit repository' }))
  await userEvent.selectOptions(screen.getByLabelText('Registration'), '')
  expect(screen.getByLabelText('Repository name')).toHaveValue('')
})

it.each(['{', '{}', '[]', '[1]', '[""]'])('rejects invalid verification arguments: %s', async (value) => {
  render(<RepositoryForm api={createApi('t', fakeFetch({}))} repositories={[repo]} onChanged={vi.fn()} />)
  await userEvent.selectOptions(screen.getByLabelText('Registration'), 'r1')
  await userEvent.clear(screen.getByLabelText('Verification arguments'))
  fireEvent.change(screen.getByLabelText('Verification arguments'), { target: { value } })
  await userEvent.click(screen.getByRole('button', { name: 'Preview repository' }))
  expect(screen.getByRole('alert')).toBeInTheDocument()
})
