import { useState, type FormEvent } from 'react'
import { type Api, type Stage, type VersionRow } from './api'
import { CodeChanges } from './CodeChanges'
import { DiffView } from './DiffView'
import { ActorBadge } from './ActorBadge'
import { useLoad } from './useLoad'
import { ReviewFindings } from './ReviewFindings'

interface Props {
  api: Api
  taskId: string
  stage: Stage
  version: number
  refreshKey: number
  onChanged: () => void
}

type Mode = 'none' | 'reject' | 'changes' | 'edit'

// A version can be acted on only while it is the latest, fresh and not yet decided.
export function isActionable(row: VersionRow, latest: number): boolean {
  return row.version === latest && !row.stale && !row.approved_at && !row.rejected_at && !row.changes_comment
}

export function StageView({ api, taskId, stage, version, refreshKey, onChanged }: Props) {
  const detail = useLoad(() => api.task(taskId), [api, taskId, refreshKey])
  const diff = useLoad(() => api.diff(taskId, stage, version), [api, taskId, stage, version, refreshKey])
  const [mode, setMode] = useState<Mode>('none')
  const [text, setText] = useState('')
  const [problem, setProblem] = useState('')

  const rows = (detail.data?.versions ?? []).filter((v) => v.stage === stage)
  const row = rows.find((v) => v.version === version)
  const latest = Math.max(0, ...rows.map((v) => v.version))

  const run = async (action: () => Promise<unknown>) => {
    setProblem('')
    try {
      await action()
      setMode('none')
      setText('')
      onChanged()
    } catch (err) {
      setProblem((err as Error).message)
    }
  }

  const open = (next: Mode) => {
    setProblem('')
    setMode(next)
    setText(next === 'edit' && row ? pretty(row.output) : '')
  }

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (mode === 'reject') return run(() => api.reject(taskId, stage, version, text))
    if (mode === 'changes') return run(() => api.requestChanges(taskId, stage, version, text))
    let output: unknown
    try {
      output = JSON.parse(text)
    } catch {
      setProblem('The output must be valid JSON.')
      return
    }
    return run(() => api.edit(taskId, stage, version, output))
  }

  const error = detail.error ?? diff.error
  if (error !== null && row === undefined) return <p role="alert" className="error">{error}</p>
  if (row === undefined) return <p className="empty">Loading…</p>

  return (
    <section aria-labelledby="stage-title">
      <h2 id="stage-title">
        <ActorBadge actor={row.actor} roles={detail.data?.roles} /> {stage} v{version}
      </h2>
      <ul className="badges">
        {row.stale && <li>Stale: an earlier stage changed. Rerun this stage.</li>}
        {row.approved_at && <li>Approved by {row.approved_by}</li>}
        {row.rejected_at && <li>Rejected by {row.rejected_by}: {row.reason}</li>}
        {row.changes_comment && <li>Changes requested by {row.changes_by}: {row.changes_comment}</li>}
        {row.edited_by && <li>Edited by {row.edited_by}</li>}
      </ul>
      {error !== null && <p role="alert" className="error">{error}</p>}
      {stage === 'review' && row.actor === 'tyr' && <ReviewFindings output={row.output} />}
      {stage === 'code' && detail.data?.task.branch !== undefined && (
        <section aria-label="Code changes">
          <h3>Code changes</h3>
          <CodeChanges api={api} taskId={taskId} refreshKey={refreshKey} />
        </section>
      )}
      {diff.data !== null && (
        <>
          <p className="hint">
            +{diff.data.added} −{diff.data.removed} compared with {diff.data.from === 0 ? 'nothing' : `v${diff.data.from}`}
          </p>
          <DiffView ops={diff.data.ops} />
        </>
      )}
      {isActionable(row, latest) && (
        <div className="actions">
          <button type="button" onClick={() => run(() => api.approve(taskId, stage, version))}>Approve</button>
          <button type="button" onClick={() => open('changes')}>Request changes</button>
          <button type="button" onClick={() => open('edit')}>Edit</button>
          <button type="button" onClick={() => open('reject')}>Reject</button>
        </div>
      )}
      {mode !== 'none' && (
        <form onSubmit={submit}>
          <label htmlFor="action-text">{labels[mode]}</label>
          <textarea id="action-text" rows={mode === 'edit' ? 12 : 4} value={text} onChange={(e) => setText(e.target.value)} />
          <button type="submit">Submit</button>
        </form>
      )}
      {problem !== '' && <p role="alert" className="error">{problem}</p>}
    </section>
  )
}

const labels: Record<Exclude<Mode, 'none'>, string> = {
  reject: 'Reason for rejecting',
  changes: 'What should change',
  edit: 'Edited output (JSON)',
}

function pretty(output: string): string {
  return JSON.stringify(JSON.parse(output), null, 2)
}
