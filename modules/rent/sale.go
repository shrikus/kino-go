package rent

// Selling the terms for Telegram Stars, with nobody's hand in it: a free try once, plans with prices an admin sets,
// a link to pay in Telegram (an order), the days added when the money comes, reminders, refunds.
//
//	POST /m/rent/try                 the asker's free try -> as GET /me
//	POST /m/rent/orders              {"days", "by"?} -> {"id", "url", "stars"}  a link to pay a plan, good for an hour; by "sbp", "crypto" — in roubles (card.go)
//	GET  /m/rent/orders/{id}         {"paid"}  the asker's own
//	GET  /api/rent/offer             {"on", "price", "try", "plans", "bot", "word"}  open to all: the login page and the guide at /apps name it while it is sold ("bot", the support, stays when it is not)
//	POST /m/rent/sale                (admin) {"on"?, "no_stars"?, "plans"?, "try_days"?, "seats"?, "rub"?, "ahead"?}
//	POST /m/rent/payments/refund     (admin) {"charge"}  the Stars go back, what is left of its days goes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"kino-go/core"
	"kino-go/modules/telegram"
)

const saleSchema = `
ALTER TABLE rent_terms ADD COLUMN told INTEGER NOT NULL DEFAULT 0;   -- the last reminder given (sale.go)
ALTER TABLE rent_terms ADD COLUMN span INTEGER NOT NULL DEFAULT 0;   -- days given the last time
CREATE TABLE IF NOT EXISTS rent_tries (who TEXT PRIMARY KEY, at INTEGER NOT NULL) WITHOUT ROWID; -- user:<name>, tg:<id>
CREATE TABLE IF NOT EXISTS rent_orders (
	id    TEXT    PRIMARY KEY,
	user  TEXT    NOT NULL,
	days  INTEGER NOT NULL,
	stars INTEGER NOT NULL,
	at    INTEGER NOT NULL,
	paid  INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS rent_payments (
	charge   TEXT    PRIMARY KEY,          -- Telegram's id of the payment
	ord      TEXT    NOT NULL,
	user     TEXT    NOT NULL,
	days     INTEGER NOT NULL,
	stars    INTEGER NOT NULL,
	payer    INTEGER NOT NULL,             -- on Telegram; anybody may pay for a user
	name     TEXT    NOT NULL DEFAULT '',
	at       INTEGER NOT NULL,
	refunded INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;
`

// periodSchema: what each payment's days cover, so that giving it back takes only what is left of them; and the
// payments nobody could be given the days of
const periodSchema = `
ALTER TABLE rent_payments ADD COLUMN since INTEGER NOT NULL DEFAULT 0;
ALTER TABLE rent_payments ADD COLUMN till  INTEGER NOT NULL DEFAULT 0;
ALTER TABLE rent_payments ADD COLUMN lost  INTEGER NOT NULL DEFAULT 0;   -- its order or user is gone: no days given
`

// guessPeriods: the periods of the payments made before they were kept. Each begins where the one before it ended, or
// when it was paid; then, from the last one back, none goes past the term's end or the start of the next. Days given
// by hand or to try, not known here, only make the guess earlier than it was: a refund takes too few days, not too many.
func guessPeriods(ctx context.Context, q core.Execer) error {
	type row struct {
		charge, user              string
		at, days, until, from, to int64
	}
	rows, err := q.QueryContext(ctx, `SELECT p.charge, p.user, p.at, p.days, coalesce(t.until, 0)
FROM rent_payments p LEFT JOIN rent_terms t ON t.user = p.user WHERE p.refunded = 0 ORDER BY p.user, p.at, p.charge`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var list []row
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.charge, &x.user, &x.at, &x.days, &x.until); err != nil {
			return err
		}
		x.from = x.at
		if n := len(list); n > 0 && list[n-1].user == x.user {
			x.from = max(x.from, list[n-1].to)
		}
		x.to = x.from + x.days*86400
		list = append(list, x)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for i := len(list) - 1; i >= 0; i-- {
		x := &list[i]
		end := x.until
		if i+1 < len(list) && list[i+1].user == x.user {
			end = list[i+1].from
		}
		if x.to > end {
			x.from, x.to = min(x.from, end-x.days*86400), end
		}
		if _, err := q.ExecContext(ctx, `UPDATE rent_payments SET since = ?, till = ? WHERE charge = ?`, x.from, x.to, x.charge); err != nil {
			return err
		}
	}
	return nil
}

const orderLife = time.Hour

// Plan: days for Stars
type Plan struct {
	Days  int `json:"days"`
	Stars int `json:"stars"`
	// its price in roubles, paid not by Stars (0 — by the price of a Star)
	Roubles int `json:"roubles,omitempty"`
}

type sale struct {
	On       bool    `json:"on"`
	Plans    []Plan  `json:"plans"`
	TryDays  int     `json:"try_days"`            // 0 — no free try
	Seats    int     `json:"seats"`               // users with a term per server at most; nobody new past it (0 — no limit)
	Rub      float64 `json:"rub"`                 // about what a Star costs a buyer in roubles, for the words beside a price
	CardSoon bool    `json:"card_soon,omitempty"` // the pages name the prices in roubles: SBP and crypto are to come
	Word     string  `json:"word,omitempty"`      // a word a payment service asked to put on the site for its check: at the foot of the open pages
	Ahead    int     `json:"ahead"`               // days a user may have paid for ahead at most (0 — no limit)
	NoStars  bool    `json:"no_stars,omitempty"`  // not paid by Stars, whether the bot works or not
	cards    bool    // SBP and crypto work (card.go)
}

// roubled: the prices in roubles are shown — paid by SBP and crypto, now or soon
func (s sale) roubled() bool { return s.CardSoon || s.cards }

// stars (m.mu held): Stars are taken — not switched off, and the bot that makes the invoices works
func (m *Module) stars() bool { return !m.sale.NoStars && botOf() != "" }

// defSale: 150 Stars a month, three months at most and no cheaper — some 300 ₽ to the buyer, about half of it to the
// seller; some 27 users make twice a 2000 ₽ server
var defSale = sale{Plans: []Plan{{Days: 30, Stars: 150}, {Days: 91, Stars: 450}}, TryDays: 1, Seats: 40, Rub: 2, Ahead: 91}

func (s sale) check() error {
	if len(s.Plans) == 0 || len(s.Plans) > 8 {
		return errors.New("тарифов — от 1 до 8")
	}
	seen := map[int]bool{}
	for _, p := range s.Plans {
		if p.Days < 1 || p.Days > maxDays || p.Stars < 1 || p.Stars > 10000 || seen[p.Days] {
			return errors.New("тариф: разные сроки от 1 дня и цена от 1 до 10000 звёзд")
		}
		if p.Roubles < 0 || p.Roubles > 1000000 {
			return errors.New("тариф: цена в рублях — до 1000000")
		}
		seen[p.Days] = true
	}
	if s.Ahead != 0 && (s.Ahead < s.longest() || s.Ahead > maxDays) {
		return errors.New("оплата вперёд: не меньше самого длинного тарифа")
	}
	if s.TryDays < 0 || s.TryDays > 30 || s.Seats < 0 || s.Rub < 0 || s.Rub > 1000 {
		return errors.New("тест — до 30 дней")
	}
	if utf8.RuneCountInString(s.Word) > 64 {
		return errors.New("проверочное слово — не длиннее 64 знаков")
	}
	return nil
}

func (s sale) longest() (days int) {
	for _, p := range s.Plans {
		days = max(days, p.Days)
	}
	return days
}

func (s sale) plan(days int) (Plan, bool) {
	for _, p := range s.Plans {
		if p.Days == days {
			return p, true
		}
	}
	return Plan{}, false
}

func (m *Module) loadSale(ctx context.Context) {
	m.sale = defSale
	m.sale.Plans = slices.Clone(defSale.Plans)
	if b, ok, _ := m.store.KV(ctx, "sale"); ok {
		s := defSale
		s.Plans = nil // or the kept ones are written over the defaults
		s.Ahead = -1  // kept before there was such a limit: not shorter than the plans kept with it
		err := json.Unmarshal(b, &s)
		if s.Ahead < 0 {
			s.Ahead = max(defSale.Ahead, s.longest())
		}
		if err == nil {
			err = s.check()
		}
		if err != nil {
			m.log.Error("the sale's settings are not taken: it is off", "err", err)
			return
		}
		m.sale = s
	}
}

// period: days as words («1 месяц»)
func period(days int) string {
	word := func(n int, one, few, many string) string {
		a, b := n%100, n%10
		w := many
		if a < 11 || a > 14 {
			if b == 1 {
				w = one
			} else if b > 1 && b < 5 {
				w = few
			}
		}
		return strconv.Itoa(n) + " " + w
	}
	switch {
	case days%365 == 0:
		return word(days/365, "год", "года", "лет")
	case days >= 28 && days%30 <= days/30 && days < 365: // 30, 91, 182: calendar months, about
		return word(days/30, "месяц", "месяца", "месяцев")
	}
	return word(days, "день", "дня", "дней")
}

// room (m.mu held): "" — the user may take a term; one who has it may always go on
func (m *Module) room(user string) string {
	if t, ok := m.terms[user]; ok && t.active() {
		return ""
	}
	servers, taken := 0, 0
	for id := range m.servers {
		if m.alive(id) {
			servers++
		}
	}
	if servers == 0 {
		return "Серверы сейчас не работают, попробуйте позже."
	}
	for _, t := range m.terms {
		if t.active() {
			taken++
		}
	}
	if m.sale.Seats > 0 && taken >= servers*m.sale.Seats {
		return "Все места заняты, попробуйте позже."
	}
	return ""
}

// early: a renewal is let in this many days before the end, over the limit of what may be paid ahead
const early = 7

// ahead (m.mu held): "" — so many days more keep the user within what may be paid ahead
func (m *Module) ahead(user string, days int) string {
	t := m.terms[user]
	if m.sale.Ahead == 0 || !t.active() {
		return ""
	}
	from := t.Until - int64(m.sale.Ahead+early-days)*86400
	if time.Now().Unix() >= from {
		return ""
	}
	return "Вперёд можно оплатить не больше чем на " + period(m.sale.Ahead) + ". Продлить на " + period(days) + " можно будет с " + day(from) + "."
}

// plans (m.mu held): the plans the user may take now; why — there is none
func (m *Module) plans(user string) (list []Plan, why string) {
	list = []Plan{}
	if why = m.room(user); why != "" {
		return list, why
	}
	for _, p := range m.sale.Plans {
		if w := m.ahead(user, p.Days); w == "" {
			list = append(list, p)
		} else if why == "" {
			why = w // the shortest one's: the first to open
		}
	}
	if len(list) > 0 {
		why = ""
	}
	return list, why
}

// add: days more (or fewer) of a term. What comes on top of a running one, or is taken off it, does not make it a
// shorter one: a day given for a trouble is no try (span)
func (t *term) add(days int) {
	if days > 0 {
		if t.active() {
			t.span = max(t.span, days)
		} else {
			t.span = days
		}
	}
	t.Until = max(t.Until, time.Now().Unix()) + int64(days)*86400
	t.told = 0
}

// give (m.mu held) adds days to a user's term, making it when there is none
func (m *Module) give(ctx context.Context, q core.Execer, user string, days int) (term, error) {
	t, ok := m.terms[user]
	if !ok {
		t = term{User: user, login: "kg" + random(6), password: random(12), Streams: defStreams, IPs: defIPs, Use: true}
	}
	t.add(days)
	return t, putTerm(ctx, q, t)
}

// canBuy: a grown-up user of their own
func canBuy(v core.Viewer) bool { return v.Name != "" && !v.Guest && !v.Kids }

func (m *Module) handleTry(w http.ResponseWriter, r *http.Request) {
	v, _ := core.ViewerOf(r.Context())
	if !canBuy(v) {
		fail(w, http.StatusForbidden, "здесь это недоступно")
		return
	}
	if err := m.try(r.Context(), v.Name); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	m.await(r.Context(), v.Name)
	m.handleMe(w, r)
}

// the bot, as the sale uses it (fakes in tests)
var (
	idOf         = telegram.IDOf // the Telegram a user linked, 0 — none
	botOf        = telegram.BotID
	tell         = telegram.Tell
	transactions = telegram.Transactions
	setCommands  = telegram.SetCommands
	tellAdmins   = telegram.TellAdmins
)

func tryKeys(user string, id int64) []string {
	keys := []string{"user:" + user}
	if id != 0 {
		keys = append(keys, "tg:"+strconv.FormatInt(id, 10))
	}
	return keys
}

// tried: the user, or their Telegram, had the free try or a term already
func (m *Module) tried(ctx context.Context, user string, id int64) bool {
	if _, ok := m.terms[user]; ok {
		return true
	}
	for _, k := range tryKeys(user, id) {
		n := 0
		if m.db.QueryRowContext(ctx, `SELECT count(*) FROM rent_tries WHERE who = ?`, k).Scan(&n) != nil || n > 0 {
			return true
		}
	}
	return false
}

func (m *Module) try(ctx context.Context, user string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.sale.On || m.sale.TryDays == 0 {
		return errors.New("теста сейчас нет")
	}
	id := idOf(user) // once: unlinked meanwhile, the mark is still written
	if m.tried(ctx, user, id) {
		return errors.New("тест уже был")
	}
	if id == 0 {
		// the try is one per Telegram: without one, new accounts would take it again and again
		return errors.New("сначала привяжите Telegram: Настройки → Telegram")
	}
	if why := m.room(user); why != "" {
		return errors.New(why)
	}
	return m.tx(ctx, func(tx *sql.Tx) (term, error) {
		for _, k := range tryKeys(user, id) {
			if _, err := tx.ExecContext(ctx, `INSERT INTO rent_tries (who, at) VALUES (?, ?)`, k, time.Now().Unix()); err != nil {
				return term{}, err
			}
		}
		t, err := m.give(ctx, tx, user, m.sale.TryDays)
		if err != nil {
			return t, err
		}
		t.span = -m.sale.TryDays // the try's mark; what is paid or given later replaces it
		return t, putTerm(ctx, tx, t)
	})
}

// tx (m.mu held): a change of a term with what goes with it, whole or not at all; the memory follows
func (m *Module) tx(ctx context.Context, fn func(tx *sql.Tx) (term, error)) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t, err := fn(tx)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if t.User != "" {
		m.terms[t.User] = t
	}
	return nil
}

type order struct {
	ID, User    string
	Days, Stars int
	At, Paid    int64
	Roubles     int // paid by Way, not by Stars
	Way         string
	PID, URL    string // at the payment service
}

func (m *Module) order(ctx context.Context, id string) (o order, err error) {
	err = m.db.QueryRowContext(ctx, `SELECT id, user, days, stars, at, paid, roubles, way, pid, url FROM rent_orders WHERE id = ?`, id).
		Scan(&o.ID, &o.User, &o.Days, &o.Stars, &o.At, &o.Paid, &o.Roubles, &o.Way, &o.PID, &o.URL)
	return o, err
}

const payload = "rent:" // before the order's id

// mayBuy: the plan, when the user may take it now
func (m *Module) mayBuy(ctx context.Context, user string, days int) (Plan, error) {
	m.mu.Lock()
	p, ok := m.sale.plan(days)
	why := ""
	switch {
	case !m.sale.On:
		why = "Аренда сейчас не продаётся."
	case !ok:
		why = "Такого тарифа больше нет."
	default:
		if why = m.room(user); why == "" {
			why = m.ahead(user, p.Days)
		}
	}
	m.mu.Unlock()
	if why != "" {
		return p, errors.New(why)
	}
	now := time.Now().Unix()
	// unpaid orders a day old are of no use to anybody; money by a bank or a blockchain may come late
	m.db.ExecContext(ctx, `DELETE FROM rent_orders WHERE paid = 0 AND (at < ? AND way = '' OR at < ?)`, now-86400, now-90*86400)
	n := 0
	if err := m.db.QueryRowContext(ctx, `SELECT count(*) FROM rent_orders WHERE user = ? AND paid = 0 AND at > ?`, user, now-3600).Scan(&n); err != nil {
		return p, err
	}
	if n >= 30 {
		return p, errors.New("слишком много счетов за час, подождите")
	}
	return p, nil
}

// turn: a user's orders are made one after another, or many at once would each see none of the others
func (m *Module) turn(ctx context.Context, user string) (done func(), err error) {
	m.mu.Lock()
	c := m.buying[user]
	if c == nil {
		c = make(chan struct{}, 1)
		m.buying[user] = c
	}
	m.mu.Unlock()
	select {
	case c <- struct{}{}:
		return func() { <-c }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// newOrder: a link to pay a plan for a user
func (m *Module) newOrder(ctx context.Context, user string, days int) (order, string, error) {
	o, err := m.starOrder(ctx, user, days)
	if err != nil {
		return o, "", err
	}
	link, err := m.invoice(ctx, "TorrServer: "+period(o.Days), "Доступ к TorrServer на "+period(o.Days)+" для пользователя "+user, payload+o.ID, o.Stars)
	return o, link, err
}

var errNoStars = errors.New("Звёзды Telegram сейчас не принимаются. Оплатить можно в KinoGo: Настройки → TorrServer.")

func (m *Module) starOrder(ctx context.Context, user string, days int) (order, error) {
	done, err := m.turn(ctx, user)
	if err != nil {
		return order{}, err
	}
	defer done()
	m.mu.Lock()
	off := m.sale.NoStars
	m.mu.Unlock()
	if off {
		return order{}, errNoStars
	}
	p, err := m.mayBuy(ctx, user, days)
	if err != nil {
		return order{}, err
	}
	o := order{ID: random(20), User: user, Days: p.Days, Stars: p.Stars, At: time.Now().Unix()}
	_, err = m.db.ExecContext(ctx, `INSERT INTO rent_orders (id, user, days, stars, at) VALUES (?,?,?,?,?)`, o.ID, user, o.Days, o.Stars, o.At)
	return o, err
}

func (m *Module) handleOrder(w http.ResponseWriter, r *http.Request) {
	v, _ := core.ViewerOf(r.Context())
	if !canBuy(v) {
		fail(w, http.StatusForbidden, "здесь это недоступно")
		return
	}
	var req struct {
		Days int    `json:"days"`
		By   string `json:"by"`
	}
	if !read(w, r, &req) {
		return
	}
	if req.By != "" {
		o, err := m.newCardOrder(r.Context(), v.Name, req.Days, req.By, core.BaseURL(m.public, r))
		if err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		core.WriteJSON(w, 200, map[string]any{"id": o.ID, "url": o.URL, "roubles": o.Roubles})
		return
	}
	o, link, err := m.newOrder(r.Context(), v.Name, req.Days)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	core.WriteJSON(w, 200, map[string]any{"id": o.ID, "url": link, "stars": o.Stars})
}

func (m *Module) handleOrderState(w http.ResponseWriter, r *http.Request) {
	v, _ := core.ViewerOf(r.Context())
	o, err := m.order(r.Context(), r.PathValue("id"))
	if err != nil || o.User != v.Name {
		fail(w, http.StatusNotFound, "нет такого счёта")
		return
	}
	if o.Paid > 0 {
		m.await(r.Context(), v.Name) // «оплачено» — when it works already
	}
	w.Header().Set("Cache-Control", "no-store")
	core.WriteJSON(w, 200, map[string]any{"paid": o.Paid > 0})
}

// seller: the bot's side of it (telegram.Seller)
type seller struct{ m *Module }

func (s seller) Check(ctx context.Context, pay string, stars int) string {
	id, ok := strings.CutPrefix(pay, payload)
	o, err := s.m.order(ctx, id)
	switch {
	case !ok || err != nil || o.Way != "":
		return "Счёт не найден. Откройте новый в KinoGo."
	case o.Paid > 0:
		return "Этот счёт уже оплачен."
	case time.Since(time.Unix(o.At, 0)) > orderLife || stars != o.Stars:
		return "Счёт устарел. Откройте новый в KinoGo."
	case !s.m.exists(o.User):
		return "Такого пользователя больше нет."
	}
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	if !s.m.sale.On { // switched off since the invoice was opened
		return "Аренда сейчас не продаётся."
	}
	if s.m.sale.NoStars {
		return errNoStars.Error()
	}
	if why := s.m.room(o.User); why != "" {
		return why
	}
	return s.m.ahead(o.User, o.Days) // of several invoices opened at once the later ones stop here
}

// errNobody: the days of a payment have nobody to go to
var errNobody = errors.New("нет получателя")

func (s seller) Paid(ctx context.Context, p telegram.Payment) (string, error) {
	id, ok := strings.CutPrefix(p.Payload, payload)
	if !ok {
		return "", errors.New("not an order: " + p.Payload)
	}
	o, err := s.m.order(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: счёта больше нет", errNobody)
	}
	if err != nil {
		return "", err
	}
	m := s.m
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.refunding[p.Charge] {
		return "", errors.New("the payment is being given back")
	}
	n := 0
	if err := m.db.QueryRowContext(ctx, taken, p.Charge).Scan(&n); err != nil {
		return "", err
	}
	if n == 0 {
		if !m.exists(o.User) {
			return "", fmt.Errorf("%w: пользователя %s больше нет", errNobody, o.User)
		}
		if err := m.credit(ctx, o, p.Charge, p.Stars, p.Payer, p.At); err != nil {
			return "", err
		}
		m.log.Info("paid", "user", o.User, "days", o.Days, "stars", p.Stars, "charge", p.Charge)
	}
	return "Оплачено: " + period(o.Days) + " для " + o.User + ". TorrServer работает до " + day(m.terms[o.User].Until) + ". KinoGo подключит его сам.", nil
}

// credit (m.mu held): the days of a paid order are given and the payment noted, both or neither
func (m *Module) credit(ctx context.Context, o order, charge string, stars int, by telegram.Payer, at int64) error {
	return m.tx(ctx, func(tx *sql.Tx) (term, error) {
		t, err := m.give(ctx, tx, o.User, o.Days)
		if err != nil {
			return t, err
		}
		// OR REPLACE: noted as lost before
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO rent_payments (charge, ord, user, days, stars, payer, name, at, since, till, roubles) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
			charge, o.ID, o.User, o.Days, stars, by.ID, by.Name, at, t.Until-int64(o.Days)*86400, t.Until, o.Roubles); err != nil {
			return term{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE rent_orders SET paid = ? WHERE id = ?`, at, o.ID); err != nil {
			return term{}, err
		}
		return t, nil
	})
}

func day(at int64) string { return time.Unix(at, 0).In(moscow).Format("02.01.2006 15:04") + " мск" }

var moscow = time.FixedZone("MSK", 3*3600)

func (m *Module) offers(user string) []telegram.Offer { // m.mu held
	out := []telegram.Offer{}
	if m.sale.On && !m.sale.NoStars {
		list, _ := m.plans(user)
		for _, p := range list {
			out = append(out, telegram.Offer{Text: period(p.Days) + " — " + strconv.Itoa(p.Stars) + " ⭐", Data: strconv.Itoa(p.Days)})
		}
	}
	return out
}

func (s seller) Offers(_ context.Context, user string) (string, []telegram.Offer) {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	if s.m.sale.On && s.m.sale.NoStars { // sold, but not here
		text := "Оплатить аренду TorrServer можно в KinoGo: Настройки → TorrServer."
		if t, ok := s.m.terms[user]; ok && t.active() {
			text = "TorrServer работает до " + day(t.Until) + ". Продлить можно в KinoGo: Настройки → TorrServer."
		}
		return text, nil
	}
	if user == "" { // the plans are there to be seen; the bot says what to do first when one is chosen
		if o := s.m.offers(""); len(o) > 0 {
			return "Выберите срок:", o
		}
		return "Аренда TorrServer сейчас не продаётся.", nil
	}
	o := s.m.offers(user)
	t, ok := s.m.terms[user]
	switch {
	case ok && t.active() && len(o) == 0:
		text := "TorrServer работает до " + day(t.Until) + "."
		if _, why := s.m.plans(user); s.m.sale.On && why != "" {
			text += " " + why
		}
		return text, nil
	case ok && t.active():
		return "TorrServer работает до " + day(t.Until) + ". Продлить:", o
	case len(o) == 0:
		return "Аренда TorrServer сейчас не продаётся.", nil
	}
	return "Выберите срок:", o
}

func (s seller) Order(ctx context.Context, user, data string) (string, error) {
	if !s.m.grown(user) {
		return "", errors.New("Для детского профиля аренда не продаётся")
	}
	days, _ := strconv.Atoi(data)
	_, link, err := s.m.newOrder(ctx, user, days)
	return link, err
}

// reconcile: payments the bot took and we did not (we went down between the two), and Stars given back not from the
// panel: Telegram's own list is asked
func (m *Module) reconcile(ctx context.Context) error {
	bot := botOf()
	if bot == "" {
		return nil
	}
	// a place in the list of this very bot: another one's list is another
	key := "star_offset/" + bot
	b, ok, err := m.store.KV(ctx, key)
	if err != nil {
		return err
	}
	if !ok { // kept before it was a bot's own: the bot of now has it, once
		if b, ok, err = m.store.KV(ctx, "star_offset"); err != nil {
			return err
		}
		if ok {
			if err := m.store.SetKV(ctx, key, b); err != nil {
				return err
			}
			if err := m.store.DeleteKV(ctx, "star_offset"); err != nil {
				return err
			}
		}
	}
	offset, _ := strconv.Atoi(string(b))
	for {
		list, n, err := transactions(ctx, offset)
		if err != nil {
			return err
		}
		if err := m.settle(ctx, list); err != nil {
			return err
		}
		if n < 100 || len(list) > 0 && time.Since(time.Unix(list[len(list)-1].At, 0)) < 2*time.Minute { // the last page, or one with payments left for later: read again the next time
			return m.store.SetKV(ctx, key, []byte(strconv.Itoa(offset)))
		}
		offset += n
	}
}

// settle: a page of Telegram's list, as it happened
func (m *Module) settle(ctx context.Context, list []telegram.Payment) error {
	back := map[string]bool{}
	for _, p := range list {
		back[p.Charge] = back[p.Charge] || p.Back
	}
	for _, p := range list {
		var err error
		switch {
		case p.Back:
			err = m.returned(ctx, p)
		case !back[p.Charge]: // one given back already needs nothing: known, it is taken back below; not known, it gives no days
			err = m.missed(ctx, p)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// returned: the Stars of a payment went back to the payer; one refunded in the panel is noted already
func (m *Module) returned(ctx context.Context, p telegram.Payment) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var user string
	err := m.db.QueryRowContext(ctx, `SELECT user FROM rent_payments WHERE charge = ? AND refunded = 0`, p.Charge).Scan(&user)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := m.takeBack(ctx, p.Charge, p.At); err != nil {
		return err
	}
	m.log.Warn("refunded not from the panel", "user", user, "charge", p.Charge)
	return nil
}

// takeBack (m.mu held): a payment is noted as given back, and what is left of its days goes; what was paid after it
// begins so much earlier
func (m *Module) takeBack(ctx context.Context, charge string, at int64) error {
	// read before the transaction: one that reads first and writes after does not wait for another writer, it fails
	var user string
	var since, till, rest int64
	if err := m.db.QueryRowContext(ctx, `SELECT user, since, till FROM rent_payments WHERE charge = ?`, charge).Scan(&user, &since, &till); err != nil {
		return err
	}
	t, ok := m.terms[user]
	if ok {
		rest = max(0, min(till, t.Until)-max(since, time.Now().Unix()))
	}
	return m.tx(ctx, func(tx *sql.Tx) (term, error) {
		if _, err := tx.ExecContext(ctx, `UPDATE rent_payments SET refunded = ?, till = till - ? WHERE charge = ?`, at, rest, charge); err != nil {
			return term{}, err
		}
		if rest == 0 {
			return term{}, nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE rent_payments SET since = since - ?, till = till - ? WHERE user = ? AND charge <> ? AND since >= ?`,
			rest, rest, user, charge, till); err != nil {
			return term{}, err
		}
		t.Until -= rest
		return t, putTerm(ctx, tx, t)
	})
}

// cut: a term made to end earlier by an admin — the payments' days past its end are no more
func cut(ctx context.Context, q core.Execer, user string, until int64) error {
	_, err := q.ExecContext(ctx, `UPDATE rent_payments SET since = min(since, ?), till = ? WHERE user = ? AND till > ?`, until, until, user, until)
	return err
}

// taken: the payment is dealt with — its days given, or its Stars back
const taken = `SELECT count(*) FROM rent_payments WHERE charge = ? AND (lost = 0 OR refunded > 0)`

func (m *Module) missed(ctx context.Context, p telegram.Payment) error {
	if !strings.HasPrefix(p.Payload, payload) || time.Since(time.Unix(p.At, 0)) < time.Minute {
		return nil // somebody else's, or the bot is about to bring it
	}
	n := 0
	if err := m.db.QueryRowContext(ctx, taken, p.Charge).Scan(&n); err != nil || n > 0 {
		return err
	}
	text, err := seller{m}.Paid(ctx, p)
	if errors.Is(err, errNobody) { // a person decides; said once
		return m.lose(ctx, p, err)
	}
	if err != nil {
		return err // the page is read again
	}
	m.log.Warn("a payment found late", "charge", p.Charge)
	tell(ctx, p.Payer.ID, text)
	return nil
}

// lose notes a payment nobody could be given the days of: it is in the panel's list, where its Stars can be given back
func (m *Module) lose(ctx context.Context, p telegram.Payment, why error) error {
	o, err := m.order(ctx, strings.TrimPrefix(p.Payload, payload))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	user := "без получателя"
	if o.User != "" {
		user = strings.TrimSuffix(o.User, gone) + gone
	}
	res, err := m.db.ExecContext(ctx, `INSERT OR IGNORE INTO rent_payments (charge, ord, user, days, stars, payer, name, at, lost) VALUES (?,?,?,?,?,?,?,?,1)`,
		p.Charge, o.ID, user, o.Days, p.Stars, p.Payer.ID, p.Payer.Name, p.At)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil // known
	}
	m.log.Error("a payment for nobody", "charge", p.Charge, "err", why)
	tellAdmins(ctx, fmt.Sprintf("Оплата без получателя: %d ⭐ от %s (id %d). Номер: %s. %v. Вернуть звёзды можно в списке оплат.", p.Stars, p.Payer.Name, p.Payer.ID, p.Charge, why))
	return nil
}

// remind: 3 days and 1 day before the end, and at it; a short term (the try) — only at the end
func (m *Module) remind(ctx context.Context) error {
	if botOf() == "" {
		return nil
	}
	type word struct {
		was    term // before it was noted as told
		id     int64
		text   string
		offers []telegram.Offer
	}
	var out []word
	m.mu.Lock()
	now := time.Now().Unix()
	for _, t := range m.terms {
		left, stage, text := t.Until-now, 0, ""
		switch {
		case left <= 0:
			stage, text = 3, "Аренда TorrServer закончилась."
		case left <= 86400 && t.span > 2:
			stage, text = 2, "Аренда TorrServer закончится "+day(t.Until)+"."
		case left <= 3*86400 && t.span > 7:
			stage, text = 1, "До конца аренды TorrServer осталось меньше 3 дней: "+day(t.Until)+"."
		}
		if stage <= t.told {
			continue
		}
		was := t
		t.told = stage
		if err := m.saveTerm(ctx, t); err != nil {
			m.mu.Unlock()
			return err
		}
		if id := idOf(t.User); id != 0 && now-t.Until < 3*86400 {
			offers := m.offers(t.User)
			if len(offers) > 0 {
				text += " Продлить можно здесь или в KinoGo: Настройки → TorrServer."
			} else if m.sale.On && m.sale.NoStars {
				text += " Продлить можно в KinoGo: Настройки → TorrServer."
			}
			out = append(out, word{was, id, text, offers})
		}
	}
	m.mu.Unlock()
	for _, x := range out {
		if err := tell(ctx, x.id, x.text, x.offers...); err != nil {
			m.log.Warn("reminder", "err", err)
			if !errors.Is(err, telegram.ErrRefused) { // Telegram did not answer: said the next time
				m.untold(ctx, x.was)
			}
		}
	}
	return nil
}

// untold: a reminder did not get through — the term is as it was, unless it has changed since
func (m *Module) untold(ctx context.Context, was term) {
	ctx, stop := kept(ctx)
	defer stop()
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.terms[was.User]
	if !ok || t.Until != was.Until || t.told <= was.told {
		return
	}
	t.told = was.told
	if err := m.saveTerm(ctx, t); err != nil {
		m.log.Error("reminder", "err", err)
	}
}

func (m *Module) handleOffer(w http.ResponseWriter, _ *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]any{"on": false}
	if len(m.servers) > 0 { // those who have rented are helped while nothing is sold too
		out["bot"] = telegram.Bot()
	}
	if m.sale.On && len(m.servers) > 0 {
		p := m.sale.Plans[0]
		out = map[string]any{"on": true, "price": m.sale.price(p) + " за " + period(p.Days), "bot": telegram.Bot()}
		if cards := m.cards(); cards != nil {
			out["plans"] = cards
		}
		if m.sale.Word != "" {
			out["word"] = m.sale.Word
		}
		if m.sale.TryDays > 0 && botOf() != "" { // the try asks for a Telegram: nobody links one while the bot is down
			out["try"] = period(m.sale.TryDays)
		}
	}
	core.WriteJSON(w, 200, out)
}

func (m *Module) handleSale(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sale
	s.Plans = nil // a list given replaces the old one whole
	if !read(w, r, &s) {
		return
	}
	if s.Plans == nil {
		s.Plans = m.sale.Plans
	}
	if err := s.check(); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	// something has to take the money: SBP and crypto, or the bot its Stars
	if s.On && !s.cards && (s.NoStars || !telegram.On()) && (!m.sale.On || s.NoStars && !m.sale.NoStars) {
		fail(w, http.StatusBadRequest, "платить будет нечем: включите СБП и криптовалюту или звёзды Telegram (им нужен работающий бот)")
		return
	}
	sort.Slice(s.Plans, func(i, j int) bool { return s.Plans[i].Days < s.Plans[j].Days })
	b, _ := json.Marshal(s)
	if err := m.store.SetKV(r.Context(), "sale", b); err != nil {
		broken(w, err)
		return
	}
	if s.On != m.sale.On || s.NoStars != m.sale.NoStars { // the bot's «Меню» names what is sold (asks Shop: once m.mu is free)
		go func() {
			ctx, stop := kept(r.Context())
			defer stop()
			setCommands(ctx)
		}()
	}
	m.sale = s
	core.WriteJSON(w, 200, s)
}

type payment struct {
	Charge   string `json:"charge"`
	User     string `json:"user"`
	Days     int    `json:"days"`
	Stars    int    `json:"stars"`
	Roubles  int    `json:"roubles,omitempty"` // instead of Stars
	Name     string `json:"name"`
	At       int64  `json:"at"`
	Refunded int64  `json:"refunded,omitempty"`
}

// payments: the last ones, and the Stars and the roubles of the last 30 days without what was given back
func (m *Module) payments(ctx context.Context) (list []payment, month, roubles int, err error) {
	list = []payment{}
	rows, err := m.db.QueryContext(ctx, `SELECT charge, user, days, stars, roubles, name, at, refunded FROM rent_payments ORDER BY max(at, refunded) DESC LIMIT 50`)
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var p payment
		if err := rows.Scan(&p.Charge, &p.User, &p.Days, &p.Stars, &p.Roubles, &p.Name, &p.At, &p.Refunded); err != nil {
			return nil, 0, 0, err
		}
		list = append(list, p)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, 0, err
	}
	err = m.db.QueryRowContext(ctx, `SELECT coalesce(sum(stars), 0), coalesce(sum(roubles), 0) FROM rent_payments WHERE refunded = 0 AND at > ?`,
		time.Now().Unix()-30*86400).Scan(&month, &roubles)
	return list, month, roubles, err
}

func (m *Module) handleRefund(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Charge string `json:"charge"`
	}
	if !read(w, r, &req) {
		return
	}
	if strings.HasPrefix(req.Charge, rollyCharge) { // it has no way to ask for it
		fail(w, http.StatusBadRequest, "верните деньги в кабинете RollyPay: дни снимутся сами")
		return
	}
	ctx := r.Context()
	var user string
	var payer, refunded int64
	state := func(ctx context.Context) error {
		return m.db.QueryRowContext(ctx, `SELECT user, payer, refunded FROM rent_payments WHERE charge = ?`, req.Charge).Scan(&user, &payer, &refunded)
	}
	m.mu.Lock()
	err := state(ctx)
	busy := m.refunding[req.Charge]
	if err == nil && refunded == 0 && !busy {
		m.refunding[req.Charge] = true
		defer func() { // after the unlock below: deferred before it
			m.mu.Lock()
			delete(m.refunding, req.Charge)
			m.mu.Unlock()
		}()
	}
	m.mu.Unlock()
	switch {
	case err != nil || refunded > 0:
		fail(w, http.StatusBadRequest, "нет такой оплаты или она уже возвращена")
		return
	case busy:
		fail(w, http.StatusBadRequest, "эту оплату сейчас возвращают")
		return
	}
	// not under the lock: Telegram may answer slowly, and everybody's playback asks for it.
	// Refunded there and not noted here (a crash between the two): Telegram says so, and it is noted now
	if err := m.refund(ctx, payer, req.Charge); err != nil && !strings.Contains(err.Error(), "CHARGE_ALREADY_REFUNDED") {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	ctx, stop := kept(ctx) // the Stars are back: noted though the admin's page is closed
	defer stop()
	m.mu.Lock()
	defer m.mu.Unlock()
	if err = state(ctx); err == nil && refunded == 0 { // else reconcile has seen it in Telegram's list meanwhile
		err = m.takeBack(ctx, req.Charge, time.Now().Unix())
	}
	if err != nil {
		broken(w, err)
		return
	}
	m.log.Info("refunded", "user", user, "charge", req.Charge)
	core.WriteJSON(w, 200, map[string]any{})
}
