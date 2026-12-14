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
  const titles = new Map((tasks.data ?? []).map((t) => [t.id, t.title]))
  const error = approvals.error ?? tasks.error

  return (
    <section aria-labelledby="inbox-title">
      <h2 id="inbox-title">Approvals</h2>
      {error !== null && <p role="alert" className="error">{error}</p>}
      {approvals.data?.length === 0 && <p className="empty">Nothing is waiting for you.</p>}
      <ul className="list">
        {(approvals.data ?? []).map((v) => (
          <li key={`${v.task_id}/${v.stage}/${v.version}`}>
            <button type="button" onClick={() => onSelect(v.task_id, v.stage, v.version)}>
              <ActorBadge actor={v.actor} /> <span className="stage">{v.stage}</span> v{v.version} · {titles.get(v.task_id) ?? v.task_id}
            </button>
          </li>
        ))}
      </ul>
    </section>
  )
}
