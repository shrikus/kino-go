// The pictures' drawing, loaded on demand (ui/avatar.tsx): DiceBear with the Avataaars style (THIRD-PARTY.md).
import { createAvatar } from '@dicebear/core'
import * as avataaars from '@dicebear/avataaars'

const backgrounds = ['b6e3f4', 'c0aede', 'd1d4f9', 'ffd5dc', 'ffdfbf', 'f2c230']
const cache = new Map<string, string>()

// avatarURI: the picture as a data: URI ("avataaars:seed", else one from the name)
export function avatarURI(spec: string | undefined, name: string): string {
  // any "style:seed" draws as Avataaars with its seed (earlier pictures of other styles keep their seed)
  const seed = spec && /^[\w-]+:[\w-]+$/.test(spec) ? spec.split(':')[1] : name.replace(/[^\w-]/g, '') || 'kino'
  const hit = cache.get(seed)
  if (hit) return hit
  const uri = createAvatar(avataaars, { seed, radius: 50, backgroundColor: backgrounds }).toDataUri()
  cache.set(seed, uri)
  return uri
}
