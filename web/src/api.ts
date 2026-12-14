export type Stage = 'intake' | 'design' | 'code' | 'review'

export interface TaskRow {
  id: string
  repo_id: string
  title: string
  state: string
  created_at: string
  branch?: string
}

export interface VersionRow {
  task_id: string
  stage: Stage
  version: number
  output: string
  actor?: string
  stale: boolean
  created_at: string
  approved_by?: string
  approved_at?: string
  rejected_by?: string
  rejected_at?: string
  reason?: string
  changes_comment?: string
  changes_by?: string
  edited_by?: string
}

export interface TaskDetail {
  task: TaskRow
  versions: VersionRow[]
}

export interface DiffOp {
  kind: 'equal' | 'add' | 'del'
  text: string
}

export interface DiffResult {
  stage: Stage
  from: number
  to: number
  added: number
  removed: number
  ops: DiffOp[]
}

export interface CodeDiff {
  branch: string
  files: string[]
  patch: string
  truncated: boolean
}

export class ApiError extends Error {
  readonly status: number

  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

export type FetchFn = (input: string, init?: RequestInit) => Promise<Response>

const enc = encodeURIComponent

export function createApi(token: string, fetchFn: FetchFn = (input, init) => fetch(input, init)) {
  async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
    const headers: Record<string, string> = { Authorization: `Bearer ${token}` }
    if (body !== undefined) headers['Content-Type'] = 'application/json'
    const res = await fetchFn(path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) })
    const data: unknown = await res.json().catch(() => ({}))
    if (!res.ok) {
      const message = (data as { error?: string }).error
      throw new ApiError(res.status, message ?? res.statusText)
    }
    return data as T
  }

  const version = (taskId: string, stage: Stage, v: number) =>
    `/api/tasks/${enc(taskId)}/stages/${enc(stage)}/versions/${v}`

  return {
    tasks: () => request<TaskRow[]>('GET', '/api/tasks'),
    task: (id: string) => request<TaskDetail>('GET', `/api/tasks/${enc(id)}`),
    approvals: () => request<VersionRow[]>('GET', '/api/approvals'),
    codeDiff: (id: string) => request<CodeDiff>('GET', `/api/tasks/${enc(id)}/diff`),
    diff: (taskId: string, stage: Stage, v: number) => request<DiffResult>('GET', `${version(taskId, stage, v)}/diff`),
    approve: (taskId: string, stage: Stage, v: number) => request<unknown>('POST', `${version(taskId, stage, v)}/approve`),
    reject: (taskId: string, stage: Stage, v: number, reason: string) =>
      request<unknown>('POST', `${version(taskId, stage, v)}/reject`, { reason }),
    requestChanges: (taskId: string, stage: Stage, v: number, comment: string) =>
      request<unknown>('POST', `${version(taskId, stage, v)}/request-changes`, { comment }),
    edit: (taskId: string, stage: Stage, v: number, output: unknown) =>
      request<{ version: number }>('POST', `${version(taskId, stage, v)}/edit`, { output }),
  }
}

export type Api = ReturnType<typeof createApi>
