import type { Stage } from './api'
import { stageRoles } from './roles'

export function RoleBadge({ stage }: { stage: Stage }) {
  return (
    <span className="role-badges">
      {stageRoles[stage].map((role) => (
        <img
          key={role.id}
          className={`avatar role-${role.id}`}
          src={role.avatar}
          alt={role.name}
          width={32}
          height={32}
        />
      ))}
    </span>
  )
}
