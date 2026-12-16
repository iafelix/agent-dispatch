import { useCallback, useMemo, useState } from 'react'
import { createApi, type Stage } from './api'
import { Inbox } from './Inbox'
import { StageView } from './StageView'
import { TaskDetail } from './TaskDetail'
import { TaskList } from './TaskList'
import { NewTask } from './NewTask'
import { Agents } from './Agents'
import { TokenGate } from './TokenGate'
import { useEvents } from './useEvents'
import emblem from '../themes/norse/emblem.png'

export const TOKEN_KEY = 'agent-dispatch-token'

type Tab = 'approvals' | 'tasks' | 'new' | 'agents'

interface Selection {
  taskId: string
  stage?: Stage
  version?: number
}

export default function App() {
  const [token, setToken] = useState(() => sessionStorage.getItem(TOKEN_KEY) ?? '')
  const signOut = useCallback(() => {
    sessionStorage.removeItem(TOKEN_KEY)
    setToken('')
  }, [])
  const save = (t: string) => {
    sessionStorage.setItem(TOKEN_KEY, t)
    setToken(t)
  }
  if (token === '') return <TokenGate onToken={save} />
  return <Shell token={token} onSignOut={signOut} />
}

function Shell({ token, onSignOut }: { token: string; onSignOut: () => void }) {
  const [tab, setTab] = useState<Tab>('approvals')
  const [selection, setSelection] = useState<Selection | null>(null)
  const [refreshKey, setRefreshKey] = useState(0)
  const refresh = useCallback(() => setRefreshKey((k) => k + 1), [])
  useEvents(token, refresh)

  // A rejected token ends the session instead of showing the same error everywhere.
  const api = useMemo(
    () =>
      createApi(token, async (input, init) => {
        const res = await fetch(input, init)
        if (res.status === 401) onSignOut()
        return res
      }),
    [token, onSignOut],
  )

  const reviewing = tab === 'approvals' || tab === 'tasks'
  return (
    <div className="shell">
      <header>
        <h1><img className="emblem" src={emblem} alt="" width={28} height={28} /> agent-dispatch</h1>
        <nav aria-label="Sections">
          <button type="button" aria-pressed={tab === 'approvals'} onClick={() => setTab('approvals')}>Approvals</button>
          <button type="button" aria-pressed={tab === 'tasks'} onClick={() => setTab('tasks')}>Tasks</button>
          <button type="button" aria-pressed={tab === 'new'} onClick={() => setTab('new')}>New task</button>
          <button type="button" aria-pressed={tab === 'agents'} onClick={() => setTab('agents')}>Agents</button>
        </nav>
        <button type="button" onClick={onSignOut}>Sign out</button>
      </header>
      <aside>
        {tab === 'new' || tab === 'agents' ? <p className="hint">Register a checkout, name its agents, preview a local task, then approve each stage.</p> : tab === 'approvals' ? (
          <Inbox api={api} refreshKey={refreshKey} onSelect={(taskId, stage, version) => setSelection({ taskId, stage, version })} />
        ) : (
          <TaskList api={api} refreshKey={refreshKey} onSelect={(taskId) => setSelection({ taskId })} />
        )}
      </aside>
      <main>
        {tab === 'new' && <NewTask api={api} refreshKey={refreshKey} onChanged={refresh} onCreated={(taskId) => { setTab('tasks'); setSelection({ taskId }); refresh() }} />}
        {tab === 'agents' && <Agents api={api} refreshKey={refreshKey} onChanged={refresh} />}
        {reviewing && selection === null && <p className="empty">Select an item.</p>}
        {reviewing && selection !== null && selection.stage === undefined && (
          <TaskDetail
            api={api}
            taskId={selection.taskId}
            refreshKey={refreshKey}
            onSelect={(stage, version) => setSelection({ taskId: selection.taskId, stage, version })}
          />
        )}
        {reviewing && selection?.stage !== undefined && selection.version !== undefined && (
          <StageView
            api={api}
            taskId={selection.taskId}
            stage={selection.stage}
            version={selection.version}
            refreshKey={refreshKey}
            onChanged={refresh}
          />
        )}
      </main>
    </div>
  )
}
