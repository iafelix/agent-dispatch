import type { Stage } from './api'
import freya from '../themes/norse/avatars/freya.png'
import mimir from '../themes/norse/avatars/mimir.png'
import thor from '../themes/norse/avatars/thor.png'
import tyr from '../themes/norse/avatars/tyr.png'

export interface Role {
  id: string
  name: string
  avatar: string
}

// The UI only labels a stage with a role; Go decides which role actually runs it.
export const stageRoles: Record<Stage, Role> = {
  intake: { id: 'freya', name: 'Freya', avatar: freya },
  design: { id: 'mimir', name: 'Mimir', avatar: mimir },
  code: { id: 'thor', name: 'Thor', avatar: thor },
  review: { id: 'tyr', name: 'Tyr', avatar: tyr },
}
