package telegram

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"kino-go/core"
)

// signed: the words Telegram gives a page opened by u
func signed(u tgUser, token string, at time.Time) string {
	user, _ := json.Marshal(u)
	said := fmt.Sprintf("auth_date=%d\nquery_id=q\nsignature=s\nuser=%s", at.Unix(), user)
	key := hmac.New(sha256.New, []byte("WebAppData"))
	key.Write([]byte(token))
	h := hmac.New(sha256.New, key.Sum(nil))
	h.Write([]byte(said))
	q := url.Values{"hash": {hex.EncodeToString(h.Sum(nil))}}
	for _, l := range strings.Split(said, "\n") {
		k, v, _ := strings.Cut(l, "=")
		q.Set(k, v)
	}
	return q.Encode()
}

func TestOpener(t *testing.T) {
	now := time.Now()
	good := signed(annTG, testToken, now)
	if u, ok := opener(good, testToken, now); !ok || u.ID != annTG.ID {
		t.Fatal(u, ok)
	}
	for what, c := range map[string]struct {
		init, token string
		now         time.Time
	}{
		"another bot's":   {good, "123:other", now},
		"no token":        {good, "", now},
		"old":             {good, testToken, now.Add(25 * time.Hour)},
		"from the future": {good, testToken, now.Add(-time.Hour)},
		"changed":         {strings.Replace(good, "200", "100", 1), testToken, now},
		"twice a field":   {good + "&user=%7B%22id%22%3A100%7D", testToken, now},
		"no signature":    {"user=%7B%22id%22%3A100%7D&auth_date=" + fmt.Sprint(now.Unix()), testToken, now},
		"empty":           {"", testToken, now},
	} {
		if _, ok := opener(c.init, c.token, c.now); ok {
			t.Error(what, "is taken")
		}
	}
}

// The mini app: who opened it is told by the signature alone; an admin's part is for admins.
func TestApp(t *testing.T) {
	w, s := newWorld(t), &fakeSeller{}
	live.Store(w.m)
	SetSeller(s)
	t.Cleanup(func() { live.Store(nil); seller.Store(nil) })
	w.linkAs(t, "boss", bossTG)
	w.linkAs(t, "ann", annTG)
	ask := func(u tgUser, action, more string, want int) map[string]any {
		t.Helper()
		init, _ := json.Marshal(signed(u, testToken, time.Now()))
		rec := w.do("POST", "/api/tg/"+action, `{"init":`+string(init)+more+`}`, "", core.Viewer{})
		if rec.Code != want {
			t.Fatal(action, rec.Code, rec.Body.String())
		}
		return decode(t, rec)
	}
	if rec := w.do("POST", "/api/tg/me", `{"init":"user=x"}`, "", core.Viewer{Name: "boss", Admin: true}); rec.Code != 401 {
		t.Fatal("a session stands for the signature", rec.Code)
	}
	me := ask(annTG, "me", "", 200)
	if me["user"] != "ann" || me["admin"] != nil || me["rent"].(map[string]any)["active"] != true || len(me["docs"].([]any)) != 2 || me["site"] != "https://kino.example.com" {
		t.Fatal(me)
	}
	if u := ask(annTG, "order", `,"days":30`, 200)["url"]; u != "https://t.me/$invoice" {
		t.Fatal(u)
	}
	ask(newTG, "order", `,"days":30`, 400)
	ask(annTG, "try", "", 200)
	if len(s.tries) != 1 || s.tries[0] != "ann" {
		t.Fatal(s.tries)
	}
	ask(newTG, "try", "", 400)

	code, _ := w.loginLink(t, "tv")
	w.startFrom(newTG, code)
	if me = ask(newTG, "me", "", 200); me["user"] != "" || me["pending"] != true {
		t.Fatal(me)
	}
	ask(annTG, "let", `,"id":300,"yes":true`, 403)
	sums := ask(bossTG, "me", "", 200)["admin"].(map[string]any)
	if len(sums["requests"].([]any)) != 1 || sums["rent"].(map[string]any)["rented"] != 7.0 {
		t.Fatal(sums)
	}
	sums = ask(bossTG, "let", `,"id":300,"yes":true`, 200)["admin"].(map[string]any)
	if len(sums["requests"].([]any)) != 0 || w.m.userOf(newTG.ID) != "newbie" {
		t.Fatal(sums, w.m.userOf(newTG.ID))
	}

	page := w.do("GET", "/tg", "", "", core.Viewer{})
	if page.Code != 200 || !strings.Contains(page.Body.String(), "/tg/app.js?v="+appTag) || !strings.Contains(page.Header().Get("Content-Security-Policy"), "web.telegram.org") {
		t.Fatal(page.Code, page.Body.String())
	}
	for f, want := range map[string]int{"app.js": 200, "app.css": 200, "cover.jpg": 200, "app.html": 404, "x": 404} {
		if rec := w.do("GET", "/tg/"+f, "", "", core.Viewer{}); rec.Code != want {
			t.Error(f, rec.Code)
		}
	}
}

// The chat's menu: one message with a picture, changed in its place; the picture goes to Telegram once; where there
// are none the words go alone.
func TestScreens(t *testing.T) {
	w := newWorld(t)
	live.Store(w.m)
	SetSeller(&fakeSeller{})
	t.Cleanup(func() { live.Store(nil); seller.Store(nil) })
	SetCommands(t.Context())
	w.bot.mu.Lock()
	about := w.bot.about
	w.bot.mu.Unlock()
	door, _ := json.Marshal(about)
	if !strings.Contains(string(door), `"url":"https://kino.example.com/tg"`) || strings.Contains(string(door), "setMyDescription") || !strings.Contains(string(door), "setMyShortDescription") {
		t.Fatal(string(door)) // the owner's own words stay
	}
	w.startFrom(newTG, "")
	w.press(newTG, "m:rent")
	w.press(newTG, "m:home")
	w.startFrom(newTG, "")
	if got := fmt.Sprint(w.bot.photos); got != "[file <nil> <nil> big]" {
		t.Fatal(got)
	}
	l := w.bot.to(newTG.ID)
	if rent := l[1]; !strings.Contains(rent.Text, "1 месяц — <b>300 ₽ или 100 ⭐</b>") || !strings.Contains(fmt.Sprint(rent.Rows), "https://kino.example.com/rent") {
		t.Fatal(rent)
	}
	w.bot.mu.Lock()
	w.bot.plain = true
	w.bot.mu.Unlock()
	w.press(newTG, "m:rent")
	if x := w.bot.to(newTG.ID); len(x) != len(l)+1 || !strings.Contains(x[len(x)-1].Text, "Аренда") {
		t.Fatal(x)
	}
	// without https there is no app to open
	w.m.public = "http://10.0.0.5:9118"
	if rows, _ := json.Marshal(w.m.menu(t.Context())); strings.Contains(string(rows), "web_app") {
		t.Fatal(string(rows))
	}
}
