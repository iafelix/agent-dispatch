import { render, screen } from '@testing-library/react'
import { RoleBadge } from './RoleBadge'
import { stageRoles } from './roles'

describe('RoleBadge', () => {
  it.each(Object.entries(stageRoles))('shows the %s role', (stage, role) => {
    render(<RoleBadge stage={stage as keyof typeof stageRoles} />)
    const img = screen.getByRole('img', { name: role.name })
    expect(img).toHaveAttribute('src', role.avatar)
    expect(img).toHaveClass(`role-${role.id}`)
  })
})
