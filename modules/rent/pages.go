package rent

// The sale's open pages, no login needed: what is sold, the user agreement, the privacy policy. Made here, not in the
// client: they must open for anybody, with no script. Only while the sale is on.
//
//	GET /rent           what it is, what it costs, how it is given, whom to ask
//	GET /rent/terms     the user agreement
//	GET /rent/privacy   the privacy policy

import (
	"html/template"
	"net/http"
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
	on, about := m.sale.On, m.sale.about()
	m.mu.Unlock()
	if !on {
		http.NotFound(w, r)
		return
	}
	base := core.BaseURL(m.public, r) // the page is the asker's own: the address they came by
	in := map[string]any{"Name": siteName(base), "Bot": telegram.Bot(), "Title": "Аренда TorrServer", "Shop": true,
		"Lead": "Готовый сервер для просмотра видео из торрентов: ставить и настраивать ничего не нужно.", "Sections": sections(about)}
	for _, p := range papers(base) {
		if strings.HasSuffix(r.URL.Path, "/"+p.id) {
			in["Title"], in["Shop"], in["Lead"], in["Sections"] = p.title, false, "Редакция от "+docsDate, sections(p.parts)
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if err := page.Execute(w, in); err != nil {
		m.log.Warn("page", "err", err)
	}
}
