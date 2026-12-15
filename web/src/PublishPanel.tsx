import { useState, type FormEvent } from 'react'
import type { Api, PublishPreview } from './api'
import { useLoad } from './useLoad'

interface Props {
  api: Api
  taskId: string
  refreshKey: number
}

export function PublishPanel({ api, taskId, refreshKey }: Props) {
  const [open, setOpen] = useState(false)
  const preview = useLoad(() => (open ? api.publishPreview(taskId) : Promise.resolve(null)), [api, taskId, refreshKey, open])
  return (
    <section aria-label="Pull request">
      <button type="button" aria-expanded={open} onClick={() => setOpen(!open)}>Pull request</button>
      {open && preview.error !== null && <p role="alert" className="error">{preview.error}</p>}
      {open && preview.data !== null && <PublishForm key={preview.data.code_version} api={api} preview={preview.data} />}
    </section>
  )
}

function PublishForm({ api, preview }: { api: Api; preview: PublishPreview }) {
  const [title, setTitle] = useState(preview.title)
  const [body, setBody] = useState(preview.body)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const publication = preview.publication
  const submit = async (event: FormEvent) => {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      await api.publish(preview.task_id, preview.code_version, title, body)
    } catch (error) {
      setError(String(error))
    } finally {
      setBusy(false)
    }
  }
  if (publication?.status === 'done') {
    return <p className="hint">Pull request created: <a href={publication.url} rel="noreferrer noopener">{publication.url}</a></p>
  }
  return (
    <form onSubmit={(event) => { void submit(event) }}>
      <p className="hint">Pushes {preview.branch} to origin and opens a pull request against {preview.base}: {preview.files.join(', ')}</p>
      {publication?.status === 'running' && <p className="hint">Publishing…</p>}
      {publication?.status === 'failed' && <p role="alert" className="error">{publication.error}</p>}
      {error !== null && <p role="alert" className="error">{error}</p>}
      <label htmlFor="publish-title">Pull request title</label>
      <input id="publish-title" required maxLength={200} value={title} onChange={(event) => setTitle(event.target.value)} />
      <label htmlFor="publish-body">Pull request description</label>
      <textarea id="publish-body" value={body} onChange={(event) => setBody(event.target.value)} />
      <p className="hint">Drafted from approved evidence. Nothing is pushed until you confirm.</p>
      <div className="actions"><button type="submit" disabled={busy || publication?.status === 'running'}>Create pull request</button></div>
    </form>
  )
}
