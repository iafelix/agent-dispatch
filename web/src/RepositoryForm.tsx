import { useState, type FormEvent } from 'react'
import type { Api, Repository } from './api'

interface Props {
  api: Api
  repositories: Repository[]
  onChanged: () => void
}

const emptyRepo: Repository = { id: '', name: '', path: '', base: 'main', model: '', review_model: '', verify: ['go', 'test', './...'], local_runs: false, publish: false }

export function RepositoryForm({ api, repositories, onChanged }: Props) {
  const [repo, setRepo] = useState(emptyRepo)
  const [verify, setVerify] = useState(JSON.stringify(emptyRepo.verify))
  const [preview, setPreview] = useState<Repository | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const select = (id: string) => {
    const selected = repositories.find((item) => item.id === id) ?? emptyRepo
    setRepo(selected)
    setVerify(JSON.stringify(selected.verify))
    setPreview(null)
    setError(null)
  }
  const prepare = (event: FormEvent) => {
    event.preventDefault()
    setError(null)
    try {
      const parsed: unknown = JSON.parse(verify)
      if (!Array.isArray(parsed) || parsed.length === 0 || !parsed.every((item: unknown): item is string => typeof item === 'string' && item.trim() !== '')) {
        throw new Error('Verification must be a nonempty JSON array of nonempty strings.')
      }
      setPreview({ ...repo, verify: parsed })
    } catch (error) {
      setError(String(error))
    }
  }
  const save = async (confirmed: Repository) => {
    setBusy(true)
    setError(null)
    try {
      setRepo(await api.saveRepository(confirmed))
      setPreview(null)
      onChanged()
    } catch (error) {
      setError(String(error))
    } finally {
      setBusy(false)
    }
  }
  return (
    <section aria-labelledby="repository-form-title">
      <h2 id="repository-form-title">Register or edit repository</h2>
      {error !== null && <p role="alert" className="error">{error}</p>}
      {preview !== null ? (
        <section aria-labelledby="repository-preview-title">
          <h2 id="repository-preview-title">Repository preview</h2>
          <p>{preview.name}: {preview.path}</p>
          <p className="hint">Base: {preview.base} · Local runs: {preview.local_runs ? 'enabled' : 'observe-only'} · Pull requests: {preview.publish ? 'enabled' : 'disabled'}</p>
          <p className="hint">Verification arguments: {JSON.stringify(preview.verify)}</p>
          <p className="hint">Author: {preview.model || 'CLI default'} · Reviewer: {preview.review_model || 'required when creating a task'}</p>
          <p className="hint">Tracker writes remain disabled. Agents may edit only task worktrees after stage approval.</p>
          <div className="actions">
            <button type="button" disabled={busy} onClick={() => { void save(preview) }}>Confirm repository</button>
            <button type="button" disabled={busy} onClick={() => setPreview(null)}>Edit repository</button>
          </div>
        </section>
      ) : (
        <form onSubmit={prepare}>
          <label htmlFor="registered-repo">Registration</label>
          <select id="registered-repo" value={repo.id} onChange={(event) => select(event.target.value)}>
            <option value="">Register new repository</option>
            {repositories.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
          </select>
          <label htmlFor="repo-name">Repository name</label>
          <input id="repo-name" required value={repo.name} onChange={(event) => setRepo({ ...repo, name: event.target.value })} />
          <label htmlFor="repo-path">Checkout path</label>
          <input id="repo-path" required value={repo.path} onChange={(event) => setRepo({ ...repo, path: event.target.value })} />
          <p className="hint">Absolute path of an existing Git checkout. No checkout is discovered or enabled automatically.</p>
          <label htmlFor="repo-base">Base branch</label>
          <input id="repo-base" required value={repo.base} onChange={(event) => setRepo({ ...repo, base: event.target.value })} />
          <label htmlFor="repo-model">Default model</label>
          <input id="repo-model" value={repo.model} onChange={(event) => setRepo({ ...repo, model: event.target.value })} />
          <p className="hint">Leave empty to use the Copilot CLI default.</p>
          <label htmlFor="repo-review-model">Default reviewer model</label>
          <input id="repo-review-model" maxLength={200} value={repo.review_model} onChange={(event) => setRepo({ ...repo, review_model: event.target.value })} />
          <p className="hint">A separate model for independent review. Tasks may override this default.</p>
          <label htmlFor="repo-verify">Verification arguments</label>
          <textarea id="repo-verify" value={verify} onChange={(event) => setVerify(event.target.value)} />
          <p className="hint">A JSON array executed directly, not through a shell.</p>
          <label><input type="checkbox" checked={repo.local_runs} onChange={(event) => setRepo({ ...repo, local_runs: event.target.checked })} /> Enable local agent runs</label>
          <p className="hint">Opt in explicitly. Stage approvals are still required; tracker writes remain off.</p>
          <label><input type="checkbox" checked={repo.publish} onChange={(event) => setRepo({ ...repo, publish: event.target.checked })} /> Allow publishing pull requests</label>
          <p className="hint">Opt in explicitly. Only the task branch is pushed, after you review and confirm each pull request.</p>
          <div className="actions"><button type="submit">Preview repository</button></div>
        </form>
      )}
    </section>
  )
}
