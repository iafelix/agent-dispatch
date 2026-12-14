import type { DiffResult, TaskRow, VersionRow } from './api'

export const task = (over: Partial<TaskRow> = {}): TaskRow => ({
  id: 't1',
  repo_id: 'example-repo',
  title: 'Add example feature',
  state: 'sized',
  created_at: '2026-12-14T12:00:00.000Z',
  ...over,
})

export const version = (over: Partial<VersionRow> = {}): VersionRow => ({
  task_id: 't1',
  stage: 'intake',
  version: 1,
  output: '{"goal":"x"}',
  stale: false,
  created_at: '2026-12-14T12:01:00.000Z',
  ...over,
})

export const diffResult = (over: Partial<DiffResult> = {}): DiffResult => ({
  stage: 'intake',
  from: 0,
  to: 1,
  added: 1,
  removed: 0,
  ops: [{ kind: 'add', text: '{"goal":"x"}' }],
  ...over,
})
