import type { Stage } from './api'
import { stageRoles } from './roles'

export function RoleBadge({ stage }: { stage: Stage }) {
  const role = stageRoles[stage]
  return <img className={`avatar role-${role.id}`} src={role.avatar} alt={role.name} width={32} height={32} />
}
