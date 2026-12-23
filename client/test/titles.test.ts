import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { showTitle } from '../src/titles.ts'

test('formats go, words that only contain them stay', () => {
  assert.equal(showTitle('Дюна / Dune (2021) UHD BDRemux 2160p от TORRNADO | 4K | HDR | Dolby Vision Profile 7', 3), 'Дюна / Dune (2021) от TORRNADO')
  assert.equal(showTitle('Фильм (2020) HDR10+DV WEB-DL 1080p HEVC', 3), 'Фильм (2020)')
  assert.equal(showTitle('Фильм (2020) xhdr от HDClub', 3), 'Фильм (2020) xhdr от HDClub')
})

// Safari before 16.4 fails on a lookbehind when it reads the script: nothing of the client runs
test('no lookbehind in the source', () => {
  const walk = (d: string): string[] => readdirSync(d, { withFileTypes: true }).flatMap((e) => (e.isDirectory() ? walk(join(d, e.name)) : [join(d, e.name)]))
  const bad = walk(new URL('../src', import.meta.url).pathname).filter((f) => /\.(ts|tsx)$/.test(f) && /\(\?<[!=]/.test(readFileSync(f, 'utf8')))
  assert.deepEqual(bad, [])
})
