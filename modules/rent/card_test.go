package rent

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"kino-go/core"
	"kino-go/modules/telegram"
)

type fakeTill struct {
	made  []order
	tests int
	st    map[string]paidState
	err   error
}

func (f *fakeTill) create(_ context.Context, o order, _, _ string, test bool) (string, string, error) {
	if f.err != nil {
		return "", "", f.err
	}
	if test {
		f.tests++
		return "pay_test", "https://pay.example.com/test", nil
	}
	f.made = append(f.made, o)
	pid := "pay_" + strconv.Itoa(len(f.made))
	f.st[pid] = paidState{o.ID, "created", int64(o.Roubles) * 100, "RUB", false}
	return pid, "https://pay.example.com/" + pid, nil
}

func (f *fakeTill) state(_ context.Context, pid string) (paidState, error) {
	st, ok := f.st[pid]
	if !ok || f.err != nil {
		return st, errors.New("no answer")
	}
	return st, nil
}

func (f *fakeTill) set(pid, status string) { st := f.st[pid]; st.Status = status; f.st[pid] = st }

// ring: a callback of the service
func ring(m *Module, secret, order, pid string) int {
	body := `{"event_type":"payment.paid","payment_id":"` + pid + `","order_id":"` + order + `","status":"paid","amount":"300.00"}`
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte("1700000000." + body))
	r := httptest.NewRequest("POST", "/api/rent/rollypay", strings.NewReader(body))
	r.Header.Set("X-Timestamp", "1700000000")
	r.Header.Set("X-Signature", hex.EncodeToString(h.Sum(nil)))
	w := httptest.NewRecorder()
	m.handleRolly(w, r)
	return w.Code
}

func cardShop(t *testing.T) (*Module, *fakeTill) {
	m, _ := shop(t)
	f := &fakeTill{st: map[string]paidState{}}
	m.cashier = func(string) cashier { return f }
	was := tell
	t.Cleanup(func() { tell = was })
	tell = tellNobody
	call(t, m.handleSetRolly, core.Viewer{}, nil, `{"key":"k","secret":"s","on":true}`, "", 200)
	return m, f
}

func TestCard(t *testing.T) {
	m, f := cardShop(t)
	bg, ann := context.Background(), core.Viewer{Name: "ann"}
	buy := func(by string) string {
		return call(t, m.handleOrder, ann, nil, `{"days":30,"by":"`+by+`"}`, "", 200)["id"].(string)
	}
	for _, v := range []core.Viewer{{Name: "guest", Guest: true}, {Name: "kid", Kids: true}, {}} {
		call(t, m.handleOrder, v, nil, `{"days":30,"by":"sbp"}`, "", 403)
	}
	call(t, m.handleOrder, ann, nil, `{"days":30,"by":"cash"}`, "", 400)
	id := buy("sbp")
	if buy("sbp") != id || len(f.made) != 1 || f.made[0].Roubles != 300 {
		t.Fatal("pressed twice: one payment", f.made)
	}
	if buy("crypto") == id {
		t.Fatal("another way is another payment")
	}
	if (seller{m}).Check(bg, payload+id, 0) == "" {
		t.Fatal("an order in roubles paid by Stars")
	}

	if ring(m, "wrong", id, "pay_1") != 403 || ring(m, "", id, "pay_1") != 403 {
		t.Fatal("a stranger's callback")
	}
	if ring(m, "s", id, "pay_1") != 200 || left(m, "ann") > 0 {
		t.Fatal("days given for the callback's word, not the service's")
	}
	f.set("pay_1", "paid")
	if ring(m, "s", id, "pay_2") != 200 || left(m, "ann") > 0 {
		t.Fatal("another order's payment")
	}
	f.err = errors.New("down")
	if ring(m, "s", id, "pay_1") != 503 {
		t.Fatal("the service is to call again")
	}
	f.err = nil
	for range 3 {
		if ring(m, "s", id, "pay_1") != 200 {
			t.Fatal("not taken")
		}
	}
	if left(m, "ann") != 30 {
		t.Fatal("paid once", left(m, "ann"))
	}
	if call(t, m.handleOrderState, ann, map[string]string{"id": id}, "", "", 200)["paid"] != true {
		t.Fatal("the order is not paid")
	}
	if list, stars, roubles, err := m.payments(bg); err != nil || len(list) != 1 || stars != 0 || roubles != 300 || list[0].Roubles != 300 {
		t.Fatal(list, stars, roubles, err)
	}
	call(t, m.handleRefund, core.Viewer{}, nil, `{"charge":"rolly:pay_1"}`, "", 400) // in the service's own panel
	f.set("pay_1", "refunded")
	for range 2 {
		ring(m, "s", id, "pay_1")
	}
	if left(m, "ann") != 0 {
		t.Fatal("given back, and the days stay", left(m, "ann"))
	}
	f.set("pay_1", "paid") // an old callback once more
	ring(m, "s", id, "pay_1")
	if left(m, "ann") != 0 {
		t.Fatal("days for money given back")
	}
}

func TestCardOdd(t *testing.T) {
	m, f := cardShop(t)
	bg, ann := context.Background(), core.Viewer{Name: "ann"}
	id := call(t, m.handleOrder, ann, nil, `{"days":30,"by":"sbp"}`, "", 200)["id"].(string)
	good := f.st["pay_1"]
	good.Status = "paid"
	for _, bad := range []func(*paidState){func(s *paidState) { s.Kopecks = 100 }, func(s *paidState) { s.Currency = "EUR" },
		func(s *paidState) { s.Test = true }, func(s *paidState) { s.Order = "x" }} {
		st := good
		bad(&st)
		f.st["pay_1"] = st
		if ring(m, "s", id, "pay_1") != 200 || left(m, "ann") > 0 {
			t.Fatal("days for", st)
		}
	}
	// its callback never came: found by asking
	f.st["pay_1"] = good
	m.db.Exec(`UPDATE rent_orders SET at = at - 600`)
	if err := m.askOpen(bg); err != nil || left(m, "ann") != 30 {
		t.Fatal(err, left(m, "ann"))
	}
	// the user is gone meanwhile: noted, for nobody
	id = call(t, m.handleOrder, core.Viewer{Name: "bob"}, nil, `{"days":30,"by":"sbp"}`, "", 200)["id"].(string)
	m.removed(bg, "bob")
	f.set("pay_2", "paid")
	was := m.exists
	m.exists = func(u string) bool { return u != "bob"+gone && was(u) }
	for range 2 {
		if ring(m, "s", id, "pay_2") != 200 {
			t.Fatal("asked for ever")
		}
	}
	if list, _, _, _ := m.payments(bg); len(list) != 2 {
		t.Fatal(list)
	}
}

func TestCardSettings(t *testing.T) {
	m, f := cardShop(t)
	boss := core.Viewer{Name: "boss", Admin: true}
	call(t, admin(m.handleSetRolly), core.Viewer{Name: "ann"}, nil, `{"on":false}`, "", 403)
	x := call(t, m.handleSetRolly, boss, nil, `{}`, "", 200)
	if x["key"] != true || x["secret"] != true || x["tested"] != 0.0 {
		t.Fatal(x)
	}
	if call(t, m.handleTestRolly, boss, nil, "", "", 200)["url"] == "" || f.tests != 1 {
		t.Fatal("no test payment")
	}
	if ring(m, "s", testOrder+"abc", "pay_test") != 200 || m.rolly.Tested == 0 || len(m.terms) != 0 {
		t.Fatal("the test's callback")
	}
	m.loadSale(context.Background())
	m.loadRolly(context.Background())
	if !m.sale.cards || m.rolly.Tested == 0 {
		t.Fatal("not kept")
	}
	m.sale.On = true
	call(t, m.handleSale, boss, nil, `{"try_days":2}`, "", 200)
	if !m.sale.cards {
		t.Fatal("the sale's change switched the payment off")
	}
	call(t, m.handleSetRolly, boss, nil, `{"key":""}`, "", 200)
	call(t, m.handleSetRolly, boss, nil, `{"on":true}`, "", 400)
	call(t, m.handleOrder, core.Viewer{Name: "ann"}, nil, `{"days":30,"by":"sbp"}`, "", 400)
}

func TestCardPage(t *testing.T) {
	m, f := cardShop(t)
	do := func(method, path, form string, v core.Viewer) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form))
		if form != "" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		r = r.WithContext(core.WithViewer(r.Context(), v))
		w := httptest.NewRecorder()
		if method == "POST" {
			m.handlePay(w, r)
		} else {
			m.handlePage(w, r)
		}
		return w
	}
	ann := core.Viewer{Name: "ann"}
	if b := do("GET", "/rent/pay?days=30&by=sbp", "", core.Viewer{}).Body.String(); strings.Contains(b, "<form") || strings.Contains(b, "недоступна") || !strings.Contains(b, "войдите") {
		t.Fatal("a stranger")
	}
	if b := do("GET", "/rent/pay?days=30", "", ann).Body.String(); !strings.Contains(b, "<form method=\"post\"") || !strings.Contains(b, "<b>ann</b>") {
		t.Fatal(b)
	}
	if p := m.sale.price(Plan{Days: 30, Stars: 150, Roubles: 250}); p != "250 ₽ или 150 ⭐" { // no «около 300 ₽» beside it
		t.Fatal(p)
	}
	form := url.Values{"days": {"30"}, "by": {"sbp"}}.Encode()
	if w := do("POST", "/rent/pay", form, ann); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "https://pay.example.com/pay_1" {
		t.Fatal(w.Code, w.Header())
	}
	do("POST", "/rent/pay", form, core.Viewer{})
	if len(f.made) != 1 {
		t.Fatal("a stranger's payment")
	}
	f.err = errors.New("down")
	if b := do("POST", "/rent/pay", strings.Replace(form, "sbp", "crypto", 1), ann).Body.String(); !strings.Contains(b, "не отвечает") {
		t.Fatal("no word of the trouble")
	}
}

func TestAfter(t *testing.T) {
	m := setup(t) // the sale is off
	for path, want := range map[string][]string{"/rent/success": {"Спасибо за оплату!", `href="/">Перейти на сайт`, "Поддержка"},
		"/rent/fail":              {"Оплата не прошла", `href="/rent">Попробовать ещё раз`},
		"/rent/fail?days=30":      {`href="/rent/pay?days=30">Попробовать ещё раз`},
		"/rent/fail?days=%22%3Ex": {`href="/rent">Попробовать ещё раз`}} {
		w := httptest.NewRecorder()
		m.handleAfter(w, httptest.NewRequest("GET", path, nil))
		for _, x := range want {
			if w.Code != 200 || !strings.Contains(w.Body.String(), x) || strings.Contains(w.Body.String(), "ZgotmplZ") {
				t.Error(path, w.Code, "lacks", x)
			}
		}
	}
}

// the service as its docs say it answers
func TestRolly(t *testing.T) {
	var got map[string]any
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "k" || len(r.Header.Get("X-Nonce")) < 16 {
			w.WriteHeader(401)
			w.Write([]byte(`{"error":"nonce already used"}`))
			return
		}
		if r.Method == "POST" && r.URL.Path == "/payments" {
			json.NewDecoder(r.Body).Decode(&got)
			w.Write([]byte(`{"payment_id":"pay_a-1","order_id":"o1","status":"created","pay_url":"https://pay.rollypay.io/pay/tok_1"}`))
			return
		}
		w.Write([]byte(`{"payment_id":"` + strings.TrimPrefix(r.URL.Path, "/payments/") + `","order_id":"o1","amount":"300.00","payment_currency":"RUB","status":"paid","paid_at":"2026-02-23T12:05:32Z"}`))
	}))
	defer s.Close()
	bg, c := context.Background(), rolly{"k", s.URL}
	pid, link, err := c.create(bg, order{ID: "o1", Days: 30, Roubles: 300, Way: "sbp", At: time.Now().Unix()}, "TorrServer", "https://k.example.com", false)
	if err != nil || pid != "pay_a-1" || link != "https://pay.rollypay.io/pay/tok_1" {
		t.Fatal(pid, link, err)
	}
	if got["amount"] != "300.00" || got["payment_method"] != "sbp" || got["order_id"] != "o1" || got["test"] != nil || got["success_redirect_url"] != "https://k.example.com/rent/success" || got["fail_redirect_url"] != "https://k.example.com/rent/fail?days=30" {
		t.Fatal(got)
	}
	st, err := c.state(bg, pid)
	if err != nil || st != (paidState{"o1", "paid", 30000, "RUB", false}) {
		t.Fatal(st, err)
	}
	if _, err := (rolly{"no", s.URL}).state(bg, pid); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatal(err)
	}
	if _, err := c.state(bg, "../payouts"); err == nil {
		t.Fatal("a path for an id")
	}
}

func tellNobody(context.Context, int64, string, ...telegram.Offer) error { return nil }

// A refund whose callback never came is found by asking; what is still paid gives nothing twice.
func TestPaidAsked(t *testing.T) {
	m, f := cardShop(t)
	was := paidPause
	paidPause = 0
	t.Cleanup(func() { paidPause = was })
	bg := context.Background()
	name := func(i int) string { return "u" + strconv.Itoa(i) }
	for i := range paidPage + 2 {
		id := call(t, m.handleOrder, core.Viewer{Name: name(i)}, nil, `{"days":30,"by":"sbp"}`, "", 200)["id"].(string)
		pid := "pay_" + strconv.Itoa(i+1)
		f.set(pid, "paid")
		ring(m, "s", id, pid)
	}
	f.set("pay_1", "chargeback")
	f.set("pay_9", "refunded") // the last by its name: on the second page
	for range 5 {
		if err := m.askPaid(bg); err != nil {
			t.Fatal(err)
		}
	}
	for i := range paidPage + 2 {
		want := int64(30)
		if i == 0 || i == 8 {
			want = 0
		}
		if left(m, name(i)) != want {
			t.Fatal(name(i), left(m, name(i)))
		}
	}
	f.set("pay_2", "refunded")
	if m.askPaid(bg); left(m, "u1") != 30 {
		t.Fatal("asked again at once")
	}
	m.backs.at = time.Now().Add(-paidEvery)
	f.err = errors.New("down")
	m.askPaid(bg)
	m.askPaid(bg)
	if f.err = nil; left(m, "u1") != 30 {
		t.Fatal("days taken for no answer")
	}
	m.backs.at = time.Now().Add(-paidEvery)
	for range 2 {
		if err := m.askPaid(bg); err != nil {
			t.Fatal(err)
		}
	}
	if left(m, "u1") != 0 || left(m, "u2") != 30 {
		t.Fatal(left(m, "u1"), left(m, "u2"))
	}
}

// Part of the money went back: the days were given, the admins are not told otherwise.
func TestPartBack(t *testing.T) {
	m, f := cardShop(t)
	was, told := tellAdmins, 0
	t.Cleanup(func() { tellAdmins = was })
	tellAdmins = func(context.Context, string) error { told++; return nil }
	id := call(t, m.handleOrder, core.Viewer{Name: "ann"}, nil, `{"days":30,"by":"sbp"}`, "", 200)["id"].(string)
	f.set("pay_1", "paid")
	ring(m, "s", id, "pay_1")
	st := f.st["pay_1"]
	st.Kopecks = 100
	f.st["pay_1"] = st
	if ring(m, "s", id, "pay_1") != 200 || told != 0 || left(m, "ann") != 30 {
		t.Fatal(told, left(m, "ann"))
	}
}

// Pressed many times at once: one payment; and no more invoices than are allowed.
func TestOrdersAtOnce(t *testing.T) {
	m, f := cardShop(t)
	many := func(n int, fn func()) {
		var wg sync.WaitGroup
		for range n {
			wg.Add(1)
			go func() { defer wg.Done(); fn() }()
		}
		wg.Wait()
	}
	many(30, func() { m.newCardOrder(context.Background(), "ann", 30, "sbp", "https://k.example.com") })
	if len(f.made) != 1 {
		t.Fatal("payments made:", len(f.made))
	}
	m.invoice = func(context.Context, string, string, string, int) (string, error) { return "https://t.me/x", nil }
	many(100, func() { m.newOrder(context.Background(), "bob", 30) })
	n := 0
	if m.db.QueryRow(`SELECT count(*) FROM rent_orders WHERE user = 'bob'`).Scan(&n); n != 30 {
		t.Fatal("invoices:", n)
	}
}

// Every open payment is asked about, however many newer ones there are.
func TestAskOpenAll(t *testing.T) {
	m, f := cardShop(t)
	id := call(t, m.handleOrder, core.Viewer{Name: "ann"}, nil, `{"days":30,"by":"sbp"}`, "", 200)["id"].(string)
	f.set("pay_1", "paid")
	now := time.Now().Unix()
	m.db.Exec(`UPDATE rent_orders SET at = ? WHERE id = ?`, now-3600, id)
	for i := range 150 {
		pid := "new_" + strconv.Itoa(i)
		f.st[pid] = paidState{pid, "created", 30000, "RUB", false}
		if _, err := m.db.Exec(`INSERT INTO rent_orders (id, user, days, stars, at, roubles, way, pid) VALUES (?,'bob',30,0,?,300,'sbp',?)`, pid, now-600, pid); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.askOpen(context.Background()); err != nil || left(m, "ann") != 30 {
		t.Fatal(err, left(m, "ann"))
	}
}

// The admins are told of a payment for nobody with nothing locked: Telegram may answer slowly.
func TestNobodyUnlocked(t *testing.T) {
	m, f := cardShop(t)
	was, told := tellAdmins, 0
	t.Cleanup(func() { tellAdmins = was })
	tellAdmins = func(context.Context, string) error {
		told++
		if !m.mu.TryLock() {
			t.Error("locked while Telegram is asked")
			return nil
		}
		m.mu.Unlock()
		return nil
	}
	id := call(t, m.handleOrder, core.Viewer{Name: "bob"}, nil, `{"days":30,"by":"sbp"}`, "", 200)["id"].(string)
	m.exists = func(u string) bool { return false }
	f.set("pay_1", "paid")
	for range 2 {
		if ring(m, "s", id, "pay_1") != 200 {
			t.Fatal("not taken")
		}
	}
	if told != 1 {
		t.Fatal("told", told)
	}
}
