import { useState, type FormEvent } from 'react'
import type { Api, TaskPreview } from './api'
import { RepositoryForm } from './RepositoryForm'
import { useLoad } from './useLoad'

interface Props {
  api: Api
  refreshKey: number
  onChanged: () => void
  onCreated: (id: string) => void
}

export function NewTask({ api, refreshKey, onChanged, onCreated }: Props) {
  const repos = useLoad(() => api.repositories(), [api, refreshKey])
  const [repoId, setRepoId] = useState('')
  const [title, setTitle] = useState('')
  const [description, setDescription] = useState('')
  const [model, setModel] = useState('')
  const [reviewModel, setReviewModel] = useState('')
  const [manage, setManage] = useState(false)
  const [preview, setPreview] = useState<TaskPreview | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const prepare = async (event: FormEvent) => {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      setPreview(await api.previewTask({ repo_id: repoId, title, description, model, review_model: reviewModel }))
    } catch (error) {
      setError(String(error))
    } finally {
      setBusy(false)
    }
  }
  const create = async (confirmed: TaskPreview) => {
    setBusy(true)
    setError(null)
    try {
      const task = await api.createTask(confirmed.input)
      onCreated(task.id)
    } catch (error) {
      setError(String(error))
    } finally {
      setBusy(false)
    }
  }

  if (repos.error !== null) return <p role="alert" className="error">{repos.error}</p>
  if (repos.data === null) return <p className="empty">Loading repositories…</p>
  return (
    <section aria-labelledby="new-task-title">
      <h2 id="new-task-title">New task</h2>
      <p className="hint">Local work only. Each stage requires approval; nothing is pushed or merged.</p>
      <button type="button" aria-expanded={manage} onClick={() => setManage(!manage)}>Manage repositories</button>
      {manage && <RepositoryForm api={api} repositories={repos.data} onChanged={onChanged} />}
      {error !== null && <p role="alert" className="error">{error}</p>}
      {preview === null ? (
        <form onSubmit={(event) => { void prepare(event) }}>
          <label htmlFor="task-repo">Repository</label>
          <select id="task-repo" required value={repoId} disabled={busy} onChange={(event) => setRepoId(event.target.value)}>
            <option value="">Select a registered repository</option>
            {repos.data.map((repo) => <option key={repo.id} value={repo.id} disabled={!repo.local_runs}>{repo.name}</option>)}
          </select>
          <p className="hint">Repositories start observe-only. Explicitly enable local agent runs in Manage repositories.</p>
          <label htmlFor="task-title-input">Task title</label>
          <input id="task-title-input" required maxLength={200} value={title} disabled={busy} onChange={(event) => setTitle(event.target.value)} />
          <label htmlFor="task-description">Task description</label>
          <textarea id="task-description" maxLength={16000} value={description} disabled={busy} onChange={(event) => setDescription(event.target.value)} />
          <label htmlFor="task-model">Task model</label>
          <input id="task-model" maxLength={200} value={model} disabled={busy} onChange={(event) => setModel(event.target.value)} />
          <p className="hint">Optional override for both design and code. Leave empty to use their configured role models.</p>
          <label htmlFor="task-review-model">Reviewer model</label>
          <input id="task-review-model" maxLength={200} value={reviewModel} disabled={busy} onChange={(event) => setReviewModel(event.target.value)} />
          <p className="hint">Required here or in the registration. Must differ from the actual author model reported by the CLI.</p>
          <div className="actions"><button type="submit" disabled={busy}>Preview task</button></div>
        </form>
      ) : (
        <section aria-labelledby="task-preview-title">
          <h2 id="task-preview-title">Task preview</h2>
          <p>{preview.input.title}</p>
          <p className="task-description">{preview.input.description}</p>
          <p className="hint">Repository: {preview.repository.name} · Base: {preview.repository.base}</p>
          <p className="hint">Checkout: {preview.repository.path}</p>
          <p className="hint">Verification arguments: {JSON.stringify(preview.repository.verify)}</p>
          <p className="hint">Design: {preview.repository.roles.design.name} · {preview.input.design_model || 'CLI default'} · Code: {preview.repository.roles.code.name} · {preview.input.code_model || 'CLI default'}</p>
          <p className="hint">Review: {preview.repository.roles.review.name} · {preview.input.review_model}</p>
          <p className="hint">Approve the code output to start review, then decide separately on its findings.</p>
          <p className="hint">Creating this task only creates an intake approval gate. No agent runs before approval.</p>
          <div className="actions">
            <button type="button" disabled={busy} onClick={() => { void create(preview) }}>Create local task</button>
            <button type="button" disabled={busy} onClick={() => setPreview(null)}>Back to editing</button>
          </div>
        </section>
      )}
    </section>
  )
}
