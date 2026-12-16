import type { Api } from './api'
import { RepositoryForm } from './RepositoryForm'
import { useLoad } from './useLoad'

interface Props {
  api: Api
  refreshKey: number
  onChanged: () => void
}

export function Agents({ api, refreshKey, onChanged }: Props) {
  const repos = useLoad(() => api.repositories(), [api, refreshKey])
  if (repos.error !== null) return <p role="alert" className="error">{repos.error}</p>
  if (repos.data === null) return <p className="empty">Loading repositories…</p>
  return (
    <section aria-labelledby="agents-title">
      <h2 id="agents-title">Agents</h2>
      <p className="hint">Pick a repository to set the name, avatar, model, and instructions of its design, code, and review agents.</p>
      <RepositoryForm api={api} repositories={repos.data} onChanged={onChanged} />
    </section>
  )
}
