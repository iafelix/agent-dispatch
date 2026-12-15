import { useState } from 'react'
import type { Api, Stage } from './api'
import { CodeChanges } from './CodeChanges'
import { useLoad } from './useLoad'
import { ExecutionSummary } from './ExecutionSummary'
import { PublishPanel } from './PublishPanel'

interface Props {
  api: Api
  taskId: string
  refreshKey: number
  onSelect: (stage: Stage, version: number) => void
}

export function TaskDetail({ api, taskId, refreshKey, onSelect }: Props) {
  const [retryKey, setRetryKey] = useState(0)
  const detail = useLoad(() => api.task(taskId), [api, taskId, refreshKey, retryKey])
  const [showCode, setShowCode] = useState(false)
  if (detail.error !== null) return <p role="alert" className="error">{detail.error}</p>
  if (detail.data === null) return <p className="empty">Loading…</p>
  return (
    <section aria-labelledby="task-title">
      <h2 id="task-title">{detail.data.task.title}</h2>
      <p className="hint">State: {detail.data.task.state}</p>
      {detail.data.task.managed && <ExecutionSummary api={api} taskId={taskId} refreshKey={refreshKey + retryKey} onChanged={() => setRetryKey((key) => key + 1)} />}
      {detail.data.task.branch && (
        <>
          <p className="hint">Branch: {detail.data.task.branch}</p>
          <button type="button" aria-expanded={showCode} onClick={() => setShowCode(!showCode)}>Code changes</button>
          {showCode && <CodeChanges api={api} taskId={taskId} refreshKey={refreshKey} />}
          {detail.data.task.managed && <PublishPanel api={api} taskId={taskId} refreshKey={refreshKey} />}
        </>
      )}
      {detail.data.versions.length === 0 && <p className="empty">No stage output yet.</p>}
      <ul className="list">
        {detail.data.versions.map((v) => (
          <li key={`${v.stage}/${v.version}`}>
            <button type="button" onClick={() => onSelect(v.stage, v.version)}>
              <span className="stage">{v.stage}</span> v{v.version}
              {v.stale && ' · stale'}
              {v.approved_at && ' · approved'}
              {v.rejected_at && ' · rejected'}
              {v.changes_comment && ' · changes requested'}
            </button>
          </li>
        ))}
      </ul>
    </section>
  )
}
