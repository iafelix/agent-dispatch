import type { Api } from './api'
import { useLoad } from './useLoad'

interface Props {
  api: Api
  refreshKey: number
  onSelect: (taskId: string) => void
}

export function TaskList({ api, refreshKey, onSelect }: Props) {
  const tasks = useLoad(() => api.tasks(), [api, refreshKey])
  return (
    <section aria-labelledby="tasks-title">
      <h2 id="tasks-title">Tasks</h2>
      {tasks.error !== null && <p role="alert" className="error">{tasks.error}</p>}
      {tasks.data?.length === 0 && <p className="empty">No tasks yet.</p>}
      <ul className="list">
        {(tasks.data ?? []).map((t) => (
          <li key={t.id}>
            <button type="button" onClick={() => onSelect(t.id)}>
              {t.title} <span className={`state state-${t.state}`}>{t.state}</span>
            </button>
          </li>
        ))}
      </ul>
    </section>
  )
}
