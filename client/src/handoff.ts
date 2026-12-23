// handOff: «Клиент TorrServer» set to the TorrServe app (Settings → TorrServer, our Android app with TorrServe on the
// box): a release about to be played goes to that app, as Lampa did — its own window (seeds, speed, preload), its file
// list, its player. Our player is not opened at all: the viewer stays where they started it (the releases, the card)
// and comes back there. false: ours plays it.
import { img } from './api'
import { radio } from './radio'
import type { Launch } from './router'
import { history, settings } from './store'
import { torrentLink } from './torr'
import { boxTorrServe } from './ui/errors'

export function handOff(launch: Launch): boolean {
  const { item, release, season, episode } = launch
  const link = torrentLink(release)
  if (settings.get().tsClient !== 'app' || !link || !boxTorrServe()) return false
  radio.stop() // a film: the radio stops
  const where = episode ? `${season ? 'Сезон ' + season + ', ' : ''}серия ${episode}` : ''
  const title = item.title + (where ? ' — ' + where : '')
  if (item.id) history.add(item, season, episode, { release, hash: release.hash || launch.hash || '', file: launch.file || 0, outside: true })
  location.href = 'intent:' + link + '#Intent;' + (/^magnet:/i.test(link) ? '' : 'type=application/x-bittorrent;') +
    'package=ru.yourok.torrserve;S.title=' + encodeURIComponent(title) + ';S.poster=' + encodeURIComponent(img('w342', item.poster)) + ';end'
  return true
}
