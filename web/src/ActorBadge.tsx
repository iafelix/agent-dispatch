import type { RoleSettings } from './api'
import { actors, avatarImages } from './roles'

export function ActorBadge({ actor, roles }: { actor?: string; roles?: RoleSettings }) {
  const stageRole = actor === 'mimir' ? roles?.design : actor === 'coder' ? roles?.code : actor === 'tyr' ? roles?.review : undefined
  const role = actor === undefined ? undefined : actors[actor]
  const name = stageRole?.name ?? role?.name ?? 'Unknown actor'
  const avatar = stageRole === undefined ? role?.avatar : avatarImages[stageRole.avatar]
  if (role?.avatar !== undefined) {
    return avatar === undefined
      ? <span className={`actor-label actor-${role.id}`}>{name}</span>
      : <img className={`avatar role-${role.id}`} src={avatar} alt={name} width={32} height={32} />
  }
  if (stageRole !== undefined && avatar !== undefined) {
    return <img className={`avatar role-${actor}`} src={avatar} alt={name} width={32} height={32} />
  }
  return <span className={`actor-label actor-${role?.id ?? 'unknown'}`}>{name}</span>
}
