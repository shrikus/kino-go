// Package rent: TorrServers the server's owner lends to its users. Each is a machine of its own with a TorrServer
// behind a gate (package gate, install/ts-node); an admin adds it here, gets its key, and gives users a term. Nothing
// shows to anybody until there is a server and a term, or the sale is on (sale.go: a free try, plans for Telegram Stars).
// An admin may give a term by hand too. watch.go looks after the servers' certificates.
//
// A user's rented server takes the place of their own TorrServer on all their devices (torrserver.SetRented), unless
// they choose their own. It is the same one from play to play, and another when it stops reporting.
//
//	GET  /m/rent/me                 the asker's: {"active", "until", "streams", "ips", "use", "servers", "server",
//	                                "auto", "url", "login", "password"}; {"active": false} — none;
//	                                with the sale on, "sale": {"plans", "try_days", "rub", "full"}
//	POST /m/rent/me                 {"use"?: bool, "server"?: id (0 — chosen by the server), "new_password"?: true}
//	GET  /m/rent/admin              (admin) {"servers", "terms", "sale", "payments", "month"}
//	POST /m/rent/servers            (admin) {"name", "url"} -> {"id", "key"}  the key is shown once
//	POST /m/rent/servers/{id}       (admin) {"name"?, "url"?, "on"?, "new_key"?: true} -> {"key"?}
//	DELETE /m/rent/servers/{id}     (admin)
//	POST /m/rent/terms/{user}       (admin) {"days"?, "streams"?, "ips"?}  days are added to what is left (may be
//	                                negative); a user without a term gets one
//	DELETE /m/rent/terms/{user}     (admin) ends now
//	POST /api/rent/sync             (a gate, by its key) its report -> {"accounts"}
package rent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"kino-go/core"
	"kino-go/gate"
	"kino-go/modules/telegram"
	"kino-go/modules/torrserver"
)

func init() { core.Register("rent", func() core.Module { return &Module{} }) }

const (
	defStreams = 3
	defIPs     = 3
	maxDays    = 3660
	// aliveFor: a server that did not report for longer is not given (a gate reports every 5 s)
	aliveFor = 90 * time.Second
)

// awaitFor: a new login reaches the gates in 5 s, when they are there
var awaitFor = 12 * time.Second

const schema = `
CREATE TABLE IF NOT EXISTS rent_servers (
	id   INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT    NOT NULL,
	url  TEXT    NOT NULL,
	key  TEXT    NOT NULL UNIQUE,         -- sha256 of its key, hex
	is_on INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS rent_terms (
	user     TEXT    PRIMARY KEY,
	login    TEXT    NOT NULL UNIQUE,     -- on the rented TorrServer
	password TEXT    NOT NULL,            -- shown to the user: another program (Lampa) needs it typed
	until    INTEGER NOT NULL,
	streams  INTEGER NOT NULL,
	ips      INTEGER NOT NULL,
	in_use   INTEGER NOT NULL DEFAULT 1,  -- 0: they chose their own TorrServer
	pinned   INTEGER NOT NULL DEFAULT 0,  -- the server they chose; 0 — ours to choose
	server   INTEGER NOT NULL DEFAULT 0   -- the one they are on
) WITHOUT ROWID;
`

type server struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	On   bool   `json:"on"`
	key  string
}

type term struct {
	User     string `json:"user"`
	Until    int64  `json:"until"`
	Streams  int    `json:"streams"`
	IPs      int    `json:"ips"`
	Use      bool   `json:"use"`
	Server   int64  `json:"server"`
	Trial    bool   `json:"trial,omitempty"` // the free try, or a day given to try: set where it is sent (trial)
	login    string
	password string
	pinned   int64
	told     int
	span     int
}

func (t term) active() bool { return time.Now().Unix() < t.Until }

type seen struct {
	at  time.Time
	rep gate.Report
}

type Module struct {
	db      *sql.DB
	store   *core.Store
	exists  func(user string) bool
	grown   func(user string) bool // not a children's profile
	invoice func(ctx context.Context, title, descr, payload string, stars int) (string, error)
	refund  func(ctx context.Context, payer int64, charge string) error
	public  string // the config's public_url
	log     *slog.Logger
	mu      sync.Mutex // the state below; the tables follow it
	servers map[int64]server
	terms   map[string]term
	seen    map[int64]seen              // the reports: not kept over a restart
	known   map[int64]map[string]string // the accounts each gate took last: login -> sum(password)
	started time.Time

	sale      sale
	certs     map[int64]cert
	downSince map[int64]down
	rolly     rollySettings
	cashier   func(key string) cashier // the payment service (a fake in tests)
	askedOld  time.Time                // askOpen's: the older orders
	refunding map[string]bool          // payments whose Stars are going back now (handleRefund)
	buying    map[string]chan struct{} // a user's orders are made one after another (turn)
	backs     sweep                    // askPaid's place
}

func (m *Module) Manifest() core.Manifest {
	return core.Manifest{ID: "rent", Name: "Аренда TorrServer", Version: "1", Deps: []string{"torrserver"}}
}

func (m *Module) Init(ctx context.Context, h *core.Host) error {
	m.invoice, m.refund, m.public = telegram.Invoice, telegram.Refund, h.PublicURL()
	if err := m.open(ctx, h.Store(), h.Log()); err != nil {
		return err
	}
	users := h.Accounts()
	m.exists = func(user string) bool { _, ok := users.Get(user); return ok }
	m.grown = func(user string) bool { a, ok := users.Get(user); return ok && !a.Kids }
	if len(users.List()) > 0 { // none at all: the list was not read, or the server is new
		if err := m.dropGone(ctx); err != nil {
			return err
		}
	}
	core.OnUserRemoved(m.removed)
	core.OnUserRenamed(m.rename)
	torrserver.SetRented(m.rented)
	torrserver.SetTerm(m.term)
	telegram.SetSeller(seller{m})
	r := h.HTTP()
	r.HandleFunc("GET /me", m.handleMe)
	r.HandleFunc("POST /me", m.handleSetMe)
	r.HandleFunc("GET /admin", admin(m.handleAdmin))
	r.HandleFunc("POST /servers", admin(m.handleAddServer))
	r.HandleFunc("POST /servers/{id}", admin(m.handleSetServer))
	r.HandleFunc("DELETE /servers/{id}", admin(m.handleDropServer))
	r.HandleFunc("POST /terms/{user}", admin(m.handleTerm))
	r.HandleFunc("DELETE /terms/{user}", admin(m.handleEnd))
	r.HandleFunc("POST /try", m.handleTry)
	r.HandleFunc("POST /orders", m.handleOrder)
	r.HandleFunc("GET /orders/{id}", m.handleOrderState)
	r.HandleFunc("POST /sale", admin(m.handleSale))
	r.HandleFunc("POST /payments/refund", admin(m.handleRefund))
	r.HandleRootFunc("POST /api/rent/sync", m.handleSync)
	r.HandleRootFunc("GET /api/rent/offer", m.handleOffer)
	r.HandleRootFunc("GET /rent", m.handlePage)
	r.HandleRootFunc("GET /rent/pay", m.handlePage)
	r.HandleRootFunc("POST /rent/pay", m.handlePay)
	r.HandleRootFunc("GET /rent/success", m.handleAfter)
	r.HandleRootFunc("GET /rent/fail", m.handleAfter)
	r.HandleRootFunc("POST /api/rent/rollypay", m.handleRolly)
	r.HandleFunc("POST /rolly", admin(m.handleSetRolly))
	r.HandleFunc("POST /rolly/test", admin(m.handleTestRolly))
	r.HandleRootFunc("GET /rent/terms", m.handlePage)
	r.HandleRootFunc("GET /rent/privacy", m.handlePage)
	h.Jobs().Every("rent-payments", 5*time.Minute, time.Minute, m.reconcile)
	h.Jobs().Every("rent-cards", 2*time.Minute, time.Minute, m.askOpen)
	h.Jobs().Every("rent-paid", 5*time.Minute, 3*time.Minute, m.askPaid)
	h.Jobs().Every("rent-reminders", 10*time.Minute, 2*time.Minute, m.remind)
	h.Jobs().Every("rent-certs", time.Minute, 10*time.Second, m.watchCerts)
	h.Jobs().Every("rent-servers", time.Minute, 2*time.Minute, m.watchServers)
	return nil
}

func (m *Module) open(ctx context.Context, store *core.Store, log *slog.Logger) error {
	db := store.DB
	m.db, m.store, m.log, m.started = db, store, log, time.Now()
	if m.cashier == nil {
		m.cashier = func(key string) cashier { return rolly{key, rollyBase} }
	}
	m.certs, m.downSince, m.refunding = map[int64]cert{}, map[int64]down{}, map[string]bool{}
	m.buying = map[string]chan struct{}{}
	m.servers, m.terms, m.seen = map[int64]server{}, map[string]term{}, map[int64]seen{}
	m.known = map[int64]map[string]string{}
	err := core.Migrate(ctx, db, "kino.db", "rent", []core.Migration{{Version: 1, Name: "servers and terms",
		Up: func(ctx context.Context, q core.Execer) error { _, err := q.ExecContext(ctx, schema); return err }},
		{Version: 2, Name: "the sale: orders, payments, tries", Up: func(ctx context.Context, q core.Execer) error {
			_, err := q.ExecContext(ctx, saleSchema)
			return err
		}},
		{Version: 3, Name: "the period of each payment", Up: func(ctx context.Context, q core.Execer) error {
			if _, err := q.ExecContext(ctx, periodSchema); err != nil {
				return err
			}
			return guessPeriods(ctx, q)
		}},
		{Version: 4, Name: "payments in roubles", Up: func(ctx context.Context, q core.Execer) error {
			_, err := q.ExecContext(ctx, cardSchema)
			return err
		}}}, log)
	if err != nil {
		return err
	}
	m.loadSale(ctx)
	m.loadRolly(ctx)
	rows, err := db.QueryContext(ctx, `SELECT id, name, url, key, is_on FROM rent_servers`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var s server
		if err := rows.Scan(&s.ID, &s.Name, &s.URL, &s.key, &s.On); err != nil {
			return err
		}
		m.servers[s.ID] = s
	}
	if err := rows.Err(); err != nil {
		return err
	}
	ts, err := db.QueryContext(ctx, `SELECT user, login, password, until, streams, ips, in_use, pinned, server, told, span FROM rent_terms`)
	if err != nil {
		return err
	}
	defer ts.Close()
	for ts.Next() {
		var t term
		if err := ts.Scan(&t.User, &t.login, &t.password, &t.Until, &t.Streams, &t.IPs, &t.Use, &t.pinned, &t.Server, &t.told, &t.span); err != nil {
			return err
		}
		m.terms[t.User] = t
	}
	return ts.Err()
}

// saveTerm (m.mu held): the table first, the memory after
func (m *Module) saveTerm(ctx context.Context, t term) error {
	err := putTerm(ctx, m.db, t)
	if err == nil {
		m.terms[t.User] = t
	}
	return err
}

func putTerm(ctx context.Context, q core.Execer, t term) error {
	_, err := q.ExecContext(ctx, `INSERT OR REPLACE INTO rent_terms
	(user, login, password, until, streams, ips, in_use, pinned, server, told, span) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		t.User, t.login, t.password, t.Until, t.Streams, t.IPs, t.Use, t.pinned, t.Server, t.told, t.span)
	return err
}

func (m *Module) end(ctx context.Context, user string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	err := m.tx(ctx, func(tx *sql.Tx) (term, error) {
		if _, err := tx.ExecContext(ctx, `DELETE FROM rent_terms WHERE user = ?`, user); err != nil {
			return term{}, err
		}
		return term{}, cut(ctx, tx, user, time.Now().Unix())
	})
	if err == nil {
		delete(m.terms, user)
	}
	return err
}

// kept: a context for what must be written though the one who asked has gone (a closed page), not without end
func kept(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
}

// gone: after the name of a removed user, in what is kept of them: no user's name can have it
const gone = " (удалён)"

// dropGone: users removed while their hook could not write (removed): what is left under their names is not a later
// user's of the same name
func (m *Module) dropGone(ctx context.Context) error {
	rows, err := m.db.QueryContext(ctx, `SELECT user FROM rent_terms UNION SELECT user FROM rent_orders UNION SELECT user FROM rent_payments WHERE lost = 0`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var list []string
	for rows.Next() {
		var user string
		if err := rows.Scan(&user); err != nil {
			return err
		}
		if !strings.HasSuffix(user, gone) && !m.exists(user) {
			list = append(list, user)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for _, user := range list {
		m.log.Warn("what a removed user left is dropped", "user", user, "until", m.terms[user].Until)
		m.removed(ctx, user)
	}
	return nil
}

// removed: a user is gone — their term too; their payments and orders stay under a name nobody can have: giving a
// payment back never takes the days of a later user of the same name, an invoice still open never gives them any
func (m *Module) removed(ctx context.Context, user string) {
	ctx, stop := kept(ctx)
	defer stop()
	if err := m.end(ctx, user); err != nil {
		m.log.Error("removed", "user", user, "err", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.terms, user) // not written: the next start sees to it (dropGone)
	for _, q := range []string{`UPDATE rent_payments SET user = ? WHERE user = ?`, `UPDATE rent_orders SET user = ? WHERE user = ?`} {
		if _, err := m.db.ExecContext(ctx, q, user+gone, user); err != nil {
			m.log.Error("removed", "user", user, "err", err)
		}
	}
}

func (m *Module) rename(ctx context.Context, from, to string) {
	ctx, stop := kept(ctx)
	defer stop()
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.terms[from]
	if _, err := m.db.ExecContext(ctx, `UPDATE rent_terms SET user = ? WHERE user = ?`, to, from); err != nil {
		m.log.Error("rename", "err", err)
		return
	}
	for _, q := range []string{`UPDATE rent_orders SET user = ? WHERE user = ?`, `UPDATE rent_payments SET user = ? WHERE user = ?`} {
		if _, err := m.db.ExecContext(ctx, q, to, from); err != nil {
			m.log.Error("rename", "err", err)
		}
	}
	if !ok {
		return
	}
	delete(m.terms, from)
	t.User = to
	m.terms[to] = t
}

// alive (m.mu held): the server is on, its https works, it reports, and its TorrServer answers. Just after our own start nobody has
// reported yet: all are taken as alive.
func (m *Module) alive(id int64) bool {
	s, ok := m.servers[id]
	if !ok || !s.On || m.certs[id].fails >= 2 { // a broken https: the players would refuse it
		return false
	}
	x, ok := m.seen[id]
	if !ok {
		return time.Since(m.started) < aliveFor
	}
	return x.rep.Up && time.Since(x.at) < aliveFor
}

// ranked (m.mu held): the alive servers, the least loaded first — by what they send now, then by the users on them
func (m *Module) ranked() []server {
	on := map[int64]int{}
	for _, t := range m.terms {
		if t.active() && t.Use {
			on[t.Server]++
		}
	}
	var out []server
	for id, s := range m.servers {
		if m.alive(id) {
			out = append(out, s)
		}
	}
	// 100 Mbit/s of difference counts, less is noise
	load := func(s server) int { return int(m.seen[s.ID].rep.Mbps) / 100 }
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if load(a) != load(b) {
			return load(a) < load(b)
		}
		if on[a.ID] != on[b.ID] {
			return on[a.ID] < on[b.ID]
		}
		return a.ID < b.ID
	})
	return out
}

// place (m.mu held): the user's server and the one behind it; the user's changes only when it is gone. With none
// alive the last one stays: its error is the one to show.
func (m *Module) place(ctx context.Context, t term) (main, backup *server) {
	ranked := m.ranked()
	want := t.Server
	if t.pinned != 0 {
		want = t.pinned
	}
	if !m.alive(want) {
		if len(ranked) > 0 {
			want = ranked[0].ID
		} else if _, ok := m.servers[want]; !ok {
			return nil, nil
		}
	}
	if want != t.Server {
		t.Server = want
		if err := m.saveTerm(ctx, t); err != nil {
			m.log.Error("place", "err", err)
		}
	}
	s := m.servers[want]
	for i := range ranked {
		if ranked[i].ID != want {
			return &s, &ranked[i]
		}
	}
	return &s, nil
}

// ready (m.mu held): every gate at work took the term's login. Before that a server knows nobody by it and would ask for
// a password. A gate not heard since our own start knew it before.
func (m *Module) ready(t term) bool {
	for id := range m.servers {
		if k := m.known[id]; k != nil && m.alive(id) && k[t.login] != sum(t.password) {
			return false
		}
	}
	return true
}

// await: until the user's login is taken by the servers, for a while at most
func (m *Module) await(ctx context.Context, user string) {
	for stop := time.Now().Add(awaitFor); time.Now().Before(stop); {
		m.mu.Lock()
		t, ok := m.terms[user]
		done := !ok || !t.active() || m.ready(t)
		m.mu.Unlock()
		if done {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// term: torrserver's other question — until when the user's rental runs, in use or not (0: none)
func (m *Module) term(user string) (until int64, trial bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.terms[user]; ok && t.active() {
		return t.Until, t.trial()
	}
	return 0, false
}

// rented: torrserver's question — the user's rented server in use now (nil: none)
func (m *Module) rented(ctx context.Context, user string) *torrserver.Rented {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.terms[user]
	if !ok || !t.active() || !t.Use || !m.ready(t) {
		return nil
	}
	s, b := m.place(ctx, t)
	if s == nil {
		return nil
	}
	out := &torrserver.Rented{Name: s.Name, URL: s.URL, User: t.login, Password: t.password, Trial: t.trial(), Until: t.Until}
	if b != nil {
		out.Backup = &torrserver.Rented{Name: b.Name, URL: b.URL, User: t.login, Password: t.password}
	}
	return out
}

// random: n characters without look-alikes (typed with a remote)
func random(n int) string {
	const abc = "abcdefghjkmnpqrstuvwxyz23456789" // 31
	out := make([]byte, 0, n)
	for b := make([]byte, 1); len(out) < n; {
		rand.Read(b)
		if b[0] < 248 { // 8×31: no letter more often than another
			out = append(out, abc[b[0]%31])
		}
	}
	return string(out)
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func fail(w http.ResponseWriter, code int, msg string) {
	core.WriteJSON(w, code, map[string]string{"error": msg})
}

func broken(w http.ResponseWriter, err error) { fail(w, http.StatusInternalServerError, err.Error()) }

func read(w http.ResponseWriter, r *http.Request, v any) bool {
	err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(v)
	if err != nil && !errors.Is(err, io.EOF) {
		fail(w, http.StatusBadRequest, "bad request")
		return false
	}
	return true
}

func admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if v, ok := core.ViewerOf(r.Context()); !ok || !v.Admin {
			fail(w, http.StatusForbidden, "только для администратора")
			return
		}
		h(w, r)
	}
}

func (m *Module) handleMe(w http.ResponseWriter, r *http.Request) {
	v, _ := core.ViewerOf(r.Context())
	m.noteSite(r.Context(), v, core.BaseURL("", r))
	m.mu.Lock()
	defer m.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	t, ok := m.terms[v.Name]
	if !ok || v.Guest || !t.active() {
		out := map[string]any{"active": false}
		if canBuy(v) {
			m.addSale(r.Context(), out, v.Name)
		}
		if ok && !v.Guest {
			out["until"] = t.Until // it was, and ended
		}
		core.WriteJSON(w, 200, out)
		return
	}
	s, _ := m.place(r.Context(), t)
	t = m.terms[v.Name]
	type choice struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Up   bool   `json:"up"`
		URL  string `json:"url,omitempty"` // the viewer's device measures its way to each
	}
	list := []choice{}
	for id, x := range m.servers {
		if x.On {
			c := choice{ID: id, Name: x.Name, Up: m.alive(id)}
			if !v.Kids {
				c.URL = x.URL
			}
			list = append(list, c)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	out := map[string]any{"active": true, "trial": t.trial(), "until": t.Until, "streams": t.Streams, "ips": t.IPs, "use": t.Use,
		"servers": list, "server": t.Server, "auto": t.pinned == 0}
	if canBuy(v) {
		m.addSale(r.Context(), out, v.Name)
	}
	if s != nil && !v.Kids { // for other programs: not a child's business
		out["url"], out["login"], out["password"] = s.URL, t.login, t.password
	}
	core.WriteJSON(w, 200, out)
}

// addSale (m.mu held): what the asker may buy, while the sale is on
func (m *Module) addSale(ctx context.Context, out map[string]any, user string) {
	if !m.sale.On || len(m.servers) == 0 {
		return
	}
	list, why := m.plans(user)
	if m.sale.roubled() {
		for i := range list { // a copy: the plans set keep theirs
			list[i].Roubles = m.sale.card(list[i])
		}
		out["card_soon"] = true
		out["card"] = m.sale.cards // paid by them now, not some day
	}
	if !m.stars() { // switched off, or the bot that makes the invoices does not work: only the others pay
		out["stars_off"] = true
	}
	x := map[string]any{"plans": list, "rub": m.sale.Rub, "full": why}
	// the try asks for a Telegram: nobody links one while the bot is down
	if id := idOf(user); m.sale.TryDays > 0 && !m.tried(ctx, user, id) && (id != 0 || botOf() != "") {
		x["try_days"] = m.sale.TryDays
	}
	out["sale"] = x
}

// trial: the free try (span below zero, sale.go), or a day given by hand to try
func (t term) trial() bool { return t.span < 0 || t.span == 1 }

func (m *Module) handleSetMe(w http.ResponseWriter, r *http.Request) {
	v, ok := core.ViewerOf(r.Context())
	if !ok || v.Guest || v.Kids {
		fail(w, http.StatusForbidden, "здесь это не меняется")
		return
	}
	var req struct {
		Use    *bool  `json:"use"`
		Server *int64 `json:"server"`
		New    bool   `json:"new_password"`
	}
	if !read(w, r, &req) {
		return
	}
	err := func() error {
		m.mu.Lock()
		defer m.mu.Unlock()
		t, ok := m.terms[v.Name]
		if !ok || !t.active() {
			return errors.New("аренды сейчас нет")
		}
		if req.Use != nil {
			t.Use = *req.Use
		}
		if req.Server != nil {
			if s, ok := m.servers[*req.Server]; *req.Server != 0 && (!ok || !s.On) {
				return errors.New("нет такого сервера")
			}
			t.pinned = *req.Server
		}
		if req.New {
			t.password = random(12)
		}
		return m.saveTerm(r.Context(), t)
	}()
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.New {
		m.await(r.Context(), v.Name)
	}
	m.handleMe(w, r)
}

func (m *Module) handleAdmin(w http.ResponseWriter, r *http.Request) {
	pays, month, roubles, err := m.payments(r.Context())
	if err != nil {
		broken(w, err)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	type row struct {
		server
		Up     bool         `json:"up"`
		Seen   int64        `json:"seen"` // the last report; 0 — none since our start
		Report *gate.Report `json:"report,omitempty"`
		Cert   *cert        `json:"cert,omitempty"`
	}
	servers, terms := []row{}, []term{}
	for id, s := range m.servers {
		x := row{server: s}
		if v, ok := m.seen[id]; ok {
			x.Up, x.Seen, x.Report = m.alive(id), v.at.Unix(), &v.rep
		}
		if c, ok := m.certs[id]; ok {
			x.Cert = &c
		}
		servers = append(servers, x)
	}
	for _, t := range m.terms {
		t.Trial = t.trial()
		terms = append(terms, t)
	}
	sort.Slice(servers, func(i, j int) bool { return servers[i].ID < servers[j].ID })
	sort.Slice(terms, func(i, j int) bool { return terms[i].User < terms[j].User })
	w.Header().Set("Cache-Control", "no-store")
	core.WriteJSON(w, 200, map[string]any{"servers": servers, "terms": terms, "sale": m.sale, "payments": pays, "month": month, "month_roubles": roubles, "rolly": m.rollyShown(),
		"bot": telegram.On()})
}

// address: https only — the login goes with every request, and a page on https plays from nothing else
func address(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("адрес вида https://ts1.example.com")
	}
	return raw, nil
}

func (m *Module) handleAddServer(w http.ResponseWriter, r *http.Request) {
	var req struct{ Name, URL string }
	if !read(w, r, &req) {
		return
	}
	addr, err := address(req.URL)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s := server{Name: strings.TrimSpace(req.Name), URL: addr, On: true}
	if s.Name == "" {
		u, _ := url.Parse(addr)
		s.Name = u.Hostname()
	}
	key := random(40)
	s.key = sum(key)
	m.mu.Lock()
	defer m.mu.Unlock()
	res, err := m.db.ExecContext(r.Context(), `INSERT INTO rent_servers (name, url, key) VALUES (?,?,?)`, s.Name, s.URL, s.key)
	if err == nil {
		s.ID, err = res.LastInsertId()
	}
	if err != nil {
		broken(w, err)
		return
	}
	m.servers[s.ID] = s
	core.WriteJSON(w, 200, map[string]any{"id": s.ID, "key": key})
}

func (m *Module) handleSetServer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name   *string `json:"name"`
		URL    *string `json:"url"`
		On     *bool   `json:"on"`
		NewKey bool    `json:"new_key"`
	}
	if !read(w, r, &req) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.servers[id]
	if !ok {
		fail(w, http.StatusNotFound, "нет такого сервера")
		return
	}
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		s.Name = strings.TrimSpace(*req.Name)
	}
	if req.URL != nil {
		addr, err := address(*req.URL)
		if err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		s.URL = addr
	}
	if req.On != nil {
		s.On = *req.On
	}
	out := map[string]any{}
	if req.NewKey {
		key := random(40)
		s.key = sum(key)
		out["key"] = key
	}
	if _, err := m.db.ExecContext(r.Context(), `UPDATE rent_servers SET name = ?, url = ?, key = ?, is_on = ? WHERE id = ?`,
		s.Name, s.URL, s.key, s.On, id); err != nil {
		broken(w, err)
		return
	}
	if m.servers[id].URL != s.URL {
		delete(m.certs, id) // looked at anew (watchCerts)
	}
	m.servers[id] = s
	core.WriteJSON(w, 200, out)
}

func (m *Module) handleDropServer(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.db.ExecContext(r.Context(), `DELETE FROM rent_servers WHERE id = ?`, id); err != nil {
		broken(w, err)
		return
	}
	delete(m.servers, id)
	delete(m.seen, id)
	delete(m.known, id)
	delete(m.certs, id)
	delete(m.downSince, id)
	core.WriteJSON(w, 200, map[string]any{})
}

func (m *Module) handleTerm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Days    int  `json:"days"`
		Streams *int `json:"streams"`
		IPs     *int `json:"ips"`
	}
	if !read(w, r, &req) {
		return
	}
	bad := func(n *int) bool { return n != nil && (*n < 1 || *n > 100) }
	if req.Days < -maxDays || req.Days > maxDays || bad(req.Streams) || bad(req.IPs) {
		fail(w, http.StatusBadRequest, "дни — до 3660, потоки и адреса — от 1 до 100")
		return
	}
	user := r.PathValue("user")
	if !m.exists(user) {
		fail(w, http.StatusNotFound, "нет такого пользователя")
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.terms[user]
	if !ok {
		if req.Days <= 0 {
			fail(w, http.StatusBadRequest, "укажите, на сколько дней")
			return
		}
		t = term{User: user, login: "kg" + random(6), password: random(12), Streams: defStreams, IPs: defIPs, Use: true}
	}
	if req.Days != 0 {
		t.add(req.Days)
	}
	if req.Streams != nil {
		t.Streams = *req.Streams
	}
	if req.IPs != nil {
		t.IPs = *req.IPs
	}
	if err := m.tx(r.Context(), func(tx *sql.Tx) (term, error) {
		if req.Days < 0 {
			if err := cut(r.Context(), tx, user, t.Until); err != nil {
				return t, err
			}
		}
		return t, putTerm(r.Context(), tx, t)
	}); err != nil {
		broken(w, err)
		return
	}
	core.WriteJSON(w, 200, t)
}

func (m *Module) handleEnd(w http.ResponseWriter, r *http.Request) {
	if err := m.end(r.Context(), r.PathValue("user")); err != nil {
		broken(w, err)
		return
	}
	core.WriteJSON(w, 200, map[string]any{})
}

// handleSync: a gate's report, answered with everybody who may come in. Each server knows them all: a user changes
// servers without waiting.
func (m *Module) handleSync(w http.ResponseWriter, r *http.Request) {
	key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	h := sum(key)
	whose := func() (id int64) {
		for _, s := range m.servers {
			if ok && subtle.ConstantTimeCompare([]byte(h), []byte(s.key)) == 1 {
				id = s.ID
			}
		}
		return id
	}
	m.mu.Lock()
	id := whose()
	m.mu.Unlock()
	if id == 0 {
		fail(w, http.StatusUnauthorized, "unknown key")
		return
	}
	var rep gate.Report
	if !read(w, r, &rep) { // not under the lock: a gate that sends its report slowly would hold everybody
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if whose() != id {
		fail(w, http.StatusUnauthorized, "unknown key") // removed meanwhile
		return
	}
	m.seen[id] = seen{time.Now(), rep}
	list, known := []gate.Account{}, map[string]string{}
	if m.servers[id].On {
		for _, t := range m.terms {
			if t.active() {
				list = append(list, gate.Account{Login: t.login, Pass: sum(t.password), Until: t.Until, Streams: t.Streams, IPs: t.IPs})
				known[t.login] = sum(t.password)
			}
		}
	}
	m.known[id] = known
	sort.Slice(list, func(i, j int) bool { return list[i].Login < list[j].Login })
	// off: nobody is given only while the server is; its users' lists stay on it (an older gate does not look)
	core.WriteJSON(w, 200, map[string]any{"accounts": list, "off": !m.servers[id].On})
}
