import type { Api, Stage } from './api'
import { ActorBadge } from './ActorBadge'
import { useLoad } from './useLoad'

interface Props {
  api: Api
  refreshKey: number
  onSelect: (taskId: string, stage: Stage, version: number) => void
}

export function Inbox({ api, refreshKey, onSelect }: Props) {
  const approvals = useLoad(() => api.approvals(), [api, refreshKey])
  const tasks = useLoad(() => api.tasks(), [api, refreshKey])
  const repositories = useLoad(() => api.repositories(), [api, refreshKey])
  const taskRows = new Map((tasks.data ?? []).map((task) => [task.id, task]))
  const rolesByRepo = new Map((repositories.data ?? []).map((repo) => [repo.id, repo.roles]))
  const error = approvals.error ?? tasks.error ?? repositories.error

  return (
    <section aria-labelledby="inbox-title">
      <h2 id="inbox-title">Approvals</h2>
      {error !== null && <p role="alert" className="error">{error}</p>}
      {approvals.data?.length === 0 && <p className="empty">Nothing is waiting for you.</p>}
      <ul className="list">
        {(approvals.data ?? []).map((v) => (
          <li key={`${v.task_id}/${v.stage}/${v.version}`}>
            <button type="button" onClick={() => onSelect(v.task_id, v.stage, v.version)}>
              <ActorBadge actor={v.actor} roles={rolesByRepo.get(taskRows.get(v.task_id)?.repo_id ?? '')} /> <span className="stage">{v.stage}</span> v{v.version} · {taskRows.get(v.task_id)?.title ?? v.task_id}
            </button>
          </li>
        ))}
      </ul>
    </section>
  )
}
