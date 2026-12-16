import { useState, type FormEvent } from 'react'
import type { AgentRole, Api, Repository, RoleSettings } from './api'
import { avatarImages, avatarOptions, defaultRoles } from './roles'

interface Props {
  api: Api
  repositories: Repository[]
  onChanged: () => void
}

const emptyRepo: Repository = { id: '', name: '', path: '', base: 'main', model: '', review_model: '', roles: defaultRoles, verify: ['go', 'test', './...'], local_runs: false, publish: false }
const roleStages = [
  { id: 'design', title: 'Design role', builtIn: 'design the task from the repository without editing files' },
  { id: 'code', title: 'Code role', builtIn: 'implement the approved design, tests first, without committing or pushing' },
  { id: 'review', title: 'Review role', builtIn: 'review the diff against the design and task, read-only' },
] as const

export function RepositoryForm({ api, repositories, onChanged }: Props) {
  // Start on a registered repository so its saved role models and instructions are visible.
  const initial = repositories[0] ?? emptyRepo
  const [repo, setRepo] = useState(initial)
  const [verify, setVerify] = useState(JSON.stringify(initial.verify))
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
  const updateRole = (stage: keyof RoleSettings, key: keyof AgentRole, value: string) => {
    setRepo((current) => ({
      ...current,
      roles: { ...current.roles, [stage]: { ...current.roles[stage], [key]: value } },
    }))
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
          <ul className="list">
            {roleStages.map(({ id, title }) => {
              const role = preview.roles[id]
              return (
                <li key={id}>
                  <p>{title}: {role.name} · {role.model || 'CLI default'} · avatar {role.avatar || 'none'}</p>
                  <p className="hint">{`${title} instructions: ${role.prompt || 'none'}`}</p>
                </li>
              )
            })}
          </ul>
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
          <h3>Workflow roles</h3>
          <p className="hint">These roles run design, code, and review. Tool access and approval gates are fixed by the app.</p>
          {roleStages.map(({ id, title, builtIn }) => {
            const role = repo.roles[id]
            return (
              <fieldset key={id}>
                <legend>{title}</legend>
                <label htmlFor={`${id}-role-name`}>{title} name</label>
                <input id={`${id}-role-name`} required maxLength={80} value={role.name} onChange={(event) => updateRole(id, 'name', event.target.value)} />
                <label htmlFor={`${id}-role-avatar`}>{title} avatar</label>
                <select id={`${id}-role-avatar`} value={role.avatar} onChange={(event) => updateRole(id, 'avatar', event.target.value)}>
                  {avatarOptions.map((option) => <option key={option.id} value={option.id}>{option.name}</option>)}
                </select>
                {avatarImages[role.avatar] !== undefined && <img className="avatar" src={avatarImages[role.avatar]} alt={`${role.name} avatar preview`} width={32} height={32} />}
                <label htmlFor={`${id}-role-model`}>{title} model</label>
                <input id={`${id}-role-model`} maxLength={200} placeholder={id === 'review' ? 'Required before a task can run' : 'Copilot CLI default'} value={role.model} onChange={(event) => updateRole(id, 'model', event.target.value)} />
                <p className="hint">{id === 'review' ? 'Required before a task can run; you can also set it per task. It must differ from the code author model.' : 'Leave empty to use the Copilot CLI default.'}</p>
                <label htmlFor={`${id}-role-prompt`}>{title} instructions</label>
                <textarea id={`${id}-role-prompt`} maxLength={4000} placeholder={`Built in: ${builtIn}. Anything you add here is appended to that.`} value={role.prompt} onChange={(event) => updateRole(id, 'prompt', event.target.value)} />
              </fieldset>
            )
          })}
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
