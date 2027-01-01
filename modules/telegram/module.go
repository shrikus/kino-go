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
//	GET  /api/auth/telegram            {"on", "bot", "auto", "down"}  the login screen: the bot is on; new people
//	                                   are let in without an admin; down: it is set up, but Telegram takes its token
//	                                   no more (banned, deleted) or froze it (open)
//	POST /api/auth/telegram            {"pin"?} -> {"token", "url", "check", "expires"}  a login link for this device
//	                                   (open; from a children's profile: the parents' PIN); 10 per address, 500 in
//	                                   all (the oldest goes); check: 4 digits the bot's question repeats
//	GET  /api/auth/telegram/{token}    {"state": "wait" | "pending" | "confirm" | "rejected" | "denied" | "ok" |
//	                                   "gone"}  confirm: the bot asked the person; denied: they said «Это не я»; on
//	                                   "ok" the device is logged in
//	GET  /m/telegram/me                {"on", "bot", "down", "linked": {"id", "username", "name"} | null, "no_pass"}
//	POST /m/telegram/link              -> {"token", "url", "check", "expires"}  a link to bind one's Telegram (not a
//	                                   guest, not a children's profile); bound on the person's «Да, это я»
//	GET  /m/telegram/link/{token}      {"state": "wait" | "confirm" | "ok" | "denied" | "taken" | "gone"}
//	POST /m/telegram/unlink            one's own Telegram unbound
//	GET  /m/telegram/admin             (admin) {"enabled", "token", "bot", "error", "requests", "rejected", "linked",
//	                                   "pre"}
//	POST /m/telegram/admin             (admin) {"enabled"?, "token"?, "auto"?}  "" clears the token; a token is checked
//	                                   first; auto: new people are let in without an admin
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
	"errors"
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
	Auto    bool   `json:"auto"` // new people are let in at once, without an admin (autoPerHour of them)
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
	NoPassword(ctx context.Context, name string) error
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
	done  string // how it was decided, for the messages sent meanwhile (start)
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
	codesPerIP  = 10
	codesMax    = 500
	// codeIdle: a code nobody Started for so long may make room for a new one when codesMax are live
	codeIdle = 2 * time.Minute
	// codesPerMinute: new codes in all per minute (a flood from many addresses is refused, not let in)
	codesPerMinute = 120
	// codesPerIPMinute: of them from one address, those replaced by the same device's next one too
	codesPerIPMinute = 20
	// autoPerHour: people let in without an admin per hour; the ones above it wait for an admin as usual
	autoPerHour = 30
)

type Module struct {
	cfg   Config
	log   *slog.Logger
	store *core.Store
	acc   accounts
	http  *http.Client
	// public: the config's public_url
	public string

	cmdMu    sync.Mutex // commands
	mu       sync.Mutex
	set      settings
	bot      string // the bot's @username (getMe), "" — none yet
	botErr   string // why the bot is not working
	dead     bool   // Telegram takes the bot's token no more (errToken): the bot is off until it does again
	api      *botAPI
	stop     context.CancelFunc
	links    map[string]*link // by user
	byTG     map[int64]string // Telegram id -> user
	requests map[int64]*request
	rejected map[int64]*rejectedMark
	pre      map[string]*prelink   // an admin's pre-links: by username, lower case
	codes    map[string]*code      // by the code in the link
	made     window                // codes made lately (newCode)
	madeBy   map[string]*window    // the same by address
	lanes    lanes                 // what people sent, being answered (poll)
	autoed   []time.Time           // when people were let in without an admin, the last hour's
	autoOnce map[int64]bool        // Telegrams that had their account without an admin: another one is an admin's to give
	asked    map[int64][]time.Time // questions about payments passed to the admins (pay.go)
	helping  map[int64]time.Time   // who pressed «Поддержка», when: their next messages are the question (shop.go)
	says     map[int64]*window     // messages and presses of each person this minute (floods)
	offsets  map[string]int64      // by the bot's id: the next update to ask for (those before it are handled)
	ctx      context.Context       // the module's life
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
	m.ctx, m.public = ctx, h.PublicURL()
	m.load(ctx)
	m.noPasswords(ctx)
	core.OnUserRenamed(m.renamed)
	core.OnUserRemoved(m.removed)
	m.routes(h.HTTP())
	h.Jobs().Every("telegram-asks", 24*time.Hour, 10*time.Minute, func(ctx context.Context) error { m.forgetAsks(ctx); return nil })
	live.Store(m)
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
	m.autoOnce = map[int64]bool{}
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
	all, _ = m.store.KVPrefix(ctx, "auto/")
	for k := range all {
		if id, err := strconv.ParseInt(strings.TrimPrefix(k, "auto/"), 10, 64); err == nil {
			m.autoOnce[id] = true
		}
	}
	// a user removed while persist could not write: what is left of them is not a later user's of the same name.
	// No users at all: their list was not read, nothing is dropped
	users := len(m.acc.List()) > 0
	gone := func(key, user string) bool {
		if _, ok := m.acc.Get(user); ok || !users || user == "" {
			return false
		}
		m.log.Warn("telegram: what a removed user left is dropped", "key", key)
		if err := m.store.DeleteKV(ctx, key); err != nil {
			m.log.Error("telegram: store", "key", key, "err", err)
		}
		return true
	}
	all, _ = m.store.KVPrefix(ctx, "link/")
	for k, b := range all {
		var l link
		if json.Unmarshal(b, &l) == nil && l.User != "" && l.TG.ID != 0 && !gone(k, l.User) {
			m.links[l.User] = &l
			m.byTG[l.TG.ID] = l.User
		}
	}
	all, _ = m.store.KVPrefix(ctx, "prelink/")
	for k, b := range all {
		var p prelink
		if json.Unmarshal(b, &p) == nil && p.User != "" && p.Username != "" && m.links[p.User] == nil && !gone(k, p.User) {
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
	// questions noted before the key had the bot's id: this bot's
	if bot := botID(m.set.Token); bot != "" {
		all, _ = m.store.KVPrefix(ctx, "ask/")
		for k, b := range all {
			if rest := strings.TrimPrefix(k, "ask/"); strings.Count(rest, "/") == 1 && m.store.SetKV(ctx, "ask/"+bot+"/"+rest, b) == nil {
				m.store.DeleteKV(ctx, k)
			}
		}
	}
}

// noPasswords, once: the users made here before the core kept that their password is one nobody knows. One linked the
// moment they were made was made by approve; anybody else had an account first
func (m *Module) noPasswords(ctx context.Context) {
	const key = "nopass"
	if _, ok, err := m.store.KV(ctx, key); ok || err != nil || len(m.acc.List()) == 0 {
		return
	}
	m.mu.Lock()
	made := []string{}
	for user, l := range m.links {
		if u, ok := m.acc.Get(user); ok && !u.Admin && u.Created > 0 && l.At >= u.Created && l.At-u.Created <= 5 {
			made = append(made, user)
		}
	}
	m.mu.Unlock()
	for _, u := range made {
		if err := m.acc.NoPassword(ctx, u); err != nil {
			m.log.Error("telegram: no password", "user", u, "err", err)
			return // the rest at the next start
		}
	}
	if err := m.store.SetKV(ctx, key, []byte("1")); err != nil {
		m.log.Error("telegram: store", "key", key, "err", err)
	}
	m.log.Info("telegram: users who may set their first password", "n", len(made))
}

func idKey(id int64) string { return strconv.FormatInt(id, 10) }

// persist writes what memory holds now for these users' links, pre-links (by username) and Telegram ids' requests
// and turned-down marks — set or deleted as memory has them. Under m.mu: the store follows the order the changes
// were made in, so a change written late never brings back what a later one removed. Written though the one who asked
// has gone (a closed page): a link left in the store would be back after a restart.
func (m *Module) persist(ctx context.Context, users, pres []string, ids []int64) {
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer stop()
	m.mu.Lock()
	defer m.mu.Unlock()
	put := func(key string, v any, ok bool) {
		var err error
		if ok {
			b, _ := json.Marshal(v)
			err = m.store.SetKV(ctx, key, b)
		} else {
			err = m.store.DeleteKV(ctx, key)
		}
		if err != nil {
			m.log.Error("telegram: store", "key", key, "err", err)
		}
	}
	for _, u := range users {
		if u == "" {
			continue
		}
		l := m.links[u]
		put("link/"+u, l, l != nil)
	}
	for _, p := range pres {
		if p == "" {
			continue
		}
		x := m.pre[p]
		put("prelink/"+p, x, x != nil)
	}
	for _, id := range ids {
		if id == 0 {
			continue
		}
		q := m.requests[id]
		put("request/"+idKey(id), q, q != nil)
		x := m.rejected[id]
		put("rejected/"+idKey(id), x, x != nil)
	}
}

// renamed: a user got another name — their link follows them
func (m *Module) renamed(ctx context.Context, from, to string) {
	m.mu.Lock()
	pre := ""
	if p := m.preOf(from); p != nil {
		p.User = to
		pre = p.Username
	}
	if l := m.links[from]; l != nil {
		delete(m.links, from)
		l.User = to
		m.links[to] = l
		m.byTG[l.TG.ID] = to
	}
	m.mu.Unlock()
	m.persist(ctx, []string{from, to}, []string{pre}, nil)
}

// removed: a user removed — their link goes
func (m *Module) removed(ctx context.Context, user string) {
	m.mu.Lock()
	pre := ""
	if p := m.preOf(user); p != nil {
		delete(m.pre, p.Username)
		pre = p.Username
	}
	if l := m.links[user]; l != nil {
		delete(m.links, user)
		delete(m.byTG, l.TG.ID)
	}
	for c, x := range m.codes { // what was asked of them is not a later user's of the same name
		if x.user == user && x.live() {
			delete(m.codes, c)
		}
	}
	m.mu.Unlock()
	m.persist(ctx, []string{user}, []string{pre}, nil)
}

// on: the bot works (switched on, a token, Telegram knows it and still does)
func (m *Module) on() (bool, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.set.Enabled && m.set.Token != "" && m.bot != "" && !m.dead && !m.frozen(), m.bot
}

// frozen: Telegram froze the bot; m.mu held
func (m *Module) frozen() bool { return m.api != nil && m.api.frozen.Load() }

// down: the bot is set up and switched on, but Telegram takes its token no more or froze it. A network failure is not that: the
// bot is as it was
func (m *Module) down() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.set.Enabled && m.set.Token != "" && (m.dead || m.frozen())
}

// apply (re)starts the bot as the settings say: the old poller stops, a new one starts when on with a token
func (m *Module) apply() {
	m.mu.Lock()
	if m.stop != nil {
		m.stop()
		m.stop = nil
	}
	m.bot, m.botErr, m.dead, m.api = "", "", false, nil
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

// lanes: what people send is handled one by one for each of them, for a few people at once
type lanes struct {
	mu sync.Mutex
	m  map[int64][]func() // waiting, by person; one that is there is being handled
	n  int                // all that wait or are being handled
	at int                // the people being handled now
	// changed is closed and made anew when something is done
	changed chan struct{}
}

const (
	laneCount = 4
	// laneMost: with so many waiting the bot asks for no more
	laneMost = 300
	// batchWait: how long the next updates wait for the last ones: Telegram gives 10 s to answer before a payment
	batchWait = 2 * time.Second
)

func (l *lanes) add(id int64, f func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m, l.changed = map[int64][]func(){}, make(chan struct{})
	}
	list, busy := l.m[id]
	l.m[id] = append(list, f)
	l.n++
	if !busy {
		go l.run(id)
	}
}

func (l *lanes) run(id int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for len(l.m[id]) > 0 {
		for l.at >= laneCount {
			c := l.changed
			l.mu.Unlock()
			<-c
			l.mu.Lock()
		}
		f := l.m[id][0]
		l.m[id] = l.m[id][1:]
		l.at++
		l.mu.Unlock()
		f()
		l.mu.Lock()
		l.at--
		l.n--
		close(l.changed)
		l.changed = make(chan struct{})
	}
	delete(l.m, id)
}

// wait: until all is handled, or for batchWait while not too much is left
func (l *lanes) wait(ctx context.Context) {
	late := time.NewTimer(batchWait)
	defer late.Stop()
	for over := false; ; {
		l.mu.Lock()
		n, c := l.n, l.changed
		l.mu.Unlock()
		if n == 0 || over && n < laneMost {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-late.C:
			over = true
		case <-c:
		}
	}
}

// from: who sent an update that may be handled beside other people's (0 — a payment: handled before the next updates
// are asked for, Telegram forgets it then)
func (u tgUpdate) from() int64 {
	switch {
	case u.Message != nil && u.Message.Paid == nil && u.Message.From != nil:
		return u.Message.From.ID
	case u.Callback != nil:
		return u.Callback.From.ID
	}
	return 0
}

// poll: the bot's loop — who it is, then the updates; a failure waits (5 s doubling to 5 min)
func (m *Module) poll(ctx context.Context, api *botAPI) {
	wait := 5 * time.Second
	pause := func(err error) bool {
		m.mu.Lock()
		if m.api == api {
			m.botErr = err.Error()
			if errors.Is(err, errToken) {
				m.dead = true
				m.botErr = "Telegram не принимает токен бота: бот заблокирован, удалён или токен сменён (" + m.botErr + ")"
			}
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
				m.bot, m.botErr, m.dead = me.Username, "", false
			}
			m.mu.Unlock()
			m.log.Info("telegram: bot on", "bot", "@"+me.Username)
			m.commands(ctx, api)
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
	asked := time.Now()
	for {
		if api.frozen.Load() && time.Since(asked) >= 5*time.Minute { // the list of commands: harmless, and refused while frozen
			m.commands(ctx, api)
			asked = time.Now()
		}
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
			m.botErr, m.dead = "", false
		}
		m.mu.Unlock()
		was := offset
		for _, u := range ups { // Telegram waits 10 s for these: not behind everybody's messages
			if u.PreCheckout != nil && u.ID >= offset {
				go m.handle(ctx, api, u)
			}
		}
		for _, u := range ups {
			if ctx.Err() != nil {
				break // stopped: the rest is the next poller's
			}
			if u.ID < offset {
				continue
			}
			if id := u.from(); id != 0 {
				m.lanes.add(id, func() { m.handle(m.ctx, api, u) }) // by the module's life: the next poller does not get it
			} else if u.PreCheckout == nil {
				m.handle(ctx, api, u)
			}
			offset = u.ID + 1
			m.mu.Lock()
			m.offsets[bot] = offset
			m.mu.Unlock()
		}
		m.lanes.wait(ctx)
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
