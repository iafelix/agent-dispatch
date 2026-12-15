import { useState } from 'react'
import type { Api } from './api'
import { useLoad } from './useLoad'

interface Props {
  api: Api
  taskId: string
  refreshKey: number
  onChanged: () => void
}

export function ExecutionSummary({ api, taskId, refreshKey, onChanged }: Props) {
  const result = useLoad(() => api.execution(taskId), [api, taskId, refreshKey])
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const retry = async () => {
    setBusy(true)
    setError(null)
    try {
      await api.retryTask(taskId)
      onChanged()
    } catch (error) {
      setError(String(error))
    } finally {
      setBusy(false)
    }
  }
  if (result.error !== null) return <p role="alert" className="error">{result.error}</p>
  if (result.data === null) return <p className="empty">Loading execution…</p>
  const { execution, totals } = result.data
  return (
    <section aria-label="Local execution">
      <p className="hint">Execution: {execution.status} · Stage: {execution.stage}</p>
      <p className="hint">Stages need fresh approvals and an enabled registration. Active inputs cannot be edited.</p>
      {execution.stage === 'review' && execution.status === 'waiting' && <p className="hint">Approve the latest code output to start the independent reviewer. Its findings require separate approval.</p>}
      <p className="hint">{totals.runs} runs · {totals.tokens} tokens · {(totals.nano_aiu / 1e9).toFixed(3)} AI credits{totals.estimated && ' · estimated usage'}</p>
      {execution.error !== '' && <p role="alert" className="error">{execution.error}</p>}
      {error !== null && <p role="alert" className="error">{error}</p>}
      {(execution.status === 'failed' || execution.status === 'interrupted') && <button type="button" disabled={busy} onClick={() => { void retry() }}>Retry stage</button>}
    </section>
  )
}
