import { render, screen } from '@testing-library/react'
import { ActorBadge } from './ActorBadge'
import { actors } from './roles'
import { defaultRoles } from './roles'

describe('ActorBadge', () => {
  it('shows the actor avatar when artwork exists', () => {
    render(<ActorBadge actor="mimir" />)
    const img = screen.getByRole('img', { name: 'Mimir' })
    const avatar = actors.mimir?.avatar
    if (avatar === undefined) throw new Error('Mimir avatar is not configured')
    expect(img).toHaveAttribute('src', avatar)
    expect(img).toHaveClass('role-mimir')
  })

  it('uses the configured display name and selected avatar for an agent actor', () => {
    const roles = { ...defaultRoles, code: { ...defaultRoles.code, name: 'Builder', avatar: 'thor' } }
    render(<ActorBadge actor="coder" roles={roles} />)
    const img = screen.getByRole('img', { name: 'Builder' })
    expect(img).toHaveAttribute('src', expect.stringContaining('thor'))
    expect(img).toHaveClass('role-coder')
  })

  it('uses a text badge when a configured role has no avatar', () => {
    const roles = { ...defaultRoles, design: { ...defaultRoles.design, name: 'Planner', avatar: '' } }
    render(<ActorBadge actor="mimir" roles={roles} />)
    expect(screen.getByText('Planner')).toHaveClass('actor-mimir')
  })

  it('uses a text badge when a code role has no avatar', () => {
    const roles = { ...defaultRoles, code: { ...defaultRoles.code, name: 'Builder', avatar: '' } }
    render(<ActorBadge actor="coder" roles={roles} />)
    expect(screen.getByText('Builder')).toHaveClass('actor-coder')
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
