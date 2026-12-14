import { useState, type FormEvent } from 'react'
import emblem from '../themes/norse/emblem.png'

interface Props {
  onToken: (token: string) => void
}
export function TokenGate({ onToken }: Props) {
  const [value, setValue] = useState('')
  const [error, setError] = useState('')

  const submit = (e: FormEvent) => {
    e.preventDefault()
    const token = value.trim()
    if (token === '') {
      setError('Enter the token.')
      return
    }
    onToken(token)
  }

  return (
    <main className="gate">
      <h1><img className="emblem" src={emblem} alt="" width={28} height={28} /> agent-dispatch</h1>
      <form onSubmit={submit}>
        <label htmlFor="token">API token</label>
        <input id="token" type="password" autoComplete="off" value={value} onChange={(e) => setValue(e.target.value)} />
        <p className="hint">The token is in the file data/api-token. It stays in this tab only.</p>
        {error !== '' && <p role="alert" className="error">{error}</p>}
        <button type="submit">Continue</button>
      </form>
    </main>
  )
}
