export type Stage = 'intake' | 'design' | 'code' | 'review'

export interface TaskRow {
  id: string
  repo_id: string
  title: string
  state: string
  created_at: string
  branch?: string
  managed?: boolean
}

export interface Repository {
  id: string
  name: string
  path: string
  base: string
  model: string
  review_model: string
  roles: RoleSettings
  verify: string[]
  local_runs: boolean
  publish: boolean
}

export interface AgentRole {
  name: string
  avatar: string
  model: string
  prompt: string
}

export interface RoleSettings {
  design: AgentRole
  code: AgentRole
  review: AgentRole
}

export interface TaskInput {
  repo_id: string
  title: string
  description: string
  model: string
  design_model?: string
  code_model?: string
  review_model: string
}

export interface ReviewFinding {
  severity: string
  file: string
  line: number
  message: string
}

export interface ReviewReport {
  summary: string
  findings: ReviewFinding[]
  author_models: string[]
  reviewer_models: string[]
  intake_version: number
  design_version: number
  code_version: number
}

export interface TaskPreview {
  input: TaskInput
  repository: Repository
}

export interface TaskExecution {
  execution: { status: string; stage: string; error: string }
  totals: { runs: number; tokens: number; nano_aiu: number; estimated: boolean }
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
  roles?: RoleSettings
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

export interface Publication {
  task_id: string
  code_version: number
  branch: string
  title: string
  status: 'running' | 'done' | 'failed'
  url?: string
  error?: string
}

export interface PublishPreview {
  task_id: string
  code_version: number
  branch: string
  base: string
  title: string
  body: string
  files: string[]
  publication?: Publication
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
    repositories: () => request<Repository[]>('GET', '/api/repos'),
    saveRepository: (repo: Repository) =>
      request<Repository>(repo.id === '' ? 'POST' : 'PUT', repo.id === '' ? '/api/repos' : `/api/repos/${enc(repo.id)}`, repo),
    previewTask: (input: TaskInput) => request<TaskPreview>('POST', '/api/tasks/preview', input),
    createTask: (input: TaskInput) => request<{ id: string }>('POST', '/api/tasks', input),
    execution: (id: string) => request<TaskExecution>('GET', `/api/tasks/${enc(id)}/execution`),
    retryTask: (id: string) => request<unknown>('POST', `/api/tasks/${enc(id)}/retry`),
    tasks: () => request<TaskRow[]>('GET', '/api/tasks'),
    task: (id: string) => request<TaskDetail>('GET', `/api/tasks/${enc(id)}`),
    approvals: () => request<VersionRow[]>('GET', '/api/approvals'),
    codeDiff: (id: string) => request<CodeDiff>('GET', `/api/tasks/${enc(id)}/diff`),
    publishPreview: (id: string) => request<PublishPreview>('GET', `/api/tasks/${enc(id)}/publish`),
    publish: (id: string, codeVersion: number, title: string, body: string) =>
      request<Publication>('POST', `/api/tasks/${enc(id)}/publish`, { code_version: codeVersion, title, body }),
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
