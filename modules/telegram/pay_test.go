package telegram

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeSeller struct {
	paid  []Payment
	tries []string
	err   error
}

func (s *fakeSeller) Check(_ context.Context, payload string, stars int) string {
	if payload == "rent:1" && stars == 100 {
		return ""
	}
	return "Счёт устарел."
}
func (s *fakeSeller) Paid(_ context.Context, p Payment) (string, error) {
	s.paid = append(s.paid, p)
	return "Оплачено", s.err
}
func (s *fakeSeller) Offers(_ context.Context, user string) (string, []Offer) {
	if user == "" {
		return "Привяжите", nil
	}
	return "Продлить:", []Offer{{"1 месяц", "30"}}
}
func (s *fakeSeller) Order(_ context.Context, user, data string) (string, error) {
	return Invoice(context.Background(), "T", "D", user+data, 100)
}
func (s *fakeSeller) Shop(context.Context) *Shop {
	return &Shop{Site: "https://kino.example.com", Title: "Аренда", About: "Описание", Docs: []Doc{{"terms", "Соглашение", "Условия"}, {"privacy", "Политика", "Данные"}}}
}
func (s *fakeSeller) Window(_ context.Context, user string) *Window {
	return &Window{Active: user == "ann", Plans: []WindowPlan{{Days: 30, Period: "1 месяц", Price: "300 ₽", Pay: "https://kino.example.com/rent/pay?days=30", Stars: 100}}}
}
func (s *fakeSeller) Try(_ context.Context, user string) error {
	s.tries = append(s.tries, user)
	return s.err
}
func (s *fakeSeller) Sums(context.Context) (*Sums, error) { return &Sums{Rented: 7}, nil }

func TestPayments(t *testing.T) {
	w, s, bg := newWorld(t), &fakeSeller{}, context.Background()
	live.Store(w.m)
	SetSeller(s)
	t.Cleanup(func() { live.Store(nil); seller.Store(nil) })
	w.linkAs(t, "boss", bossTG)
	w.linkAs(t, "ann", annTG)
	last := func(chat int64) string { l := w.bot.to(chat); return l[len(l)-1].Text }
	say := func(from tgUser, text string, paid *tgPaid) {
		w.m.handle(bg, w.api, tgUpdate{Message: &tgMessage{From: &from, Chat: tgChat{ID: from.ID, Type: "private"}, Text: text, Paid: paid}})
	}

	for _, c := range []struct {
		cur  string
		sum  int
		want bool
	}{{"XTR", 100, true}, {"XTR", 1, false}, {"USD", 100, false}} {
		w.m.handle(bg, w.api, tgUpdate{PreCheckout: &tgPreCheckout{ID: "q", From: annTG, Currency: c.cur, Total: c.sum, Payload: "rent:1"}})
		x := w.bot.calls[len(w.bot.calls)-1]
		if x["ok"] != c.want || (x["error_message"] == nil) != c.want {
			t.Fatal(c, x)
		}
	}
	say(annTG, "", &tgPaid{Currency: "XTR", Total: 100, Payload: "rent:1", Charge: "c1"})
	if len(s.paid) != 1 || s.paid[0].Charge != "c1" || s.paid[0].Payer.ID != annTG.ID || last(annTG.ID) != "Оплачено" {
		t.Fatal(s.paid, last(annTG.ID))
	}
	s.err = errors.New("no")
	say(annTG, "", &tgPaid{Currency: "XTR", Total: 100, Payload: "rent:1", Charge: "c2"})
	if !strings.Contains(last(annTG.ID), "/paysupport") {
		t.Fatal(last(annTG.ID))
	}

	say(annTG, "/rent", nil)
	if l := w.bot.to(annTG.ID); len(l[len(l)-1].Rows) != 5 {
		t.Fatal(l[len(l)-1])
	}
	w.press(annTG, "pay:30")
	x := w.bot.calls[len(w.bot.calls)-1]
	if x["method"] != "createInvoiceLink" || x["currency"] != "XTR" || x["payload"] != "ann30" || !strings.Contains(last(annTG.ID), "ann") {
		t.Fatal(x)
	}
	n := len(w.bot.calls)
	w.press(newTG, "pay:30") // nobody's Telegram buys nothing
	if len(w.bot.calls) != n || !strings.Contains(last(newTG.ID), "Войти через Telegram") {
		t.Fatal("an order for nobody", last(newTG.ID))
	}
	if say(newTG, "/terms", nil); last(newTG.ID) != "Условия" {
		t.Fatal(last(newTG.ID))
	}
	before := len(w.bot.to(bossTG.ID))
	for range 5 { // a few in a row all get there
		say(newTG, "/paysupport где мой месяц", nil)
	}
	if got := len(w.bot.to(bossTG.ID)) - before; got != 5 || !strings.Contains(last(bossTG.ID), "где мой месяц") {
		t.Fatal(got, last(bossTG.ID))
	}

	list, all, err := Transactions(bg, 0)
	if err != nil || all != 2 || len(list) != 2 || list[0].Charge != "c1" || list[0].Payer.ID != annTG.ID || list[0].Back ||
		!list[1].Back || list[1].Charge != "c1" || list[1].Payer.ID != annTG.ID || list[1].At != 6 {
		t.Fatal(list, all, err)
	}
	if err := Refund(bg, 5, "c1"); err != nil || w.bot.calls[len(w.bot.calls)-1]["telegram_payment_charge_id"] != "c1" {
		t.Fatal(err)
	}
}

// A flood of messages from one person is not answered past the limit; a payment is taken in all the same, and others
// are answered.
func TestFlood(t *testing.T) {
	w, s, bg := newWorld(t), &fakeSeller{}, context.Background()
	live.Store(w.m)
	SetSeller(s)
	t.Cleanup(func() { live.Store(nil); seller.Store(nil) })
	say := func(from tgUser, paid *tgPaid) {
		w.m.handle(bg, w.api, tgUpdate{Message: &tgMessage{From: &from, Chat: tgChat{ID: from.ID, Type: "private"}, Text: "hi", Paid: paid}})
	}
	for range saysPerMinute + 20 {
		say(newTG, nil)
	}
	if n := len(w.bot.to(newTG.ID)); n != saysPerMinute {
		t.Fatal(n)
	}
	n := len(w.bot.calls)
	w.press(newTG, "pay:30")
	if len(w.bot.calls) != n {
		t.Fatal("a press past the limit answered")
	}
	say(newTG, &tgPaid{Currency: "XTR", Total: 100, Payload: "rent:1", Charge: "c1"})
	if len(s.paid) != 1 {
		t.Fatal("a payment dropped")
	}
	if say(annTG, nil); len(w.bot.to(annTG.ID)) != 1 {
		t.Fatal("somebody else not answered")
	}
}

// TellAdmins says whether any admin got it
func TestTellAdmins(t *testing.T) {
	bg := context.Background()
	if err := TellAdmins(bg, "x"); !errors.Is(err, ErrOff) {
		t.Fatal(err)
	}
	w := newWorld(t)
	live.Store(w.m)
	t.Cleanup(func() { live.Store(nil) })
	w.linkAs(t, "ann", annTG)
	n := len(w.bot.to(annTG.ID))
	if err := TellAdmins(bg, "x"); err == nil {
		t.Fatal("no admin linked, taken as told")
	}
	w.linkAs(t, "boss", bossTG)
	if err := TellAdmins(bg, "news"); err != nil {
		t.Fatal(err)
	}
	if l := w.bot.to(bossTG.ID); l[len(l)-1].Text != "news" || len(w.bot.to(annTG.ID)) != n {
		t.Fatal(l)
	}
	dead, cancel := context.WithCancel(bg)
	cancel()
	if err := TellAdmins(dead, "lost"); err == nil {
		t.Fatal("not delivered, taken as told")
	}
}
