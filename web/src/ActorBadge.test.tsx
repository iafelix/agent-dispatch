import { render, screen } from '@testing-library/react'
import { ActorBadge } from './ActorBadge'
import { actors } from './roles'

describe('ActorBadge', () => {
  it('shows the actor avatar when artwork exists', () => {
    render(<ActorBadge actor="mimir" />)
    const img = screen.getByRole('img', { name: 'Mimir' })
    const avatar = actors.mimir?.avatar
    if (avatar === undefined) throw new Error('Mimir avatar is not configured')
    expect(img).toHaveAttribute('src', avatar)
    expect(img).toHaveClass('role-mimir')
  })

  it.each([
    ['user', 'User'],
    ['coder', 'Coder'],
    ['system', 'System'],
  ])('labels the %s actor', (actor, name) => {
    render(<ActorBadge actor={actor} />)
    expect(screen.getByText(name)).toHaveClass(`actor-${actor}`)
  })

  it('labels old records without a known actor as unknown', () => {
    render(<ActorBadge />)
    expect(screen.getByText('Unknown actor')).toHaveClass('actor-unknown')
  })

  it('labels an unrecognized actor as unknown', () => {
    render(<ActorBadge actor="future-role" />)
    expect(screen.getByText('Unknown actor')).toHaveClass('actor-unknown')
  })
})
