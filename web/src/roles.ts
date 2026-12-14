import type { Stage } from './api'
import freya from '../themes/norse/avatars/freya.png'
import mimir from '../themes/norse/avatars/mimir.png'
import thor from '../themes/norse/avatars/thor.png'
import loki from '../themes/norse/avatars/loki.png'
import tyr from '../themes/norse/avatars/tyr.png'

export interface Role {
  id: string
  name: string
  avatar: string
}

// A code stage may be handled by either backend or frontend; the API does not expose a specific role.
export const stageRoles: Record<Stage, Role[]> = {
  intake: [{ id: 'freya', name: 'Freya', avatar: freya }],
  design: [{ id: 'mimir', name: 'Mimir', avatar: mimir }],
  code: [
    { id: 'thor', name: 'Thor', avatar: thor },
    { id: 'loki', name: 'Loki', avatar: loki },
  ],
  review: [{ id: 'tyr', name: 'Tyr', avatar: tyr }],
}
