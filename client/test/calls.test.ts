import { test } from 'node:test'
import assert from 'node:assert/strict'
import { calls, callText, stillHushed } from '../src/calls.ts'

const a = (id: string, more = {}) => ({ id, name: id.toUpperCase(), private: true, enabled: true, cookie_set: false, ...more })
const list = [a('kz'), a('lf'), a('off', { enabled: false }), a('lent', { lent: true }), a('open', { private: false }), a('mine', { username: 'u' }),
  a('rt', { username: 'u', login_lost: true }), a('tb', { private: false, captcha_now: true })]

test('the trackers that wait for the viewer, by reason', () => {
  assert.deepEqual(calls(list).map((c) => [c.why, c.trackers.map((t) => t.id)]), [['code', ['tb']], ['lost', ['rt']], ['login', ['kz', 'lf']]])
  assert.match(callText(calls(list)[2]), /^KZ, LF: нужен вход\. Без ваших аккаунтов/)
})
test('a closed line stays closed until the reason changes or goes', () => {
  assert.deepEqual(calls(list, { kz: 'login', lf: 'login', tb: 'code' }).map((c) => c.why), ['lost'])
  assert.deepEqual(calls([a('kz', { username: 'u', login_lost: true })], { kz: 'login' }).map((c) => c.why), ['lost'])
  assert.deepEqual(stillHushed([a('kz', { username: 'u' }), a('lf')], { kz: 'login', lf: 'login' }), { lf: 'login' })
})
