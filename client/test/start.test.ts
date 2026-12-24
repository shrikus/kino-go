import { test } from 'node:test'
import assert from 'node:assert/strict'
import { tryState } from '../src/start.ts'

test('the free day is offered to whom it is there for', () => {
  const on = { on: true, try: '1 день' }, me = { guest: false }, sale = { plans: [], rub: 2, full: '' }
  assert.equal(tryState(null, null), 'no')
  assert.equal(tryState({ on: false }, null, me), 'no')
  assert.equal(tryState(on, null), 'login')
  assert.equal(tryState(on, null, { guest: true }), 'login')
  assert.equal(tryState(on, null, { guest: false, kids: true }), 'no')
  assert.equal(tryState(on, { active: false, sale: { ...sale, try_days: 1 } }, me), 'try')
  assert.equal(tryState(on, { active: false, sale }, me), 'used')
  assert.equal(tryState(on, { active: false, sale: { ...sale, try_days: 1, full: 'мест нет' } }, me), 'full')
  assert.equal(tryState(on, { active: true, sale }, me), 'active')
})
