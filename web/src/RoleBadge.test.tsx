import { render, screen } from '@testing-library/react'
import { RoleBadge } from './RoleBadge'
import { stageRoles } from './roles'

describe('RoleBadge', () => {
  it.each(Object.entries(stageRoles))('shows the roles for %s', (stage, roles) => {
    render(<RoleBadge stage={stage as keyof typeof stageRoles} />)
    expect(screen.getAllByRole('img')).toHaveLength(roles.length)
    for (const role of roles) {
      const img = screen.getByRole('img', { name: role.name })
      expect(img).toHaveAttribute('src', role.avatar)
      expect(img).toHaveClass(`role-${role.id}`)
    }
  })
})
