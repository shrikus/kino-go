import { test } from 'node:test'
import assert from 'node:assert/strict'
import { ownServer, pages, passes, pick, tsKind, type Filter, type Known, type Sort } from '../src/userlist.ts'

const day = 86400, now = 1000 * day
const user = (name: string, created: number, seen: number, more = {}) => ({ name, admin: false, me: false, created: now - created * day, seen: seen < 0 ? 0 : now - seen * day, ...more })
const users = [
  user('boss', 400, 0, { admin: true, me: true }), user('Анна', 100, 31), user('борис', 3, 1, { no_pass: true }),
  user('Vera', 90, -1), user('gleb', 2, -1), user('kid', 200, 5, { kids: true }),
]
const know: Record<string, Known & { tgName?: string }> = {
  boss: { ts: 'own', tg: true }, Анна: { ts: 'none', tg: true, tgName: '@anna_tg' }, борис: { ts: 'trial', tg: false }, Vera: { ts: 'none', tg: false }, gleb: {}, kid: { ts: 'own', tg: false },
}
const names = (filters: Filter[], text = '', sort: Sort = 'name', desc = false) =>
  pick(users, { text, filters, sort, desc, now }, (n) => know[n]).map((u) => u.name)

test('the filters of the users, one and several at once', () => {
  assert.deepEqual(names(['away']).sort(), ['Vera', 'Анна']) // never seen: by the registration
  assert.deepEqual(names(['never']).sort(), ['Vera', 'gleb'])
  assert.deepEqual(names(['new']).sort(), ['gleb', 'борис'])
  assert.deepEqual(names(['nots']).sort(), ['Vera', 'Анна']) // not loaded yet (gleb) is not "none"
  assert.deepEqual(names(['trial']), ['борис'])
  assert.deepEqual(names(['notg']).sort(), ['Vera', 'борис']) // a children's profile has none anyway
  assert.deepEqual(names(['nopass']), ['борис'])
  assert.deepEqual(names(['away', 'notg']), ['Vera'])
  assert.deepEqual(names(['admin', 'kids']), [])
  assert.equal(passes('away', { ...users[0], seen: 0 }, {}, now), false) // it is them looking
})

test('the search by a name or Telegram, the order, the pages', () => {
  assert.deepEqual(names([], 'АНН'), ['Анна'])
  assert.deepEqual(names([], '@anna'), ['Анна'])
  assert.deepEqual(names([], '', 'seen', true), ['boss', 'борис', 'kid', 'Анна', 'gleb', 'Vera'])
  assert.deepEqual(names([], '', 'created', false)[0], 'boss')
  assert.deepEqual(names([], '', 'name', true), names([]).reverse())
  assert.deepEqual(pages(5, 1), [1, 2, 3, 4, 5])
  assert.deepEqual(pages(12, 6), [1, 0, 5, 6, 7, 0, 12])
  assert.deepEqual(pages(12, 1), [1, 2, 0, 12])
})

test('what the devices watch by: an address of their own or the TorrServe app', () => {
  const none = { url: '', app: false }, app = { url: '', app: true }, own = { url: 'http://box:8090', app: true }
  assert.equal(ownServer([]), '')
  assert.equal(ownServer([none]), '')
  assert.equal(ownServer([app]), 'приложение TorrServe на устройстве')
  assert.equal(ownServer([own]), 'свой на устройстве, http://box:8090') // the address says more
  assert.equal(ownServer([own, app, none]), 'свой на устройствах: 1 из 3, приложение TorrServe на устройствах: 1 из 3')
})

test('who rents is a renter, not one without a server, also while the rented one is not in use', () => {
  assert.equal(tsKind({ url: '', rented_until: 42 }, false), 'rent')
  assert.equal(tsKind({ url: '', rented_until: 42, rented_trial: true }, false), 'trial')
  assert.equal(tsKind({ url: 'http://box:8090' }, false), 'own')
  assert.equal(tsKind({ url: '' }, true), 'own')
  assert.equal(tsKind({ url: '' }, false), 'none')
})
