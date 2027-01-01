package rent

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"kino-go/core"
	"kino-go/gate"
	"kino-go/modules/telegram"
)

func shop(t *testing.T) (*Module, *[]string) {
	m := setup(t)
	was := idOf
	t.Cleanup(func() { idOf = was })
	idOf = func(user string) int64 { return int64(sum(user)[0]) + 1 } // everybody has a Telegram of their own
	pays, back := []string{}, &[]string{}
	m.invoice = func(_ context.Context, _, _, p string, _ int) (string, error) {
		pays = append(pays, p)
		return "https://t.me/$" + p, nil
	}
	m.refund = func(_ context.Context, _ int64, c string) error { *back = append(*back, c); return nil }
	m.servers[1] = server{ID: 1, Name: "One", URL: "https://ts1.example.com", On: true}
	m.seen[1] = seen{time.Now(), gate.Report{Up: true}}
	m.sale.On = true
	return m, back
}

func left(m *Module, user string) int64 {
	return (m.terms[user].Until - time.Now().Unix() + 60) / 86400
}

func TestSale(t *testing.T) {
	m, back := shop(t)
	bg, ann, s := context.Background(), core.Viewer{Name: "ann"}, seller{m}
	if x := call(t, m.handleMe, ann, nil, "", "", 200)["sale"].(map[string]any); x["try_days"] != 1.0 || x["full"] != "" {
		t.Fatal(x)
	}
	for _, v := range []core.Viewer{{Name: "guest", Guest: true}, {Name: "kid", Kids: true}, {}} {
		call(t, m.handleTry, v, nil, "", "", 403)
		call(t, m.handleOrder, v, nil, `{"days":30}`, "", 403)
		if call(t, m.handleMe, v, nil, "", "", 200)["sale"] != nil {
			t.Fatal("offered to", v)
		}
	}
	if call(t, m.handleTry, ann, nil, "", "", 200)["active"] != true || left(m, "ann") != 1 {
		t.Fatal("the try")
	}
	if x := m.rented(bg, "ann"); x == nil || !x.Trial || x.Until != m.terms["ann"].Until {
		t.Fatalf("the admins' list does not know a try: %+v", x)
	}
	if call(t, m.handleMe, ann, nil, "", "", 200)["trial"] != true {
		t.Fatal("the try is not named so")
	}
	call(t, m.handleTry, ann, nil, "", "", 400)
	m.end(bg, "ann")
	call(t, m.handleTry, ann, nil, "", "", 400) // once, whatever came after

	call(t, m.handleOrder, ann, nil, `{"days":31}`, "", 400)
	o := call(t, m.handleOrder, ann, nil, `{"days":30}`, "", 200)
	id := o["id"].(string)
	if o["stars"] != 150.0 || s.Check(bg, payload+id, 150) != "" || s.Check(bg, payload+id, 1) == "" || s.Check(bg, payload+"x", 150) == "" || s.Check(bg, id, 150) == "" {
		t.Fatal("the check before the money")
	}
	pay := telegram.Payment{Charge: "c1", Payload: payload + id, Stars: 150, Payer: telegram.Payer{ID: 7, Name: "Friend"}, At: time.Now().Unix()}
	for range 3 { // Telegram may bring it again
		if _, err := s.Paid(bg, pay); err != nil {
			t.Fatal(err)
		}
	}
	if left(m, "ann") != 30 {
		t.Fatalf("paid once: %d days", left(m, "ann"))
	}
	if call(t, m.handleMe, ann, nil, "", "", 200)["trial"] != false {
		t.Fatal("paid, and still a try")
	}
	path := map[string]string{"id": id}
	if call(t, m.handleOrderState, ann, path, "", "", 200)["paid"] != true || s.Check(bg, payload+id, 150) == "" {
		t.Fatal("the order is paid")
	}
	call(t, m.handleOrderState, core.Viewer{Name: "bob"}, path, "", "", 404)

	// another month on top; its refund takes it back, once
	id = call(t, m.handleOrder, ann, nil, `{"days":30}`, "", 200)["id"].(string)
	pay.Charge, pay.Payload = "c2", payload+id
	if err := m.missed(bg, pay); err != nil || left(m, "ann") != 30 {
		t.Fatal("a payment of this minute is the bot's to bring", err)
	}
	pay.At -= 120
	if err := m.missed(bg, pay); err != nil || left(m, "ann") != 60 {
		t.Fatal("found late", err, left(m, "ann"))
	}
	if list, month, _, err := m.payments(bg); err != nil || len(list) != 2 || month != 300 {
		t.Fatal(list, month, err)
	}
	m.refund = func(context.Context, int64, string) error { return errors.New("no") }
	call(t, m.handleRefund, ann, nil, `{"charge":"c2"}`, "", 502)
	if left(m, "ann") != 60 {
		t.Fatal("the days went and the Stars did not")
	}
	m.refund = func(_ context.Context, _ int64, c string) error { *back = append(*back, c); return nil }
	call(t, m.handleRefund, ann, nil, `{"charge":"c2"}`, "", 200)
	call(t, m.handleRefund, ann, nil, `{"charge":"c2"}`, "", 400)
	if left(m, "ann") != 30 || len(*back) != 1 {
		t.Fatal("refunded once", left(m, "ann"), *back)
	}
	m.missed(bg, pay) // still in Telegram's list
	if left(m, "ann") != 30 {
		t.Fatal("a refunded payment counted again")
	}
}

// a new login is given out once the servers know it: before that they would ask for a password
func TestReady(t *testing.T) {
	m, _ := shop(t)
	ctx, ann := context.Background(), core.Viewer{Name: "ann"}
	s := m.servers[1]
	s.key = sum("k")
	m.servers[1] = s
	sync := func() { call(t, m.handleSync, core.Viewer{}, nil, `{"up":true}`, "k", 200) }
	was := awaitFor
	t.Cleanup(func() { awaitFor = was })
	sync()
	awaitFor = 300 * time.Millisecond
	call(t, m.handleTry, ann, nil, "", "", 200)
	if m.rented(ctx, "ann") != nil {
		t.Fatal("sent to a server that does not know her")
	}
	if until, trial := m.term("ann"); until != m.terms["ann"].Until || !trial {
		t.Fatal("she rents all the same", until, trial)
	}
	sync()
	if m.rented(ctx, "ann") == nil {
		t.Fatal("known, and not sent")
	}
	awaitFor = 10 * time.Second
	go func() { time.Sleep(400 * time.Millisecond); sync() }()
	start := time.Now()
	call(t, m.handleSetMe, ann, nil, `{"new_password":true}`, "", 200)
	if d := time.Since(start); d < 300*time.Millisecond || d > 5*time.Second || m.rented(ctx, "ann") == nil {
		t.Fatal("answered when the new password works", d)
	}
}

// no more than so much paid ahead, whatever was opened before
func TestAhead(t *testing.T) {
	m, _ := shop(t)
	bg, ann, s := context.Background(), core.Viewer{Name: "ann"}, seller{m}
	var ids []string
	for range 5 { // five invoices at once
		ids = append(ids, call(t, m.handleOrder, ann, nil, `{"days":30}`, "", 200)["id"].(string))
	}
	paid := 0
	for i, id := range ids {
		if s.Check(bg, payload+id, 150) != "" {
			continue
		}
		paid++
		if _, err := s.Paid(bg, telegram.Payment{Charge: string(rune('a' + i)), Payload: payload + id, Stars: 150, At: time.Now().Unix()}); err != nil {
			t.Fatal(err)
		}
	}
	if paid != 3 || left(m, "ann") != 90 {
		t.Fatal("three months at most", paid, left(m, "ann"))
	}
	call(t, m.handleOrder, ann, nil, `{"days":30}`, "", 400)
	x := call(t, m.handleMe, ann, nil, "", "", 200)["sale"].(map[string]any)
	if len(x["plans"].([]any)) != 0 || x["full"] == "" {
		t.Fatal(x)
	}
	if text, o := s.Offers(bg, "ann"); len(o) != 0 || text == "" {
		t.Fatal(text, o)
	}
	a := m.terms["ann"]
	a.Until = time.Now().Unix() + 60*86400
	m.terms["ann"] = a
	if x := call(t, m.handleMe, ann, nil, "", "", 200)["sale"].(map[string]any); len(x["plans"].([]any)) != 1 || x["full"] != "" {
		t.Fatal("a month fits, three do not", x)
	}
	a.Until = time.Now().Unix() + 6*86400
	m.terms["ann"] = a
	call(t, m.handleOrder, ann, nil, `{"days":91}`, "", 200) // in time for the end
	call(t, m.handleSale, core.Viewer{Name: "boss", Admin: true}, nil, `{"ahead":60}`, "", 400)
}

func TestSeats(t *testing.T) {
	m, _ := shop(t)
	m.sale.Seats = 1
	bg, s := context.Background(), seller{m}
	bobs := call(t, m.handleOrder, core.Viewer{Name: "bob"}, nil, `{"days":30}`, "", 200)["id"].(string)
	call(t, m.handleTry, core.Viewer{Name: "ann"}, nil, "", "", 200)
	call(t, m.handleTry, core.Viewer{Name: "bob"}, nil, "", "", 400)
	if s.Check(bg, payload+bobs, 150) == "" {
		t.Fatal("no seat left: the money must not be taken")
	}
	call(t, m.handleOrder, core.Viewer{Name: "ann"}, nil, `{"days":30}`, "", 200) // hers already
	m.seen[1] = seen{time.Now(), gate.Report{Up: false}}
	m.sale.Seats = 0
	call(t, m.handleOrder, core.Viewer{Name: "bob"}, nil, `{"days":30}`, "", 400) // nothing works: nothing sold
}

func TestSaleSettings(t *testing.T) {
	m, _ := shop(t)
	was := botOf
	t.Cleanup(func() { botOf = was })
	botOf = func() string { return "1" }
	boss := core.Viewer{Name: "boss", Admin: true}
	call(t, m.handleSale, boss, nil, `{"plans":[]}`, "", 400)
	call(t, m.handleSale, boss, nil, `{"plans":[{"days":30,"stars":0}]}`, "", 400)
	call(t, m.handleSale, boss, nil, `{"plans":[{"days":365,"stars":5},{"days":30,"stars":150}],"seats":7,"ahead":365}`, "", 200)
	if m.sale.Plans[0].Days != 30 || len(m.sale.Plans) != 2 || m.sale.Seats != 7 || m.sale.TryDays != 1 || !m.sale.On {
		t.Fatalf("%+v", m.sale)
	}
	if x := call(t, m.handleOffer, core.Viewer{}, nil, "", "", 200); x["on"] != true || x["price"] != "150 ⭐ (около 300 ₽) за 1 месяц" || x["try"] != "1 день" {
		t.Fatal(x)
	}
	m.loadSale(context.Background())
	if len(m.sale.Plans) != 2 || defSale.Plans[0].Stars != 150 {
		t.Fatalf("kept: %+v, defaults: %+v", m.sale, defSale)
	}
	m.store.SetKV(context.Background(), "sale", []byte(`{"on":true,"plans":[{"days":365,"stars":5}],"seats":9}`)) // before the limit
	if m.loadSale(context.Background()); !m.sale.On || m.sale.Ahead != 365 || m.sale.Seats != 9 {
		t.Fatalf("older settings: %+v", m.sale)
	}
	call(t, m.handleSale, boss, nil, `{"on":false}`, "", 200)
	if x := call(t, m.handleOffer, core.Viewer{}, nil, "", "", 200); x["on"] != false || x["price"] != nil {
		t.Fatal("offered while not sold", x)
	}
	call(t, m.handleSale, boss, nil, `{"on":true}`, "", 400) // no bot: nothing to be paid by
}

func TestPeriod(t *testing.T) {
	for d, want := range map[int]string{1: "1 день", 3: "3 дня", 7: "7 дней", 30: "1 месяц", 91: "3 месяца", 182: "6 месяцев", 365: "1 год", 730: "2 года", 45: "45 дней"} {
		if got := period(d); got != want {
			t.Errorf("%d: %s, want %s", d, got, want)
		}
	}
}

// the free try is one per Telegram, whatever accounts it makes; without a Telegram there is none
func TestTryNeedsTelegram(t *testing.T) {
	m, _ := shop(t)
	ids := map[string]int64{"bob": 7, "bob-2": 7}
	idOf = func(user string) int64 { return ids[user] }
	try := func(name string, code int) {
		t.Helper()
		call(t, m.handleTry, core.Viewer{Name: name}, nil, "", "", code)
	}
	try("ann", 400) // none linked
	if left(m, "ann") > 0 {
		t.Fatal("a try without a Telegram")
	}
	try("bob", 200)
	delete(ids, "bob") // unlinked; the same Telegram made another account
	try("bob", 400)
	try("bob-2", 400)
	delete(ids, "bob-2")
	try("bob-2", 400)
}

// A removed user's payment given back takes no days of a later user of the same name.
func TestRefundOfRemoved(t *testing.T) {
	m, _ := shop(t)
	bg, boss := context.Background(), core.Viewer{Name: "boss", Admin: true}
	pay := func(charge string) {
		id := call(t, m.handleOrder, core.Viewer{Name: "bob"}, nil, `{"days":30}`, "", 200)["id"].(string)
		if _, err := (seller{m}).Paid(bg, telegram.Payment{Charge: charge, Payload: payload + id, Stars: 150, At: time.Now().Unix()}); err != nil {
			t.Fatal(err)
		}
	}
	pay("old")
	m.removed(bg, "bob")
	pay("new")
	call(t, m.handleRefund, boss, nil, `{"charge":"old"}`, "", 200)
	if left(m, "bob") != 30 {
		t.Fatalf("the new bob has %d days", left(m, "bob"))
	}
}

// Stars given back not from the panel: Telegram's list says so, and the days go, once.
func TestRefundOutside(t *testing.T) {
	m, _ := shop(t)
	bg := context.Background()
	pay := func(charge string) telegram.Payment {
		id := call(t, m.handleOrder, core.Viewer{Name: "ann"}, nil, `{"days":30}`, "", 200)["id"].(string)
		return telegram.Payment{Charge: charge, Payload: payload + id, Stars: 150, At: time.Now().Unix() - 300}
	}
	back := func(charge string) telegram.Payment {
		return telegram.Payment{Charge: charge, Stars: 150, At: time.Now().Unix() - 100, Back: true}
	}
	c1, c2 := pay("c1"), pay("c2")
	settle := func(want int64, list ...telegram.Payment) {
		t.Helper()
		if err := m.settle(bg, list); err != nil || left(m, "ann") != want {
			t.Fatal(err, left(m, "ann"), "days, want", want)
		}
	}
	settle(60, c1, c2)
	settle(30, c1, c2, back("c1"))
	settle(30, c1, c2, back("c1"))
	c3 := pay("c3")
	settle(30, c1, c2, back("c1"), c3, back("c3"), back("nobody's")) // paid and given back before we heard of it
	call(t, m.handleRefund, core.Viewer{Name: "boss", Admin: true}, nil, `{"charge":"c1"}`, "", 400)
	call(t, m.handleRefund, core.Viewer{Name: "boss", Admin: true}, nil, `{"charge":"c2"}`, "", 200)
	if err := m.settle(bg, []telegram.Payment{c1, c2, back("c1"), back("c2")}); err != nil || m.terms["ann"].Until > time.Now().Unix()+60 {
		t.Fatal("refunded in the panel, and taken again or not at all", err, left(m, "ann"))
	}
	if left(m, "ann") < 0 {
		t.Fatal("the days taken twice")
	}
}

// paidFor: a user's payment of 30 days taken in
func paidFor(t *testing.T, m *Module, user, charge string) telegram.Payment {
	t.Helper()
	id := call(t, m.handleOrder, core.Viewer{Name: user}, nil, `{"days":30}`, "", 200)["id"].(string)
	p := telegram.Payment{Charge: charge, Payload: payload + id, Stars: 150, At: time.Now().Unix() - 300}
	if _, err := (seller{m}).Paid(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	return p
}

// pass: so many days go by for a user
func pass(t *testing.T, m *Module, user string, days int64) {
	t.Helper()
	x := m.terms[user]
	x.Until -= days * 86400
	if err := m.saveTerm(context.Background(), x); err != nil {
		t.Fatal(err)
	}
	if _, err := m.db.Exec(`UPDATE rent_payments SET at = at - ?1, since = since - ?1, till = till - ?1 WHERE user = ?2`, days*86400, user); err != nil {
		t.Fatal(err)
	}
}

var boss = core.Viewer{Name: "boss", Admin: true}

// A payment given back takes what is left of its own days, never those of another one.
func TestRefundPeriods(t *testing.T) {
	refund := func(m *Module, charge string, want int64) {
		t.Helper()
		call(t, m.handleRefund, boss, nil, `{"charge":"`+charge+`"}`, "", 200)
		if got := max(0, left(m, "ann")); got != want {
			t.Fatalf("%s given back: %d days left, want %d", charge, got, want)
		}
	}
	setDays := func(m *Module, days string) {
		t.Helper()
		call(t, m.handleTerm, boss, map[string]string{"user": "ann"}, `{"days":`+days+`}`, "", 200)
	}

	m, _ := shop(t) // used up, and another bought later
	paidFor(t, m, "ann", "a")
	pass(t, m, "ann", 40)
	paidFor(t, m, "ann", "b")
	refund(m, "a", 30)
	refund(m, "b", 0)

	m, _ = shop(t) // paid ahead: the running one is given back, the next ones begin earlier
	paidFor(t, m, "ann", "a")
	paidFor(t, m, "ann", "b")
	paidFor(t, m, "ann", "c")
	pass(t, m, "ann", 10)
	refund(m, "a", 60)
	pass(t, m, "ann", 10) // 10 days of b are used
	refund(m, "b", 30)
	refund(m, "c", 0)

	m, _ = shop(t) // renewed before the end; the later one first
	paidFor(t, m, "ann", "a")
	pass(t, m, "ann", 25)
	paidFor(t, m, "ann", "b")
	refund(m, "b", 5)
	refund(m, "a", 0)

	m, _ = shop(t) // days taken off by hand are not taken twice; those given by hand stay
	paidFor(t, m, "ann", "a")
	setDays(m, "-10")
	paidFor(t, m, "ann", "b")
	setDays(m, "7")
	refund(m, "a", 37)
	refund(m, "b", 7)

	m, _ = shop(t) // ended by hand, bought again
	paidFor(t, m, "ann", "a")
	if err := m.end(context.Background(), "ann"); err != nil {
		t.Fatal(err)
	}
	paidFor(t, m, "ann", "b")
	refund(m, "a", 30)
}

// Payments made before their periods were kept get them by the step of the migration.
func TestGuessPeriods(t *testing.T) {
	m, _ := shop(t)
	bg, now := context.Background(), time.Now().Unix()
	const d = 86400
	add := func(user, charge string, at int64) {
		if _, err := m.db.Exec(`INSERT INTO rent_payments (charge, ord, user, days, stars, payer, at) VALUES (?, '', ?, 30, 150, 1, ?)`, charge, user, at); err != nil {
			t.Fatal(err)
		}
	}
	term := func(user string, until int64) {
		if err := m.saveTerm(bg, term{User: user, login: user, password: "p", Until: until}); err != nil {
			t.Fatal(err)
		}
	}
	add("ann", "a1", now-10*d) // paid ahead
	add("ann", "a2", now-9*d)
	term("ann", now+50*d)
	add("bob", "b1", now-10*d) // ended by hand on the 5th day, bought again a day later
	add("bob", "b2", now-4*d)
	term("bob", now+26*d)
	add("cat", "c1", now-50*d) // no term any more
	if err := guessPeriods(bg, m.db); err != nil {
		t.Fatal(err)
	}
	for charge, want := range map[string][2]int64{"a1": {-10, 20}, "a2": {20, 50}, "b1": {-34, -4}, "b2": {-4, 26}} {
		var since, till int64
		if err := m.db.QueryRow(`SELECT since, till FROM rent_payments WHERE charge = ?`, charge).Scan(&since, &till); err != nil {
			t.Fatal(err)
		}
		if since != now+want[0]*d || till != now+want[1]*d {
			t.Errorf("%s: from %d to %d, want %v", charge, (since-now)/d, (till-now)/d, want)
		}
	}
	call(t, m.handleRefund, boss, nil, `{"charge":"b1"}`, "", 200)
	call(t, m.handleRefund, boss, nil, `{"charge":"c1"}`, "", 200)
	if left(m, "bob") != 26 {
		t.Fatal("bob lost days of the later payment", left(m, "bob"))
	}
}

// Telegram answering a refund slowly holds nobody up; the same payment is not given back twice at once.
func TestRefundUnlocked(t *testing.T) {
	m, _ := shop(t)
	p := paidFor(t, m, "ann", "a")
	asked, answer, done := make(chan bool), make(chan bool), make(chan bool)
	ctx, leave := context.WithCancel(core.WithViewer(context.Background(), boss))
	m.refund = func(context.Context, int64, string) error { asked <- true; <-answer; return nil }
	go func() {
		m.handleRefund(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(`{"charge":"a"}`)).WithContext(ctx))
		close(done)
	}()
	<-asked
	free := make(chan bool)
	go func() { call(t, m.handleOffer, core.Viewer{}, nil, "", "", 200); close(free) }()
	select {
	case <-free:
	case <-time.After(5 * time.Second):
		t.Error("everybody waits for Telegram")
	}
	if !t.Failed() {
		call(t, m.handleRefund, boss, nil, `{"charge":"a"}`, "", 400)
		if _, err := (seller{m}).Paid(context.Background(), p); err == nil {
			t.Error("taken in while it is given back")
		}
	}
	leave() // the admin closed the page
	close(answer)
	<-done
	if max(0, left(m, "ann")) != 0 || len(m.refunding) != 0 {
		t.Fatal("given back, and the days stay", left(m, "ann"), m.refunding)
	}
}

// What a removed user left goes to no later user of the same name: the invoices open or paid, the term — written
// though the admin's page is closed, or dropped at the next start.
func TestRemovedLeavesNothing(t *testing.T) {
	m, _ := shop(t)
	bg := context.Background()
	exists := true
	m.exists = func(string) bool { return exists }
	paidFor(t, m, "bob", "a")
	id := call(t, m.handleOrder, core.Viewer{Name: "bob"}, nil, `{"days":30}`, "", 200)["id"].(string)
	closed, stop := context.WithCancel(bg)
	stop()
	m.removed(closed, "bob")
	late := telegram.Payment{Charge: "late", Payload: payload + id, Stars: 150, At: time.Now().Unix() - 300}
	m.exists = func(user string) bool { return !strings.HasSuffix(user, gone) } // another bob
	if (seller{m}).Check(bg, late.Payload, 150) == "" {
		t.Fatal("the old bob's invoice may be paid")
	}
	if err := m.missed(bg, late); err != nil || len(m.terms) != 0 {
		t.Fatal("the new bob has the old one's days", err, m.terms)
	}
	again := &Module{}
	if err := again.open(bg, m.store, m.log); err != nil || len(again.terms) != 0 {
		t.Fatal("the term is back after a restart", err, again.terms)
	}

	paidFor(t, m, "cat", "c")
	m.exists = func(user string) bool { return user != "cat" } // removed, and the hook never ran
	if err := m.dropGone(bg); err != nil || len(m.terms) != 0 {
		t.Fatal(err, m.terms)
	}
	m.exists = func(string) bool { return true }
	paidFor(t, m, "cat", "c2")
	call(t, m.handleRefund, boss, nil, `{"charge":"c"}`, "", 200)
	if left(m, "cat") != 30 {
		t.Fatal(left(m, "cat"))
	}
}

// A payment for nobody is in the list, once, and its Stars can be given back; one the database did not take is tried
// again and is not called lost.
func TestLostPayment(t *testing.T) {
	m, back := shop(t)
	bg := context.Background()
	lost := telegram.Payment{Charge: "x", Payload: payload + "nosuch", Stars: 150, Payer: telegram.Payer{ID: 7, Name: "Ann"}, At: time.Now().Unix() - 300}
	for range 2 {
		if err := m.missed(bg, lost); err != nil {
			t.Fatal(err)
		}
	}
	if list, _, _, err := m.payments(bg); err != nil || len(list) != 1 || list[0].Charge != "x" {
		t.Fatal(list, err)
	}
	call(t, m.handleRefund, boss, nil, `{"charge":"x"}`, "", 200)
	if err := m.missed(bg, lost); err != nil || len(*back) != 1 {
		t.Fatal(err, *back)
	}

	id := call(t, m.handleOrder, core.Viewer{Name: "ann"}, nil, `{"days":30}`, "", 200)["id"].(string)
	p := telegram.Payment{Charge: "y", Payload: payload + id, Stars: 150, At: time.Now().Unix() - 300}
	if _, err := m.db.Exec(`CREATE TRIGGER busy BEFORE INSERT ON rent_terms BEGIN SELECT RAISE(ABORT, 'busy'); END`); err != nil {
		t.Fatal(err)
	}
	if err := m.missed(bg, p); err == nil {
		t.Fatal("not taken in, and the list is read on")
	}
	m.db.Exec(`DROP TRIGGER busy`)
	if err := m.missed(bg, p); err != nil || left(m, "ann") != 30 {
		t.Fatal(err, left(m, "ann"))
	}
}

// The place in Telegram's list is each bot's own; the one kept before that is the bot's of now.
func TestReconcilePerBot(t *testing.T) {
	m, _ := shop(t)
	bg := context.Background()
	wasBot, wasList := botOf, transactions
	t.Cleanup(func() { botOf, transactions = wasBot, wasList })
	bot, asked := "1", -1
	botOf = func() string { return bot }
	transactions = func(_ context.Context, offset int) ([]telegram.Payment, int, error) {
		asked = offset
		return nil, 0, nil
	}
	m.store.SetKV(bg, "star_offset", []byte("200"))
	for _, x := range []struct {
		bot  string
		want int
	}{{"1", 200}, {"2", 0}, {"1", 200}} {
		bot = x.bot
		if err := m.reconcile(bg); err != nil || asked != x.want {
			t.Fatalf("bot %s: from %d, want %d (%v)", x.bot, asked, x.want, err)
		}
	}
}

// A day given for a trouble, or days taken off, make no try of a paid term.
func TestSpanStays(t *testing.T) {
	m, _ := shop(t)
	paidFor(t, m, "ann", "a")
	for _, d := range []string{"1", "-5"} {
		call(t, m.handleTerm, boss, map[string]string{"user": "ann"}, `{"days":`+d+`}`, "", 200)
		if x := m.terms["ann"]; x.trial() || x.span != 30 {
			t.Fatal(d, x.span)
		}
	}
	call(t, m.handleTerm, boss, map[string]string{"user": "bob"}, `{"days":1}`, "", 200)
	if x := m.terms["bob"]; !x.trial() {
		t.Fatal("a day to try")
	}
}

func TestCheckSaleOff(t *testing.T) {
	m, _ := shop(t)
	id := call(t, m.handleOrder, core.Viewer{Name: "ann"}, nil, `{"days":30}`, "", 200)["id"].(string)
	if why := (seller{m}).Check(context.Background(), payload+id, 150); why != "" {
		t.Fatal(why)
	}
	was, told := setCommands, make(chan bool, 1)
	t.Cleanup(func() { setCommands = was })
	setCommands = func(ctx context.Context) { (seller{m}).Shop(ctx); told <- true } // it asks what is sold: no deadlock
	call(t, m.handleSale, boss, nil, `{"on":false}`, "", 200)
	if (seller{m}).Check(context.Background(), payload+id, 150) == "" {
		t.Fatal("paid while nothing is sold")
	}
	select {
	case <-told:
	case <-time.After(5 * time.Second):
		t.Fatal("the bot's commands are the old ones")
	}
}

// Stars are not offered while the server's bot does not work.
func TestStarsOff(t *testing.T) {
	m, _ := shop(t)
	was := botOf
	t.Cleanup(func() { botOf = was })
	for bot, off := range map[string]any{"": true, "1": nil} {
		botOf = func() string { return bot }
		if x := call(t, m.handleMe, core.Viewer{Name: "ann"}, nil, "", "", 200); x["stars_off"] != off || x["sale"] == nil {
			t.Fatalf("bot %q: %v", bot, x)
		}
	}
}

// A reminder Telegram did not take is given again; one it refused is not.
func TestRemindAgain(t *testing.T) {
	m, _ := shop(t)
	bg := context.Background()
	wasBot, wasTell := botOf, tell
	t.Cleanup(func() { botOf, tell = wasBot, wasTell })
	botOf = func() string { return "1" }
	n, answer := 0, errors.New("no network")
	tell = func(context.Context, int64, string, ...telegram.Offer) error { n++; return answer }
	paidFor(t, m, "ann", "a")
	pass(t, m, "ann", 28)
	for i, x := range []struct {
		err  error
		want int
	}{{answer, 1}, {nil, 2}, {nil, 2}} {
		answer = x.err
		if err := m.remind(bg); err != nil || n != x.want {
			t.Fatal(i, n, err)
		}
	}
	pass(t, m, "ann", 1) // the last day's
	answer = telegram.ErrRefused
	m.remind(bg)
	if m.remind(bg); n != 3 {
		t.Fatal("told again though refused", n)
	}
}

// Sold by SBP alone: the sale goes on without the bot, and Stars are switched off on their own.
func TestNoStars(t *testing.T) {
	m, _ := shop(t)
	boss, ann, bg := core.Viewer{Name: "boss", Admin: true}, core.Viewer{Name: "ann"}, context.Background()
	wasBot, wasID, wasSet := botOf, idOf, setCommands
	t.Cleanup(func() { botOf, idOf, setCommands = wasBot, wasID, wasSet })
	setCommands = func(context.Context) {}
	botOf = func() string { return "1" }
	id := call(t, m.handleOrder, ann, nil, `{"days":30}`, "", 200)["id"].(string) // open while Stars are switched off

	call(t, m.handleSale, boss, nil, `{"no_stars":true}`, "", 400) // nothing else takes the money
	m.sale.cards = true
	call(t, m.handleSale, boss, nil, `{"on":false}`, "", 200)
	call(t, m.handleSale, boss, nil, `{"on":true,"no_stars":true}`, "", 200) // no bot in the tests: SBP is enough
	if !m.sale.cards || !m.sale.On || !m.sale.NoStars {
		t.Fatalf("%+v", m.sale)
	}
	if x := call(t, m.handleMe, ann, nil, "", "", 200); x["stars_off"] != true || x["card"] != true {
		t.Fatal(x)
	}
	call(t, m.handleOrder, ann, nil, `{"days":30}`, "", 400)
	if (seller{m}).Check(bg, payload+id, 150) == "" {
		t.Fatal("an invoice opened before is still paid")
	}
	if text, o := (seller{m}).Offers(bg, "ann"); len(o) != 0 || !strings.Contains(text, "в KinoGo") {
		t.Fatal(text, o)
	}
	if p := m.sale.price(Plan{Days: 30, Stars: 150, Roubles: 300}); p != "300 ₽" {
		t.Fatal(p)
	}
	// the free try needs a Telegram: not offered where none can be linked
	botOf, idOf = func() string { return "" }, func(string) int64 { return 0 }
	if x := call(t, m.handleMe, ann, nil, "", "", 200)["sale"].(map[string]any); x["try_days"] != nil {
		t.Fatal(x)
	}
}
