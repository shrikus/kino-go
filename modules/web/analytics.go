package web

// Site analytics: the server's owner adds their own counters to the web client's page — Google Analytics (GA4),
// Yandex Metrika, or any code of their own — with no change to the code. The config's "web.analytics" gives the
// defaults; what an admin saves in Settings → Администрирование → Аналитика is kept in the module's store and lies over the config as a
// whole (as the master's settings do). The snippets go before </head> of index.html as it is served; the assets are
// not touched. The client keeps one URL for all its screens and sends each move between them as a page view itself
// (client/src/title.ts; window.KG_YM tells it the Metrika counter).
//
//	GET  /m/web/analytics  (admin) {"google", "yandex", "webvisor", "head_html"}
//	POST /m/web/analytics  (admin) {"google"?, "yandex"?, "webvisor"?, "head_html"?} — "" clears a field

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"

	"kino-go/core"
)

// Analytics: the counters put on the client's page
type Analytics struct {
	Google   string `json:"google"`    // GA4 measurement ID, G-XXXXXXXXXX
	Yandex   string `json:"yandex"`    // Yandex Metrika counter number
	Webvisor bool   `json:"webvisor"`  // Metrika's Webvisor: it records the visitors' sessions (off by default)
	HeadHTML string `json:"head_html"` // any code of the owner's own, put into <head> as is
}

const analyticsKV = "analytics"

// maxHeadHTML: the owner's own code, no more than this
const maxHeadHTML = 16 << 10

var (
	googleID = regexp.MustCompile(`^G-[A-Z0-9]{4,20}$`)
	yandexID = regexp.MustCompile(`^[0-9]{1,12}$`)
)

// normalize trims the fields and checks the IDs
func (a Analytics) normalize() (Analytics, error) {
	a.Google = strings.ToUpper(strings.TrimSpace(a.Google))
	a.Yandex = strings.TrimSpace(a.Yandex)
	a.HeadHTML = strings.TrimSpace(a.HeadHTML)
	if a.Google != "" && !googleID.MatchString(a.Google) {
		return a, errors.New("идентификатор Google Analytics — вида G-XXXXXXXXXX")
	}
	if a.Yandex != "" && !yandexID.MatchString(a.Yandex) {
		return a, errors.New("номер счётчика Яндекс Метрики — только цифры")
	}
	if len(a.HeadHTML) > maxHeadHTML {
		return a, errors.New("свой код — не больше 16 КБ")
	}
	return a, nil
}

// scrub: ahead of every counter — a one-time code in the address (?pair=, a QR code scanned on another device's
// screen) is taken out before any counter reads the address; the client finds it in window.KG_PAIR (main.tsx)
const scrub = `<script>(function(){try{var q=new URLSearchParams(location.search);if(!q.has('pair'))return;` +
	`window.KG_PAIR=q.get('pair');q.delete('pair');var s=q.toString();` +
	`history.replaceState(history.state,'',location.pathname+(s?'?'+s:'')+location.hash)}catch(e){}})();</script>`

// afterLoad: a function called once the page has loaded and no key was pressed for 4 s — the counters' own scripts come
// then, not in the way of the first screen (a third of its time on a TV) nor of the remote (running them held a TV for
// a third of a second, right as the viewer walked the rows); what is counted before waits in their queues
const afterLoad = `(function(f){var t=0,h=function(){clearTimeout(t);t=setTimeout(function(){removeEventListener('keydown',h,true);f()},4000)},` +
	`g=function(){addEventListener('keydown',h,true);h()};` +
	`if(document.readyState==='complete')g();else addEventListener('load',g)})`

// snippet: the code put before </head> ("" — nothing)
func (a Analytics) snippet() string {
	var b strings.Builder
	if a.Google != "" && googleID.MatchString(a.Google) {
		id := html.EscapeString(a.Google)
		b.WriteString(`<script>` + afterLoad + `(function(){var s=document.createElement('script');s.async=1;` +
			`s.src='https://www.googletagmanager.com/gtag/js?id=` + id + `';document.head.appendChild(s)});window.dataLayer=window.dataLayer||[];function gtag(){dataLayer.push(arguments);}` +
			`gtag('js',new Date());gtag('config','` + id + `',{page_location:location.origin+location.pathname+location.search});</script>`)
	}
	if a.Yandex != "" && yandexID.MatchString(a.Yandex) {
		webvisor := ""
		if a.Webvisor {
			webvisor = ",webvisor:true"
		}
		b.WriteString(`<script>(function(m,e,t,r,i,k,a){m[i]=m[i]||function(){(m[i].a=m[i].a||[]).push(arguments)};` +
			`m[i].l=1*new Date();for(var j=0;j<document.scripts.length;j++){if(document.scripts[j].src===r){return;}}` +
			`k=e.createElement(t),a=e.getElementsByTagName(t)[0],k.async=1,k.src=r;` + afterLoad + `(function(){a.parentNode.insertBefore(k,a)})})` +
			`(window,document,"script","https://mc.yandex.ru/metrika/tag.js","ym");` +
			`window.KG_YM=` + a.Yandex + `;ym(` + a.Yandex + `,"init",{clickmap:true,trackLinks:true,accurateTrackBounce:true` + webvisor + `});</script>`)
	}
	if a.HeadHTML != "" {
		b.WriteString(a.HeadHTML)
	}
	if b.Len() == 0 {
		return ""
	}
	return scrub + b.String()
}

// tag: a short mark of the snippet, for the page's ETag
func tagOf(snippet string) string {
	if snippet == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(snippet))
	return hex.EncodeToString(sum[:4])
}

// headEnd: the end of a page's head, in any case. Found in the page itself: strings.ToLower changes the length of some
// letters (İ in a server's name), and a place found in its result is another one in the page
var headEnd = regexp.MustCompile(`(?i)</head>`)

// inject puts the snippet before the page's </head> (the last one, any case); a page without it is left as is
func inject(page []byte, snippet string) []byte {
	if snippet == "" {
		return page
	}
	all := headEnd.FindAllIndex(page, -1)
	if len(all) == 0 {
		return page
	}
	i := all[len(all)-1][0]
	out := make([]byte, 0, len(page)+len(snippet))
	out = append(out, page[:i]...)
	out = append(out, snippet...)
	out = append(out, page[i:]...)
	return out
}

// analytics: Settings over the config
func (m *Module) analytics(ctx context.Context) Analytics {
	a := m.cfg.Analytics
	if b, ok, _ := m.h.Store().KV(ctx, analyticsKV); ok {
		var s Analytics
		if json.Unmarshal(b, &s) == nil {
			a = s
		}
	}
	if n, err := a.normalize(); err == nil {
		return n
	}
	m.h.Log().Warn("web.analytics: not used — fix it in Settings or the config", "google", a.Google, "yandex", a.Yandex)
	return Analytics{}
}

func admin(r *http.Request) bool {
	v, ok := core.ViewerOf(r.Context())
	return ok && v.Admin
}

func (m *Module) handleAnalytics(w http.ResponseWriter, r *http.Request) {
	if !admin(r) {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только для администратора"})
		return
	}
	core.WriteJSON(w, http.StatusOK, m.static.analytics())
}

func (m *Module) handleSetAnalytics(w http.ResponseWriter, r *http.Request) {
	if !admin(r) {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только для администратора"})
		return
	}
	var req struct {
		Google   *string `json:"google"`
		Yandex   *string `json:"yandex"`
		Webvisor *bool   `json:"webvisor"`
		HeadHTML *string `json:"head_html"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 2*maxHeadHTML)).Decode(&req) != nil {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	a := m.static.analytics()
	if req.Google != nil {
		a.Google = *req.Google
	}
	if req.Yandex != nil {
		a.Yandex = *req.Yandex
	}
	if req.Webvisor != nil {
		a.Webvisor = *req.Webvisor
	}
	if req.HeadHTML != nil {
		a.HeadHTML = *req.HeadHTML
	}
	a, err := a.normalize()
	if err != nil {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	b, _ := json.Marshal(a)
	if err := m.h.Store().SetKV(r.Context(), analyticsKV, b); err != nil {
		core.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	m.static.setAnalytics(a)
	core.WriteJSON(w, http.StatusOK, a)
}
