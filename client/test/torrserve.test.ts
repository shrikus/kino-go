import { test } from 'node:test'
import assert from 'node:assert/strict'
import { browser } from './browser.ts'

test('a box that plays by the TorrServe app needs no TorrServer; the app gone, it does again', async () => {
  const { window } = browser({})
  const { settings } = await import('../src/store.ts')
  const { byTorrServe } = await import('../src/torrserve.ts')
  let installed = 141
  settings.set({ tsClient: 'app' })
  assert.equal(byTorrServe(), false) // not our app: a browser
  window.AndroidJS = { torrServe: () => JSON.stringify({ installed }), openTorrServe: () => true }
  assert.equal(byTorrServe(), true)
  installed = -1
  assert.equal(byTorrServe(), false) // removed from the box
  installed = 141
  settings.set({ tsClient: 'inner' })
  assert.equal(byTorrServe(), false)
})
