import { fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createApi } from './api'
import { fakeFetch } from './fake-server'
import { RepositoryForm } from './RepositoryForm'
import { defaultRoles } from './roles'

const repo = { id: 'r1', name: 'example', path: '/example/repo', base: 'main', model: '', review_model: '', roles: defaultRoles, verify: ['true'], local_runs: false, publish: false }

it('edits an existing registration, explicitly enables runs, previews, and reports save errors', async () => {
  render(<RepositoryForm api={createApi('t', fakeFetch({ 'PUT /api/repos/r1': { status: 409, body: { error: 'Repository busy' } } }))} repositories={[repo]} onChanged={vi.fn()} />)
  await userEvent.selectOptions(screen.getByLabelText('Registration'), 'r1')
  await userEvent.clear(screen.getByLabelText('Base branch'))
  await userEvent.type(screen.getByLabelText('Base branch'), 'development')
  await userEvent.type(screen.getByLabelText('Code role model'), 'example-model')
  await userEvent.type(screen.getByLabelText('Review role model'), 'review-model')
  await userEvent.click(screen.getByLabelText('Enable local agent runs'))
  await userEvent.click(screen.getByLabelText('Allow publishing pull requests'))
  await userEvent.click(screen.getByRole('button', { name: 'Preview repository' }))
  expect(screen.getByText(/Local runs: enabled · Pull requests: enabled/)).toBeInTheDocument()
  expect(screen.getByText(/Code role: Coder · example-model/)).toBeInTheDocument()
  expect(screen.getByText(/Review role: Tyr · review-model/)).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Edit repository' }))
  await userEvent.click(screen.getByRole('button', { name: 'Preview repository' }))
  await userEvent.click(screen.getByRole('button', { name: 'Confirm repository' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('Repository busy')
  await userEvent.click(screen.getByRole('button', { name: 'Edit repository' }))
  await userEvent.selectOptions(screen.getByLabelText('Registration'), '')
  expect(screen.getByLabelText('Repository name')).toHaveValue('')
})

it('opens on the first registered repository with its saved role settings', () => {
  const saved = { ...repo, roles: { ...defaultRoles, design: { ...defaultRoles.design, model: 'saved-model', prompt: 'Saved instructions.' } } }
  render(<RepositoryForm api={createApi('t', fakeFetch({}))} repositories={[saved]} onChanged={vi.fn()} />)
  expect(screen.getByLabelText('Registration')).toHaveValue('r1')
  expect(screen.getByLabelText('Design role model')).toHaveValue('saved-model')
  expect(screen.getByLabelText('Design role instructions')).toHaveValue('Saved instructions.')
})

it('shows what applies when a role model or instructions are left empty', () => {
  render(<RepositoryForm api={createApi('t', fakeFetch({}))} repositories={[]} onChanged={vi.fn()} />)
  expect(screen.getByLabelText('Design role model')).toHaveAttribute('placeholder', 'Copilot CLI default')
  expect(screen.getByLabelText('Review role model')).toHaveAttribute('placeholder', 'Required before a task can run')
  expect(screen.getByLabelText('Design role instructions')).toHaveAttribute('placeholder', expect.stringContaining('Built in: design the task'))
  expect(screen.getByLabelText('Code role instructions')).toHaveAttribute('placeholder', expect.stringContaining('Built in: implement the approved design'))
  expect(screen.getByLabelText('Review role instructions')).toHaveAttribute('placeholder', expect.stringContaining('Built in: review the diff'))
})

it('edits role names, avatars, models, and instructions and saves them in the previewed registration', async () => {
  const save = vi.fn((body: unknown) => ({ body }))
  const api = createApi('t', fakeFetch({ 'POST /api/repos': save }))
  render(<RepositoryForm api={api} repositories={[]} onChanged={vi.fn()} />)
  await userEvent.type(screen.getByLabelText('Repository name'), 'example')
  await userEvent.type(screen.getByLabelText('Checkout path'), '/example/repo')
  await userEvent.clear(screen.getByLabelText('Design role name'))
  await userEvent.type(screen.getByLabelText('Design role name'), 'Planner')
  await userEvent.selectOptions(screen.getByLabelText('Design role avatar'), 'freya')
  expect(screen.getByRole('img', { name: 'Planner avatar preview' })).toBeInTheDocument()
  await userEvent.type(screen.getByLabelText('Design role model'), 'design-model')
  await userEvent.type(screen.getByLabelText('Design role instructions'), 'Focus on small interfaces.')
  await userEvent.click(screen.getByRole('button', { name: 'Preview repository' }))
  expect(screen.getByText(/Design role: Planner · design-model · avatar freya/)).toBeInTheDocument()
  expect(screen.getByText('Design role instructions: Focus on small interfaces.')).toBeInTheDocument()
  expect(screen.getByText('Code role instructions: none')).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Confirm repository' }))
  expect(save).toHaveBeenCalledWith(expect.objectContaining({
    roles: expect.objectContaining({
      design: expect.objectContaining({ name: 'Planner', avatar: 'freya', model: 'design-model', prompt: 'Focus on small interfaces.' }),
    }),
  }))
})

it.each(['{', '{}', '[]', '[1]', '[""]'])('rejects invalid verification arguments: %s', async (value) => {
  render(<RepositoryForm api={createApi('t', fakeFetch({}))} repositories={[repo]} onChanged={vi.fn()} />)
  await userEvent.selectOptions(screen.getByLabelText('Registration'), 'r1')
  await userEvent.clear(screen.getByLabelText('Verification arguments'))
  fireEvent.change(screen.getByLabelText('Verification arguments'), { target: { value } })
  await userEvent.click(screen.getByRole('button', { name: 'Preview repository' }))
  expect(screen.getByRole('alert')).toBeInTheDocument()
})
