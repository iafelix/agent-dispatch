import type { Api } from './api'
import { PatchView } from './PatchView'
import { useLoad } from './useLoad'

interface Props {
  api: Api
  taskId: string
  refreshKey: number
}

export function CodeChanges({ api, taskId, refreshKey }: Props) {
  const changes = useLoad(() => api.codeDiff(taskId), [api, taskId, refreshKey])
  if (changes.error !== null) return <p role="alert" className="error">{changes.error}</p>
  if (changes.data === null) return <p className="empty">Loading…</p>
  const { files, patch, truncated } = changes.data
  if (files.length === 0) return <p className="empty">The agent has not changed any file.</p>
  return (
    <div>
      <p className="hint">{files.length} {files.length === 1 ? 'file' : 'files'} changed: {files.join(', ')}</p>
      {truncated && <p className="hint">The patch is long, so only the first part is shown.</p>}
      <PatchView patch={patch} />
    </div>
  )
}
