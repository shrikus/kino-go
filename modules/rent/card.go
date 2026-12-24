package rent

// Paying a plan in roubles, on the site: SBP and crypto through a payment service (RollyPay, https://docs.rollypay.io).
// The service only says that something has happened to a payment; what exactly is asked from the service itself, so a
// day is given for its own word on the status and the sum, never for a callback's body.
//
//	POST /m/rent/orders            {"days", "by": "sbp"|"crypto"} -> {"id", "url", "roubles"}  (sale.go)
//	POST /rent/pay                 the same from the open page's form: on to the service's page
//	POST /api/rent/rollypay        the service's callback, signed
//	POST /m/rent/rolly             (admin) {"key"?, "secret"?, "on"?} -> as in GET /m/rent/admin, "rolly"; neither key is shown again
//	POST /m/rent/rolly/test        (admin) -> {"url"}  a payment of no money, to see the callback come

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"kino-go/core"
	"kino-go/modules/telegram"
)

const cardSchema = `
ALTER TABLE rent_orders ADD COLUMN roubles INTEGER NOT NULL DEFAULT 0;  -- 0: for Stars
ALTER TABLE rent_orders ADD COLUMN way     TEXT    NOT NULL DEFAULT ''; -- sbp, crypto
ALTER TABLE rent_orders ADD COLUMN pid     TEXT    NOT NULL DEFAULT ''; -- the payment service's id of the payment
ALTER TABLE rent_orders ADD COLUMN url     TEXT    NOT NULL DEFAULT ''; -- the service's page to pay at
ALTER TABLE rent_payments ADD COLUMN roubles INTEGER NOT NULL DEFAULT 0;
`

// cashier: a payment service
type cashier interface {
	// create: a payment for an order; base — the site the payer comes back to (/rent/success, /rent/fail)
	create(ctx context.Context, o order, title, base string, test bool) (pid, link string, err error)
	state(ctx context.Context, pid string) (paidState, error)
}

// paidState: a payment as the service knows it now
type paidState struct {
	Order, Status string
	Kopecks       int64
	Currency      string
	Test          bool
}

// cardLife: a link to pay is given again for so long (the service's own life of it is 30 minutes)
const cardLife = 20 * time.Minute

// testOrder: before the id of an admin's test payment; no order of anybody's
const testOrder = "test-"

const rollyCharge = "rolly:" // before the service's id, in rent_payments

type rollySettings struct {
	Key    string `json:"key"`    // X-API-Key
	Secret string `json:"secret"` // signs the callbacks
	On     bool   `json:"on"`
	Tested int64  `json:"tested,omitempty"` // when a test payment's callback came with these keys
}

func (s rollySettings) ready() bool { return s.On && s.Key != "" && s.Secret != "" }

type rolly struct{ key, base string }

const rollyBase = "https://rollypay.io/api/v1"

var rollyClient = &http.Client{Timeout: 15 * time.Second}

func (c rolly) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Key", c.key)
	req.Header.Set("X-Nonce", random(32))
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := rollyClient.Do(req)
	if err != nil {
		return fmt.Errorf("RollyPay не отвечает: %w", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("RollyPay не отвечает: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error string `json:"error"`
		}
		json.Unmarshal(b, &e)
		return fmt.Errorf("RollyPay: HTTP %d %s", resp.StatusCode, e.Error)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

func (c rolly) create(ctx context.Context, o order, title, base string, test bool) (string, string, error) {
	in := map[string]any{"amount": strconv.Itoa(o.Roubles) + ".00", "payment_currency": "RUB", "payment_method": o.Way, "order_id": o.ID,
		"description": title, "success_redirect_url": base + "/rent/success", "fail_redirect_url": base + "/rent/fail?days=" + strconv.Itoa(o.Days)}
	if test {
		in["test"] = true
	}
	var out struct {
		ID  string `json:"payment_id"`
		URL string `json:"pay_url"`
	}
	if err := c.call(ctx, http.MethodPost, "/payments", in, &out); err != nil {
		return "", "", err
	}
	if u, err := url.Parse(out.URL); err != nil || u.Scheme != "https" || u.Host == "" || !paymentID.MatchString(out.ID) {
		return "", "", errors.New("RollyPay: непонятный ответ")
	}
	return out.ID, out.URL, nil
}

var paymentID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

func (c rolly) state(ctx context.Context, pid string) (paidState, error) {
	var x struct {
		ID       string `json:"payment_id"`
		Order    string `json:"order_id"`
		Amount   string `json:"amount"`
		Currency string `json:"payment_currency"`
		Status   string `json:"status"`
		Test     bool   `json:"test"`
		Env      string `json:"environment"`
	}
	if !paymentID.MatchString(pid) {
		return paidState{}, errors.New("RollyPay: not a payment's id")
	}
	if err := c.call(ctx, http.MethodGet, "/payments/"+pid, nil, &x); err != nil {
		return paidState{}, err
	}
	sum, err := strconv.ParseFloat(x.Amount, 64)
	if err != nil || x.ID != pid {
		return paidState{}, errors.New("RollyPay: непонятный ответ")
	}
	return paidState{x.Order, x.Status, int64(math.Round(sum * 100)), x.Currency, x.Test || x.Env == "sandbox"}, nil
}

func (m *Module) loadRolly(ctx context.Context) {
	if b, ok, _ := m.store.KV(ctx, "rolly"); ok {
		if err := json.Unmarshal(b, &m.rolly); err != nil {
			m.log.Error("RollyPay's settings are not read: it is off", "err", err)
			m.rolly = rollySettings{}
		}
	}
	m.sale.cards = m.rolly.ready()
}

// saveRolly (m.mu held)
func (m *Module) saveRolly(ctx context.Context, s rollySettings) error {
	b, _ := json.Marshal(s)
	if err := m.store.SetKV(ctx, "rolly", b); err != nil {
		return err
	}
	m.rolly, m.sale.cards = s, s.ready()
	return nil
}

func (m *Module) till() (cashier, rollySettings) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cashier(m.rolly.Key), m.rolly
}

// newCardOrder: a page of the service to pay a plan at
func (m *Module) newCardOrder(ctx context.Context, user string, days int, way, base string) (order, error) {
	till, set := m.till()
	if ways[way] == "" || !set.ready() {
		return order{}, errors.New("Этот способ оплаты сейчас не работает.")
	}
	done, err := m.turn(ctx, user)
	if err != nil {
		return order{}, err
	}
	defer done()
	p, err := m.mayBuy(ctx, user, days)
	if err != nil {
		return order{}, err
	}
	m.mu.Lock()
	roubles := m.sale.card(p)
	m.mu.Unlock()
	if roubles <= 0 {
		return order{}, errors.New("У этого тарифа нет цены в рублях.")
	}
	now := time.Now().Unix()
	// pressed again: the same page, not one more payment
	var id string
	err = m.db.QueryRowContext(ctx, `SELECT id FROM rent_orders WHERE user = ? AND days = ? AND way = ? AND roubles = ? AND paid = 0 AND url <> '' AND at > ? ORDER BY at DESC LIMIT 1`,
		user, days, way, roubles, now-int64(cardLife/time.Second)).Scan(&id)
	if err == nil {
		return m.order(ctx, id)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return order{}, err
	}
	o := order{ID: random(20), User: user, Days: days, At: now, Roubles: roubles, Way: way}
	if _, err := m.db.ExecContext(ctx, `INSERT INTO rent_orders (id, user, days, stars, at, roubles, way) VALUES (?,?,?,0,?,?,?)`,
		o.ID, user, o.Days, o.At, o.Roubles, o.Way); err != nil {
		return o, err
	}
	ctx, stop := kept(ctx) // made there, it is noted here though the page is closed
	defer stop()
	o.PID, o.URL, err = till.create(ctx, o, "TorrServer: "+period(o.Days), base, false)
	if err != nil {
		m.log.Warn("a payment is not made", "way", way, "err", err)
		return o, errors.New("Платёжная система сейчас не отвечает. Попробуйте позже или другой способ.")
	}
	_, err = m.db.ExecContext(ctx, `UPDATE rent_orders SET pid = ?, url = ? WHERE id = ?`, o.PID, o.URL, o.ID)
	return o, err
}

// signed: the callback is the service's own
func signed(secret, at, sign string, body []byte) bool {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(at + "."))
	h.Write(body)
	return secret != "" && hmac.Equal([]byte(hex.EncodeToString(h.Sum(nil))), []byte(strings.ToLower(sign)))
}

func (m *Module) handleRolly(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	till, set := m.till() // switched off, it still tells of the payments made before
	if !signed(set.Secret, r.Header.Get("X-Timestamp"), r.Header.Get("X-Signature"), body) {
		m.log.Warn("RollyPay: a callback with a wrong signature", "ip", core.ClientIP(r))
		fail(w, http.StatusForbidden, "invalid signature")
		return
	}
	var ev struct {
		Payment string `json:"payment_id"`
		Order   string `json:"order_id"`
	}
	if json.Unmarshal(body, &ev) != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	if ev.Payment != "" && ev.Order != "" { // else a payout's
		ctx, stop := context.WithTimeout(context.WithoutCancel(r.Context()), 8*time.Second) // the service waits for 10
		defer stop()
		if strings.HasPrefix(ev.Order, testOrder) {
			err = m.tested(ctx)
		} else {
			err = m.ask(ctx, till, ev.Order, ev.Payment)
		}
		if err != nil { // it calls again
			m.log.Warn("RollyPay: a callback is not dealt with", "payment", ev.Payment, "err", err)
			fail(w, http.StatusServiceUnavailable, "try again")
			return
		}
	}
	core.WriteJSON(w, 200, map[string]any{})
}

func (m *Module) tested(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.rolly
	s.Tested = time.Now().Unix()
	return m.saveRolly(ctx, s)
}

// ask: what has become of an order's payment, and what follows of it here. Any number of times
func (m *Module) ask(ctx context.Context, till cashier, id, pid string) error {
	o, err := m.order(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		m.log.Error("RollyPay: a payment of an unknown order", "order", id, "payment", pid)
		return nil
	}
	if err != nil {
		return err
	}
	if o.Way == "" || o.PID != "" && o.PID != pid {
		m.log.Error("RollyPay: a payment of another order", "order", id, "payment", pid)
		return nil
	}
	st, err := till.state(ctx, pid)
	if err != nil {
		return err
	}
	if st.Order != o.ID || st.Test {
		m.log.Error("RollyPay: a payment of another order", "order", id, "payment", pid, "test", st.Test)
		return nil
	}
	charge := rollyCharge + pid
	switch st.Status {
	case "paid":
		if st.Currency != "RUB" || st.Kopecks != int64(o.Roubles)*100 {
			return m.oddSum(ctx, o, pid, st)
		}
		return m.cardPaid(ctx, o, charge)
	case "refunded", "chargeback":
		return m.cardBack(ctx, o, charge, st.Status)
	}
	return nil
}

func (m *Module) oddSum(ctx context.Context, o order, pid string, st paidState) error {
	n := 0
	if err := m.db.QueryRowContext(ctx, taken, rollyCharge+pid).Scan(&n); err != nil {
		return err
	}
	if n > 0 { // its days were given for the right sum: a part went back since
		m.log.Warn("RollyPay: a paid order's sum is another now", "order", o.ID, "payment", pid, "kopecks", st.Kopecks)
		return nil
	}
	key := "odd/" + pid
	if _, ok, err := m.store.KV(ctx, key); ok || err != nil {
		return err // said once
	}
	m.log.Error("RollyPay: paid another sum", "order", o.ID, "payment", pid, "kopecks", st.Kopecks, "currency", st.Currency)
	tellAdmins(ctx, fmt.Sprintf("RollyPay: оплата %s пришла на другую сумму: %.2f %s вместо %d RUB (%s). Дни не выданы, проверьте её в кабинете RollyPay.",
		pid, float64(st.Kopecks)/100, st.Currency, o.Roubles, o.User))
	return m.store.SetKV(ctx, key, []byte("1"))
}

func (m *Module) cardPaid(ctx context.Context, o order, charge string) error {
	now := time.Now().Unix()
	m.mu.Lock()
	n := 0
	if err := m.db.QueryRowContext(ctx, taken, charge).Scan(&n); err != nil || n > 0 {
		m.mu.Unlock()
		return err
	}
	if !m.exists(o.User) {
		res, err := m.db.ExecContext(ctx, `INSERT OR IGNORE INTO rent_payments (charge, ord, user, days, stars, payer, name, at, lost, roubles) VALUES (?,?,?,?,0,0,?,?,1,?)`,
			charge, o.ID, strings.TrimSuffix(o.User, gone)+gone, o.Days, ways[o.Way], now, o.Roubles)
		m.mu.Unlock() // not held while Telegram is asked
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			m.log.Error("a payment for nobody", "charge", charge, "user", o.User)
			tellAdmins(ctx, fmt.Sprintf("Оплата без получателя: %d ₽ за %s, пользователя больше нет. Вернуть деньги можно в кабинете RollyPay, номер: %s.",
				o.Roubles, o.User, strings.TrimPrefix(charge, rollyCharge)))
		}
		return nil
	}
	err := m.credit(ctx, o, charge, 0, telegram.Payer{Name: ways[o.Way]}, now)
	until := m.terms[o.User].Until
	m.mu.Unlock()
	if err != nil {
		return err
	}
	m.log.Info("paid", "user", o.User, "days", o.Days, "roubles", o.Roubles, "way", o.Way, "charge", charge)
	if id := idOf(o.User); id != 0 {
		tell(ctx, id, "Оплачено: "+period(o.Days)+". TorrServer работает до "+day(until)+". KinoGo подключит его сам.")
	}
	return nil
}

// cardBack: the money went back, by the seller's wish or the bank's
func (m *Module) cardBack(ctx context.Context, o order, charge, status string) error {
	m.mu.Lock()
	n := 0
	err := m.db.QueryRowContext(ctx, `SELECT count(*) FROM rent_payments WHERE charge = ? AND refunded = 0`, charge).Scan(&n)
	if err == nil && n > 0 {
		err = m.takeBack(ctx, charge, time.Now().Unix())
	}
	m.mu.Unlock()
	if err != nil || n == 0 {
		return err
	}
	m.log.Warn("refunded", "user", o.User, "charge", charge, "status", status)
	what := "Возврат"
	if status == "chargeback" {
		what = "Банк отозвал оплату"
	}
	tellAdmins(ctx, fmt.Sprintf("%s в RollyPay: %d ₽, %s, %s. Неиспользованные дни сняты.", what, o.Roubles, o.User, period(o.Days)))
	return nil
}

// askOpen: the payments whose callback has not come (we were down): the ones of the last 3 hours each time, the older
// ones, of 3 days, once in half an hour
func (m *Module) askOpen(ctx context.Context) error {
	till, set := m.till()
	if set.Key == "" {
		return nil
	}
	now := time.Now()
	since := now.Add(-3 * time.Hour)
	if now.Sub(m.askedOld) > 30*time.Minute {
		since, m.askedOld = now.Add(-72*time.Hour), now
	}
	list, err := m.pairs(ctx, `SELECT id, pid FROM rent_orders WHERE paid = 0 AND pid <> '' AND at > ? AND at < ? ORDER BY at DESC`,
		since.Unix(), now.Unix()-60)
	if err != nil {
		return err
	}
	var last error
	failed := 0 // in a row
	for _, x := range list {
		if err := m.ask(ctx, till, x[0], x[1]); err != nil {
			last = err
			failed++
		} else {
			failed = 0
		}
		if ctx.Err() != nil || failed >= 10 { // the service is down: the next time
			break
		}
	}
	return last
}

func (m *Module) pairs(ctx context.Context, q string, args ...any) (list [][2]string, err error) {
	rows, err := m.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var x [2]string
		if err := rows.Scan(&x[0], &x[1]); err != nil {
			return nil, err
		}
		list = append(list, x)
	}
	return list, rows.Err()
}

// sweep: a walk over the paid orders
type sweep struct {
	at   time.Time // when it began
	from string    // the last charge asked about
	on   bool
}

const (
	paidEvery = 12 * time.Hour
	paidPage  = 10
)

var paidPause = time.Second // between two questions to the service

// askPaid: the paid orders with days left, twice a day, a page each time: money given back whose callback has not come
func (m *Module) askPaid(ctx context.Context) error {
	till, set := m.till()
	if set.Key == "" {
		return nil
	}
	s := &m.backs // this job's only
	if !s.on {
		if time.Since(s.at) < paidEvery {
			return nil
		}
		*s = sweep{at: time.Now(), on: true}
	}
	list, err := m.pairs(ctx, `SELECT ord, charge FROM rent_payments WHERE charge > ? AND charge LIKE ? AND refunded = 0 AND lost = 0 AND till > ? ORDER BY charge LIMIT ?`,
		s.from, rollyCharge+"%", time.Now().Unix(), paidPage)
	if err != nil {
		return err
	}
	var last error
	for _, x := range list {
		if err := m.ask(ctx, till, x[0], strings.TrimPrefix(x[1], rollyCharge)); err != nil {
			last = err // asked again in the next walk
		}
		s.from = x[1]
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(paidPause):
		}
	}
	s.on = len(list) == paidPage
	return last
}

// rollyShown (m.mu held): the settings for the panel, the keys themselves never
func (m *Module) rollyShown() map[string]any {
	return map[string]any{"on": m.rolly.On, "key": m.rolly.Key != "", "secret": m.rolly.Secret != "", "tested": m.rolly.Tested}
}

func (m *Module) handleSetRolly(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key    *string `json:"key"`
		Secret *string `json:"secret"`
		On     *bool   `json:"on"`
	}
	if !read(w, r, &req) {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.rolly
	for _, x := range []struct {
		to   *string
		from *string
	}{{&s.Key, req.Key}, {&s.Secret, req.Secret}} {
		if x.from == nil {
			continue
		}
		v := strings.TrimSpace(*x.from)
		if len(v) > 300 || strings.ContainsFunc(v, func(c rune) bool { return c <= ' ' || c > '~' }) {
			fail(w, http.StatusBadRequest, "это не похоже на ключ")
			return
		}
		if v != *x.to {
			*x.to, s.Tested = v, 0
		}
	}
	if req.On != nil {
		s.On = *req.On
	}
	if s.On && !s.ready() {
		if req.On != nil && *req.On {
			fail(w, http.StatusBadRequest, "сначала впишите API-ключ и секрет подписи")
			return
		}
		s.On = false // a key was wiped
	}
	if err := m.saveRolly(r.Context(), s); err != nil {
		broken(w, err)
		return
	}
	core.WriteJSON(w, 200, m.rollyShown())
}

func (m *Module) handleTestRolly(w http.ResponseWriter, r *http.Request) {
	till, set := m.till()
	if set.Key == "" || set.Secret == "" {
		fail(w, http.StatusBadRequest, "сначала впишите API-ключ и секрет подписи")
		return
	}
	_, link, err := till.create(r.Context(), order{ID: testOrder + random(16), Roubles: 300, Way: "sbp"}, "Проверка KinoGo", core.BaseURL(m.public, r), true)
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	core.WriteJSON(w, 200, map[string]any{"url": link})
}
