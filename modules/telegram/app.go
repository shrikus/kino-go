package telegram

// The bot's mini app: a page that opens inside Telegram (the chat's «Открыть» button) with what the person has here,
// what is sold, the support and, for the admins, the requests and the sums. Telegram signs who opened it with the
// bot's token (initData); there is no session and no cookie of ours in it.
//
//	GET  /tg            the page; /tg/app.js, /tg/app.css, /tg/cover.jpg
//	POST /api/tg/me     {init}            -> what it shows
//	POST /api/tg/order  {init, days}      -> {url}: an invoice in Stars
//	POST /api/tg/try    {init}            -> as me: the free try taken
//	POST /api/tg/let    {init, id, yes}   -> as me: an admin's answer to a request

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"kino-go/core"
	"kino-go/modules/web"
)

//go:embed app
var appFiles embed.FS

var (
	coverJPG, _ = appFiles.ReadFile("app/cover.jpg")
	appPage     = template.Must(template.ParseFS(appFiles, "app/app.html"))
	appTag      = func() string { // the files' version, in their addresses
		h := sha256.New()
		for _, f := range []string{"app.js", "app.css", "cover.jpg"} {
			b, _ := appFiles.ReadFile("app/" + f)
			h.Write(b)
		}
		return hex.EncodeToString(h.Sum(nil)[:5])
	}()
)

// openLife: how long Telegram's word of who opened the page is taken
const openLife = 24 * time.Hour

// opener: who opened the page, by Telegram's signature (https://core.telegram.org/bots/webapps#validating-data-received-via-the-mini-app)
func opener(init, token string, now time.Time) (tgUser, bool) {
	var u tgUser
	q, err := url.ParseQuery(init)
	if err != nil || token == "" || len(init) > 8<<10 {
		return u, false
	}
	said := []string{}
	for k, v := range q {
		if len(v) != 1 {
			return u, false
		}
		if k != "hash" {
			said = append(said, k+"="+v[0])
		}
	}
	sort.Strings(said)
	sign := func(key, text string) []byte {
		h := hmac.New(sha256.New, []byte(key))
		h.Write([]byte(text))
		return h.Sum(nil)
	}
	got, err := hex.DecodeString(q.Get("hash"))
	if err != nil || !hmac.Equal(got, sign(string(sign("WebAppData", token)), strings.Join(said, "\n"))) {
		return u, false
	}
	at, _ := strconv.ParseInt(q.Get("auth_date"), 10, 64)
	if age := now.Sub(time.Unix(at, 0)); age < -5*time.Minute || age > openLife {
		return u, false
	}
	return u, json.Unmarshal([]byte(q.Get("user")), &u) == nil && u.ID > 0 && !u.IsBot
}

// siteKV: this site's address as an admin's own browser reaches it (noteSite)
const siteKV = "site"

// site: this site's address, no slash at the end ("" — not known yet)
func (m *Module) site(ctx context.Context) string {
	if m.public != "" {
		return strings.TrimRight(m.public, "/")
	}
	if b, ok, _ := m.store.KV(ctx, siteKV); ok {
		return string(b)
	}
	if s := m.shop(ctx); s != nil {
		return s.Site
	}
	return ""
}

// noteSite keeps the address an admin opened the bot's settings by: a stranger's Host header never gets into the bot's links
func (m *Module) noteSite(ctx context.Context, base string) {
	if m.public != "" || !strings.HasPrefix(base, "https://") {
		return
	}
	if _, ok, _ := m.store.KV(ctx, siteKV); ok {
		return
	}
	if u, err := url.Parse(base); err == nil && u.Host != "" && u.User == nil {
		m.store.SetKV(ctx, siteKV, []byte("https://"+u.Host))
	}
}

// appURL: the mini app's address ("" — there is none: Telegram opens https only)
func (m *Module) appURL(ctx context.Context) string {
	if s := m.site(ctx); strings.HasPrefix(s, "https://") {
		return s + "/tg"
	}
	return ""
}

func (m *Module) handleApp(w http.ResponseWriter, r *http.Request) {
	name, logo := web.Shown()
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Robots-Tag", "noindex")
	// Telegram's web version shows it in a frame
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'self' https://web.telegram.org https://*.telegram.org")
	if err := appPage.Execute(w, map[string]string{"Name": name, "Logo": logo, "Tag": appTag}); err != nil {
		m.log.Warn("telegram: the app's page", "err", err)
	}
}

func (m *Module) handleAppFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	if name != "app.js" && name != "app.css" && name != "cover.jpg" {
		http.NotFound(w, r)
		return
	}
	if r.URL.Query().Get("v") == appTag {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.ServeFileFS(w, r, appFiles, "app/"+name)
}

func (m *Module) handleAppAsk(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req struct {
		Init string `json:"init"`
		Days int    `json:"days"`
		ID   int64  `json:"id"`
		Yes  bool   `json:"yes"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req) != nil {
		fail(w, 400, "bad request")
		return
	}
	m.mu.Lock()
	token := m.set.Token
	m.mu.Unlock()
	if on, _ := m.on(); !on {
		fail(w, 503, "Бот сейчас не работает. Попробуйте позже.")
		return
	}
	from, ok := opener(req.Init, token, time.Now())
	if !ok {
		fail(w, 401, "Откройте приложение заново из бота.")
		return
	}
	if m.floods(from.ID) {
		fail(w, 429, "Слишком много запросов. Подождите минуту.")
		return
	}
	ctx, user, s := r.Context(), m.userOf(from.ID), theSeller()
	var err error
	switch r.PathValue("action") {
	case "me":
	case "order":
		link := ""
		if s == nil || user == "" {
			err = errors.New("Сначала войдите на сайт через Telegram.")
		} else if link, err = s.Order(ctx, user, strconv.Itoa(req.Days)); err == nil {
			core.WriteJSON(w, 200, map[string]string{"url": link})
			return
		}
	case "try":
		if s == nil || user == "" {
			err = errors.New("Сначала войдите на сайт через Telegram.")
		} else {
			err = s.Try(ctx, user)
		}
	case "let":
		if a, ok := m.acc.Get(user); !ok || !a.Admin {
			fail(w, 403, "только для администратора")
			return
		}
		if req.Yes {
			_, err = m.approve(ctx, req.ID, user)
		} else {
			_, err = m.reject(ctx, req.ID, user)
		}
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	core.WriteJSON(w, 200, m.appState(ctx, from, user))
}

// appState: what the page shows
func (m *Module) appState(ctx context.Context, from tgUser, user string) map[string]any {
	on, bot := m.on()
	out := map[string]any{"user": user, "bot": bot, "on": on, "site": m.site(ctx), "name": strings.TrimSpace(from.First)}
	m.mu.Lock()
	out["pending"], out["rejected"] = m.requests[from.ID] != nil, m.rejected[from.ID] != nil
	m.mu.Unlock()
	s := theSeller()
	if s != nil {
		if x := s.Window(ctx, user); x != nil {
			out["rent"] = x
		}
		if shop := s.Shop(ctx); shop != nil {
			docs := []map[string]string{}
			for _, d := range shop.Docs {
				docs = append(docs, map[string]string{"id": d.ID, "title": d.Title})
			}
			out["docs"] = docs
		}
	}
	if a, ok := m.acc.Get(user); ok && a.Admin {
		out["admin"] = m.appSums(ctx, s)
	}
	return out
}

func (m *Module) appSums(ctx context.Context, s Seller) map[string]any {
	users, week, now := 0, 0, time.Now().Unix()
	for _, a := range m.acc.List() {
		if users++; now-a.Created < 7*86400 {
			week++
		}
	}
	reqs := []requestView{}
	m.mu.Lock()
	linked := len(m.links)
	for _, q := range m.requests {
		reqs = append(reqs, requestView{tgView: viewTG(q.TG), At: q.At})
	}
	m.mu.Unlock()
	sort.Slice(reqs, func(i, j int) bool { return reqs[i].At < reqs[j].At })
	out := map[string]any{"users": users, "week": week, "linked": linked, "requests": reqs}
	if s != nil {
		if x, err := s.Sums(ctx); err != nil {
			m.log.Warn("telegram: the sums", "err", err)
		} else if x != nil {
			out["rent"] = x
		}
	}
	return out
}
