import { ApiError, createApi } from './api'
import { fakeFetch } from './fake-server'
import { defaultRoles } from './roles'

describe('createApi', () => {
  it('synchronizes local registration, preview, creation, execution, and retry contracts', async () => {
    const repo = { id: '', name: 'example', path: '/example/repo', base: 'main', model: '', review_model: 'review-model', roles: defaultRoles, verify: ['true'], local_runs: true, publish: false }
    const input = { repo_id: 'r1', title: 'Example', description: '', model: '', review_model: 'review-model' }
    const api = createApi('t', fakeFetch({
      'GET /api/repos': { body: [repo] },
      'POST /api/repos': { body: { ...repo, id: 'r/1' } },
      'PUT /api/repos/r%2F1': { body: { ...repo, id: 'r/1' } },
      'POST /api/tasks/preview': { body: { input, repository: repo } },
      'POST /api/tasks': { body: { id: 't/1' } },
      'GET /api/tasks/t%2F1/execution': { body: { execution: { status: 'waiting' } } },
      'POST /api/tasks/t%2F1/retry': { body: {} },
    }))
    expect(await api.repositories()).toHaveLength(1)
    const saved = await api.saveRepository(repo)
    expect(saved.id).toBe('r/1')
    await api.saveRepository(saved)
    expect((await api.previewTask(input)).input).toEqual(input)
    expect(await api.createTask(input)).toEqual({ id: 't/1' })
    await api.execution('t/1')
    await api.retryTask('t/1')
  })
  it('sends the bearer token and no content type on a GET', async () => {
    const fetchFn = fakeFetch({ 'GET /api/tasks': { body: [] } })
    await createApi('tok', fetchFn).tasks()
    const init = fetchFn.mock.calls[0]?.[1]
    expect(init?.headers).toEqual({ Authorization: 'Bearer tok' })
    expect(init?.body).toBeUndefined()
  })

  it('sends a JSON body with its content type', async () => {
    const fetchFn = fakeFetch({ 'POST /api/tasks/t1/stages/design/versions/2/reject': { body: {} } })
    await createApi('tok', fetchFn).reject('t1', 'design', 2, 'no')
    const init = fetchFn.mock.calls[0]?.[1]
    expect(init?.headers).toEqual({ Authorization: 'Bearer tok', 'Content-Type': 'application/json' })
    expect(init?.body).toBe('{"reason":"no"}')
  })

  it('reaches every endpoint with the right method, path and body', async () => {
    const seen: string[] = []
    const fetchFn = fakeFetch({
      'GET /api/tasks': { body: [] },
      'GET /api/tasks/a%2Fb': { body: {} },
      'GET /api/approvals': { body: [] },
      'GET /api/tasks/t1/diff': { body: { files: [] } },
      'GET /api/tasks/t1/stages/code/versions/3/diff': { body: {} },
      'POST /api/tasks/t1/stages/code/versions/3/approve': () => (seen.push('approve'), {}),
      'POST /api/tasks/t1/stages/code/versions/3/reject': (b) => (seen.push(JSON.stringify(b)), {}),
      'POST /api/tasks/t1/stages/code/versions/3/request-changes': (b) => (seen.push(JSON.stringify(b)), {}),
      'POST /api/tasks/t1/stages/code/versions/3/edit': (b) => (seen.push(JSON.stringify(b)), { body: { version: 4 } }),
    })
    const api = createApi('tok', fetchFn)
    await api.tasks()
    await api.task('a/b')
    await api.approvals()
    await api.codeDiff('t1')
    await api.diff('t1', 'code', 3)
    await api.approve('t1', 'code', 3)
    await api.reject('t1', 'code', 3, 'r')
    await api.requestChanges('t1', 'code', 3, 'c')
    expect(await api.edit('t1', 'code', 3, { a: 1 })).toEqual({ version: 4 })
    expect(seen).toEqual(['approve', '{"reason":"r"}', '{"comment":"c"}', '{"output":{"a":1}}'])
  })

  it('throws an ApiError with the server message and status', async () => {
    const fetchFn = fakeFetch({ 'GET /api/tasks': { status: 409, body: { error: 'stale' } } })
    const err = await createApi('tok', fetchFn).tasks().catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect((err as ApiError).status).toBe(409)
    expect((err as ApiError).message).toBe('stale')
  })

  it('falls back to the status text when the error has no message or is not JSON', async () => {
    const noMessage = vi.fn(async () => new Response('{}', { status: 500, statusText: 'Server Error' }))
    await expect(createApi('t', noMessage).tasks()).rejects.toThrow('Server Error')
    const notJson = vi.fn(async () => new Response('<html>', { status: 502, statusText: 'Bad Gateway' }))
    await expect(createApi('t', notJson).tasks()).rejects.toThrow('Bad Gateway')
  })

  it('uses the global fetch by default', async () => {
    const global = fakeFetch({ 'GET /api/tasks': { body: [{ id: 'x' }] } })
    vi.stubGlobal('fetch', global)
    expect(await createApi('tok').tasks()).toEqual([{ id: 'x' }])
    vi.unstubAllGlobals()
  })
})
