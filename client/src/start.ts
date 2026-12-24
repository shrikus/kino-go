// Whom the rental's free day is offered to («Как начать смотреть», «Тарифы»: screens/start.tsx)
import type { RentMe, RentOffer } from './api'

export type Try = 'login' | 'try' | 'used' | 'full' | 'active' | 'no'
// tryState: what the free day is for this viewer — login: a guest or nobody yet; used: only a plan is left; no: nothing
// is sold to them (a children's profile, the sale off, no free day at all)
export function tryState(offer: RentOffer | null, me: RentMe | null, user?: { guest: boolean; kids?: boolean }): Try {
  if (!offer || !offer.on || (user && user.kids)) return 'no'
  if (!user || user.guest) return 'login'
  if (!me) return 'no'
  if (me.active) return 'active'
  if (!me.sale) return 'no'
  if (me.sale.full) return 'full'
  return me.sale.try_days ? 'try' : 'used'
}
