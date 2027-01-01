package rent

// The sale's open pages, no login needed: what is sold, the user agreement, the privacy policy. Made here, not in the
// client: they must open for anybody, with no script. Only while the sale is on.
//
//	GET /rent           what it is, what it costs, how it is given, whom to ask
//	GET /rent/pay       ?days=30: a plan, its price in roubles, the ways to pay (while those are announced: CardSoon);
//	                    &by=sbp|crypto: the way chosen, while it is not open yet: nothing is charged
//	POST /rent/pay      a form {days, by}: on to the payment service's page (card.go)
//	GET /rent/success   where the payment service sends the payer back to; the money is confirmed apart from it (card.go)
//	GET /rent/fail      ?days=30: the same, not paid; the plan to try again
//	GET /rent/terms     the user agreement
//	GET /rent/privacy   the privacy policy

import (
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"kino-go/core"
	"kino-go/modules/telegram"
	"kino-go/modules/web"
)

type block struct {
	Text string
	List []string // instead of Text
}

type section struct {
	Head   string
	Blocks []block
}

// offer: a plan's card on the page
type offer struct {
	Days    int    `json:"days"`
	Period  string `json:"period"` // «1 месяц»
	Price   string `json:"price"`  // «300 ₽»
	Stars   int    `json:"stars"`
	Streams int    `json:"streams"`
	IPs     int    `json:"ips"`
}

// cards (m.mu held): the plans with a price in roubles
func (m *Module) cards() (list []offer) {
	if !m.sale.On || !m.sale.roubled() {
		return nil
	}
	for _, p := range m.sale.Plans {
		if r := m.sale.card(p); r > 0 {
			list = append(list, offer{p.Days, period(p.Days), strconv.Itoa(r) + " ₽", p.Stars, defStreams, defIPs})
		}
	}
	return list
}

// ways: how a plan is to be paid in roubles
var ways = map[string]string{"sbp": "СБП", "crypto": "Криптовалюта"}

// sections: the parts with their «— » paragraphs gathered into lists
func sections(list []part) (out []section) {
	for _, p := range list {
		s := section{Head: p.Head}
		for _, t := range p.Text {
			item, ok := strings.CutPrefix(t, "— ")
			if n := len(s.Blocks); ok && n > 0 && s.Blocks[n-1].List != nil {
				s.Blocks[n-1].List = append(s.Blocks[n-1].List, item)
			} else if ok {
				s.Blocks = append(s.Blocks, block{List: []string{item}})
			} else {
				s.Blocks = append(s.Blocks, block{Text: t})
			}
		}
		out = append(out, s)
	}
	return out
}

var page = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="ru">
<head>
<meta charset="UTF-8" />
<meta name="viewport" content="width=device-width, initial-scale=1.0" />
<meta name="theme-color" content="#0e1014" />
<title>{{.Title}} — {{.Name}}</title>
<meta name="description" content="{{.Lead}}" />
<link rel="icon" type="image/png" href="/favicon.png" />
<link rel="stylesheet" href="/apps/guide.css" />
</head>
<body>
<header class="wrap top">
  <a class="brand" href="/"><img src="{{.Logo}}" alt="" /><span>{{.Name}}</span></a>
  <a class="btn btn--quiet" href="/">Открыть сайт</a>
</header>
<main class="wrap">
  <section class="hero">
  <h1>{{.Title}}</h1>
  <p class="lead">{{.Lead}}</p>
  {{if .Offers}}<div class="plans">{{range .Offers}}<section class="plan">
    <h2>TorrServer на {{.Period}}</h2>
    <b>{{.Price}}</b>
    <ul><li>свой логин и пароль на весь срок</li><li>до {{.Streams}} видео одновременно</li><li>до {{.IPs}} мест одновременно</li><li>подключение на ваших устройствах само</li></ul>
    <a class="btn" href="/rent/pay?days={{.Days}}">Оплатить {{.Price}}</a>
  </section>{{end}}</div>{{end}}
  {{with .Pay}}{{if $.Say}}<div class="say" role="status">{{$.Say}}</div>{{end}}{{if $.Way}}<div class="say" role="status"><b>Оплата временно недоступна</b><br>{{$.Way}}: этот способ скоро заработает. Деньги не списаны.{{if $.Bot}} Сейчас можно оплатить звёздами Telegram: {{.Stars}} ⭐.{{end}}</div>{{end}}
  <div class="plans"><section class="plan">
    <h2>TorrServer на {{.Period}}</h2>
    <b>{{.Price}}</b>
    <ul><li>свой логин и пароль на весь срок</li><li>до {{.Streams}} видео одновременно</li><li>до {{.IPs}} мест одновременно</li><li>доступ включится сам сразу после оплаты</li></ul>
    {{if not $.Cards}}<a class="btn" href="/rent/pay?days={{.Days}}&amp;by=sbp">Оплатить по СБП</a>
    <a class="btn" href="/rent/pay?days={{.Days}}&amp;by=crypto">Оплатить криптовалютой</a>
    {{else if $.User}}<p>Для пользователя <b>{{$.User}}</b></p>
    <form method="post" action="/rent/pay"><input type="hidden" name="days" value="{{.Days}}" />
    <button class="btn" name="by" value="sbp">Оплатить по СБП</button>
    <button class="btn" name="by" value="crypto">Оплатить криптовалютой</button></form>
    {{else}}<p>Чтобы оплатить по СБП или криптовалютой, сначала войдите на сайт, затем откройте «Настройки» → «TorrServer».</p>
    <a class="btn" href="/">Войти</a>
    {{end}}    {{if and $.Bot $.ByStars}}<a class="btn btn--quiet" href="https://t.me/{{$.Bot}}?start=rent">Звёздами Telegram: {{.Stars}} ⭐</a>{{end}}
  </section></div>
  <p class="lead">Оплачивая, вы принимаете <a href="/rent/terms" target="_blank" rel="noopener">пользовательское соглашение</a> и <a href="/rent/privacy" target="_blank" rel="noopener">политику конфиденциальности</a>. <a href="/rent">Другие тарифы</a></p>{{end}}
  {{if .Next}}<div class="buy"><a class="btn" href="{{.Next}}">{{.NextText}}</a></div>{{end}}
  {{if .Shop}}<div class="buy">
    {{if .Bot}}<a class="btn" href="https://t.me/{{.Bot}}?start=rent">Купить в Telegram</a>{{end}}
    <a class="btn btn--quiet" href="/">Войти и купить на сайте</a>
  </div>{{end}}
  </section>
  <div class="doc">
  {{range .Sections}}<section>{{if .Head}}<h2>{{.Head}}</h2>{{end}}
  {{range .Blocks}}{{if .List}}<ul>{{range .List}}<li>{{.}}</li>{{end}}</ul>{{else}}<p>{{.Text}}</p>{{end}}
  {{end}}</section>{{end}}
  <section><h2 id="support">Поддержка</h2>
  {{if .Bot}}<p>Напишите нашему боту <a href="https://t.me/{{.Bot}}?start=support">@{{.Bot}}</a>: кнопка «Поддержка» или команда /support. Ответ придёт туда же.</p>
  {{else}}<p>Напишите администратору сайта.</p>{{end}}</section>
  </div>
</main>
<footer class="wrap foot">
  <a href="/apps">Приложения и TorrServer</a>
  <a href="/rent">Аренда TorrServer</a>
  <a href="/rent/terms" target="_blank" rel="noopener">Пользовательское соглашение</a>
  <a href="/rent/privacy" target="_blank" rel="noopener">Политика конфиденциальности</a>
  {{if .Bot}}<a href="https://t.me/{{.Bot}}?start=support">Поддержка: @{{.Bot}}</a>{{end}}
  {{if .Word}}<span>{{.Word}}</span>{{end}}
</footer>
</body>
</html>
`))

// handlePay: the payment page's form
func (m *Module) handlePay(w http.ResponseWriter, r *http.Request) {
	v, _ := core.ViewerOf(r.Context())
	days, _ := strconv.Atoi(r.PostFormValue("days"))
	if !canBuy(v) {
		http.Redirect(w, r, "/rent/pay?days="+strconv.Itoa(days), http.StatusSeeOther)
		return
	}
	o, err := m.newCardOrder(r.Context(), v.Name, days, r.PostFormValue("by"), core.BaseURL(m.public, r))
	if err != nil {
		m.show(w, r, strconv.Itoa(days), err.Error())
		return
	}
	http.Redirect(w, r, o.URL, http.StatusSeeOther)
}

func (m *Module) handlePage(w http.ResponseWriter, r *http.Request) {
	m.show(w, r, r.URL.Query().Get("days"), "")
}

// handleAfter: back from the payment. Open while nothing is sold too: the sale may have been switched off meanwhile
func (m *Module) handleAfter(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	word := m.sale.Word
	m.mu.Unlock()
	name, logo := web.Shown()
	in := map[string]any{"Name": name, "Logo": logo, "Word": word, "Bot": telegram.Bot(), "Title": "Спасибо за оплату!",
		"Lead": "Как только платёж подтвердится, доступ включится сам, обычно в течение минуты.",
		"Next": "/", "NextText": "Перейти на сайт", "Sections": []section{{Head: "Что дальше", Blocks: []block{{List: []string{
			"Ничего настраивать не нужно: сервер подключится на всех устройствах, где вы вошли на сайт.",
			"Срок аренды виден в «Настройки» → «TorrServer».",
			"Криптовалюта идёт дольше: доступ включится, когда перевод подтвердит сеть.",
			"Если через 15 минут доступа нет, напишите в поддержку."}}}}}}
	if strings.HasSuffix(r.URL.Path, "/fail") {
		in["Title"], in["Lead"] = "Оплата не прошла", "Платёж отменён, отклонён или истекло его время. Доступ не включён."
		in["Next"], in["NextText"] = "/rent", "Попробовать ещё раз"
		if days, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && days > 0 {
			in["Next"] = "/rent/pay?days=" + strconv.Itoa(days)
		}
		in["Sections"] = []section{{Head: "Что можно сделать", Blocks: []block{{List: []string{
			"Попробуйте ещё раз или выберите другой способ оплаты.",
			"Если деньги списались, не платите второй раз: когда платёж дойдёт, доступ включится сам.",
			"Если деньги списались, а доступа нет, напишите в поддержку: укажите время и сумму платежа."}}}}}
	}
	m.render(w, in)
}

// show: a page; days — the plan on the payment's, say — a word over it
func (m *Module) show(w http.ResponseWriter, r *http.Request, days, say string) {
	m.mu.Lock()
	on, about, cards, word, paying, stars := m.sale.On, m.sale.about(), m.cards(), m.sale.Word, m.sale.cards, !m.sale.NoStars
	m.mu.Unlock()
	if !on {
		http.NotFound(w, r)
		return
	}
	base := core.BaseURL(m.public, r) // the page is the asker's own: the address they came by
	name, logo := web.Shown()
	in := map[string]any{"Name": name, "Logo": logo, "Word": word, "Bot": telegram.Bot(), "Title": "Аренда TorrServer", "Shop": true, "ByStars": stars,
		"Lead": "Готовый сервер для просмотра видео из торрентов: ставить и настраивать ничего не нужно.", "Sections": sections(about), "Offers": cards}
	if r.URL.Path == "/rent/pay" {
		var plan *offer
		for i, c := range cards {
			if strconv.Itoa(c.Days) == days {
				plan = &cards[i]
			}
		}
		if plan == nil { // no such plan (now), or nothing priced in roubles
			http.Redirect(w, r, "/rent", http.StatusFound)
			return
		}
		in["Title"], in["Lead"], in["Shop"] = "Оплата", "Проверьте тариф и выберите способ оплаты.", false
		in["Offers"], in["Sections"], in["Pay"], in["Way"] = nil, nil, plan, ""
		if in["Say"], in["Cards"] = say, paying; !paying {
			in["Way"] = ways[r.URL.Query().Get("by")]
		}
		if v, _ := core.ViewerOf(r.Context()); canBuy(v) {
			in["User"] = v.Name
		}
	}
	for _, p := range papers(base) {
		if strings.HasSuffix(r.URL.Path, "/"+p.id) {
			in["Offers"] = nil
			in["Title"], in["Shop"], in["Lead"], in["Sections"] = p.title, false, "Редакция от "+docsDate, sections(p.parts)
		}
	}
	m.render(w, in)
}

func (m *Module) render(w http.ResponseWriter, in map[string]any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if err := page.Execute(w, in); err != nil {
		m.log.Warn("page", "err", err)
	}
}
