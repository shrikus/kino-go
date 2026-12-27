// Builds KinoGo/avatar.js: the users' pictures' drawing (client/src/ui/avatar-draw.ts) in one file for the app's
// JavaScriptCore. Run after client's `npm ci`: node appletv/make-avatar.mjs
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { createRequire } from 'node:module'
import { pathToFileURL } from 'node:url'

const here = import.meta.dirname, client = path.join(here, '../client')
const { build } = await import(pathToFileURL(createRequire(client + '/x.js').resolve('vite')).href)
const entry = path.join(client, 'avatar-entry.js'), out = fs.mkdtempSync(path.join(os.tmpdir(), 'avatar-'))
fs.writeFileSync(entry, `import { createAvatar } from '@dicebear/core'
import * as avataaars from '@dicebear/avataaars'
globalThis.avatar = (seed) => createAvatar(avataaars, { seed, radius: 50, backgroundColor: ['b6e3f4', 'c0aede', 'd1d4f9', 'ffd5dc', 'ffdfbf', 'f2c230'] }).toString()
`)
try {
  await build({ root: client, configFile: false, publicDir: false, logLevel: 'warn', build: { outDir: out, emptyOutDir: true, lib: { entry, formats: ['iife'], name: 'x', fileName: () => 'avatar.js' } } })
  fs.copyFileSync(path.join(out, 'avatar.js'), path.join(here, 'KinoGo/avatar.js'))
} finally {
  fs.rmSync(entry)
  fs.rmSync(out, { recursive: true })
}
