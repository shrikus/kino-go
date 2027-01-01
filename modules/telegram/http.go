package telegram

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"kino-go/core"
)

// mounter: where routes go — the core's router (/m/telegram/… and the root), a plain mux in tests
type mounter interface {
	root(pattern string, f http.HandlerFunc)
	mod(pattern string, f http.HandlerFunc)
}

type coreMounter struct{ r *core.Router }

func (c coreMounter) root(p string, f http.HandlerFunc) { c.r.HandleRootFunc(p, f) }
func (c coreMounter) mod(p string, f http.HandlerFunc)  { c.r.HandleFunc(p, f) }

func (m *Module) routes(r *core.Router) { m.routesOn(coreMounter{r}) }

func (m *Module) routesOn(r mounter) {
	r.root("GET /api/auth/telegram", m.handleState)
	r.root("POST /api/auth/telegram", m.handleLoginLink)
	r.root("GET /api/auth/telegram/{token}", m.handleLoginPoll)
	r.root("GET /tg", m.handleApp)
	r.root("GET /tg/{file}", m.handleAppFile)
	r.root("POST /api/tg/{action}", m.handleAppAsk)
	r.mod("GET /me", m.handleMe)
	r.mod("POST /link", m.handleLink)
	r.mod("GET /link/{token}", m.handleLinkPoll)
	r.mod("POST /unlink", m.handleUnlink)
	r.mod("GET /admin", m.handleAdmin)
	r.mod("POST /admin", m.handleSetAdmin)
	r.mod("POST /requests/{id}", m.handleRequest)
	r.mod("POST /users/{name}", m.handleSetUser)
}

func fail(w http.ResponseWriter, status int, msg string) {
	core.WriteJSON(w, status, map[string]string{"error": msg})
}

func (m *Module) startURL(c string) string {
	_, bot := m.on()
	return "https://t.me/" + bot + "?start=" + c
}

// handleState: the login screen asks whether to offer the bot
func (m *Module) handleState(w http.ResponseWriter, r *http.Request) {
	on, bot := m.on()
	m.mu.Lock()
	auto := m.set.Auto
	m.mu.Unlock()
	core.WriteJSON(w, 200, map[string]any{"on": on, "bot": bot, "auto": auto, "down": m.down()})
}

// offWord: why there is no link to the bot — word, or that it does not work for now
func (m *Module) offWord(word string) string {
	if m.down() {
		return "Telegram временно не работает, попробуйте позже"
	}
	return word
}

// handleLoginLink: a login link for the asking device
func (m *Module) handleLoginLink(w http.ResponseWriter, r *http.Request) {
	if on, _ := m.on(); !on {
		fail(w, 404, m.offWord("вход через Telegram выключен"))
		return
	}
	ip := core.ClientIP(r)
	if m.acc.Throttled(ip) {
		fail(w, 429, "слишком много попыток, подождите 15 минут")
		return
	}
	v, _ := core.ViewerOf(r.Context())
	kids := v.Kids
	if !m.acc.KidsLeave(w, r) { // from a children's profile: logging in as somebody else is leaving it
		return
	}
	dev := m.acc.Device(w, r)
	c, x := m.newCode("login", dev, m.acc.DeviceName(r), ip, "", kids)
	if x == nil {
		fail(w, 429, "слишком много входов сразу")
		return
	}
	core.WriteJSON(w, 200, map[string]any{"token": x.token, "url": m.startURL(c), "check": x.check, "expires": x.created.Add(codeLife).Unix()})
}

// handleLoginPoll: the device waits; on "ok" it is logged in
func (m *Module) handleLoginPoll(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	v, _ := core.ViewerOf(r.Context())
	m.mu.Lock()
	c, x := m.byToken(r.PathValue("token"))
	// another device's code, or a children's profile logged in here since: the code does not take it over
	if x == nil || x.kind != "login" || x.device != m.acc.DeviceOf(r) || (v.Kids && !x.kidsOK) {
		m.mu.Unlock()
		core.WriteJSON(w, 200, map[string]string{"state": "gone"})
		return
	}
	state, user := x.state, x.user
	if !x.live() {
		delete(m.codes, c)
	}
	m.mu.Unlock()
	if state != "ok" {
		core.WriteJSON(w, 200, map[string]string{"state": state})
		return
	}
	if err := m.acc.Login(w, r, user, "telegram"); err != nil {
		core.WriteJSON(w, 200, map[string]string{"state": "gone"})
		return
	}
	core.WriteJSON(w, 200, map[string]string{"state": "ok"})
}

// fullUser: a logged-in user of their own (not a guest, not a children's profile); answered when not
func fullUser(w http.ResponseWriter, r *http.Request) (core.Viewer, bool) {
	v, ok := core.ViewerOf(r.Context())
	if !ok || v.Name == "" || v.Guest {
		fail(w, 403, "войдите своим именем")
		return v, false
	}
	if v.Kids {
		fail(w, 403, "из детского профиля нельзя")
		return v, false
	}
	return v, true
}

type tgView struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
}

func viewTG(u tgUser) tgView {
	return tgView{ID: u.ID, Username: u.Username, Name: strings.TrimSpace(u.First + " " + u.Last)}
}

func (m *Module) handleMe(w http.ResponseWriter, r *http.Request) {
	v, _ := core.ViewerOf(r.Context())
	on, bot := m.on()
	out := map[string]any{"on": on, "bot": bot, "down": m.down(), "linked": nil}
	if u, ok := m.acc.Get(v.Name); ok && u.NoPass {
		out["no_pass"] = true // unlinking asks for a password first
	}
	m.mu.Lock()
	if l := m.links[v.Name]; l != nil && !v.Guest {
		out["linked"] = viewTG(l.TG)
	}
	m.mu.Unlock()
	core.WriteJSON(w, 200, out)
}

func (m *Module) handleLink(w http.ResponseWriter, r *http.Request) {
	v, ok := fullUser(w, r)
	if !ok {
		return
	}
	if on, _ := m.on(); !on {
		fail(w, 404, m.offWord("бот Telegram не настроен"))
		return
	}
	c, x := m.newCode("link", m.acc.Device(w, r), m.acc.DeviceName(r), core.ClientIP(r), v.Name, false)
	if x == nil {
		fail(w, 429, "слишком много ссылок сразу")
		return
	}
	core.WriteJSON(w, 200, map[string]any{"token": x.token, "url": m.startURL(c), "check": x.check, "expires": x.created.Add(codeLife).Unix()})
}

func (m *Module) handleLinkPoll(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	v, _ := core.ViewerOf(r.Context())
	m.mu.Lock()
	defer m.mu.Unlock()
	c, x := m.byToken(r.PathValue("token"))
	if x == nil || x.kind != "link" || x.user != v.Name {
		core.WriteJSON(w, 200, map[string]string{"state": "gone"})
		return
	}
	if !x.live() {
		delete(m.codes, c)
	}
	core.WriteJSON(w, 200, map[string]string{"state": x.state})
}

func (m *Module) handleUnlink(w http.ResponseWriter, r *http.Request) {
	v, ok := fullUser(w, r)
	if !ok {
		return
	}
	// Telegram is their only way in: without it, and with a password nobody knows, no new device would let them in
	if u, ok := m.acc.Get(v.Name); ok && u.NoPass {
		core.WriteJSON(w, http.StatusConflict, map[string]string{"error": "сначала задайте пароль: Настройки → Профиль. Иначе на новом устройстве войти будет нечем"})
		return
	}
	m.mu.Lock()
	was := int64(0)
	if l := m.links[v.Name]; l != nil {
		was = l.TG.ID
	}
	m.mu.Unlock()
	m.removed(r.Context(), v.Name)
	m.log.Info("telegram: unlinked", "user", v.Name)
	if was != 0 { // or somebody at another's device would put their own in its place unheard; not waited for
		go m.notify(m.ctx, was, "Этот Telegram отвязан от пользователя "+v.Name+". Войти через него больше нельзя.\n\n"+
			"Если это сделали не вы, смените пароль и привяжите свой Telegram заново: Настройки → Telegram.")
	}
	core.WriteJSON(w, 200, map[string]any{})
}

func admin(w http.ResponseWriter, r *http.Request) (core.Viewer, bool) {
	v, ok := core.ViewerOf(r.Context())
	if !ok || !v.Admin {
		fail(w, 403, "только для администратора")
		return v, false
	}
	return v, true
}

type requestView struct {
	tgView
	At int64  `json:"at"`
	By string `json:"by,omitempty"`
}

type linkedView struct {
	User string `json:"user"`
	tgView
}

// preView: an account waiting for its Telegram's first Start
type preView struct {
	User     string `json:"user"`
	Username string `json:"username"`
	By       string `json:"by"`
	At       int64  `json:"at"`
	Expires  int64  `json:"expires"`
	Expired  bool   `json:"expired"` // the admin gives it again to renew it
}

func (m *Module) adminView() map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	reqs, rej, linked, pre := []requestView{}, []requestView{}, []linkedView{}, []preView{}
	for _, q := range m.requests {
		reqs = append(reqs, requestView{tgView: viewTG(q.TG), At: q.At})
	}
	for _, x := range m.rejected {
		rej = append(rej, requestView{tgView: viewTG(x.TG), At: x.At, By: x.By})
	}
	for _, l := range m.links {
		linked = append(linked, linkedView{User: l.User, tgView: viewTG(l.TG)})
	}
	for _, p := range m.pre {
		pre = append(pre, preView{User: p.User, Username: p.Username, By: p.By, At: p.At,
			Expires: time.Unix(p.At, 0).Add(preLife).Unix(), Expired: p.expired()})
	}
	sort.Slice(pre, func(i, j int) bool { return pre[i].User < pre[j].User })
	sort.Slice(reqs, func(i, j int) bool { return reqs[i].At < reqs[j].At })
	sort.Slice(rej, func(i, j int) bool { return rej[i].At > rej[j].At })
	sort.Slice(linked, func(i, j int) bool { return linked[i].User < linked[j].User })
	bot, why := m.bot, m.botErr
	if why == "" && m.frozen() {
		why = "Telegram заморозил бота: он принимает сообщения, но не отвечает. Обращение о разморозке — в чате с @BotFather; когда бота разморозят, вход включится сам"
	}
	return map[string]any{"enabled": m.set.Enabled, "token": m.set.Token != "", "auto": m.set.Auto, "bot": bot, "error": why,
		"requests": reqs, "rejected": rej, "linked": linked, "pre": pre}
}

func (m *Module) handleAdmin(w http.ResponseWriter, r *http.Request) {
	if _, ok := admin(w, r); !ok {
		return
	}
	m.noteSite(r.Context(), core.BaseURL("", r))
	core.WriteJSON(w, 200, m.adminView())
}

func (m *Module) handleSetAdmin(w http.ResponseWriter, r *http.Request) {
	v, ok := admin(w, r)
	if !ok {
		return
	}
	var req struct {
		Enabled *bool   `json:"enabled"`
		Token   *string `json:"token"`
		Auto    *bool   `json:"auto"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req) != nil {
		fail(w, 400, "bad request")
		return
	}
	m.noteSite(r.Context(), core.BaseURL("", r))
	m.mu.Lock()
	s := m.set
	m.mu.Unlock()
	if req.Enabled != nil {
		s.Enabled = *req.Enabled
	}
	if req.Auto != nil {
		s.Auto = *req.Auto
	}
	if req.Token != nil {
		s.Token = strings.TrimSpace(*req.Token)
		if s.Token != "" {
			// checked before it is kept: a wrong token is said at once, not in the log later
			base := m.cfg.APIBase
			if base == "" {
				base = "https://api.telegram.org"
			}
			ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			_, err := (&botAPI{base: base, token: s.Token, http: m.http}).getMe(ctx)
			cancel()
			if err != nil {
				fail(w, 400, "токен не подошёл: "+err.Error())
				return
			}
			if req.Enabled == nil {
				s.Enabled = true // a token given: the bot is meant to work
			}
		}
	}
	b, _ := json.Marshal(s)
	if err := m.store.SetKV(r.Context(), "settings", b); err != nil {
		fail(w, 500, err.Error())
		return
	}
	m.mu.Lock()
	m.set = s
	m.mu.Unlock()
	m.log.Info("telegram: settings", "enabled", s.Enabled, "token", s.Token != "", "auto", s.Auto, "by", v.Name)
	if req.Enabled == nil && req.Token == nil {
		core.WriteJSON(w, 200, m.adminView()) // nothing the bot must be restarted for
		return
	}
	m.apply()
	// the bot's name comes from getMe in the poller: a moment
	deadline := time.Now().Add(5 * time.Second)
	for s.Enabled && s.Token != "" && time.Now().Before(deadline) {
		if on, _ := m.on(); on {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	core.WriteJSON(w, 200, m.adminView())
}

func (m *Module) handleRequest(w http.ResponseWriter, r *http.Request) {
	v, ok := admin(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		fail(w, 400, "bad id")
		return
	}
	var req struct {
		Action string `json:"action"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req) != nil {
		fail(w, 400, "bad request")
		return
	}
	switch req.Action {
	case "approve":
		_, err = m.approve(r.Context(), id, v.Name)
	case "reject":
		_, err = m.reject(r.Context(), id, v.Name)
	case "clear":
		err = m.clear(r.Context(), id)
	default:
		fail(w, 400, "action: approve, reject или clear")
		return
	}
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	core.WriteJSON(w, 200, m.adminView())
}

// handleSetUser: an admin sets a user's Telegram — {"telegram": "123456789" | "@username" | ""}
func (m *Module) handleSetUser(w http.ResponseWriter, r *http.Request) {
	v, ok := admin(w, r)
	if !ok {
		return
	}
	var req struct {
		Telegram string `json:"telegram"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req) != nil {
		fail(w, 400, "bad request")
		return
	}
	if err := m.setTelegram(r.Context(), r.PathValue("name"), req.Telegram, v.Name); err != nil {
		fail(w, 400, err.Error())
		return
	}
	core.WriteJSON(w, 200, m.adminView())
}
