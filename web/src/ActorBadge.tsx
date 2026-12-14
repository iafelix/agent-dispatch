import { actors } from './roles'

export function ActorBadge({ actor }: { actor?: string }) {
  const role = actor === undefined ? undefined : actors[actor]
  if (role?.avatar !== undefined) {
    return <img className={`avatar role-${role.id}`} src={role.avatar} alt={role.name} width={32} height={32} />
  }
  return <span className={`actor-label actor-${role?.id ?? 'unknown'}`}>{role?.name ?? 'Unknown actor'}</span>
}
