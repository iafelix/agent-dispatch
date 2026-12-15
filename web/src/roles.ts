import mimir from '../themes/norse/avatars/mimir.png'

export interface Role {
  id: string
  name: string
  avatar?: string
}

export const actors: Record<string, Role> = {
  user: { id: 'user', name: 'User' },
  mimir: { id: 'mimir', name: 'Mimir', avatar: mimir },
  coder: { id: 'coder', name: 'Coder' },
  tyr: { id: 'tyr', name: 'Tyr' },
  system: { id: 'system', name: 'System' },
}
