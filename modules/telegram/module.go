// Package telegram: signing up and logging in through the server's own Telegram bot. A device's login screen shows a
// link to the bot (and a QR code of it, for a TV) and a check code; a person taps Start, and the bot tells the server
// who they are: one whose Telegram is linked to a user is asked in the bot whether to log that device in (the device,
// its address, the check code) and their «Да, это я» logs it in as them; anybody else leaves a request that an admin lets
// in or turns down — in the bot (admins who linked their Telegram get it with buttons) or in Settings → Администрирование → Пользователи. A
// user let in is a regular user (an admin can rename them, give a password). Logged-in users link their own Telegram
// in Settings (admins do, to get the requests). The password login stays as it is.
//
// The bot is the owner's: made in @BotFather, its token given in Settings → Администрирование → Telegram-бот (or the config) and kept on the
// server. It asks Telegram for its updates (long polling: a server at home has no address Telegram could call).
//
//	GET  /api/auth/telegram            {"on", "bot"}  the login screen: the bot is on (open)
//	POST /api/auth/telegram            {"pin"?} -> {"token", "url", "check", "expires"}  a login link for this device
//	                                   (open; from a children's profile: the parents' PIN); 3 per address, 500 in
//	                                   all (the oldest goes); check: 4 digits the bot's question repeats
//	GET  /api/auth/telegram/{token}    {"state": "wait" | "pending" | "confirm" | "rejected" | "denied" | "ok" |
//	                                   "gone"}  confirm: the bot asked the person; denied: they said «Это не я»; on
//	                                   "ok" the device is logged in
//	GET  /m/telegram/me                {"on", "bot", "linked": {"id", "username", "name"} | null}
//	POST /m/telegram/link              -> {"token", "url", "check", "expires"}  a link to bind one's Telegram (not a
//	                                   guest, not a children's profile); bound on the person's «Да, это я»
//	GET  /m/telegram/link/{token}      {"state": "wait" | "confirm" | "ok" | "denied" | "taken" | "gone"}
//	POST /m/telegram/unlink            one's own Telegram unbound
//	GET  /m/telegram/admin             (admin) {"enabled", "token", "bot", "error", "requests", "rejected", "linked",
//	                                   "pre"}
//	POST /m/telegram/admin             (admin) {"enabled"?, "token"?}  "" clears the token; a token is checked first
//	POST /m/telegram/requests/{id}     (admin) {"action": "approve" | "reject" | "clear"}  clear: a turned-down
//	                                   request forgotten (that person may ask again)
//	POST /m/telegram/users/{name}      (admin) {"telegram": "123456789" | "@username" | ""}  an existing account's
//	                                   Telegram: an id is linked at once, a username waits for its first Start
//	                                   for a week (prelink.go; given again: renewed; not for an admin), "" clears
//	                                   both
package telegram

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"kino-go/core"
)

func init() { core.Register("telegram", func() core.Module { return &Module{} }) }

// Config: the module's section. Its "enabled" is the core's (false — no module at all), so the bot has no switch of
// its own here: a token in the config turns the login on, Settings → Администрирование → Telegram-бот can turn it off.
type Config struct {
	Token   string `json:"token"`    // the bot's token from @BotFather: a secret
	APIBase string `json:"api_base"` // the Bot API's address: tests only (a fake one); empty — Telegram's own
}

// settings: what an admin saved in Settings → Администрирование → Telegram-бот — over the config's token as a whole
type settings struct {
	Enabled bool   `json:"enabled"`
	Token   string `json:"token"`
}

// accounts: the users (core.Accounts; a fake in tests)
type accounts interface {
	Get(name string) (core.Account, bool)
	List() []core.Account
	Create(ctx context.Context, wanted string) (string, error)
	Discard(ctx context.Context, name string) error
	Login(w http.ResponseWriter, r *http.Request, user, how string) error
	KidsLeave(w http.ResponseWriter, r *http.Request) bool
	Throttled(ip string) bool
	Device(w http.ResponseWriter, r *http.Request) string
	DeviceOf(r *http.Request) string
	DeviceName(r *http.Request) string
}

// link: a user's Telegram
type link struct {
	User string `json:"user"`
	TG   tgUser `json:"tg"`
	At   int64  `json:"at"`
}

// note: a message about a request in an admin's chat (edited when the request is decided)
type note struct {
	Chat int64 `json:"chat"`
	Msg  int64 `json:"msg"`
}

// request: somebody unknown asked to come in
type request struct {
	TG    tgUser `json:"tg"`
	At    int64  `json:"at"`
	Notes []note `json:"notes,omitempty"`
	code  string // the login link it came with: the device is asked about once it is let in
	busy  bool   // an admin is letting it in this moment (approve): nothing else answers it meanwhile
}

// rejectedMark: a request turned down — that person's Start does not bother the admins again
type rejectedMark struct {
	TG tgUser `json:"tg"`
	At int64  `json:"at"`
	By string `json:"by"`
}

const (
	maxRequests = 50 // waiting requests at most: more are refused until admins decide
	codeLife    = 10 * time.Minute
	codesPerIP  = 3
	codesMax    = 500
)

type Module struct {
	cfg   Config
	log   *slog.Logger
	store *core.Store
	acc   accounts
	http  *http.Client

	mu       sync.Mutex
	set      settings
	bot      string // the bot's @username (getMe), "" — none yet
	botErr   string // why the bot is not working
	api      *botAPI
	stop     context.CancelFunc
	links    map[string]*link // by user
	byTG     map[int64]string // Telegram id -> user
	requests map[int64]*request
	rejected map[int64]*rejectedMark
	pre      map[string]*prelink // an admin's pre-links: by username, lower case
	codes    map[string]*code    // by the code in the link
	offsets  map[string]int64    // by the bot's id: the next update to ask for (those before it are handled)
	ctx      context.Context     // the module's life
}

func (m *Module) Manifest() core.Manifest {
	return core.Manifest{ID: "telegram", Name: "Telegram", Version: "1"}
}

func (m *Module) Init(ctx context.Context, h *core.Host) error {
	if err := h.Config(&m.cfg); err != nil {
		return err
	}
	m.log, m.store, m.acc = h.Log(), h.Store(), h.Accounts()
	m.http = &http.Client{Timeout: 45 * time.Second}
	m.ctx = ctx
	m.load(ctx)
	core.OnUserRenamed(m.renamed)
	core.OnUserRemoved(m.removed)
	m.routes(h.HTTP())
	m.apply()
	return nil
}

// load reads the saved settings, links, requests and turned-down marks
func (m *Module) load(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.links, m.byTG = map[string]*link{}, map[int64]string{}
	m.requests, m.rejected, m.codes = map[int64]*request{}, map[int64]*rejectedMark{}, map[string]*code{}
	m.pre, m.offsets = map[string]*prelink{}, map[string]int64{}
	m.set = settings{Enabled: m.cfg.Token != "", Token: m.cfg.Token}
	if b, ok, _ := m.store.KV(ctx, "settings"); ok {
		var s settings
		if json.Unmarshal(b, &s) == nil {
			m.set = s
		}
	}
	all, _ := m.store.KVPrefix(ctx, "offset/")
	for k, b := range all {
		if n, err := strconv.ParseInt(string(b), 10, 64); err == nil {
			m.offsets[strings.TrimPrefix(k, "offset/")] = n
		}
	}
	all, _ = m.store.KVPrefix(ctx, "link/")
	for _, b := range all {
		var l link
		if json.Unmarshal(b, &l) == nil && l.User != "" && l.TG.ID != 0 {
			m.links[l.User] = &l
			m.byTG[l.TG.ID] = l.User
		}
	}
	all, _ = m.store.KVPrefix(ctx, "prelink/")
	for _, b := range all {
		var p prelink
		if json.Unmarshal(b, &p) == nil && p.User != "" && p.Username != "" && m.links[p.User] == nil {
			m.pre[p.Username] = &p
		}
	}
	all, _ = m.store.KVPrefix(ctx, "request/")
	for _, b := range all {
		var q request
		if json.Unmarshal(b, &q) == nil && q.TG.ID != 0 {
			m.requests[q.TG.ID] = &q
		}
	}
	all, _ = m.store.KVPrefix(ctx, "rejected/")
	for _, b := range all {
		var x rejectedMark
		if json.Unmarshal(b, &x) == nil && x.TG.ID != 0 {
			m.rejected[x.TG.ID] = &x
		}
	}
}

func idKey(id int64) string { return strconv.FormatInt(id, 10) }

func (m *Module) saveLink(ctx context.Context, l *link) {
	b, _ := json.Marshal(l)
	m.store.SetKV(ctx, "link/"+l.User, b)
}

func (m *Module) saveRequest(ctx context.Context, q *request) {
	b, _ := json.Marshal(q)
	m.store.SetKV(ctx, "request/"+idKey(q.TG.ID), b)
}

func (m *Module) saveRejected(ctx context.Context, x *rejectedMark) {
	b, _ := json.Marshal(x)
	m.store.SetKV(ctx, "rejected/"+idKey(x.TG.ID), b)
}

// renamed: a user got another name — their link follows them
func (m *Module) renamed(ctx context.Context, from, to string) {
	m.mu.Lock()
	if p := m.preOf(from); p != nil {
		p.User = to
		m.mu.Unlock()
		m.savePre(ctx, p)
		m.mu.Lock()
	}
	l := m.links[from]
	if l == nil {
		m.mu.Unlock()
		return
	}
	delete(m.links, from)
	l.User = to
	m.links[to] = l
	m.byTG[l.TG.ID] = to
	m.mu.Unlock()
	m.store.DeleteKV(ctx, "link/"+from)
	m.saveLink(ctx, l)
}

// removed: a user removed — their link goes
func (m *Module) removed(ctx context.Context, user string) {
	m.mu.Lock()
	if p := m.preOf(user); p != nil {
		delete(m.pre, p.Username)
		m.mu.Unlock()
		m.store.DeleteKV(ctx, "prelink/"+p.Username)
		m.mu.Lock()
	}
	l := m.links[user]
	if l != nil {
		delete(m.links, user)
		delete(m.byTG, l.TG.ID)
	}
	m.mu.Unlock()
	if l != nil {
		m.store.DeleteKV(ctx, "link/"+user)
	}
}

// on: the bot works (switched on, a token, Telegram knows it)
func (m *Module) on() (bool, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.set.Enabled && m.set.Token != "" && m.bot != "", m.bot
}

// apply (re)starts the bot as the settings say: the old poller stops, a new one starts when on with a token
func (m *Module) apply() {
	m.mu.Lock()
	if m.stop != nil {
		m.stop()
		m.stop = nil
	}
	m.bot, m.botErr, m.api = "", "", nil
	set := m.set
	if !set.Enabled || set.Token == "" {
		m.mu.Unlock()
		return
	}
	base := m.cfg.APIBase
	if base == "" {
		base = "https://api.telegram.org"
	}
	api := &botAPI{base: base, token: set.Token, http: m.http}
	ctx, stop := context.WithCancel(m.ctx)
	m.api, m.stop = api, stop
	m.mu.Unlock()
	go m.poll(ctx, api)
}

// poll: the bot's loop — who it is, then the updates, one by one; a failure waits (5 s doubling to 5 min)
func (m *Module) poll(ctx context.Context, api *botAPI) {
	wait := 5 * time.Second
	pause := func(err error) bool {
		m.mu.Lock()
		if m.api == api {
			m.botErr = err.Error()
		}
		m.mu.Unlock()
		m.log.Warn("telegram: bot", "err", err, "retry", wait)
		select {
		case <-ctx.Done():
			return false
		case <-time.After(wait):
		}
		wait = min(wait*2, 5*time.Minute)
		return true
	}
	for {
		me, err := api.getMe(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			m.mu.Lock()
			if m.api == api {
				m.bot, m.botErr = me.Username, ""
			}
			m.mu.Unlock()
			m.log.Info("telegram: bot on", "bot", "@"+me.Username)
			break
		}
		if !pause(err) {
			return
		}
	}
	wait = 5 * time.Second
	// where the last poller (this bot's, before a restart of the bot or the server) stopped: an update handled is
	// not handled again
	bot := botID(api.token)
	m.mu.Lock()
	offset := m.offsets[bot]
	m.mu.Unlock()
	for {
		ups, err := api.updates(ctx, offset, 25*time.Second)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			if !pause(err) {
				return
			}
			continue
		}
		wait = 5 * time.Second
		m.mu.Lock()
		if m.api == api {
			m.botErr = ""
		}
		m.mu.Unlock()
		was := offset
		for _, u := range ups {
			if ctx.Err() != nil {
				break // stopped: the rest is the next poller's
			}
			if u.ID < offset {
				continue
			}
			m.handle(ctx, api, u)
			offset = u.ID + 1
			m.mu.Lock()
			m.offsets[bot] = offset
			m.mu.Unlock()
		}
		if offset != was && bot != "" {
			m.store.SetKV(m.ctx, "offset/"+bot, []byte(strconv.FormatInt(offset, 10)))
		}
	}
}

// botID: the bot's own id, the token's part before «:» (update ids are a bot's own)
func botID(token string) string {
	id, _, _ := strings.Cut(token, ":")
	return id
}
