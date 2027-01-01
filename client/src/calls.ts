// The trackers that wait for the viewer: an account to log in with, a login the site takes no more, a code from a
// picture. The releases' screen says so in a line (watch.tsx): nobody looks into Settings for a tracker that is silent.
import type { TrackerAccount } from './api'

export type Why = 'login' | 'lost' | 'code'
export interface Call { why: Why; trackers: { id: string; name: string }[] }
type Account = Pick<TrackerAccount, 'id' | 'name' | 'private' | 'enabled' | 'lent' | 'username' | 'cookie_set' | 'user_agent' | 'captcha_now' | 'login_lost'>

export const noLogin = (a: Account) => a.private && !a.lent && !a.username && !a.cookie_set && !a.user_agent

export function whyCalls(a: Account): Why | undefined {
  if (!a.enabled) return undefined
  return a.captcha_now ? 'code' : noLogin(a) ? 'login' : a.login_lost ? 'lost' : undefined
}

// calls: one line for each reason. hushed: the ones the viewer closed, each with its reason then — another reason is told
export function calls(list: Account[], hushed: Record<string, string> = {}): Call[] {
  const out: Call[] = []
  for (const why of ['code', 'lost', 'login'] as Why[]) {
    const trackers = list.filter((a) => whyCalls(a) === why && hushed[a.id] !== why).map((a) => ({ id: a.id, name: a.name }))
    if (trackers.length) out.push({ why, trackers })
  }
  return out
}

// stillHushed: what was closed and still holds; a tracker that worked since is told of again when it stops
export const stillHushed = (list: Account[], hushed: Record<string, string>): Record<string, string> =>
  Object.fromEntries(Object.entries(hushed).filter(([id, why]) => list.some((a) => a.id === id && whyCalls(a) === why)))

export function callText(c: Call): string {
  const names = c.trackers.map((t) => t.name).join(', '), one = c.trackers.length === 1
  if (c.why === 'code') return names + ': сайт просит код с картинки. Пока его не ввели, раздачи берутся только из базы'
  if (c.why === 'lost') return names + ': сайт больше не принимает вход. Войдите снова, чтобы раздачи оттуда находились'
  return names + ': нужен вход. ' + (one ? 'Без вашего аккаунта этот трекер не ищет' : 'Без ваших аккаунтов эти трекеры не ищут')
}
