package rent

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf16"

	"kino-go/core"
)

// The open pages and the bot's texts hold what a buyer must know, with the prices as they are set.
func TestPages(t *testing.T) {
	m, _ := shop(t)
	get := func(path string) (int, string) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "https://kino.example.com"+path, nil)
		m.handlePage(w, r)
		return w.Code, w.Body.String()
	}
	for path, want := range map[string][]string{
		"/rent":         {"150 ⭐ (около 300 ₽)", "450 ⭐", "1 день", "/rent/terms", "/rent/privacy", "Поддержка", "<ul><li>"},
		"/rent/terms":   {"Пользовательское соглашение", "kino.example.com", "личный доступ к серверу", "7.2.", "10.1."},
		"/rent/privacy": {"Политика конфиденциальности", "IP-адрес", docsDate},
	} {
		code, body := get(path)
		if code != 200 {
			t.Fatal(path, code)
		}
		for _, x := range want {
			if !strings.Contains(body, x) {
				t.Errorf("%s lacks %q", path, x)
			}
		}
		if strings.Contains(body, "ZgotmplZ") {
			t.Error(path, "a value the template refused")
		}
	}
	m.sale.CardSoon = true
	if _, body := get("/rent"); !strings.Contains(body, "1 месяц: 300 ₽ или 150 ⭐") || !strings.Contains(body, "3 месяца: 900 ₽") || !strings.Contains(body, "СБП") {
		t.Error("the prices in roubles")
	}
	if _, body := get("/rent"); !strings.Contains(body, `href="/rent/pay?days=30">Оплатить 300 ₽`) || !strings.Contains(body, `days=91">Оплатить 900 ₽`) {
		t.Error("no plan to press")
	}
	// the way to the payment, nobody logged in: the plan, the price, the button, its answer
	if code, body := get("/rent/pay?days=30"); code != 200 || !strings.Contains(body, "300 ₽") || !strings.Contains(body, `days=30&amp;by=sbp">Оплатить по СБП`) ||
		strings.Contains(body, "временно недоступна") {
		t.Error("the payment page", code)
	}
	for _, by := range []string{"sbp", "crypto"} {
		if _, body := get("/rent/pay?days=30&by=" + by); !strings.Contains(body, "Оплата временно недоступна") || !strings.Contains(body, "Деньги не списаны") {
			t.Error("no answer to the button", by)
		}
	}
	// a word a payment service asks to show
	m.sale.Word = "слово"
	if _, body := get("/rent"); !strings.Contains(body, "<span>слово</span>") {
		t.Error("no word at the foot")
	}
	// the guide at /apps draws the same cards, with the same head and foot
	m.servers = map[int64]server{1: {}}
	w := httptest.NewRecorder()
	m.handleOffer(w, nil)
	if body := w.Body.String(); !strings.Contains(body, `"period":"1 месяц","price":"300 ₽"`) || !strings.Contains(body, `"word":"слово"`) || !strings.Contains(body, `"days":91`) {
		t.Error("the plans for the guide", body)
	}
	if _, body := get("/rent"); !strings.Contains(body, `<img src="/icon-192.png" alt="" /><span>KinoGo</span>`) || !strings.Contains(body, `href="/apps"`) {
		t.Error("the page's head and foot")
	}
	if code, _ := get("/rent/pay?days=7"); code != 302 {
		t.Error("no such plan", code)
	}
	if _, body := get("/rent/terms"); strings.Contains(body, "Оплатить 300") {
		t.Error("the plans on a paper")
	}
	m.sale.Plans[0].Roubles = 350
	if _, body := get("/rent"); !strings.Contains(body, "350 ₽ или 150 ⭐") {
		t.Error("a plan's own price in roubles")
	}
	m.sale.CardSoon = false
	if code, _ := get("/rent/pay?days=30"); code != 302 {
		t.Error("a payment page with nothing priced in roubles", code)
	}
	bg := context.Background()
	s := seller{m}.Shop(bg)
	if s == nil || len(s.Docs) != 2 || !strings.Contains(s.About, "150 ⭐") || s.Site != "" {
		t.Fatal(s)
	}
	for _, d := range s.Docs {
		t.Log(d.ID, len(utf16.Encode([]rune(d.Text))))
	}
	// the bot's links: an admin's own address only, the first one
	m.noteSite(bg, core.Viewer{Name: "ann"}, "https://evil.example.com")
	m.noteSite(bg, core.Viewer{Name: "boss", Admin: true}, "http://192.168.1.2:9118")
	if m.site(bg) != "" {
		t.Fatal(m.site(bg))
	}
	m.noteSite(bg, core.Viewer{Name: "boss", Admin: true}, "https://kino.example.com")
	m.noteSite(bg, core.Viewer{Name: "boss", Admin: true}, "https://other.example.com")
	if m.site(bg) != "https://kino.example.com" {
		t.Fatal(m.site(bg))
	}
	m.sale.On = false
	if code, _ := get("/rent"); code != 404 || (seller{m}).Shop(bg) != nil {
		t.Fatal("shown while nothing is sold", code)
	}
	// the support stays, the prices and the word do not
	x := call(t, m.handleOffer, core.Viewer{}, nil, "", "", 200)
	if _, bot := x["bot"]; !bot || x["on"] != false || x["plans"] != nil || x["word"] != nil {
		t.Fatal(x)
	}
}
