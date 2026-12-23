import { test } from 'node:test'
import assert from 'node:assert/strict'
import { withUnlisted } from '../src/menu.ts'

test('what was not listed keeps its place after the item before it', () => {
  assert.deepEqual(withUnlisted(['b', 'a', 'd'], ['x', 'a', 'y', 'z', 'b', 'd']), ['x', 'b', 'a', 'y', 'z', 'd'])
  assert.deepEqual(withUnlisted(['a', 'b'], ['a', 'b']), ['a', 'b'])
})
