// What a stranger sees of the rental on the login page, in a browser, while TorrServer is for rent here: a line with
// the prices at the top, the plans behind its button, the papers and the support at the foot.
import { useState } from 'preact/hooks'
import type { RentOffer } from '../api'
import { Button, Modal } from '../ui/parts'

export function OfferBar({ rent }: { rent: RentOffer }) {
  const [open, setOpen] = useState(false)
  if (!rent.plans) return null
  return (
    <div class="offer-bar">
      <span>Аренда TorrServer: {rent.plans.map((p) => p.period + ' ' + p.price).join(', ')}</span>
      <button type="button" class="offer-bar__more" onClick={() => setOpen(true)}>Подробнее</button>
      {open ? (
        <Modal title="Тарифы" onClose={() => setOpen(false)}>
          <div class="muted">TorrServer показывает видео на телевизоре, телефоне и компьютере. Наш уже настроен и всегда включён, ставить ничего не нужно.
            {rent.try ? ' Сначала можно попробовать бесплатно: ' + rent.try + ', один раз.' : ''}</div>
          <div class="offer-plans">
            {rent.plans.map((p) => (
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
          <Button onClick={() => setOpen(false)}>Закрыть</Button>
        </Modal>
      ) : null}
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
