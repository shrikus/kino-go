package rent

import (
	"context"
	"errors"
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
	if list, month, err := m.payments(bg); err != nil || len(list) != 2 || month != 300 {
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
