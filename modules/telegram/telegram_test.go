package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"kino-go/core"
)

// fakeBot: a Bot API that keeps what the bot sent
type fakeBot struct {
	mu      sync.Mutex
	sent    []sent
	edits   []string
	answers []string
	next    int64
}

type sent struct {
	Chat    int64
	Text    string
	Buttons int
}

func (f *fakeBot) serve(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if !strings.HasPrefix(r.URL.Path, "/bot"+testToken+"/") {
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "description": "Unauthorized"})
			return
		}
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		f.mu.Lock()
		defer f.mu.Unlock()
		var res any = true
		switch method {
		case "getMe":
			res = map[string]any{"id": 1, "is_bot": true, "username": "test_kino_bot"}
		case "getUpdates":
			res = []any{}
		case "sendMessage":
			n := 0
			if rm, ok := in["reply_markup"].(map[string]any); ok {
				rows := rm["inline_keyboard"].([]any)
				n = len(rows[0].([]any))
			}
			f.sent = append(f.sent, sent{Chat: int64(in["chat_id"].(float64)), Text: in["text"].(string), Buttons: n})
			f.next++
			res = map[string]any{"message_id": f.next, "chat": map[string]any{"id": in["chat_id"], "type": "private"}}
		case "editMessageText":
			f.edits = append(f.edits, in["text"].(string))
		case "answerCallbackQuery":
			f.answers = append(f.answers, in["text"].(string))
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": res})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (f *fakeBot) to(chat int64) []sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []sent{}
	for _, s := range f.sent {
		if s.Chat == chat {
			out = append(out, s)
		}
	}
	return out
}

const testToken = "123:secret-token"

// fakeAccounts: users in a map; a device is the cookie "dev"; a login is noted
type fakeAccounts struct {
	mu     sync.Mutex
	users  map[string]core.Account
	logins map[string]string // device -> user
}

func (a *fakeAccounts) Get(name string) (core.Account, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	u, ok := a.users[name]
	return u, ok
}
func (a *fakeAccounts) List() []core.Account { return nil }
func (a *fakeAccounts) Create(ctx context.Context, wanted string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	name := wanted
	if _, taken := a.users[name]; taken || name == "" {
		name += "-2"
	}
	a.users[name] = core.Account{Name: name}
	return name, nil
}
func (a *fakeAccounts) Login(w http.ResponseWriter, r *http.Request, user, how string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.users[user]; !ok {
		return errors.New("no user")
	}
	a.logins[a.DeviceOf(r)] = user
	return nil
}
func (a *fakeAccounts) KidsLeave(w http.ResponseWriter, r *http.Request) bool { return true }
func (a *fakeAccounts) Throttled(ip string) bool                              { return false }
func (a *fakeAccounts) Device(w http.ResponseWriter, r *http.Request) string  { return a.DeviceOf(r) }
func (a *fakeAccounts) DeviceOf(r *http.Request) string {
	if c, err := r.Cookie("dev"); err == nil {
		return c.Value
	}
	return ""
}

type world struct {
	m   *Module
	bot *fakeBot
	acc *fakeAccounts
	api *botAPI
	mux *http.ServeMux
}

func newWorld(t *testing.T) *world {
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	bot := &fakeBot{}
	srv := bot.serve(t)
	acc := &fakeAccounts{users: map[string]core.Account{"boss": {Name: "boss", Admin: true}, "ann": {Name: "ann"}},
		logins: map[string]string{}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	m := &Module{cfg: Config{Token: testToken, APIBase: srv.URL}, log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		store: core.NewStore(db, t.TempDir(), "telegram"), acc: acc, http: srv.Client(), ctx: ctx}
	m.load(ctx)
	m.apply()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if on, _ := m.on(); on {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the bot did not come on")
		}
		time.Sleep(10 * time.Millisecond)
	}
	mux := http.NewServeMux()
	r := &routerShim{mux: mux}
	m.routesOn(r)
	return &world{m: m, bot: bot, acc: acc, api: m.api, mux: mux}
}

// routerShim mounts the module's routes as the core does: /m/telegram/… and the root ones as they are
type routerShim struct{ mux *http.ServeMux }

func (r *routerShim) root(pattern string, f http.HandlerFunc) { r.mux.HandleFunc(pattern, f) }
func (r *routerShim) mod(pattern string, f http.HandlerFunc) {
	method, path, _ := strings.Cut(pattern, " ")
	r.mux.HandleFunc(method+" /m/telegram"+path, f)
}

// do: a request from device dev, as viewer v (empty name: nobody logged in)
func (w *world) do(method, path, body, dev string, v core.Viewer) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if dev != "" {
		r.AddCookie(&http.Cookie{Name: "dev", Value: dev})
	}
	if v.Name != "" {
		r = r.WithContext(core.WithViewer(r.Context(), v))
	}
	rec := httptest.NewRecorder()
	w.mux.ServeHTTP(rec, r)
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	return out
}

// loginLink: the device asks for a login link; its code and token
func (w *world) loginLink(t *testing.T, dev string) (code, token string) {
	t.Helper()
	out := decode(t, w.do("POST", "/api/auth/telegram", "", dev, core.Viewer{}))
	u, _ := out["url"].(string)
	if !strings.HasPrefix(u, "https://t.me/test_kino_bot?start=") {
		t.Fatalf("link %v", out)
	}
	return strings.TrimPrefix(u, "https://t.me/test_kino_bot?start="), out["token"].(string)
}

func (w *world) poll(t *testing.T, dev, token string) string {
	t.Helper()
	return decode(t, w.do("GET", "/api/auth/telegram/"+token, "", dev, core.Viewer{}))["state"].(string)
}

func (w *world) startFrom(u tgUser, arg string) {
	text := "/start"
	if arg != "" {
		text += " " + arg
	}
	w.m.handle(context.Background(), w.api, tgUpdate{Message: &tgMessage{From: &u, Chat: tgChat{ID: u.ID, Type: "private"}, Text: text}})
}

func (w *world) press(from tgUser, data string) {
	w.m.handle(context.Background(), w.api, tgUpdate{Callback: &tgCallback{ID: "cb", From: from, Data: data,
		Message: &tgMessage{ID: 1, Chat: tgChat{ID: from.ID, Type: "private"}, Text: "Заявка"}}})
}

var (
	bossTG = tgUser{ID: 100, Username: "boss_tg", First: "Boss"}
	annTG  = tgUser{ID: 200, Username: "ann_tg", First: "Ann"}
	newTG  = tgUser{ID: 300, Username: "newbie", First: "New", Last: "Person"}
)

// linkAs binds tg to user through the link flow
func (w *world) linkAs(t *testing.T, user string, tg tgUser) {
	t.Helper()
	acc, _ := w.acc.Get(user)
	v := core.Viewer{Name: user, Admin: acc.Admin}
	out := decode(t, w.do("POST", "/m/telegram/link", "{}", "dev-"+user, v))
	code := strings.TrimPrefix(out["url"].(string), "https://t.me/test_kino_bot?start=")
	w.startFrom(tg, code)
	if st := decode(t, w.do("GET", "/m/telegram/link/"+out["token"].(string), "", "dev-"+user, v))["state"]; st != "ok" {
		t.Fatalf("link %s: %v", user, st)
	}
}

func TestCodes(t *testing.T) {
	w := newWorld(t)
	code, token := w.loginLink(t, "tv")
	if len(code) < 20 || strings.ContainsAny(code, "+/=") {
		t.Fatalf("code %q", code)
	}
	if st := w.poll(t, "tv", token); st != "wait" {
		t.Fatalf("state %s", st)
	}
	if st := w.poll(t, "phone", token); st != "gone" {
		t.Fatalf("another device's poll: %s", st)
	}
	// a new link for the same device replaces the old one
	_, token2 := w.loginLink(t, "tv")
	if st := w.poll(t, "tv", token); st != "gone" {
		t.Fatalf("replaced code: %s", st)
	}
	// expired
	w.m.mu.Lock()
	for _, x := range w.m.codes {
		x.created = time.Now().Add(-codeLife - time.Second)
	}
	w.m.mu.Unlock()
	if st := w.poll(t, "tv", token2); st != "gone" {
		t.Fatalf("expired: %s", st)
	}
	// per address
	for i := 0; i < codesPerIP; i++ {
		w.loginLink(t, "d"+string(rune('a'+i)))
	}
	if rec := w.do("POST", "/api/auth/telegram", "", "dz", core.Viewer{}); rec.Code != 429 {
		t.Fatalf("over the limit: %d", rec.Code)
	}
}

func TestLinkedLogin(t *testing.T) {
	w := newWorld(t)
	w.linkAs(t, "ann", annTG)
	code, token := w.loginLink(t, "tv")
	w.startFrom(annTG, code)
	if st := w.poll(t, "tv", token); st != "ok" {
		t.Fatalf("state %s", st)
	}
	if w.acc.logins["tv"] != "ann" {
		t.Fatalf("logins %v", w.acc.logins)
	}
	// used once
	if st := w.poll(t, "tv", token); st != "gone" {
		t.Fatalf("again: %s", st)
	}
	w.startFrom(annTG, code)
	if got := w.bot.to(annTG.ID); !strings.Contains(got[len(got)-1].Text, "устарела") {
		t.Fatalf("a used code: %v", got)
	}
}

func TestRequestApprove(t *testing.T) {
	w := newWorld(t)
	w.linkAs(t, "boss", bossTG)
	code, token := w.loginLink(t, "tv")
	w.startFrom(newTG, code)
	if st := w.poll(t, "tv", token); st != "pending" {
		t.Fatalf("state %s", st)
	}
	toBoss := w.bot.to(bossTG.ID)
	last := toBoss[len(toBoss)-1]
	if last.Buttons != 2 || !strings.Contains(last.Text, "New Person (@newbie)") {
		t.Fatalf("admin's notice %+v", last)
	}
	if got := w.bot.to(newTG.ID); !strings.Contains(got[0].Text, "Заявка отправлена") {
		t.Fatalf("to the person %v", got)
	}
	// a second Start does not notify the admins again
	w.startFrom(newTG, code)
	if n := len(w.bot.to(bossTG.ID)); n != len(toBoss) {
		t.Fatalf("admins notified again")
	}
	// a regular user's button does nothing
	w.linkAs(t, "ann", annTG)
	w.press(annTG, "ok:300")
	if len(w.m.requests) != 1 || w.bot.answers[len(w.bot.answers)-1] != "Только для администраторов" {
		t.Fatalf("non-admin decided: %v %v", w.m.requests, w.bot.answers)
	}
	// somebody not linked at all
	w.press(tgUser{ID: 999}, "ok:300")
	if len(w.m.requests) != 1 {
		t.Fatal("a stranger decided")
	}
	w.press(bossTG, "ok:300")
	if _, ok := w.acc.Get("newbie"); !ok {
		t.Fatalf("no user made: %v", w.acc.users)
	}
	if st := w.poll(t, "tv", token); st != "ok" || w.acc.logins["tv"] != "newbie" {
		t.Fatalf("after approval: %s %v", st, w.acc.logins)
	}
	if len(w.bot.edits) == 0 || !strings.Contains(w.bot.edits[len(w.bot.edits)-1], "пущен как newbie") {
		t.Fatalf("admin's message %v", w.bot.edits)
	}
	got := w.bot.to(newTG.ID)
	if !strings.Contains(got[len(got)-1].Text, "одобрена") {
		t.Fatalf("to the person %v", got)
	}
	// now linked: the next login goes straight in
	code, token = w.loginLink(t, "phone")
	w.startFrom(newTG, code)
	if st := w.poll(t, "phone", token); st != "ok" || w.acc.logins["phone"] != "newbie" {
		t.Fatalf("second login %s", st)
	}
}

func TestRequestReject(t *testing.T) {
	w := newWorld(t)
	w.linkAs(t, "boss", bossTG)
	code, token := w.loginLink(t, "tv")
	w.startFrom(newTG, code)
	w.press(bossTG, "no:300")
	if st := w.poll(t, "tv", token); st != "rejected" {
		t.Fatalf("state %s", st)
	}
	before := len(w.bot.to(bossTG.ID))
	code, token = w.loginLink(t, "tv")
	w.startFrom(newTG, code)
	if st := w.poll(t, "tv", token); st != "rejected" || len(w.bot.to(bossTG.ID)) != before {
		t.Fatalf("after rejecting: %s, admins notified", st)
	}
	// an admin clears the mark: they may ask again
	boss := core.Viewer{Name: "boss", Admin: true}
	if rec := w.do("POST", "/m/telegram/requests/300", `{"action":"clear"}`, "x", boss); rec.Code != 200 {
		t.Fatalf("clear %d %s", rec.Code, rec.Body.String())
	}
	code, _ = w.loginLink(t, "tv2")
	w.startFrom(newTG, code)
	if len(w.m.requests) != 1 {
		t.Fatal("no new request after clearing")
	}
	// the admin decides in Settings too; a non-admin may not
	if rec := w.do("POST", "/m/telegram/requests/300", `{"action":"approve"}`, "x", core.Viewer{Name: "ann"}); rec.Code != 403 {
		t.Fatalf("non-admin: %d", rec.Code)
	}
	if rec := w.do("POST", "/m/telegram/requests/300", `{"action":"approve"}`, "x", boss); rec.Code != 200 {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := w.acc.Get("newbie"); !ok {
		t.Fatal("not let in from Settings")
	}
}

func TestLinkUnlink(t *testing.T) {
	w := newWorld(t)
	w.linkAs(t, "ann", annTG)
	ann := core.Viewer{Name: "ann"}
	me := decode(t, w.do("GET", "/m/telegram/me", "", "a", ann))
	if l, _ := me["linked"].(map[string]any); l == nil || l["username"] != "ann_tg" {
		t.Fatalf("me %v", me)
	}
	// that Telegram cannot be bound to somebody else
	boss := core.Viewer{Name: "boss", Admin: true}
	out := decode(t, w.do("POST", "/m/telegram/link", "{}", "b", boss))
	w.startFrom(annTG, strings.TrimPrefix(out["url"].(string), "https://t.me/test_kino_bot?start="))
	if st := decode(t, w.do("GET", "/m/telegram/link/"+out["token"].(string), "", "b", boss))["state"]; st != "taken" {
		t.Fatalf("taken: %v", st)
	}
	// a guest and a children's profile may not bind
	if rec := w.do("POST", "/m/telegram/link", "{}", "g", core.Viewer{Name: core.GuestName, Guest: true}); rec.Code != 403 {
		t.Fatalf("guest %d", rec.Code)
	}
	if rec := w.do("POST", "/m/telegram/link", "{}", "k", core.Viewer{Name: "kid", Kids: true}); rec.Code != 403 {
		t.Fatalf("kids %d", rec.Code)
	}
	w.do("POST", "/m/telegram/unlink", "{}", "a", ann)
	if me := decode(t, w.do("GET", "/m/telegram/me", "", "a", ann)); me["linked"] != nil {
		t.Fatalf("still linked %v", me)
	}
	// unknown now: a Start makes a request
	code, _ := w.loginLink(t, "tv")
	w.startFrom(annTG, code)
	if len(w.m.requests) != 1 {
		t.Fatal("no request after unlinking")
	}
	// kept across a restart
	w.m.load(context.Background())
	if len(w.m.requests) != 1 || w.m.links["ann"] != nil {
		t.Fatalf("after load: %v %v", w.m.requests, w.m.links)
	}
}

func TestAdminSettings(t *testing.T) {
	w := newWorld(t)
	boss := core.Viewer{Name: "boss", Admin: true}
	if rec := w.do("GET", "/m/telegram/admin", "", "x", core.Viewer{Name: "ann"}); rec.Code != 403 {
		t.Fatalf("non-admin %d", rec.Code)
	}
	out := decode(t, w.do("GET", "/m/telegram/admin", "", "x", boss))
	if out["token"] != true || out["bot"] != "test_kino_bot" || strings.Contains(w.do("GET", "/m/telegram/admin", "", "x", boss).Body.String(), "secret") {
		t.Fatalf("admin view %v", out)
	}
	rec := w.do("POST", "/m/telegram/admin", `{"token":"123:wrong"}`, "x", boss)
	if rec.Code != 400 || strings.Contains(rec.Body.String(), "wrong") {
		t.Fatalf("a wrong token: %d %s", rec.Code, rec.Body.String())
	}
	out = decode(t, w.do("POST", "/m/telegram/admin", `{"enabled":false}`, "x", boss))
	if out["enabled"] != false {
		t.Fatalf("off: %v", out)
	}
	if st := decode(t, w.do("GET", "/api/auth/telegram", "", "x", core.Viewer{})); st["on"] != false {
		t.Fatalf("login screen still offers it: %v", st)
	}
	if rec := w.do("POST", "/api/auth/telegram", "", "x", core.Viewer{}); rec.Code != 404 {
		t.Fatalf("a link while off: %d", rec.Code)
	}
	out = decode(t, w.do("POST", "/m/telegram/admin", `{"enabled":true}`, "x", boss))
	if out["bot"] != "test_kino_bot" {
		t.Fatalf("on again: %v", out)
	}
}

func TestNoTokenInErrors(t *testing.T) {
	b := &botAPI{base: "http://127.0.0.1:1", token: testToken, http: &http.Client{Timeout: time.Second}}
	_, err := b.getMe(context.Background())
	if err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("error %v", err)
	}
}

func TestGroupsIgnored(t *testing.T) {
	w := newWorld(t)
	code, _ := w.loginLink(t, "tv")
	u := newTG
	w.m.handle(context.Background(), w.api, tgUpdate{Message: &tgMessage{From: &u, Chat: tgChat{ID: -5, Type: "group"}, Text: "/start " + code}})
	if len(w.m.requests) != 0 || len(w.bot.to(-5)) != 0 {
		t.Fatal("a group's message was taken")
	}
}

// setTG: the admin sets a user's Telegram; the answer's code and error
func (w *world) setTG(user, value string) (int, string) {
	b, _ := json.Marshal(map[string]string{"telegram": value})
	rec := w.do("POST", "/m/telegram/users/"+user, string(b), "dev-boss", core.Viewer{Name: "boss", Admin: true})
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	e, _ := out["error"].(string)
	return rec.Code, e
}

func TestPrelinkUsername(t *testing.T) {
	w := newWorld(t)
	w.linkAs(t, "boss", bossTG)
	w.acc.users["kid"] = core.Account{Name: "kid", Kids: true}
	w.acc.users["bob"] = core.Account{Name: "bob"}
	if c, _ := w.setTG("ann", "@Ann_TG"); c != 200 {
		t.Fatalf("pre-link %d", c)
	}
	// the same username for another account, a kid, junk, a regular user calling: refused
	if c, e := w.setTG("bob", "ann_tg"); c != 400 || !strings.Contains(e, "уже ждёт первого входа как ann") {
		t.Fatalf("duplicate username: %d %s", c, e)
	}
	if c, _ := w.setTG("kid", "@kidtg"); c != 400 {
		t.Fatal("a children's profile pre-linked")
	}
	if c, _ := w.setTG("bob", "@a b"); c != 400 {
		t.Fatal("junk taken")
	}
	if rec := w.do("POST", "/m/telegram/users/bob", `{"telegram":"@bobtg"}`, "dev-ann", core.Viewer{Name: "ann"}); rec.Code != 403 {
		t.Fatalf("non-admin: %d", rec.Code)
	}
	if c, e := w.setTG("bob", "@boss_tg"); c != 400 || !strings.Contains(e, "уже привязан к пользователю boss") {
		t.Fatalf("a linked username: %d %s", c, e)
	}
	pre := decode(t, w.do("GET", "/m/telegram/admin", "", "dev-boss", core.Viewer{Name: "boss", Admin: true}))["pre"].([]any)
	if len(pre) != 1 || pre[0].(map[string]any)["username"] != "ann_tg" {
		t.Fatalf("pre %v", pre)
	}
	// ann's first Start (her username in another case): in at once, no request, the admin told
	code, token := w.loginLink(t, "tv")
	w.startFrom(tgUser{ID: 200, Username: "ANN_tg", First: "Ann"}, code)
	if st := w.poll(t, "tv", token); st != "ok" || w.acc.logins["tv"] != "ann" {
		t.Fatalf("pre-linked login %s %v", st, w.acc.logins)
	}
	if len(w.m.requests) != 0 || len(w.m.pre) != 0 || w.m.byTG[200] != "ann" {
		t.Fatalf("after the claim: %v %v %v", w.m.requests, w.m.pre, w.m.byTG)
	}
	toBoss := w.bot.to(bossTG.ID)
	if !strings.Contains(toBoss[len(toBoss)-1].Text, "ann вошёл через Telegram") {
		t.Fatalf("admin not told: %v", toBoss)
	}
	// bound by the id now: a new username changes nothing
	code, token = w.loginLink(t, "phone")
	w.startFrom(tgUser{ID: 200, Username: "ann_new", First: "Ann"}, code)
	if st := w.poll(t, "phone", token); st != "ok" || w.acc.logins["phone"] != "ann" {
		t.Fatalf("by id: %s", st)
	}
	if w.m.links["ann"].TG.Username != "ann_new" {
		t.Fatal("the link's name not refreshed")
	}
	// it survives a restart; a cleared pre-link too
	if c, _ := w.setTG("bob", "@bob_tg"); c != 200 {
		t.Fatal("bob")
	}
	if c, _ := w.setTG("bob", ""); c != 200 || len(w.m.pre) != 0 {
		t.Fatalf("clear: %v", w.m.pre)
	}
	w.setTG("bob", "@bob_tg")
	w.m.load(context.Background())
	if w.m.pre["bob_tg"] == nil || w.m.byTG[200] != "ann" {
		t.Fatalf("after load: %v %v", w.m.pre, w.m.byTG)
	}
	// a plain Start (no code) binds too, and says how to log in
	w.startFrom(tgUser{ID: 400, Username: "bob_tg"}, "")
	if w.m.byTG[400] != "bob" {
		t.Fatal("plain Start did not bind")
	}
	if got := w.bot.to(400); !strings.Contains(got[len(got)-1].Text, "привязан к пользователю bob") {
		t.Fatalf("to bob %v", got)
	}
	// renamed and removed follow
	w.setTG("ann", "@ann_other")
	w.m.renamed(context.Background(), "ann", "anna")
	if p := w.m.pre["ann_other"]; p == nil || p.User != "anna" {
		t.Fatalf("renamed %v", w.m.pre)
	}
	w.m.removed(context.Background(), "anna")
	if len(w.m.pre) != 0 {
		t.Fatalf("removed %v", w.m.pre)
	}
}

func TestPrelinkID(t *testing.T) {
	w := newWorld(t)
	w.linkAs(t, "boss", bossTG)
	w.acc.users["bob"] = core.Account{Name: "bob"}
	// somebody asked already; the admin knows them and links their id: the request is answered, the device gets in
	code, token := w.loginLink(t, "tv")
	w.startFrom(newTG, code)
	if st := w.poll(t, "tv", token); st != "pending" {
		t.Fatalf("state %s", st)
	}
	if c, e := w.setTG("ann", "300"); c != 200 {
		t.Fatalf("id: %d %s", c, e)
	}
	if st := w.poll(t, "tv", token); st != "ok" || w.acc.logins["tv"] != "ann" {
		t.Fatalf("waiting device: %s %v", st, w.acc.logins)
	}
	if len(w.m.requests) != 0 || w.m.links["ann"].TG.Username != "newbie" {
		t.Fatalf("request %v link %+v", w.m.requests, w.m.links["ann"])
	}
	if !strings.Contains(w.bot.edits[len(w.bot.edits)-1], "привязан к ann") {
		t.Fatalf("admin's message %v", w.bot.edits)
	}
	// the same id for another account: refused; the admin's own too
	if c, e := w.setTG("bob", "300"); c != 400 || !strings.Contains(e, "уже привязан к пользователю ann") {
		t.Fatalf("duplicate id: %d %s", c, e)
	}
	if c, _ := w.setTG("bob", "100"); c != 400 {
		t.Fatal("the admin's id taken")
	}
	// a bare id: linked now, the name comes with the first Start
	if c, _ := w.setTG("bob", "555"); c != 200 || w.m.byTG[555] != "bob" {
		t.Fatal("bare id")
	}
	code, token = w.loginLink(t, "pc")
	w.startFrom(tgUser{ID: 555, Username: "bobby", First: "Bob"}, code)
	if st := w.poll(t, "pc", token); st != "ok" || w.m.links["bob"].TG.Username != "bobby" {
		t.Fatalf("bare id login %s %+v", st, w.m.links["bob"])
	}
	// changing to a username drops the id link; clearing drops all
	w.setTG("bob", "@bob_two")
	if w.m.byTG[555] != "" || w.m.links["bob"] != nil || w.m.pre["bob_two"] == nil {
		t.Fatalf("change %v %v", w.m.byTG, w.m.pre)
	}
	w.setTG("bob", "")
	if len(w.m.pre) != 0 {
		t.Fatal("clear")
	}
}
