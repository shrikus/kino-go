// Radio: the server's stations (Settings → Радио) as a grid of logos, by genre; OK plays one, OK on the playing one
// stops it. It plays on in the other screens (radio.ts, the bar at the bottom).
import { useAmbient } from '../ui/ambient'
import { useEffect, useState } from 'preact/hooks'
import { api, type RadioStation } from '../api'
import { radio } from '../radio'
import { Spinner } from '../ui/parts'
import { ErrorView } from '../ui/errors'
import { IconMute, IconNext, IconPrev, IconVolume } from '../ui/icons'

export function Radio({ active }: { active: boolean }) {
  useAmbient(active, true) // no frame of its own: the frame behind stays (the screen it was opened from), as in Settings
  const [list, setList] = useState<{ stations: RadioStation[]; genres: string[]; off?: boolean } | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [genre, setGenre] = useState('')
  const [, redraw] = useState(0)
  useEffect(() => {
    if (!active) return
    api.radioStations().then((r) => { setList(r); radio.setList(r.stations) }, setError)
  }, [active])
  useEffect(() => {
    const on = () => redraw((n) => n + 1)
    window.addEventListener('kg-radio', on)
    return () => window.removeEventListener('kg-radio', on)
  }, [])
  if (error) return <div class="page"><ErrorView e={error} /></div>
  if (!list) return <div class="page"><Spinner /></div>
  const playing = radio.station()
  const shown = genre ? list.stations.filter((s) => (s.genres || []).includes(genre)) : list.stations
  return (
    <div class="page radio">
      <h1 class="page__title">Радио</h1>
      {!list.stations.length ? (
        <div class="muted">{list.off ? 'Радио для вас выключено: его включает администратор (Настройки → Администрирование → Пользователи).'
          : 'Станций пока нет: администратор загружает их список в «Настройки → Администрирование → Радио сервера» (файл JSON).'}</div>
      ) : null}
      {list.genres.length ? (
        <div class="tabsrow radio__genres" data-line>
          {['', ...list.genres].map((g) => (
            <button key={g || 'all'} class={'tab' + (g === genre ? ' tab--on' : '')} data-f tabIndex={-1} onClick={() => setGenre(g)}>
              {g || 'Все'}
            </button>
          ))}
        </div>
      ) : null}
      <div class="radio__grid">
        {shown.map((s, i) => {
          const on = playing && playing.id === s.id
          return (
            <button key={s.id} class={'radio__st' + (on ? ' radio__st--on' : '')} data-f tabIndex={-1}
              data-autofocus={(playing ? on : i === 0) ? '' : undefined}
              onClick={() => (on ? radio.stop() : radio.play(s))}>
              <span class="radio__logo">{s.logo ? <img src={s.logo} alt="" decoding="async" /> : <span class="radio__noimg">{s.title}</span>}</span>
              {/* the one playing: an equaliser in its corner, its name in the accent — no frame (the focus has the frame) */}
              {on && radio.state() !== 'error' && radio.state() !== 'loading' ? <span class="radio__eq" aria-hidden="true"><i /><i /><i /></span> : null}
              <span class="radio__title">{on ? (radio.state() === 'error' ? '⚠ ' : radio.state() === 'loading' ? '… ' : '') : ''}{s.title}</span>
              {s.tooltip ? <span class="radio__tip">{s.tooltip}</span> : null}
            </button>
          )
        })}
      </div>
    </div>
  )
}

// RadioBar: what plays, along the bottom over every screen — the previous and the next station, stop, the volume (a
// mouse's; the remote has the channel keys, OK on the station in Радио stops it: the bar is not on its way)
export function RadioBar() {
  const [, redraw] = useState(0)
  useEffect(() => {
    const on = () => redraw((n) => n + 1)
    window.addEventListener('kg-radio', on)
    return () => window.removeEventListener('kg-radio', on)
  }, [])
  const s = radio.station()
  if (!s) return null
  const st = radio.state()
  const v = radio.volume()
  return (
    <div class="radiobar">
      <div class="radiobar__now">
        {s.logo ? <img src={s.logo} alt="" /> : null}
        <span class="radiobar__title">{s.title}</span>
        <span class="radiobar__state">{st === 'loading' ? 'подключаюсь…' : st === 'error' ? 'не играет' : s.tooltip || 'играет'}</span>
      </div>
      <div class="radiobar__ctl">
        <button class="radiobar__btn" tabIndex={-1} onClick={() => radio.step(-1)} title="Предыдущая станция (канал вниз)"><IconPrev /></button>
        <button class="radiobar__btn radiobar__btn--main" tabIndex={-1} onClick={() => radio.stop()} title="Выключить">■</button>
        <button class="radiobar__btn" tabIndex={-1} onClick={() => radio.step(1)} title="Следующая станция (канал вверх)"><IconNext /></button>
      </div>
      <div class="radiobar__vol" title={'Громкость ' + Math.round(v * 100) + '%'}>
        <button class="radiobar__btn" tabIndex={-1} onClick={() => radio.setVolume(v > 0 ? 0 : 1)}>{v > 0 ? <IconVolume /> : <IconMute />}</button>
        <input type="range" min={0} max={100} value={Math.round(v * 100)} tabIndex={-1}
          onInput={(e) => radio.setVolume(Number((e.target as HTMLInputElement).value) / 100)} />
      </div>
    </div>
  )
}
