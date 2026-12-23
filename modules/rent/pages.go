package rent

// The sale's open pages, no login needed: what is sold, the user agreement, the privacy policy. Made here, not in the
// client: they must open for anybody, with no script. Only while the sale is on.
//
//	GET /rent           what it is, what it costs, how it is given, whom to ask
//	GET /rent/pay       ?days=30: a plan, its price in roubles, the ways to pay (while those are announced: CardSoon);
//	                    &by=sbp|crypto: the way chosen — not open yet, nothing is charged
//	GET /rent/terms     the user agreement
//	GET /rent/privacy   the privacy policy

import (
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"kino-go/core"
	"kino-go/modules/telegram"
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
	Days           int
	Period, Price  string // «1 месяц», «300 ₽»
	Stars, Streams int
	IPs            int
}

// cards (m.mu held): the plans with a price in roubles
func (m *Module) cards() (list []offer) {
	if !m.sale.On || !m.sale.CardSoon {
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
<style>
.doc { max-width: 46em; margin: 0; padding-bottom: 24px; }
.doc h2 { font-size: 24px; margin: 36px 0 8px; }
.doc p { margin: 0 0 10px; }
.doc ul { margin: 0 0 12px; padding-left: 22px; }
.doc li { margin: 6px 0; }
.buy { display: flex; flex-wrap: wrap; gap: 12px; margin-top: 24px; }
.plans { display: grid; grid-template-columns: repeat(auto-fit, minmax(260px, 1fr)); gap: 16px; max-width: 46em; margin-top: 28px; }
.plan { display: flex; flex-direction: column; gap: 12px; padding: 24px; border: 1px solid var(--line); border-radius: 16px; }
.plan h2 { font-size: 20px; margin: 0; }
.plan b { font-size: 32px; }
.plan ul { margin: 0 0 8px; padding-left: 20px; }
.plan .btn { margin-top: auto; }
.say { max-width: 46em; margin-top: 24px; padding: 18px 22px; border: 2px solid var(--accent); border-radius: 14px; }
.foot { display: flex; flex-wrap: wrap; gap: 10px 28px; margin-top: 24px; padding-top: 24px; padding-bottom: 48px; border-top: 1px solid var(--line); }
</style>
</head>
<body>
<header class="wrap top">
  <a class="brand" href="/"><img src="/icon-192.png" alt="" /><span>{{.Name}}</span></a>
  <a class="btn btn--quiet" href="/">Открыть сайт</a>
</header>
<main class="wrap">
  <h1>{{.Title}}</h1>
  <p class="lead">{{.Lead}}</p>
  {{if .Offers}}<div class="plans">{{range .Offers}}<section class="plan">
    <h2>TorrServer на {{.Period}}</h2>
    <b>{{.Price}}</b>
    <ul><li>свой логин и пароль на весь срок</li><li>до {{.Streams}} видео одновременно</li><li>до {{.IPs}} мест одновременно</li><li>подключение на ваших устройствах само</li></ul>
    <a class="btn" href="/rent/pay?days={{.Days}}">Оплатить {{.Price}}</a>
  </section>{{end}}</div>{{end}}
  {{with .Pay}}{{if $.Way}}<div class="say" role="status"><b>Оплата временно недоступна</b><br>{{$.Way}}: этот способ скоро заработает. Деньги не списаны.{{if $.Bot}} Сейчас можно оплатить звёздами Telegram: {{.Stars}} ⭐.{{end}}</div>{{end}}
  <div class="plans"><section class="plan">
    <h2>TorrServer на {{.Period}}</h2>
    <b>{{.Price}}</b>
    <ul><li>свой логин и пароль на весь срок</li><li>до {{.Streams}} видео одновременно</li><li>до {{.IPs}} мест одновременно</li><li>доступ включится сам сразу после оплаты</li></ul>
    <a class="btn" href="/rent/pay?days={{.Days}}&amp;by=sbp">Оплатить по СБП</a>
    <a class="btn" href="/rent/pay?days={{.Days}}&amp;by=crypto">Оплатить криптовалютой</a>
    {{if $.Bot}}<a class="btn btn--quiet" href="https://t.me/{{$.Bot}}?start=rent">Звёздами Telegram: {{.Stars}} ⭐</a>{{end}}
  </section></div>
  <p class="lead">Оплачивая, вы принимаете <a href="/rent/terms">пользовательское соглашение</a> и <a href="/rent/privacy">политику конфиденциальности</a>. <a href="/rent">Другие тарифы</a></p>{{end}}
  {{if .Shop}}<div class="buy">
    {{if .Bot}}<a class="btn" href="https://t.me/{{.Bot}}?start=rent">Купить в Telegram</a>{{end}}
    <a class="btn btn--quiet" href="/">Войти и купить на сайте</a>
  </div>{{end}}
  <div class="doc">
  {{range .Sections}}{{if .Head}}<h2>{{.Head}}</h2>{{end}}
  {{range .Blocks}}{{if .List}}<ul>{{range .List}}<li>{{.}}</li>{{end}}</ul>{{else}}<p>{{.Text}}</p>{{end}}
  {{end}}{{end}}
  <h2 id="support">Поддержка</h2>
  {{if .Bot}}<p>Напишите нашему боту <a href="https://t.me/{{.Bot}}?start=support">@{{.Bot}}</a>: кнопка «Поддержка» или команда /support. Ответ придёт туда же.</p>
  {{else}}<p>Напишите администратору сайта.</p>{{end}}
  </div>
</main>
<footer class="wrap foot">
  <a href="/rent">Аренда TorrServer</a>
  <a href="/rent/terms">Пользовательское соглашение</a>
  <a href="/rent/privacy">Политика конфиденциальности</a>
  {{if .Bot}}<a href="https://t.me/{{.Bot}}?start=support">Поддержка</a>{{end}}
</footer>
</body>
</html>
`))

func (m *Module) handlePage(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	on, about, cards := m.sale.On, m.sale.about(), m.cards()
	m.mu.Unlock()
	if !on {
		http.NotFound(w, r)
		return
	}
	base := core.BaseURL(m.public, r) // the page is the asker's own: the address they came by
	in := map[string]any{"Name": siteName(base), "Bot": telegram.Bot(), "Title": "Аренда TorrServer", "Shop": true,
		"Lead": "Готовый сервер для просмотра видео из торрентов: ставить и настраивать ничего не нужно.", "Sections": sections(about), "Offers": cards}
	if r.URL.Path == "/rent/pay" {
		var plan *offer
		for i, c := range cards {
			if strconv.Itoa(c.Days) == r.URL.Query().Get("days") {
				plan = &cards[i]
			}
		}
		if plan == nil { // no such plan (now), or nothing priced in roubles
			http.Redirect(w, r, "/rent", http.StatusFound)
			return
		}
		in["Title"], in["Lead"], in["Shop"] = "Оплата", "Проверьте тариф и выберите способ оплаты.", false
		in["Offers"], in["Sections"], in["Pay"], in["Way"] = nil, nil, plan, ways[r.URL.Query().Get("by")]
	}
	for _, p := range papers(base) {
		if strings.HasSuffix(r.URL.Path, "/"+p.id) {
			in["Offers"] = nil
			in["Title"], in["Shop"], in["Lead"], in["Sections"] = p.title, false, "Редакция от "+docsDate, sections(p.parts)
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if err := page.Execute(w, in); err != nil {
		m.log.Warn("page", "err", err)
	}
}
