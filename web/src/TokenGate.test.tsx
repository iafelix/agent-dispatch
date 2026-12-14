import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { TokenGate } from './TokenGate'

describe('TokenGate', () => {
  it('passes a trimmed token on', async () => {
    const onToken = vi.fn()
    render(<TokenGate onToken={onToken} />)
    await userEvent.type(screen.getByLabelText('API token'), '  abc  ')
    await userEvent.click(screen.getByRole('button', { name: 'Continue' }))
    expect(onToken).toHaveBeenCalledWith('abc')
  })

  it('asks for a token when the field is empty', async () => {
    const onToken = vi.fn()
    render(<TokenGate onToken={onToken} />)
    await userEvent.click(screen.getByRole('button', { name: 'Continue' }))
    expect(screen.getByRole('alert')).toHaveTextContent('Enter the token.')
    expect(onToken).not.toHaveBeenCalled()
  })
})
