import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createApi, type VersionRow } from './api'
import { fakeFetch, type Reply } from './fake-server'
import { diffResult, task, version } from './fixtures'
import { isActionable, StageView } from './StageView'

type Handler = Reply | ((body: unknown) => Reply)

function setup(
  rows: VersionRow[],
  extra: Record<string, Handler> = {},
  diffReply: Reply = { body: diffResult() },
  stage: VersionRow['stage'] = 'intake',
  hasBranch = false,
) {
  const fetchFn = fakeFetch({
    'GET /api/tasks/t1': { body: { task: task(hasBranch ? { branch: 'task/t1' } : {}), versions: rows } },
    [`GET /api/tasks/t1/stages/${stage}/versions/1/diff`]: diffReply,
    ...extra,
  })
  const onChanged = vi.fn()
  render(<StageView api={createApi('t', fetchFn)} taskId="t1" stage={stage} version={1} refreshKey={0} onChanged={onChanged} />)
  return { fetchFn, onChanged }
}

describe('StageView', () => {
  it('renders independent findings as text with model provenance and a human gate', async () => {
    setup([version({ stage: 'review', actor: 'tyr', output: JSON.stringify({
      summary: 'Requirements checked',
      findings: [{ severity: 'high', file: 'main.go', line: 12, message: 'Keep <id> and https://example.org as text' }],
      author_models: ['author-model'], reviewer_models: ['review-model'],
      intake_version: 1, design_version: 2, code_version: 3,
    }) })], {}, { body: diffResult({ stage: 'review' }) }, 'review')
    expect(await screen.findByRole('heading', { name: 'Review findings' })).toBeInTheDocument()
    expect(screen.getByText('Requirements checked')).toBeInTheDocument()
    expect(screen.getByRole('cell', { name: 'main.go:12' })).toBeInTheDocument()
    expect(screen.getByRole('cell', { name: 'Keep <id> and https://example.org as text' })).toBeInTheDocument()
    expect(screen.queryAllByRole('link')).toHaveLength(0)
    expect(screen.getByText(/Reviewer: review-model/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Approve' })).toBeInTheDocument()
  })

  it('shows the diff summary and offers the four actions on the latest open version', async () => {
    setup([version()])
    expect(await screen.findByText(/\+1 −0 compared with nothing/)).toBeInTheDocument()
    for (const name of ['Approve', 'Request changes', 'Edit', 'Reject']) {
      expect(screen.getByRole('button', { name })).toBeInTheDocument()
    }
  })

  it('names the earlier version it compares with', async () => {
    setup([version({ version: 1 })], {}, { body: diffResult({ from: 3, to: 4 }) })
    expect(await screen.findByText(/compared with v3/)).toBeInTheDocument()
  })

  it('shows the task patch inside the code stage', async () => {
    setup(
      [version({ stage: 'code' })],
      { 'GET /api/tasks/t1/diff': { body: { branch: 'task/t1', files: ['main.go'], patch: '+ code', truncated: false } } },
      { body: diffResult({ stage: 'code' }) },
      'code',
      true,
    )
    expect(await screen.findByRole('heading', { name: 'Code changes' })).toBeInTheDocument()
    expect(await screen.findByText('1 file changed: main.go')).toBeInTheDocument()
    expect(screen.getByText('+ code')).toBeInTheDocument()
  })

  it('does not request a task patch for stages without a worktree', async () => {
    setup([version({ stage: 'code' })], {}, { body: diffResult({ stage: 'code' }) }, 'code')
    expect(await screen.findByRole('heading', { name: /code v1/ })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Code changes' })).toBeNull()
  })

  it('approves and tells the app something changed', async () => {
    const { onChanged } = setup([version()], { 'POST /api/tasks/t1/stages/intake/versions/1/approve': { body: {} } })
    await userEvent.click(await screen.findByRole('button', { name: 'Approve' }))
    await vi.waitFor(() => expect(onChanged).toHaveBeenCalled())
  })

  it('rejects with a reason', async () => {
    let sent: unknown
    const { onChanged } = setup([version()], { 'POST /api/tasks/t1/stages/intake/versions/1/reject': (b) => ((sent = b), {}) })
    await userEvent.click(await screen.findByRole('button', { name: 'Reject' }))
    await userEvent.type(screen.getByLabelText('Reason for rejecting'), 'out of scope')
    await userEvent.click(screen.getByRole('button', { name: 'Submit' }))
    await vi.waitFor(() => expect(onChanged).toHaveBeenCalled())
    expect(sent).toEqual({ reason: 'out of scope' })
  })

  it('requests changes with a comment', async () => {
    let sent: unknown
    setup([version()], { 'POST /api/tasks/t1/stages/intake/versions/1/request-changes': (b) => ((sent = b), {}) })
    await userEvent.click(await screen.findByRole('button', { name: 'Request changes' }))
    await userEvent.type(screen.getByLabelText('What should change'), 'split it')
    await userEvent.click(screen.getByRole('button', { name: 'Submit' }))
    await vi.waitFor(() => expect(sent).toEqual({ comment: 'split it' }))
  })

  it('edits the output, prefilled and validated as JSON', async () => {
    let sent: unknown
    setup([version({ output: '{"goal":"x"}' })], { 'POST /api/tasks/t1/stages/intake/versions/1/edit': (b) => ((sent = b), { body: { version: 2 } }) })
    await userEvent.click(await screen.findByRole('button', { name: 'Edit' }))
    const box = screen.getByLabelText('Edited output (JSON)') as HTMLTextAreaElement
    expect(box.value).toContain('"goal": "x"')
    await userEvent.clear(box)
    await userEvent.type(box, 'not json')
    await userEvent.click(screen.getByRole('button', { name: 'Submit' }))
    expect(screen.getByRole('alert')).toHaveTextContent('The output must be valid JSON.')
    await userEvent.clear(box)
    await userEvent.click(box)
    await userEvent.paste('{"goal":"y"}')
    await userEvent.click(screen.getByRole('button', { name: 'Submit' }))
    await vi.waitFor(() => expect(sent).toEqual({ output: { goal: 'y' } }))
  })

  it('shows the server message when an action is refused and clears it when another form opens', async () => {
    setup([version()], { 'POST /api/tasks/t1/stages/intake/versions/1/approve': { status: 409, body: { error: 'the version is stale' } } })
    await userEvent.click(await screen.findByRole('button', { name: 'Approve' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('the version is stale')
    await userEvent.click(screen.getByRole('button', { name: 'Reject' }))
    expect(screen.queryByText('the version is stale')).toBeNull()
  })

  it('shows the state of a decided version and offers no actions', async () => {
    setup([version({ approved_at: 'x', approved_by: 'me', edited_by: 'ed' })])
    expect(await screen.findByText('Approved by me')).toBeInTheDocument()
    expect(screen.getByText('Edited by ed')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Approve' })).toBeNull()
  })

  it('shows rejected, sent-back and stale versions', async () => {
    setup([version({ stale: true, rejected_at: 'x', rejected_by: 'me', reason: 'no', changes_comment: 'fix', changes_by: 'me' })])
    expect(await screen.findByText(/Stale: an earlier stage changed/)).toBeInTheDocument()
    expect(screen.getByText('Rejected by me: no')).toBeInTheDocument()
    expect(screen.getByText('Changes requested by me: fix')).toBeInTheDocument()
  })

  it('shows an error before the version loads, and a diff error next to a loaded version', async () => {
    const failing = fakeFetch({
      'GET /api/tasks/t1': { status: 500, body: { error: 'task failed' } },
      'GET /api/tasks/t1/stages/intake/versions/1/diff': { status: 500, body: { error: 'diff failed' } },
    })
    const { unmount } = render(<StageView api={createApi('t', failing)} taskId="t1" stage="intake" version={1} refreshKey={0} onChanged={() => {}} />)
    expect(await screen.findByRole('alert')).toHaveTextContent('task failed')
    unmount()
    setup([version()], {}, { status: 500, body: { error: 'diff failed' } })
    expect(await screen.findByRole('alert')).toHaveTextContent('diff failed')
    expect(screen.getByRole('button', { name: 'Approve' })).toBeInTheDocument()
  })

  it('says it is loading while the version is not known yet', () => {
    const pending = vi.fn(() => new Promise<Response>(() => {}))
    render(<StageView api={createApi('t', pending)} taskId="t1" stage="intake" version={1} refreshKey={0} onChanged={() => {}} />)
    expect(screen.getByText('Loading…')).toBeInTheDocument()
  })

  it('treats a missing version in a loaded task as still loading', async () => {
    setup([version({ version: 5 })])
    expect(await screen.findByText('Loading…')).toBeInTheDocument()
  })
})

describe('isActionable', () => {
  it('needs the latest, fresh and undecided version', () => {
    expect(isActionable(version({ version: 2 }), 2)).toBe(true)
    expect(isActionable(version({ version: 1 }), 2)).toBe(false)
    expect(isActionable(version({ stale: true }), 1)).toBe(false)
    expect(isActionable(version({ approved_at: 'x' }), 1)).toBe(false)
    expect(isActionable(version({ rejected_at: 'x' }), 1)).toBe(false)
    expect(isActionable(version({ changes_comment: 'x' }), 1)).toBe(false)
  })
})
