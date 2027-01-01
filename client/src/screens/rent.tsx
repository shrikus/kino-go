// The TorrServers lent to users (modules/rent): MyRent — the viewer's own, in Настройки → TorrServer, with the free try
// and the plans while it is sold (nothing at all when it is not and they have none); RentAdminPage — the servers, the
// sale, the payments and the users' terms, in Администрирование.
import { openStart } from './start'
import { useEffect, useRef, useState } from 'preact/hooks'
import { api, type RentAdmin, type RentMe, type RentPayment, type RentPlan, type RentSale, type RentServer, type RentTerm } from '../api'
import { copyText } from '../external'
import { Button, Choice, Modal, Spinner } from '../ui/parts'
import { QR } from '../ui/qr'
import { noOpen } from '../ui/telegram'
import { inBrowser } from '../platform'
import { settings } from '../store'
import { byTorrServe, canShare, keyedURL, shareTorrServer } from '../torrserve'
import { measureLink, Param, SpeedBadges, type Ask } from './settings'

type Props = { ask: (a: Ask) => void; flash: (s: string) => void }

const DAY = 86400
const date = (at: number) => new Date(at * 1000).toLocaleDateString('ru-RU', { day: 'numeric', month: 'long', year: 'numeric' })
const daysLeft = (until: number) => Math.ceil((until - Date.now() / 1000) / DAY)
const plural = (n: number, one: string, few: string, many: string) => {
  const a = Math.abs(n) % 100, b = a % 10
  return n + ' ' + (a > 10 && a < 20 ? many : b === 1 ? one : b > 1 && b < 5 ? few : many)
}
const days = (n: number) => plural(n, 'день', 'дня', 'дней')
const speed = (mbps: number) => (mbps >= 1000 ? (mbps / 1000).toFixed(1).replace('.', ',') + ' Гбит/с' : Math.round(mbps) + ' Мбит/с')
// a plan's days as words, as the server names them (sale.go, period)
const period = (n: number) => n % 365 === 0 ? plural(n / 365, 'год', 'года', 'лет')
  : n >= 28 && n < 365 && n % 30 <= n / 30 ? plural(Math.floor(n / 30), 'месяц', 'месяца', 'месяцев') : days(n)
const price = (p: RentPlan, rub: number) => p.stars + ' ⭐' + (rub ? ' (около ' + Math.round(p.stars * rub / 10) * 10 + ' ₽)' : '')
// until when, as it is told: a try is short by itself, a term about to end is worth a word
const lasts = (until: number, trial?: boolean) => trial ? 'Тест до ' + date(until)
  : 'До ' + date(until) + ' (' + days(daysLeft(until)) + ')' + (daysLeft(until) <= 3 ? ', скоро закончится' : '')
// green while it lasts, red in its last 3 days and after; a free try is green to its end: it is a day long anyway
const tone = (until: number, trial?: boolean) => daysLeft(until) > (trial ? 0 : 3) ? 'ok' as const : 'full' as const
// Term: until when, in the colour of its state
const Term = ({ until, trial }: { until: number; trial?: boolean }) => <span class={'term--' + tone(until, trial)}>{lasts(until, trial)}</span>
const said = (e: unknown) => String((e as Error).message || e)

type Way = 'sbp' | 'crypto'

// Pay: a plan's invoice in Telegram, or (by) the payment service's page — the QR code, a button where it can open;
// waits until it is paid
function Pay({ plan, rub, by, onPaid, onClose }: { plan: RentPlan; rub: number; by?: Way; onPaid: () => void; onClose: () => void }) {
  const [order, setOrder] = useState<{ id: string; url: string; stars?: number; roubles?: number } | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    let gone = false, timer = 0
    api.rentOrder(plan.days, by).then((o) => {
      if (gone) return
      setOrder(o)
      const tick = async () => {
        try {
          const r = await api.rentOrderState(o.id)
          if (gone) return
          if (r.paid) return onPaid()
        } catch { /* the next one */ }
        if (!gone) timer = window.setTimeout(tick, 3000)
      }
      timer = window.setTimeout(tick, 3000)
    }, (e) => { if (!gone) setError(said(e)) })
    return () => { gone = true; clearTimeout(timer) }
  }, [])
  return (
    <Modal settings title={'TorrServer на ' + period(plan.days)} onClose={onClose}>
      {error ? <div class="error">{error}</div> : !order ? <Spinner /> : (
        <div class="tg">
          <QR text={order.url} size={220} />
          <div class="tg__text">
            <div><b>{by ? order.roubles + ' ₽' : price({ days: plan.days, stars: order.stars || 0 }, rub)}</b></div>
            {by ? (
              <>
                {/* the code is a link to the service's page, not the bank's own: a bank's scanner refuses it */}
                <div class="muted">{noOpen ? 'Наведите на QR-код обычную камеру телефона' : 'Нажмите «Перейти к оплате» или наведите на QR-код обычную камеру телефона'}: откроется страница оплаты.
                  {by === 'sbp' ? ' На ней выберите свой банк или отсканируйте код СБП.' : ' На ней будут сумма и адрес для перевода.'}</div>
                {by === 'sbp' ? <div><b>Этот код — не для сканера в приложении банка:</b> код СБП будет на странице оплаты.</div> : null}
              </>
            ) : (
              <div class="muted">{noOpen ? 'Наведите камеру телефона на QR-код' : 'Откройте счёт кнопкой ниже или наведите камеру телефона на QR-код'} и
                оплатите в Telegram звёздами. Если звёзд не хватает, Telegram предложит их купить.</div>
            )}
            <div class="muted">После оплаты всё включится само. {by ? 'Счёт действует полчаса' : 'Счёт действует час'}, подписка сама не продлевается.</div>
            <div class="muted">Оплачивая, вы принимаете {inBrowser ? <a href="/rent/terms" target="_blank" rel="noopener">пользовательское соглашение</a> : 'пользовательское соглашение: ' + location.host + '/rent/terms'}.</div>
          </div>
        </div>
      )}
      <div class="settings__buttons">
        {order && !noOpen ? <Button primary onClick={() => window.open(order.url, '_blank', 'noopener')}>{by ? 'Перейти к оплате' : 'Открыть Telegram'}</Button> : null}
        <Button onClick={onClose}>Закрыть</Button>
      </div>
    </Modal>
  )
}

// Ways: how to pay a plan (no onStars: they are not taken now). SBP and crypto, while they are to come (no onCard): their buttons say so, nothing is charged
function Ways({ plan, onStars, onCard, onClose }: { plan: RentPlan; onStars?: () => void; onCard?: (by: Way) => void; onClose: () => void }) {
  const [soon, setSoon] = useState('')
  return (
    <Modal settings title={'TorrServer на ' + period(plan.days) + ' — ' + plan.roubles + ' ₽'} onClose={onClose}>
      {soon ? <div class="error">Оплата временно недоступна. {soon}: этот способ скоро заработает. Деньги не списаны, сейчас можно оплатить звёздами Telegram.</div>
        : <div class="muted">Выберите способ оплаты. Доступ включится сам сразу после неё.</div>}
      <div class="settings__buttons">
        <Button primary autofocus onClick={() => (onCard ? onCard('sbp') : setSoon('СБП'))}>{'Оплатить по СБП — ' + plan.roubles + ' ₽'}</Button>
        <Button primary onClick={() => (onCard ? onCard('crypto') : setSoon('Криптовалюта'))}>{'Криптовалютой — ' + plan.roubles + ' ₽'}</Button>
        {onStars ? <Button onClick={onStars}>{'Звёздами Telegram — ' + plan.stars + ' ⭐'}</Button> : null}
        <Button onClick={onClose}>Закрыть</Button>
      </div>
    </Modal>
  )
}

export function MyRent({ ask, flash, onDevice, changed }: Props & { onDevice: boolean; changed: () => Promise<void> }) {
  const [me, setMe] = useState<RentMe | null>(null)
  const [plan, setPlan] = useState<RentPlan | null>(null) // being paid
  const [by, setBy] = useState<Way | undefined>(undefined) // not by Stars
  const [ways, setWays] = useState<RentPlan | null>(null) // chosen, how to pay is not yet
  const [picking, setPicking] = useState(false) // the server's window
  const [apps, setApps] = useState(false) // what other programs need, unfolded
  const was = useRef<boolean | undefined>(undefined) // the term ran when last asked
  useEffect(() => {
    const load = () => api.rentMe().then((x) => {
      const on = was.current === false && x.active
      was.current = x.active
      setMe(x)
      if (on) changed().catch(() => {}) // the free day started in «Как начать смотреть», over this page
    }, () => {}) // the module off: nothing to show
    load()
    window.addEventListener('kg-health', load)
    return () => window.removeEventListener('kg-health', load)
  }, [])
  const sale = me && me.sale
  if (!me || (!me.until && !sale)) return null
  const noStars = !!me.stars_off
  const cost = (p: RentPlan) => (noStars && p.roubles ? p.roubles + ' ₽' : me.card_soon && p.roubles ? p.roubles + ' ₽ или ' + p.stars + ' ⭐' : price(p, sale ? sale.rub : 0))
  const buy = sale ? (
    <>
      {sale.full ? <div class="uadmin__hint muted">{sale.full}</div> : noStars && !me.card ? (
        <div class="uadmin__hint muted">Оплата временно не работает, попробуйте позже.</div>
      ) : (
        <Param name={me.active ? 'Продлить' : 'Купить'} value={'от ' + cost(sale.plans[0])}
          descr={(noStars ? 'По СБП или криптовалютой' : me.card ? 'По СБП, криптовалютой или звёздами Telegram' : me.card_soon ? 'Звёздами Telegram, скоро — по СБП и криптовалютой' : 'Звёздами Telegram')
            + (me.active ? '. Дни прибавятся к оставшимся' : '. Заработает сразу после оплаты')}
          onClick={() => ask({
            kind: 'pick', title: me.active ? 'На сколько продлить' : 'На сколько', current: undefined,
            note: me.card ? 'Способ оплаты — на следующем шаге: СБП' + (noStars ? ' или криптовалюта' : ', криптовалюта или звёзды Telegram') : undefined,
            options: sale.plans.map((p) => ({ label: period(p.days) + ' — ' + cost(p), value: p })),
            onPick: (p: RentPlan) => {
              setBy(undefined)
              if (me.card_soon && p.roubles) setWays(p)
              else setPlan(p)
            },
          })} />
      )}
      <Param name="Описание, соглашение и поддержка" value={inBrowser ? 'Открыть' : location.host + '/rent'}
        descr={'Что входит, условия возврата, политика конфиденциальности' + (inBrowser ? '' : '. Откройте этот адрес на телефоне или компьютере')}
        onClick={() => { if (inBrowser) window.open('/rent', '_blank', 'noopener') }} />
      {ways ? <Ways plan={ways} onClose={() => setWays(null)} onStars={noStars ? undefined : () => { setPlan(ways); setWays(null) }}
        onCard={me.card ? (x) => { setBy(x); setPlan(ways); setWays(null) } : undefined} /> : null}
      {plan ? (
        <Pay plan={plan} rub={me.card_soon && plan.roubles ? 0 : sale.rub} by={by} onClose={() => setPlan(null)} onPaid={async () => {
          setPlan(null)
          flash('Оплачено, спасибо')
          try { setMe(await api.rentMe()); await changed() } catch { /* seen when the page is opened again */ }
        }} />
      ) : null}
    </>
  ) : null
  if (!me.active) {
    return (
      <>
        <div class="params__title">{me.until ? 'Арендованный TorrServer' : 'Аренда TorrServer'}</div>
        <div class="uadmin__hint muted">{me.until ? 'Аренда закончилась ' + date(me.until) + '.' + (sale ? '' : ' Продлить её может администратор')
          : 'Нет своего TorrServer? Смотрите через наш: ставить и настраивать ничего не нужно, он включится на всех ваших устройствах.'}</div>
        {sale && sale.try_days && !sale.full ? (
          <Param name="Попробовать бесплатно" value={days(sale.try_days)} descr="Один раз, без оплаты"
            onClick={() => openStart()} />
        ) : null}
        {buy}
      </>
    )
  }
  const save = async (body: Parameters<typeof api.setRentMe>[0], done: string) => {
    try {
      setMe(await api.setRentMe(body))
      await changed()
      flash(done)
    } catch (e) {
      flash(said(e))
    }
  }
  const copy = (what: string, text: string) => copyText(text).then((ok) => flash(ok ? what + ': скопировано' : text))
  const servers = me.servers || []
  const on = servers.find((x) => x.id === me.server)
  const link = me.url && me.password ? keyedURL(me.url, me.password) : ''
  const connect = (outside: boolean) => {
    if (outside) {
      settings.set({ tsClient: 'app' })
      window.dispatchEvent(new Event('kg-health'))
    }
    if (!shareTorrServer('KinoGo — ' + (on ? on.name : 'аренда'), link)) flash('Не удалось открыть TorrServe')
  }
  return (
    <>
      <div class="params__title">Арендованный TorrServer</div>
      <Param name="Смотреть через него" value={!!me.use}
        descr={<><Term until={me.until!} trial={me.trial} />{' · видео одновременно: ' + me.streams + ', из разных мест: ' + me.ips
          + (onDevice ? ' · на этом устройстве задан свой TorrServer, он важнее' : '')}</>}
        onClick={() => save({ use: !me.use }, me.use ? 'Арендованный выключен' : 'Теперь арендованный TorrServer')} />
      {buy}
      {servers.length > 1 ? (
        <Param name="Сервер" value={(on ? on.name : '—') + (me.auto ? ' (выбран сам)' : '')} descr="Если выбранный не отвечает, берётся другой"
          onClick={() => setPicking(true)} />
      ) : null}
      {picking ? <ServerPick me={me} onClose={() => setPicking(false)} onPick={(id) => { setPicking(false); save({ server: id }, 'Сервер выбран') }} /> : null}
      {me.login && me.password && me.url ? (
        <Param name="Смотреть в другой программе" value={apps ? 'Свернуть' : 'Показать'} descr="Адрес, логин и пароль для TorrServe и других. В самом KinoGo ничего вводить не нужно"
          onClick={() => setApps(!apps)} />
      ) : null}
      {apps && me.login && me.password && me.url ? (
        <>
          {canShare() ? (
            <Param name="Подключить приложение TorrServe" value={byTorrServe() ? 'Раздачи открывает TorrServe' : undefined}
              descr="Передать этот сервер в TorrServe на приставке. После смены сервера или адреса подключите заново"
              onClick={() => ask({
                kind: 'pick', title: 'Подключить TorrServe', current: undefined, confirm: true,
                note: 'Откроется TorrServe. Нажмите в нём на адрес сервера вверху слева, в списке выберите «KinoGo — ' + (on ? on.name : 'аренда')
                  + '» и нажмите «Применить». Сервер виден в списке 5 минут или пока вы не вернётесь в KinoGo.',
                options: [
                  { label: 'Подключить и смотреть через TorrServe', value: 'app' },
                  { label: 'Только подключить', value: 'link' },
                ],
                onPick: (v: string) => connect(v === 'app'),
              })} />
          ) : null}
          <Param name="Адрес для TorrServe" value={link} descr="Введите его в приложении вместо адреса сервера, логин и пароль оставьте пустыми. Никому не показывайте: внутри ваш ключ"
            onClick={() => copy('Адрес', link)} />
          <Param name="Адрес, логин и пароль отдельно" value="Показать" descr="Для программ, которые спрашивают их по одному"
            onClick={() => ask({
              kind: 'pick', title: 'Адрес, логин и пароль', note: 'Нажмите, чтобы скопировать', current: undefined,
              options: [['Адрес', me.url!], ['Логин', me.login!], ['Пароль', me.password!]].map(([what, text]) => ({ label: what + ': ' + text, value: [what, text] })),
              onPick: ([what, text]: string[]) => copy(what, text),
            })} />
          <Param name="Сменить адрес и пароль" descr="Если их узнал кто-то ещё. Прежние перестанут работать: в TorrServe введите новый адрес, KinoGo возьмёт его сам"
            onClick={() => ask({
              kind: 'pick', title: 'Сменить адрес и пароль арендованного TorrServer?', note: 'Идущий сейчас просмотр прервётся',
              options: [{ label: 'Сменить', value: true }, { label: 'Отмена', value: false }], current: false, confirm: true,
              onPick: (yes: boolean) => { if (yes) save({ new_password: true }, 'Адрес новый: заработает в течение минуты') },
            })} />
        </>
      ) : null}
    </>
  )
}

// ServerPick: which rented server to watch through; each one's speed is measured from this device, along the video's way
function ServerPick({ me, onPick, onClose }: { me: RentMe; onPick: (id: number) => void; onClose: () => void }) {
  const servers = me.servers || []
  const [got, setGot] = useState<Record<number, number | string>>({})
  const [now, setNow] = useState(0) // the one being measured
  const stop = useRef<AbortController | null>(null)
  const gone = useRef(false)
  useEffect(() => () => { gone.current = true; stop.current?.abort() }, [])
  const can = !!me.login && !!me.password && servers.some((x) => x.up && x.url)
  const measure = async () => {
    if (now) return
    setGot({})
    // one after another: together they would share this device's link
    for (const x of servers) {
      if (!x.up || !x.url) continue
      setNow(x.id)
      stop.current = new AbortController()
      const v = await measureLink(x.url, 'Basic ' + btoa(me.login + ':' + me.password), stop.current)
      if (gone.current) return
      setGot((g) => ({ ...g, [x.id]: v }))
    }
    setNow(0)
  }
  const current = me.auto ? 0 : me.server
  const note = (x: { id: number; up: boolean }) => {
    const v = got[x.id]
    return !x.up ? ' · не отвечает' : now === x.id ? ' · замеряю…' : typeof v === 'number' ? ' · ' + (v < 10 ? v.toFixed(1).replace('.', ',') + ' Мбит/с' : speed(v)) : v ? ' · ' + v : ''
  }
  return (
    <Modal settings title="Сервер" onClose={onClose}>
      <div class="choices">
      <Choice on={!current} onClick={() => onPick(0)}>Выбирать автоматически</Choice>
      {servers.map((x) => (
        <Choice key={x.id} on={x.id === current} onClick={() => onPick(x.id)}
          extra={typeof got[x.id] === 'number' ? <SpeedBadges mbps={got[x.id] as number} /> : undefined}>{x.name + note(x)}</Choice>
      ))}
      </div>
      {can ? (
        <>
          <div class="muted">Скорость от сервера до этого устройства. Замер идёт несколько секунд на каждый сервер; видео на это время лучше остановить</div>
          <div class="settings__buttons"><Button onClick={measure}>{now ? 'Замеряю…' : Object.keys(got).length ? 'Замерить ещё раз' : 'Замерить скорость'}</Button></div>
        </>
      ) : null}
    </Modal>
  )
}

const terms = [{ label: '1 день (попробовать)', value: 1 }, { label: '1 месяц', value: 30 }, { label: '3 месяца', value: 91 },
  { label: '6 месяцев', value: 182 }, { label: '1 год', value: 365 }]

export function RentAdminPage({ ask, flash }: Props) {
  const [a, setA] = useState<RentAdmin | null>(null)
  const [users, setUsers] = useState<string[]>([])
  const [error, setError] = useState('')
  const [key, setKey] = useState<{ name: string; key: string } | null>(null) // shown once
  const [showPast, setShowPast] = useState(false) // the ended terms, folded
  const load = () => api.rentAdmin().then((x) => { setA(x); setError('') },
    (e) => setError(e.status === 404 ? 'Модуль аренды выключен в конфиге сервера' : said(e)))
  useEffect(() => {
    load()
    api.users().then((r) => setUsers(r.users.map((u) => u.name)), () => {})
    const t = window.setInterval(load, 15000)
    return () => clearInterval(t)
  }, [])
  if (!a) return <div class="params">{error ? <div class="uadmin__hint muted">{error}</div> : <Spinner />}</div>

  const run = async (p: Promise<unknown>, done: string) => {
    try {
      await p
      await load()
      flash(done)
    } catch (e) {
      flash(said(e))
    }
  }
  const pick = (title: string, options: { label: string; value: any }[], onPick: (v: any) => void, note?: string) =>
    ask({ kind: 'pick', title, note, options, current: undefined, onPick })
  const sure = (title: string, yes: string, note: string, then: () => void) =>
    ask({ kind: 'pick', title, note, options: [{ label: yes, value: true }, { label: 'Отмена', value: false }], current: false, confirm: true, onPick: (v: boolean) => { if (v) then() } })

  const server = (s: RentServer) => pick(s.name, [
    { label: s.on ? 'Выключить' : 'Включить', value: 'on' }, { label: 'Название', value: 'name' }, { label: 'Адрес', value: 'url' },
    { label: 'Новый ключ', value: 'key' }, { label: 'Убрать сервер', value: 'drop' },
  ], (v) => {
    if (v === 'on') run(api.rentSetServer(s.id, { on: !s.on }), s.on ? 'Сервер выключен' : 'Сервер включён')
    if (v === 'name' || v === 'url') {
      ask({
        kind: 'input', title: v === 'name' ? 'Название сервера' : 'Адрес сервера', value: s[v as 'name' | 'url'],
        hint: v === 'name' ? 'Его видят пользователи: «Москва», «Европа»' : 'https://ts1.example.com',
        onSave: async (x) => { try { await api.rentSetServer(s.id, { [v]: x }); await load() } catch (e) { return said(e) } },
      })
    }
    if (v === 'key') {
      sure('Новый ключ для «' + s.name + '»?', 'Выдать новый', 'Старый перестанет действовать: впишите новый в .env на сервере', () =>
        run(api.rentSetServer(s.id, { new_key: true }).then((r) => setKey({ name: s.name, key: r.key || '' })), 'Ключ новый'))
    }
    if (v === 'drop') sure('Убрать «' + s.name + '»?', 'Убрать', 'Те, кто на нём, перейдут на другой сервер', () => run(api.rentDropServer(s.id), 'Сервер убран'))
  }, s.url)

  const give = (user: string) => pick('Срок для ' + user, terms, (d: number) => run(api.rentTerm(user, { days: d }), 'Аренда выдана: ' + user))
  const term = (t: RentTerm) => pick(t.user, [
    { label: 'Продлить', value: 'more' }, { label: 'Видео одновременно: ' + t.streams, value: 'streams' },
    { label: 'Из разных мест: ' + t.ips, value: 'ips' }, { label: 'Закончить сейчас', value: 'end' },
  ], (v) => {
    if (v === 'more') give(t.user)
    if (v === 'streams' || v === 'ips') {
      ask({
        kind: 'input', title: v === 'streams' ? 'Видео одновременно' : 'Из разных мест одновременно', value: String(t[v as 'streams' | 'ips']), hint: 'От 1 до 100',
        onSave: async (x) => { try { await api.rentTerm(t.user, { [v]: Number(x) || 0 }); await load() } catch (e) { return said(e) } },
      })
    }
    if (v === 'end') sure('Закончить аренду ' + t.user + '?', 'Закончить', 'Просмотр прервётся, логин и пароль удалятся, оставшийся срок пропадёт', () => run(api.rentEnd(t.user), 'Аренда закончена'))
  })

  const sale = a.sale
  const byStars = a.bot && !sale.no_stars, byCard = a.rolly.on && a.rolly.key && a.rolly.secret // what takes the money now
  const setSale = (body: Partial<RentSale>, done: string) => run(api.rentSale(body), done)
  const number = (title: string, value: number, hint: string, save: (n: number) => Partial<RentSale>) => ask({
    kind: 'input', title, value: String(value), hint,
    onSave: async (v) => {
      const n = Number(v.trim().replace(',', '.'))
      if (!v.trim() || !isFinite(n)) return 'Нужно число'
      try { await api.rentSale(save(n)); await load() } catch (e) { return said(e) }
    },
  })
  const rolly = (field: 'key' | 'secret', title: string) => ask({
    kind: 'input', title, value: '', hint: 'Пусто — стереть',
    onSave: async (v) => { try { await api.rentRolly({ [field]: v.trim() }); await load() } catch (e) { return said(e) } },
  })
  // «30=150=300, 91=450=900»: days = Stars = roubles (these may be left out: by the price of a Star)
  const plans = () => ask({
    kind: 'input', title: 'Тарифы', value: sale.plans.map((p) => p.days + '=' + p.stars + (p.roubles ? '=' + p.roubles : '')).join(', '), hint: 'Дни=звёзды=рубли через запятую: 30=150=300, 91=450=900. Рубли можно не писать',
    onSave: async (v) => {
      const list = v.split(/[,;]/).map((x) => x.trim()).filter(Boolean).map((x) => /^(\d+)\s*=\s*(\d+)(?:\s*=\s*(\d+))?$/.exec(x))
      if (!list.length || list.some((x) => !x)) return 'Напишите так: 30=150=300, 91=450=900'
      try { await api.rentSale({ plans: list.map((x) => ({ days: Number(x![1]), stars: Number(x![2]), roubles: Number(x![3] || 0) })) }); await load() } catch (e) { return said(e) }
    },
  })
  // the payments and the refunds as they happened, each a line of its own, the last one first
  const deeds = a.payments.flatMap((p) => [{ p, back: false, at: p.at }, ...(p.refunded ? [{ p, back: true, at: p.refunded }] : [])])
    .sort((x, y) => y.at - x.at || Number(y.back) - Number(x.back))
  const payment = (p: RentPayment) => {
    if (p.refunded) return
    if (p.roubles) return flash('Верните деньги в кабинете RollyPay: дни снимутся сами')
    sure('Вернуть ' + p.stars + ' ⭐?', 'Вернуть', p.user + ', ' + period(p.days) + '. Звёзды вернутся тому, кто платил (' + p.name + '), а неиспользованные дни этой оплаты снимутся', () =>
      run(api.rentRefund(p.charge), 'Звёзды возвращены'))
  }
  const cert = (s: RentServer) => !s.on || !s.cert ? '' : s.cert.error ? ' · ' + s.cert.error
    : ' · сертификат до ' + date(s.cert.until!) + (s.cert.soon ? ' и не продлился сам' : '')

  // the ones to end soonest first; the ended ones apart, the latest first (kept: they had their try, and their login)
  const now = a.terms.filter((t) => daysLeft(t.until) > 0).sort((x, y) => x.until - y.until)
  const past = a.terms.filter((t) => daysLeft(t.until) <= 0).sort((x, y) => y.until - x.until)
  const free = users.filter((u) => !now.some((t) => t.user === u))
  return (
    <div class="params">
      <div class="params__title">Серверы</div>
      <div class="uadmin__hint muted">Отдельные машины с TorrServer, которыми пользуются те, кто купил срок или получил его от вас. Как поставить — docs/rent.md в репозитории KinoGo.
        IP сервера виден в раздачах: не ставьте его на машину с самим KinoGo.</div>
      {a.servers.map((s) => (
        <Param key={s.id} name={s.name} warn={s.on && (!s.up || !!(s.cert && (s.cert.error || s.cert.soon)))}
          value={!s.on ? 'выключен' : s.up ? (s.cert && s.cert.error ? 'https не работает' : s.cert && s.cert.soon ? 'сертификат кончается' : 'работает') : !s.seen ? 'ещё не выходил на связь' : s.report && !s.report.up ? 'TorrServer не отвечает' : 'не на связи'}
          descr={s.url.replace('https://', '') + (s.up && s.report ? ' · видео: ' + s.report.videos + ', зрителей: ' + s.report.users + ', отдаёт ' + speed(s.report.mbps) : '')
            + (!s.up && s.seen ? ' · последний раз ' + new Date(s.seen * 1000).toLocaleString('ru-RU') : '') + cert(s)}
          onClick={() => server(s)} />
      ))}
      <Param name="Добавить сервер" descr="Дадим ключ, его нужно вписать в .env на сервере"
        onClick={() => ask({
          kind: 'input', title: 'Адрес сервера', value: '', hint: 'https://ts1.example.com — имя уже указывает на сервер',
          onSave: async (v) => {
            try {
              const r = await api.rentAddServer({ url: v })
              setKey({ name: v, key: r.key })
              await load()
            } catch (e) {
              return said(e)
            }
          },
        })} />
      {key ? (
        <Param name={'Ключ (KINO_KEY) для ' + key.name} value="Скопировать" descr={key.key + ' · больше он не покажется'}
          onClick={() => copyText(key.key).then((ok) => flash(ok ? 'Ключ скопирован' : 'Не скопировалось: перепишите вручную'))} />
      ) : null}
      <div class="params__title">Продажа</div>
      <Param name="Продавать" value={sale.on}
        descr={byStars || byCard ? 'Принимаем: ' + [byCard ? 'СБП и криптовалюту' : '', byStars ? 'звёзды Telegram' : ''].filter(Boolean).join(', ') + '. Дни прибавляются сами'
          : 'Платить сейчас нечем: включите ниже СБП и криптовалюту или звёзды Telegram'}
        onClick={() => setSale({ on: !sale.on }, sale.on ? 'Продажа выключена' : 'Продажа включена')} />
      <Param name="Тарифы" value="Изменить" descr={sale.plans.map((p) => period(p.days) + ' — ' + p.stars + ' ⭐' + (p.roubles ? ' / ' + p.roubles + ' ₽' : '')).join(' · ')} onClick={plans} />
      <Param name="Бесплатный тест" value={sale.try_days ? days(sale.try_days) : 'Нет'} descr="Один раз каждому пользователю"
        onClick={() => number('Бесплатный тест, дней', sale.try_days, '0 — без теста', (n) => ({ try_days: Math.round(n) }))} />
      <Param name="Мест на сервер" value={sale.seats ? String(sale.seats) : 'Без ограничения'} descr="Когда всё занято, новым не продаём; продлить можно всегда"
        onClick={() => number('Мест на один сервер', sale.seats, '0 — без ограничения', (n) => ({ seats: Math.round(n) }))} />
      <Param name="Оплата вперёд" value={sale.ahead ? 'не больше ' + (sale.ahead === 91 ? '3 месяцев' : days(sale.ahead)) : 'Без ограничения'} descr="На сколько всего можно оплатить; продлить на весь срок можно за неделю до конца"
        onClick={() => number('Оплата вперёд, дней', sale.ahead, '91 — три месяца, 0 — без ограничения. Не меньше самого длинного тарифа', (n) => ({ ahead: Math.round(n) }))} />
      <Param name="Рублей за звезду" value={sale.rub ? String(sale.rub).replace('.', ',') : 'Не показывать'} descr="Для подписи «около 300 ₽» рядом со звёздами. У тарифов с ценой в рублях показывается она, а не эта"
        onClick={() => number('Рублей за звезду', sale.rub, '0 — рубли не показывать', (n) => ({ rub: n }))} />
      <div class="params__title">Звёзды Telegram — через бота</div>
      <Param name="Принимать звёзды" value={!sale.no_stars}
        descr={!a.bot ? 'Бот сервера сейчас не работает, поэтому звёзды не предлагаются: Администрирование → Telegram-бот' : sale.no_stars ? 'Ни сайт, ни бот не предлагают звёзды' : 'Счёт выставляет бот, на сайте и в самом Telegram'}
        onClick={() => setSale({ no_stars: !sale.no_stars }, sale.no_stars ? 'Оплата звёздами включена' : 'Оплата звёздами выключена')} />
      <div class="params__title">СБП и криптовалюта — RollyPay</div>
      <Param name="Принимать оплату" value={a.rolly.on}
        descr={!a.rolly.key || !a.rolly.secret ? 'Впишите ниже API-ключ и секрет подписи кассы' : a.rolly.tested ? 'Связь проверена ' + new Date(a.rolly.tested * 1000).toLocaleString('ru-RU') : 'Ключи есть, связь ещё не проверена: сделайте тестовый платёж'}
        onClick={() => run(api.rentRolly({ on: !a.rolly.on }), a.rolly.on ? 'Оплата в рублях выключена' : 'Оплата в рублях включена')} />
      <Param name="Callback URL" value="Скопировать" descr={location.origin + '/api/rent/rollypay · впишите в настройках кассы'}
        onClick={() => copyText(location.origin + '/api/rent/rollypay').then((ok) => flash(ok ? 'Адрес скопирован' : 'Не скопировалось: перепишите вручную'))} />
      <Param name="API-ключ" value={a.rolly.key ? 'Есть' : 'Нет'} descr="Касса → api_key. После сохранения не показывается"
        onClick={() => rolly('key', 'API-ключ RollyPay')} />
      <Param name="Секрет подписи" value={a.rolly.secret ? 'Есть' : 'Нет'} descr="Касса → signing_secret. Им проверяется, что об оплате сообщил сам RollyPay"
        onClick={() => rolly('secret', 'Секрет подписи RollyPay')} />
      {a.rolly.key && a.rolly.secret ? (
        <Param name="Тестовый платёж" value="Открыть" descr="Без денег. На странице нажмите «Симулировать успешную оплату»: здесь появится время проверки"
          onClick={() => run(api.rentRollyTest().then((r) => ask({ kind: 'pick', title: 'Тестовый платёж', note: r.url, current: undefined,
            options: [{ label: 'Открыть страницу оплаты', value: true }], onPick: () => { window.open(r.url, '_blank', 'noopener') } })), 'Тестовый платёж создан')} />
      ) : null}
      {/* the payments work: there is nothing to announce */}
      {a.rolly.on && a.rolly.key && a.rolly.secret ? null : (
        <Param name="Пометка «скоро»" value={!!sale.card_soon} descr="Цены в рублях и пометка на странице /rent и в боте. Нужна, пока оплата в рублях не включена"
          onClick={() => setSale({ card_soon: !sale.card_soon }, sale.card_soon ? 'Пометка убрана' : 'Пометка показана')} />
      )}
      <Param name="Проверочное слово" value={sale.word || 'Нет'} descr="Платёжная система просит слово на сайте, чтобы убедиться, что он ваш. Видно внизу главной и страниц аренды, после проверки сотрите"
        onClick={() => ask({ kind: 'input', title: 'Проверочное слово', value: sale.word || '', hint: 'Пусто — не показывать',
          onSave: (v) => setSale({ word: v.trim() }, v.trim() ? 'Слово показано на сайте' : 'Слово убрано') })} />
      <div class="params__title">Оплаты</div>
      <div class="uadmin__hint muted">За 30 дней: {a.month} ⭐{a.month_roubles ? ' и ' + a.month_roubles + ' ₽' : ''}. {a.payments.length ? 'Нажмите на оплату, чтобы вернуть звёзды; рубли возвращаются в кабинете RollyPay' : 'Оплат пока нет'}</div>
      {deeds.map(({ p, back, at }) => (
        <Param key={p.charge + back} name={p.user} value={(back ? '−' : '+') + (p.roubles ? p.roubles + ' ₽' : p.stars + ' ⭐')} tone={back ? 'full' : 'ok'}
          descr={new Date(at * 1000).toLocaleString('ru-RU') + (back ? ' · возврат, снято: ' : ' · оплата, добавлено: ') + period(p.days)
            + (p.name ? ' · ' + (back ? 'вернули ' : 'платил ') + p.name : '') + (!back && p.refunded ? ' · позже возвращена' : '')} onClick={() => payment(p)} />
      ))}
      <div class="params__title">У кого аренда</div>
      {!now.length ? <div class="uadmin__hint muted">Сейчас ни у кого</div> : now.map((t) => {
        const on = a.servers.find((s) => s.id === t.server)
        return (
          <Param key={t.user} name={t.user} value={t.trial ? 'тест' : days(daysLeft(t.until))} tone={tone(t.until, t.trial)}
            descr={<><Term until={t.until} trial={t.trial} />{' · видео: ' + t.streams + ', мест: ' + t.ips + (!t.use ? ' · смотрит через свой' : on ? ' · ' + on.name : '')}</>}
            onClick={() => term(t)} />
        )
      })}
      {a.servers.length ? (
        <Param name="Дать аренду" descr={free.length ? 'Выберите пользователя и срок' : 'У всех уже есть'}
          onClick={() => { if (free.length) pick('Кому', free.map((u) => ({ label: u, value: u })), give) }} />
      ) : null}
      {past.length ? (
        <Param name={'Закончилась: ' + past.length} value={showPast ? 'Свернуть' : 'Показать'} descr="Доступа у них нет и мест они не занимают. Нажмите на имя, чтобы выдать новый срок"
          onClick={() => setShowPast(!showPast)} />
      ) : null}
      {showPast ? past.map((t) => (
        <Param key={'past ' + t.user} name={t.user} value={t.trial ? 'был тест' : 'была аренда'} descr={'До ' + date(t.until)} onClick={() => give(t.user)} />
      )) : null}
    </div>
  )
}
