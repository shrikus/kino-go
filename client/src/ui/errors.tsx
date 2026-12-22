// Errors as a viewer reads them: what happened, why it may be, what to do — big; the technical words small under it.
// explain() knows the errors of starting a release (TorrServer, peers, the tracker's .torrent, the file) and of the
// server's calls; anything else keeps its own message.

import { ApiError } from '../api'
import { wayOut } from '../health'
import { NOT_SET } from '../torr'

export interface Explained {
  title: string
  text: string // what happened, in words
  hint?: string // what to do
  detail?: string // the technical message, shown small
  settings?: boolean // the fix is in Settings → TorrServer
  other?: boolean // another release is the way out
  torrServe?: boolean // TorrServe is on this box (our Android app): opening it may start TorrServer
}

// boxTorrServe: the TorrServe app is installed on this box (our Android app tells)
export function boxTorrServe(): boolean {
  const a = (window as any).AndroidJS
  if (!a || typeof a.torrServe !== 'function' || typeof a.openTorrServe !== 'function') return false
  try {
    return JSON.parse(a.torrServe()).installed >= 0
  } catch {
    return false
  }
}

// openTorrServe: the TorrServe app opened (false: it could not be)
export const openTorrServe = (): boolean => {
  try {
    return !!(window as any).AndroidJS.openTorrServe()
  } catch {
    return false
  }
}

const msg = (e: unknown) => (e instanceof Error ? e.message : String(e || ''))

export function explain(e: unknown): Explained {
  const m = msg(e)
  const status = e instanceof ApiError ? e.status : -1
  const low = m.toLowerCase()
  if (m === NOT_SET) {
    return { title: 'TorrServer не задан', text: 'Раздачи играются через TorrServer — программу, которая скачивает торрент и отдаёт видео потоком.', hint: wayOut() + (boxTorrServe() ? '. TorrServe можно поставить и на эту приставку, там же.' : '.'), settings: true }
  }
  if (status === 401 && /torrserver/.test(low)) { // TorrServer's own 401 (torr.ts says so); this server's is a lost session
    return { title: 'TorrServer просит логин и пароль', text: 'На TorrServer включена защита паролем, а здесь он не задан или неверный.', hint: 'Впишите логин и пароль в Настройках → TorrServer.', settings: true }
  }
  if (status === 401) {
    return { title: 'Нужно войти снова', text: 'Вход на этом устройстве закончился (сеанс истёк или устройство отвязали).', hint: 'Войдите снова — экран входа откроется сам.', detail: m }
  }
  if (status === 0 && /https-страницу на http/.test(m)) {
    return { title: 'Браузер не пускает к TorrServer', text: 'Страница открыта по https, а TorrServer — по http: браузер такое запрещает.', hint: 'Задайте TorrServer с адресом https (публичный адрес в Настройках → TorrServer) или смотрите из приложения.', settings: true, detail: m }
  }
  if (status === 0 && /не отвечает/.test(m)) {
    const box = boxTorrServe()
    return { title: 'TorrServer не отвечает', text: 'До TorrServer не достучаться с этого устройства: он выключен, адрес неверный или устройство в другой сети.',
      hint: box ? 'Откройте TorrServe на этой приставке — он запустит TorrServer, — вернитесь и нажмите «Ещё раз».' : 'Проверьте, что TorrServer запущен, и его адрес в Настройках → TorrServer.',
      settings: true, torrServe: box, detail: m }
  }
  if (status === 504 && /peers|пиров/.test(low)) {
    return { title: 'Нет пиров', text: 'За отведённое время не нашлось ни одного раздающего: раздача неживая, или её раздают слишком мало людей.', hint: 'Выберите раздачу с большим числом сидов (▲ справа в списке).', other: true, detail: m }
  }
  if (status === 504 && /начало/.test(m)) {
    return { title: 'Файл не загружается', text: 'Раздающие есть, но начало файла от них не приходит — скорее всего, они медленные или ушли.', hint: 'Попробуйте ещё раз или выберите другую раздачу.', other: true, detail: m }
  }
  if (/torrserver: http 5\d\d/.test(low) && /torrent|link|tracker|get/.test(low)) {
    return { title: 'TorrServer не получил торрент', text: 'Трекер не отдал файл .torrent: закончился дневной лимит скачиваний (у Kinozal — 30 в сутки), слетел вход или трекер недоступен.', hint: 'Выберите раздачу с другого трекера или попробуйте позже.', other: true, detail: m }
  }
  if (status === 404 && /torrserver/.test(low)) {
    return { title: 'Раздача пропала из TorrServer', text: 'TorrServer её уже не знает — его перезапустили или очистили.', hint: 'Нажмите «Ещё раз»: раздача добавится заново.', detail: m }
  }
  if (/мастер-база не настроена/.test(low)) {
    return { title: 'Мастер-база не настроена', text: 'Каталог фильмов, постеры и описания KinoGo берёт из мастер-базы, а она ещё не задана.', hint: 'Администратору: Настройки → Администрирование → Мастер-база (адрес kinoapi и ключ API этого сервера — ключ создаётся в kinoapi, «Управление ключами»).' }
  }
  if (/мастер-база не отвечает|^tmdb: http 5/.test(low)) {
    return { title: 'Мастер-база не отвечает', text: 'Сервер KinoGo не достучался до мастер-базы, откуда берётся каталог.', hint: 'Попробуйте позже. Если так всё время — администратору: Настройки → Администрирование → Мастер-база (её состояние и учётная запись).', detail: m }
  }
  if (/failed to fetch|networkerror|load failed/.test(low)) {
    return { title: 'Нет связи', text: 'Запрос не дошёл: пропал интернет или сервер недоступен.', hint: 'Проверьте сеть и попробуйте ещё раз.', detail: m }
  }
  // any other 5xx of TorrServer is its own (or a proxy's in front of it), not KinoGo's
  if (/^torrserver: http 5\d\d/.test(low)) {
    const gateway = /\b50[234]\b|bad gateway|gateway/.test(low.replace(/^torrserver: http 5\d\d/, ''))
    return { title: 'Ошибка TorrServer', text: gateway ? 'TorrServer (или программа, через которую он открыт) не достучался туда, откуда берёт раздачу.' : 'TorrServer не справился с раздачей.',
      hint: 'Нажмите «Ещё раз» или выберите другую раздачу. Если так с любой — перезапустите TorrServer.', other: true, detail: m }
  }
  if (status >= 500) {
    return { title: 'Ошибка на сервере', text: 'Сервер KinoGo не справился с запросом.', hint: 'Попробуйте ещё раз; если повторяется — это к администратору.', detail: m }
  }
  return { title: 'Не получилось', text: m || 'Неизвестная ошибка.' }
}

// ErrorView: an explained error as a block (the title only when it is not a window's own)
export function ErrorView({ e, title = true }: { e: unknown; title?: boolean }) {
  const x = explain(e)
  return (
    <div class="errview">
      {title ? <div class="errview__title">{x.title}</div> : null}
      <div class="errview__text">{x.text}</div>
      {x.hint ? <div class="errview__hint">{x.hint}</div> : null}
      {x.detail && x.detail !== x.text ? <div class="errview__detail">Подробности: {x.detail}</div> : null}
    </div>
  )
}
