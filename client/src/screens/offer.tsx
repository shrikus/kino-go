// The rental in a browser, while TorrServer is for rent here. On the login page: a line with the prices at the top, the
// plans behind its button, the papers and the support at the foot. After the login: the foot of the side menu; the
// support stays there while nothing is sold too (on: false, the bot's name).
import { createPortal } from 'preact/compat'
import { useEffect, useState } from 'preact/hooks'
import { api, type RentOffer } from '../api'
import { enterScreen } from '../nav'
import { inBrowser } from '../platform'
import { settings } from '../store'
import { IconHelp, IconPlans } from '../ui/icons'
import { Button, Modal } from '../ui/parts'
import { TryButton, useWays } from './start'

export function useOffer(on: boolean): RentOffer | null {
  const [rent, setRent] = useState<RentOffer | null>(null)
  useEffect(() => { if (inBrowser && on) api.rentOffer().then((x) => { if (x.on || x.bot) setRent(x) }, () => {}) }, [on])
  return on ? rent : null
}

function Plans({ rent, onClose, onLogin }: { rent: RentOffer; onClose: () => void; onLogin?: () => void }) {
  const ways = useWays()
  const [done, setDone] = useState(false)
  const free = !!ways && !!rent.try && (ways.state === 'try' || ways.state === 'login') // not told of a day they had
  return (
    <Modal title="Тарифы" onClose={onClose}>
      <div class="muted">Здесь вы выбираете фильм, а показывает его TorrServer — отдельная программа. Можно бесплатно поставить свою, а можно
        смотреть через нашу: она уже настроена и всегда включена, ставить ничего не нужно.</div>
      {done ? <div class="offer-try"><b>Готово, можно смотреть</b><div>Бесплатный доступ включён. Откройте любой фильм и нажмите «Смотреть».</div></div>
        : free ? <div class="offer-try"><b>Сначала попробуйте: {rent.try} бесплатно</b><TryButton ways={ways!} onDone={() => setDone(true)} onLogin={() => { onClose(); if (onLogin) setTimeout(onLogin, 0) }} /></div> : null}
      <div class="offer-plans">
        {(rent.plans || []).map((p) => (
          <section class="offer-plan" key={p.days}>
            <h3>TorrServer на {p.period}</h3>
            <b>{p.price}</b>
            <ul>
              <li>доступ к серверу на {p.period}, свой логин и пароль</li>
              <li>до {p.streams} видео одновременно</li>
              <li>до {p.ips} мест одновременно</li>
              <li>включается сам сразу после оплаты на всех ваших устройствах</li>
              <li>помощь поддержки, без автоматического продления</li>
            </ul>
            <a class="offer-bar__more" href={'/rent/pay?days=' + p.days}>Оплатить {p.price}</a>
          </section>
        ))}
      </div>
      <Docs />
      <Button onClick={onClose}>Закрыть</Button>
    </Modal>
  )
}

// onLogin: the login's own way in (Telegram), for the free day
export function OfferBar({ rent, onLogin }: { rent: RentOffer; onLogin?: () => void }) {
  const [open, setOpen] = useState(false)
  if (!rent.plans) return null
  return (
    <div class="offer-bar">
      <span>Аренда TorrServer: {rent.plans.map((p) => p.period + ' ' + p.price).join(', ')}</span>
      <button type="button" class="offer-bar__more" onClick={() => setOpen(true)}>Подробнее</button>
      {open ? <Plans rent={rent} onClose={() => setOpen(false)} onLogin={onLogin} /> : null}
    </div>
  )
}

// SideOffer: two items at the foot of the side menu, for everybody in a browser: the plans, the support with the papers;
// each may be hidden (Settings → Интерфейс → Меню)
export function SideOffer({ on }: { on: boolean }) {
  const rent = useOffer(on)
  const [open, setOpen] = useState<'' | 'plans' | 'help'>('')
  if (!rent) return null
  const close = () => setOpen('')
  const hidden = settings.get().menuHidden || []
  const item = (what: 'plans' | 'help', title: string, Icon: typeof IconPlans) => (
    <button class="side__item" data-f tabIndex={-1} title={title}
      onClick={() => { enterScreen(document.querySelector('.screen.active'), false); setOpen(what) }}>
      <span class="side__icon"><Icon /></span>
      <span class="side__label">{title}</span>
    </button>
  )
  return (
    <>
      {rent.on && rent.plans && !hidden.includes('plans') ? item('plans', 'Тарифы', IconPlans) : null}
      {!hidden.includes('support') ? item('help', 'Поддержка', IconHelp) : null}
      {/* out of the menu: a phone's slides with a transform, and a window would slide with it */}
      {open ? createPortal(open === 'plans' ? <Plans rent={rent} onClose={close} /> : <Help rent={rent} onClose={close} />, document.querySelector('.app') || document.body) : null}
    </>
  )
}

function Help({ rent, onClose }: { rent: RentOffer; onClose: () => void }) {
  return (
    <Modal title="Поддержка" onClose={onClose}>
      {rent.bot ? (
        <>
          <div>Напишите нашему боту в Telegram: @{rent.bot}. Ответ придёт туда же.</div>
          <a class="offer-bar__more" href={'https://t.me/' + rent.bot + '?start=support'} target="_blank" rel="noopener">Написать в поддержку</a>
        </>
      ) : <div>Напишите администратору сайта.</div>}
      {rent.on ? <Docs /> : null}
      <Button onClick={onClose}>Закрыть</Button>
    </Modal>
  )
}

function Docs() {
  return (
    <div class="offer-docs">
      <a href="/rent/terms" target="_blank" rel="noopener">Пользовательское соглашение</a>
      <a href="/rent/privacy" target="_blank" rel="noopener">Политика конфиденциальности</a>
    </div>
  )
}

export function Papers({ rent }: { rent: RentOffer }) {
  return (
    <footer class="login__docs">
      <a href="/rent">Аренда TorrServer</a>
      <a href="/rent/terms" target="_blank" rel="noopener">Пользовательское соглашение</a>
      <a href="/rent/privacy" target="_blank" rel="noopener">Политика конфиденциальности</a>
      {rent.bot ? <a href={'https://t.me/' + rent.bot + '?start=support'} target="_blank" rel="noopener">Поддержка: @{rent.bot}</a> : <a href="/rent#support">Поддержка</a>}
      {rent.word ? <span>{rent.word}</span> : null}
    </footer>
  )
}
