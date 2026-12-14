import { render, screen } from '@testing-library/react'
import { DiffView } from './DiffView'

describe('DiffView', () => {
  it('marks added, removed and unchanged lines', () => {
    const { container } = render(
      <DiffView ops={[{ kind: 'equal', text: 'same' }, { kind: 'add', text: 'new' }, { kind: 'del', text: 'old' }]} />,
    )
    expect(container.querySelector('.diff-add')).toHaveTextContent('+ new')
    expect(container.querySelector('.diff-del')).toHaveTextContent('- old')
    expect(container.querySelector('.diff-equal')).toHaveTextContent('same')
  })

  it('renders agent text as text, never as HTML', () => {
    const { container } = render(<DiffView ops={[{ kind: 'add', text: '<img src=x onerror=alert(1)>' }]} />)
    expect(container.querySelector('img')).toBeNull()
    expect(screen.getByText(/<img src=x/)).toBeInTheDocument()
  })
})
