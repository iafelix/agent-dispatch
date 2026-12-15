import mimir from '../themes/norse/avatars/mimir.png'
import odin from '../themes/norse/avatars/odin.png'
import freya from '../themes/norse/avatars/freya.png'
import thor from '../themes/norse/avatars/thor.png'
import loki from '../themes/norse/avatars/loki.png'
import tyr from '../themes/norse/avatars/tyr.png'
import saga from '../themes/norse/avatars/saga.png'
import brokkr from '../themes/norse/avatars/brokkr.png'
import heimdall from '../themes/norse/avatars/heimdall.png'
import fenrir from '../themes/norse/avatars/fenrir.png'
import type { RoleSettings } from './api'

export const avatarImages: Record<string, string> = {
  odin, freya, mimir, thor, loki, tyr, saga, brokkr, heimdall, fenrir,
}

export const avatarOptions = [
  { id: '', name: 'No avatar' },
  { id: 'odin', name: 'Odin' },
  { id: 'freya', name: 'Freya' },
  { id: 'mimir', name: 'Mimir' },
  { id: 'thor', name: 'Thor' },
  { id: 'loki', name: 'Loki' },
  { id: 'tyr', name: 'Tyr' },
  { id: 'saga', name: 'Saga' },
  { id: 'brokkr', name: 'Brokkr' },
  { id: 'heimdall', name: 'Heimdall' },
  { id: 'fenrir', name: 'Fenrir' },
]

export const defaultRoles: RoleSettings = {
  design: { name: 'Mimir', avatar: 'mimir', model: '', prompt: '' },
  code: { name: 'Coder', avatar: '', model: '', prompt: '' },
  review: { name: 'Tyr', avatar: 'tyr', model: '', prompt: '' },
}

export interface Role {
  id: string
  name: string
  avatar?: string
}

export const actors: Record<string, Role> = {
  user: { id: 'user', name: 'User' },
  mimir: { id: 'mimir', name: 'Mimir', avatar: mimir },
  coder: { id: 'coder', name: 'Coder' },
  tyr: { id: 'tyr', name: 'Tyr', avatar: tyr },
  system: { id: 'system', name: 'System' },
}
