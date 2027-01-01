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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"kino-go/core"
)

// fakeBot: a Bot API that keeps what the bot sent
type fakeBot struct {
	mu      sync.Mutex
	queue   []tgUpdate // what getUpdates gives (those at the offset asked and after)
	asked   []int64    // the offsets getUpdates was called with
	sent    []sent
	edits   []string
	answers []string
	next    int64
	calls   []map[string]any // the payment methods called, with "method"
	photos  []any            // of each picture sent or message under one edited (nil): the file's id, "file" — the file itself
	plain   bool             // pictures are refused
	about   []map[string]any // the menu's button and the bot's words of itself, with "method"
	menus   []int            // how many commands each setMyCommands had
	banned  bool             // Telegram takes the token no more
	frozen  bool             // Telegram froze the bot: it only reads
	onSend  func()           // called at a sendMessage, before it is answered
}

type sent struct {
	Chat    int64
	Text    string
	Buttons int // in the first row
	ID      int64
	Rows    []any
}

func (f *fakeBot) serve(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		f.mu.Lock()
		banned, frozen := f.banned, f.frozen
		f.mu.Unlock()
		if banned || !strings.HasPrefix(r.URL.Path, "/bot"+testToken+"/") {
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 401, "description": "Unauthorized"})
			return
		}
		if frozen && method != "getMe" && method != "getUpdates" {
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 400, "description": "Bad Request: FROZEN_METHOD_INVALID"})
			return
		}
		in := map[string]any{}
		if r.ParseMultipartForm(1<<20) == nil { // a picture
			for k, v := range r.MultipartForm.Value {
				in[k] = v[0]
			}
			id, _ := strconv.ParseFloat(r.FormValue("chat_id"), 64)
			var rm map[string]any
			json.Unmarshal([]byte(r.FormValue("reply_markup")), &rm)
			in["chat_id"], in["reply_markup"], in["photo"] = id, rm, "file"
		} else {
			json.NewDecoder(r.Body).Decode(&in)
		}
		f.mu.Lock()
		hook := f.onSend
		f.mu.Unlock()
		if hook != nil && method == "sendMessage" {
			hook()
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		var res any = true
		switch method {
		case "getMe":
			res = map[string]any{"id": 1, "is_bot": true, "username": "test_kino_bot"}
		case "getUpdates":
			off := int64(in["offset"].(float64))
			f.asked = append(f.asked, off)
			out := []tgUpdate{}
			for _, u := range f.queue {
				if u.ID >= off {
					out = append(out, u)
				}
			}
			res = out
		case "sendMessage":
			n := 0
			var rows []any
			if rm, ok := in["reply_markup"].(map[string]any); ok {
				rows = rm["inline_keyboard"].([]any)
				n = len(rows[0].([]any))
			}
			f.next++
			f.sent = append(f.sent, sent{Chat: int64(in["chat_id"].(float64)), Text: in["text"].(string), Buttons: n, ID: f.next, Rows: rows})
			res = map[string]any{"message_id": f.next, "chat": map[string]any{"id": in["chat_id"], "type": "private"}}
		case "sendPhoto", "editMessageCaption":
			if f.plain {
				json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 400, "description": "Bad Request: no pictures here"})
				return
			}
			f.photos = append(f.photos, in["photo"])
			f.next++
			rows, _ := in["reply_markup"].(map[string]any)["inline_keyboard"].([]any)
			f.sent = append(f.sent, sent{Chat: int64(in["chat_id"].(float64)), Text: in["caption"].(string), ID: f.next, Rows: rows})
			res = map[string]any{"message_id": f.next, "photo": []any{map[string]any{"file_id": "small"}, map[string]any{"file_id": "big"}}}
		case "setChatMenuButton", "setMyDescription", "setMyShortDescription":
			in["method"] = method
			f.about = append(f.about, in)
		case "getMyDescription":
			res = map[string]any{"description": "Свои слова"}
		case "getMyShortDescription":
			res = map[string]any{"short_description": ""}
		case "answerPreCheckoutQuery", "createInvoiceLink", "refundStarPayment":
			in["method"] = method
			f.calls = append(f.calls, in)
			if method == "createInvoiceLink" {
				res = "https://t.me/$invoice"
			}
		case "copyMessage":
			f.next++
			f.sent = append(f.sent, sent{Chat: int64(in["chat_id"].(float64)), Text: "copy", ID: f.next})
			res = map[string]any{"message_id": f.next}
		case "getStarTransactions":
			res = map[string]any{"transactions": []any{
				map[string]any{"id": "c1", "amount": 100, "date": 5, "source": map[string]any{"type": "user", "user": annTG, "invoice_payload": "rent:1"}},
				map[string]any{"id": "c1", "amount": 100, "date": 6, "receiver": map[string]any{"type": "user", "user": annTG}}, // given back
			}}
		case "setMyCommands":
			f.menus = append(f.menus, len(in["commands"].([]any)))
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

// edited: some message was edited to hold s
func (f *fakeBot) edited(s string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.edits {
		if strings.Contains(e, s) {
			return true
		}
	}
	return false
}

const testToken = "123:secret-token"

// fakeAccounts: users in a map; a device is the cookie "dev"; a login is noted
type fakeAccounts struct {
	noPass []string      // NoPassword was asked for
	slow   time.Duration // Create takes so long: races show
	made   int           // users Create made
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
func (a *fakeAccounts) List() (out []core.Account) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, u := range a.users {
		out = append(out, u)
	}
	return out
}
func (a *fakeAccounts) Create(ctx context.Context, wanted string) (string, error) {
	time.Sleep(a.slow)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.made++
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
func (a *fakeAccounts) Discard(ctx context.Context, name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.users, name)
	return nil
}
func (a *fakeAccounts) NoPassword(ctx context.Context, name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.noPass = append(a.noPass, name)
	return nil
}
func (a *fakeAccounts) DeviceName(r *http.Request) string                     { return "Chrome · Windows" }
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
	if st := decode(t, w.do("GET", "/m/telegram/link/"+out["token"].(string), "", "dev-"+user, v))["state"]; st != "confirm" {
		t.Fatalf("link %s before the answer: %v", user, st)
	}
	w.press(tg, "y:"+code)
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
	out := decode(t, w.do("POST", "/api/auth/telegram", "", "tv", core.Viewer{}))
	code := strings.TrimPrefix(out["url"].(string), "https://t.me/test_kino_bot?start=")
	token, check := out["token"].(string), out["check"].(string)
	if len(check) != 4 {
		t.Fatalf("check code %q", check)
	}
	w.startFrom(annTG, code)
	// the Start alone logs nothing in: the bot asks, showing the device and the check code
	if st := w.poll(t, "tv", token); st != "confirm" || w.acc.logins["tv"] != "" {
		t.Fatalf("after the Start: %s %v", st, w.acc.logins)
	}
	got := w.bot.to(annTG.ID)
	q := got[len(got)-1]
	if q.Buttons != 2 || !strings.Contains(q.Text, "Код на экране: <b>"+check) || !strings.Contains(q.Text, "Chrome · Windows") ||
		!strings.Contains(q.Text, "Войти как ann") {
		t.Fatalf("the question %+v", q)
	}
	// nobody else answers it
	w.press(bossTG, "y:"+code)
	if st := w.poll(t, "tv", token); st != "confirm" {
		t.Fatalf("somebody else's answer: %s", st)
	}
	w.press(annTG, "y:"+code)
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
	// a link sent to ann by somebody else: she says «Это не я», the device does not get in, the code is dead
	code, token = w.loginLink(t, "evil")
	w.startFrom(annTG, code)
	w.press(annTG, "n:"+code)
	if st := w.poll(t, "evil", token); st != "denied" || w.acc.logins["evil"] != "" {
		t.Fatalf("denied: %s %v", st, w.acc.logins)
	}
	w.press(annTG, "y:"+code)
	if st := w.poll(t, "evil", token); st != "gone" || w.acc.logins["evil"] != "" {
		t.Fatalf("after denying: %s %v", st, w.acc.logins)
	}
	// somebody else's Start of a code already asked about: not theirs
	code, token = w.loginLink(t, "tv2")
	w.startFrom(annTG, code)
	w.startFrom(bossTG, code)
	if got := w.bot.to(bossTG.ID); !strings.Contains(got[len(got)-1].Text, "устарела") {
		t.Fatalf("a second Telegram: %v", got)
	}
	// past its life the answer is too late
	w.m.mu.Lock()
	for _, x := range w.m.codes {
		x.created = time.Now().Add(-codeLife - time.Second)
	}
	w.m.mu.Unlock()
	w.press(annTG, "y:"+code)
	if st := w.poll(t, "tv2", token); st != "gone" || w.acc.logins["tv2"] != "" {
		t.Fatalf("expired: %s", st)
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
	// let in: the device is asked about in the bot, not logged in yet
	if st := w.poll(t, "tv", token); st != "confirm" || w.acc.logins["tv"] != "" {
		t.Fatalf("after approval: %s %v", st, w.acc.logins)
	}
	w.press(newTG, "y:"+code)
	if st := w.poll(t, "tv", token); st != "ok" || w.acc.logins["tv"] != "newbie" {
		t.Fatalf("after the answer: %s %v", st, w.acc.logins)
	}
	if !w.bot.edited("пущен как newbie") {
		t.Fatalf("admin's message %v", w.bot.edits)
	}
	got := w.bot.to(newTG.ID)
	if !strings.Contains(got[len(got)-2].Text, "одобрена") || got[len(got)-1].Buttons != 2 {
		t.Fatalf("to the person %v", got)
	}
	// now linked: the next login is a question, no request
	code, token = w.loginLink(t, "phone")
	w.startFrom(newTG, code)
	w.press(newTG, "y:"+code)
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

// a bot Telegram takes no more (banned) is off, and said to be down; it is back when Telegram takes it again
func TestBannedBot(t *testing.T) {
	w := newWorld(t)
	was := live.Swap(w.m)
	t.Cleanup(func() { live.Store(was) })
	state := func() (any, any) {
		st := decode(t, w.do("GET", "/api/auth/telegram", "", "x", core.Viewer{}))
		return st["on"], st["down"]
	}
	until := func(on, down bool) {
		t.Helper()
		end := time.Now().Add(15 * time.Second)
		for {
			a, b := state()
			if a == on && b == down {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("on %v, down %v; want %v, %v", a, b, on, down)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	until(true, false)
	ban := func(v bool) {
		w.bot.mu.Lock()
		defer w.bot.mu.Unlock()
		w.bot.banned = v
	}
	ban(true)
	until(false, true)
	rec := w.do("POST", "/api/auth/telegram", "", "x", core.Viewer{})
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), "временно") {
		t.Fatalf("a link of a banned bot: %d %s", rec.Code, rec.Body.String())
	}
	if On() || Bot() != "" {
		t.Fatal("a banned bot is still offered for payments and support")
	}
	ban(false)
	until(true, false)
}

// a frozen bot takes the token and gives updates, but can answer nobody: off and down, until a call goes through
func TestFrozenBot(t *testing.T) {
	w := newWorld(t)
	freeze := func(v bool) {
		w.bot.mu.Lock()
		defer w.bot.mu.Unlock()
		w.bot.frozen = v
	}
	check := func(on, down bool) map[string]any {
		t.Helper()
		st := decode(t, w.do("GET", "/api/auth/telegram", "", "x", core.Viewer{}))
		if st["on"] != on || st["down"] != down {
			t.Fatalf("state %v; want on %v, down %v", st, on, down)
		}
		return decode(t, w.do("GET", "/m/telegram/admin", "", "x", core.Viewer{Name: "boss", Admin: true}))
	}
	freeze(true)
	w.m.commands(context.Background(), w.api)
	if a := check(false, true); !strings.Contains(a["error"].(string), "заморозил") {
		t.Fatalf("the admin is not told: %v", a["error"])
	}
	w.m.commands(context.Background(), w.api)
	check(false, true)
	freeze(false)
	w.m.commands(context.Background(), w.api)
	if a := check(true, false); a["error"] != "" {
		t.Fatalf("still said: %v", a["error"])
	}
}

// Those made by the bot before may set a password; one who linked an account they had, or an admin, may not. Once.
func TestNoPasswords(t *testing.T) {
	w := newWorld(t)
	at := time.Now().Unix() - 1000
	w.acc.users = map[string]core.Account{"made": {Name: "made", Created: at}, "had": {Name: "had", Created: at - 500},
		"boss": {Name: "boss", Admin: true, Created: at}, "alone": {Name: "alone", Created: at}}
	w.m.links = map[string]*link{"made": {User: "made", At: at + 1}, "had": {User: "had", At: at}, "boss": {User: "boss", At: at}}
	w.m.noPasswords(context.Background())
	w.m.noPasswords(context.Background())
	if len(w.acc.noPass) != 1 || w.acc.noPass[0] != "made" {
		t.Fatal(w.acc.noPass)
	}
}

func TestNoTokenInErrors(t *testing.T) {
	b := &botAPI{base: "http://127.0.0.1:1", token: testToken, http: &http.Client{Timeout: time.Second}}
	_, err := b.getMe(context.Background())
	if err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("error %v", err)
	}
	// a cancelled call (the poller stopping): still no token, still told as cancelled
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = b.getMe(ctx)
	if err == nil || strings.Contains(err.Error(), "secret-token") || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	if u := errors.Unwrap(err); u != context.Canceled {
		t.Fatalf("unwraps to %v", u)
	}
	// a slow one past its deadline
	done := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-done:
		}
	}))
	defer slow.Close()
	defer close(done)
	b.base = slow.URL
	ctx, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = b.getMe(ctx)
	if err == nil || strings.Contains(err.Error(), "secret-token") || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline: %v", err)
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
	// ann's first Start (her username in another case): bound at once, no request, the admin told; the device
	// gets in on her answer
	code, token := w.loginLink(t, "tv")
	w.startFrom(tgUser{ID: 200, Username: "ANN_tg", First: "Ann"}, code)
	if st := w.poll(t, "tv", token); st != "confirm" || w.acc.logins["tv"] != "" {
		t.Fatalf("pre-linked, before the answer %s %v", st, w.acc.logins)
	}
	w.press(tgUser{ID: 200, Username: "ANN_tg", First: "Ann"}, "y:"+code)
	if st := w.poll(t, "tv", token); st != "ok" || w.acc.logins["tv"] != "ann" {
		t.Fatalf("pre-linked login %s %v", st, w.acc.logins)
	}
	if len(w.m.requests) != 0 || len(w.m.pre) != 0 || w.m.byTG[200] != "ann" {
		t.Fatalf("after the claim: %v %v %v", w.m.requests, w.m.pre, w.m.byTG)
	}
	toBoss := w.bot.to(bossTG.ID)
	if !strings.Contains(toBoss[len(toBoss)-1].Text, "ann привязал Telegram") {
		t.Fatalf("admin not told: %v", toBoss)
	}
	// bound by the id now: a new username changes nothing
	code, token = w.loginLink(t, "phone")
	w.startFrom(tgUser{ID: 200, Username: "ann_new", First: "Ann"}, code)
	w.press(tgUser{ID: 200}, "y:"+code)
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
	if st := w.poll(t, "tv", token); st != "confirm" {
		t.Fatalf("waiting device, before the answer: %s", st)
	}
	w.press(newTG, "y:"+code)
	if st := w.poll(t, "tv", token); st != "ok" || w.acc.logins["tv"] != "ann" {
		t.Fatalf("waiting device: %s %v", st, w.acc.logins)
	}
	if len(w.m.requests) != 0 || w.m.links["ann"].TG.Username != "newbie" {
		t.Fatalf("request %v link %+v", w.m.requests, w.m.links["ann"])
	}
	if !w.bot.edited("привязан к ann") {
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
	w.press(tgUser{ID: 555}, "y:"+code)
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

func TestLinkDenied(t *testing.T) {
	w := newWorld(t)
	ann := core.Viewer{Name: "ann"}
	out := decode(t, w.do("POST", "/m/telegram/link", "{}", "a", ann))
	code := strings.TrimPrefix(out["url"].(string), "https://t.me/test_kino_bot?start=")
	w.startFrom(annTG, code)
	q := w.bot.to(annTG.ID)
	if last := q[len(q)-1]; last.Buttons != 2 || !strings.Contains(last.Text, "Привязать этот Telegram к пользователю ann") ||
		!strings.Contains(last.Text, "Код на экране: <b>"+out["check"].(string)) {
		t.Fatalf("the question %+v", last)
	}
	if w.m.byTG[annTG.ID] != "" {
		t.Fatal("bound before the answer")
	}
	w.press(annTG, "n:"+code)
	if st := decode(t, w.do("GET", "/m/telegram/link/"+out["token"].(string), "", "a", ann))["state"]; st != "denied" {
		t.Fatalf("state %v", st)
	}
	if w.m.byTG[annTG.ID] != "" || w.m.links["ann"] != nil {
		t.Fatal("bound after «Это не я»")
	}
}

func TestPrelinkExpiryAndAdmins(t *testing.T) {
	w := newWorld(t)
	w.acc.users["bob"] = core.Account{Name: "bob"}
	// an admin's account: by the id only
	if c, e := w.setTG("boss", "@boss_tg"); c != 400 || !strings.Contains(e, "числовому id") {
		t.Fatalf("admin by username: %d %s", c, e)
	}
	if c, _ := w.setTG("ann", "@ann_tg"); c != 200 {
		t.Fatal("pre-link")
	}
	// made an admin after the pre-link: not claimed
	w.acc.users["ann"] = core.Account{Name: "ann", Admin: true}
	code, token := w.loginLink(t, "tv")
	w.startFrom(annTG, code)
	if w.m.byTG[annTG.ID] != "" || w.poll(t, "tv", token) != "pending" {
		t.Fatal("an admin's pre-link claimed")
	}
	delete(w.m.requests, annTG.ID)
	w.acc.users["ann"] = core.Account{Name: "ann"}
	// a week old: expired, shown so, not claimed, somebody else may get the username
	w.m.mu.Lock()
	w.m.pre["ann_tg"].At = time.Now().Add(-preLife - time.Hour).Unix()
	w.m.mu.Unlock()
	pre := decode(t, w.do("GET", "/m/telegram/admin", "", "dev-boss", core.Viewer{Name: "boss", Admin: true}))["pre"].([]any)
	if len(pre) != 1 || pre[0].(map[string]any)["expired"] != true {
		t.Fatalf("pre %v", pre)
	}
	code, token = w.loginLink(t, "tv")
	w.startFrom(annTG, code)
	if w.m.byTG[annTG.ID] != "" || w.poll(t, "tv", token) != "pending" {
		t.Fatal("an expired pre-link claimed")
	}
	delete(w.m.requests, annTG.ID)
	// renewed by giving it again
	if c, _ := w.setTG("ann", "@ann_tg"); c != 200 || w.m.pre["ann_tg"].expired() {
		t.Fatal("not renewed")
	}
	w.m.mu.Lock()
	w.m.pre["ann_tg"].At = time.Now().Add(-preLife - time.Hour).Unix()
	w.m.mu.Unlock()
	if c, e := w.setTG("bob", "@ann_tg"); c != 200 || w.m.pre["ann_tg"].User != "bob" {
		t.Fatalf("an expired one taken over: %d %s", c, e)
	}
	code, token = w.loginLink(t, "tv")
	w.startFrom(annTG, code)
	w.press(annTG, "y:"+code)
	if st := w.poll(t, "tv", token); st != "ok" || w.acc.logins["tv"] != "bob" {
		t.Fatalf("renewed claim: %s %v", st, w.acc.logins)
	}
}

// approves and a reject at once: one user at most, the request answered once
func TestApproveRace(t *testing.T) {
	for round := 0; round < 5; round++ {
		w := newWorld(t)
		w.acc.slow = 20 * time.Millisecond
		code, _ := w.loginLink(t, "tv")
		w.startFrom(newTG, code)
		var wg sync.WaitGroup
		var mu sync.Mutex
		oks := 0
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				var err error
				if i == 7 {
					_, err = w.m.reject(context.Background(), newTG.ID, "boss")
				} else {
					_, err = w.m.approve(context.Background(), newTG.ID, "boss")
				}
				if err == nil {
					mu.Lock()
					oks++
					mu.Unlock()
				}
			}(i)
		}
		wg.Wait()
		w.acc.mu.Lock()
		made := w.acc.made
		w.acc.mu.Unlock()
		if oks != 1 || made > 1 || len(w.m.requests) != 0 {
			t.Fatalf("round %d: %d decisions, %d users made, %d requests", round, oks, made, len(w.m.requests))
		}
	}
}

// a restarted bot asks Telegram from where the last one stopped: nothing is handled twice
func TestOffsetKept(t *testing.T) {
	w := newWorld(t)
	u := tgUser{ID: 700, First: "Somebody"}
	w.bot.mu.Lock()
	w.bot.queue = []tgUpdate{{ID: 41, Message: &tgMessage{From: &u, Chat: tgChat{ID: 700, Type: "private"}, Text: "hi"}}}
	w.bot.mu.Unlock()
	wait := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	wait("not handled", func() bool { return len(w.bot.to(700)) == 1 })
	w.m.apply() // settings saved: the poller starts again
	wait("no new poller", func() bool { on, _ := w.m.on(); return on })
	w.bot.mu.Lock()
	n := len(w.bot.asked)
	w.bot.mu.Unlock()
	wait("the new poller asked nothing", func() bool { w.bot.mu.Lock(); defer w.bot.mu.Unlock(); return len(w.bot.asked) > n+1 })
	w.m.load(context.Background()) // a server restart reads it back
	if got := len(w.bot.to(700)); got != 1 || w.m.offsets["123"] != 42 {
		t.Fatalf("handled %d times, offset %v", got, w.m.offsets)
	}
}

// many addresses fill the codes: a new device waits rather than throwing out somebody's fresh login; a code nobody
// Started for a while makes room. New codes in all per minute are capped; an IPv6 /64 is one address.
func TestCodesCaps(t *testing.T) {
	w := newWorld(t)
	first, _ := w.m.newCode("login", "d0", "", "198.51.100.0", "", false)
	for i := 1; i < codesMax; i++ {
		if i%codesPerMinute == 0 {
			w.m.made = window{} // a minute later
		}
		if c, _ := w.m.newCode("login", "d"+strconv.Itoa(i), "", "198.51."+strconv.Itoa(i/250)+"."+strconv.Itoa(i%250), "", false); c == "" {
			t.Fatalf("refused at %d", i)
		}
	}
	w.m.made = window{}
	if c, _ := w.m.newCode("login", "late", "", "203.0.113.9", "", false); c != "" {
		t.Fatal("a fresh code was thrown out for a new one")
	}
	w.m.mu.Lock()
	w.m.codes[first].created = time.Now().Add(-codeIdle - time.Second) // nobody Started it for a while
	w.m.mu.Unlock()
	if c, _ := w.m.newCode("login", "late", "", "203.0.113.9", "", false); c == "" || len(w.m.codes) != codesMax || w.m.codes[first] != nil {
		t.Fatalf("full: %q %d", c, len(w.m.codes))
	}
	// the rate in all
	w3 := newWorld(t)
	made := 0
	for i := 0; i < codesPerMinute+10; i++ {
		if c, _ := w3.m.newCode("login", "r"+strconv.Itoa(i), "", "203.0."+strconv.Itoa(i/250)+"."+strconv.Itoa(i%250), "", false); c != "" {
			made++
		}
	}
	if made != codesPerMinute {
		t.Fatalf("made %d in a minute", made)
	}
	// one IPv6 home line: its /64 counts as one address
	w4 := newWorld(t)
	got := 0
	for i := 0; i < codesPerIP+2; i++ {
		if c, _ := w4.m.newCode("login", "v"+strconv.Itoa(i), "", "2001:db8:5:6::"+strconv.Itoa(i+1), "", false); c != "" {
			got++
		}
	}
	if got != codesPerIP {
		t.Fatalf("one /64 got %d codes", got)
	}
	// an unknown Telegram Starts two devices' codes: the first stops waiting
	w2 := newWorld(t)
	c1, t1 := w2.loginLink(t, "a")
	c2, t2 := w2.loginLink(t, "b")
	w2.startFrom(newTG, c1)
	w2.startFrom(newTG, c2)
	if w2.poll(t, "a", t1) != "gone" || w2.poll(t, "b", t2) != "pending" {
		t.Fatal("one Telegram kept two devices waiting")
	}
}

// a claim written late (the bot's goroutine) never brings back a link an admin cleared in between: the store follows
// memory, and a restart reads what memory had
func TestPersistFollowsMemory(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	stale := &link{User: "ann", TG: tgUser{ID: 555, Username: "ann_tg"}, At: time.Now().Unix()}
	w.m.mu.Lock()
	w.m.links["ann"], w.m.byTG[555] = stale, "ann"
	w.m.mu.Unlock()
	if err := w.m.setTelegram(ctx, "ann", "", "boss"); err != nil { // the admin clears it
		t.Fatal(err)
	}
	w.m.claimed(ctx, w.api, stale, "ann_tg") // the claim's write comes after
	w.m.load(ctx)
	w.m.mu.Lock()
	defer w.m.mu.Unlock()
	if w.m.links["ann"] != nil || w.m.byTG[555] != "" {
		t.Fatal("a cleared link came back after a restart")
	}
}

// settings.Auto: a new person gets their user at once; the device still waits for their «Да, это я»; the admins are
// told; a turned-down one is not let in; above autoPerHour people wait for an admin
func TestAutoApprove(t *testing.T) {
	w := newWorld(t)
	w.linkAs(t, "boss", bossTG)
	boss := core.Viewer{Name: "boss", Admin: true}
	if rec := w.do("POST", "/m/telegram/admin", `{"auto":true}`, "x", core.Viewer{Name: "ann"}); rec.Code != 403 || w.m.set.Auto {
		t.Fatalf("a non-admin switched it: %d", rec.Code)
	}
	// one who waits already stays until an admin or their next Start
	early := tgUser{ID: 301, Username: "early"}
	code, _ := w.loginLink(t, "early")
	w.startFrom(early, code)
	// and one turned down
	bad := tgUser{ID: 302, Username: "bad"}
	code, _ = w.loginLink(t, "bad")
	w.startFrom(bad, code)
	w.press(bossTG, "no:302")

	api := w.m.api
	out := decode(t, w.do("POST", "/m/telegram/admin", `{"auto":true}`, "x", boss))
	if out["auto"] != true || out["enabled"] != true || out["token"] != true || w.m.api != api {
		t.Fatalf("switched on: %v, bot restarted %v", out, w.m.api != api)
	}
	if st := decode(t, w.do("GET", "/api/auth/telegram", "", "x", core.Viewer{})); st["auto"] != true {
		t.Fatalf("the login screen: %v", st)
	}
	if _, ok := w.acc.Get("early"); ok {
		t.Fatal("a waiting one was let in by the switch")
	}
	w.m.mu.Lock()
	clear(w.m.codes) // one address makes codesPerIP at most
	w.m.mu.Unlock()
	code, token := w.loginLink(t, "tv")
	w.startFrom(newTG, code)
	if _, ok := w.acc.Get("newbie"); !ok || w.m.requests[newTG.ID] != nil {
		t.Fatal("not let in")
	}
	if st := w.poll(t, "tv", token); st != "confirm" || w.acc.logins["tv"] != "" {
		t.Fatalf("the device: %s", st)
	}
	toBoss := w.bot.to(bossTG.ID)
	if last := toBoss[len(toBoss)-1]; last.Buttons != 0 || !strings.Contains(last.Text, "пущен как newbie автоматически") {
		t.Fatalf("admin's notice %+v", last)
	}
	w.press(newTG, "y:"+code)
	if st := w.poll(t, "tv", token); st != "ok" || w.acc.logins["tv"] != "newbie" {
		t.Fatalf("after the answer: %s", st)
	}
	code, token = w.loginLink(t, "bad")
	w.startFrom(bad, code)
	if _, ok := w.acc.Get("bad"); ok || w.poll(t, "bad", token) != "rejected" {
		t.Fatal("a turned-down one came in")
	}
	code, _ = w.loginLink(t, "early")
	w.startFrom(early, code)
	if _, ok := w.acc.Get("early"); !ok {
		t.Fatal("the waiting one's next Start")
	}
	// kept over a restart
	w.m.load(context.Background())
	if !w.m.set.Auto {
		t.Fatal("the setting is lost")
	}
	// unlinked (or removed): the same Telegram gets no second account by itself
	w.do("POST", "/m/telegram/unlink", "", "tv", core.Viewer{Name: "newbie"})
	w.m.mu.Lock()
	clear(w.m.codes)
	w.m.mu.Unlock()
	code, token = w.loginLink(t, "again")
	w.startFrom(newTG, code)
	if _, ok := w.acc.Get("newbie-2"); ok || w.poll(t, "again", token) != "pending" {
		t.Fatal("a second account without an admin")
	}
	// the hour's share is used up: a request, with buttons
	w.m.autoed = nil
	for i := 0; i < autoPerHour; i++ {
		w.m.autoed = append(w.m.autoed, time.Now())
	}
	late := tgUser{ID: 303, Username: "late"}
	code, token = w.loginLink(t, "late")
	w.startFrom(late, code)
	toBoss = w.bot.to(bossTG.ID)
	if _, ok := w.acc.Get("late"); ok || w.poll(t, "late", token) != "pending" || toBoss[len(toBoss)-1].Buttons != 2 {
		t.Fatal("above the hour's share")
	}
	w.m.autoed[0] = time.Now().Add(-time.Hour)
	w.startFrom(late, code)
	if _, ok := w.acc.Get("late"); !ok {
		t.Fatal("an hour later")
	}
}

// A link asked for by a user removed since binds nothing: a later user of the name would be the old one's Telegram.
// The Telegram a user had is told when another takes its place.
func TestLinkOfRemoved(t *testing.T) {
	w := newWorld(t)
	ann := core.Viewer{Name: "ann"}
	out := decode(t, w.do("POST", "/m/telegram/link", "{}", "d1", ann))
	code := strings.TrimPrefix(out["url"].(string), "https://t.me/test_kino_bot?start=")
	w.startFrom(annTG, code)
	w.acc.Discard(context.Background(), "ann")
	w.press(annTG, "y:"+code)
	if w.m.links["ann"] != nil {
		t.Fatal("bound to a user who is gone")
	}
	w.acc.users["ann"] = core.Account{Name: "ann"}
	w.linkAs(t, "ann", annTG)
	w.linkAs(t, "ann", newTG)
	got := w.bot.to(annTG.ID)
	if last := got[len(got)-1].Text; !strings.Contains(last, "привязан другой Telegram") {
		t.Fatalf("the old Telegram was told %q", last)
	}
}

// A user removed: their link goes from the store though the admin's page is closed; one left there all the same is
// dropped at the next start, while the users are known.
func TestRemovedLinkStaysGone(t *testing.T) {
	w, bg := newWorld(t), context.Background()
	w.linkAs(t, "ann", annTG)
	closed, stop := context.WithCancel(bg)
	stop()
	w.m.removed(closed, "ann")
	if w.m.load(bg); w.m.userOf(annTG.ID) != "" {
		t.Fatal("the link is back after a restart")
	}
	w.linkAs(t, "ann", annTG)
	users := w.acc.users
	w.acc.users = map[string]core.Account{} // the list was not read: nothing is dropped
	if w.m.load(bg); w.m.userOf(annTG.ID) != "ann" {
		t.Fatal("dropped with no users known")
	}
	w.acc.users = users
	delete(users, "ann")
	w.m.load(bg)
	users["ann"] = core.Account{Name: "ann"} // another ann
	if w.m.load(bg); w.m.userOf(annTG.ID) != "" {
		t.Fatal("the old Telegram is the new ann's")
	}
}

// The Telegram a user unlinks is told: a stranger at their device would put another in its place unheard.
func TestUnlinkTold(t *testing.T) {
	w := newWorld(t)
	w.linkAs(t, "ann", annTG)
	n := len(w.bot.to(annTG.ID))
	w.do("POST", "/m/telegram/unlink", "{}", "a", core.Viewer{Name: "ann"})
	for stop := time.Now().Add(3 * time.Second); len(w.bot.to(annTG.ID)) == n; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(stop) {
			t.Fatal("not told")
		}
	}
	if l := w.bot.to(annTG.ID); !strings.Contains(l[n].Text, "отвязан") {
		t.Fatal(l[n].Text)
	}
}

// A request decided in Settings while the bot still tells the admins of it: their message is edited all the same.
func TestDecidedMeanwhile(t *testing.T) {
	w := newWorld(t)
	w.linkAs(t, "boss", bossTG)
	code, _ := w.loginLink(t, "d")
	var sending atomic.Bool
	w.bot.mu.Lock()
	w.bot.onSend = func() {
		// once the request is there, before the admins hear of it; the approval's own messages go by
		if w.m.requests[newTG.ID] != nil && sending.CompareAndSwap(false, true) {
			w.do("POST", "/m/telegram/requests/300", `{"action":"approve"}`, "x", core.Viewer{Name: "boss", Admin: true})
		}
	}
	w.bot.mu.Unlock()
	w.startFrom(newTG, code)
	if !w.bot.edited("пущен как newbie") {
		t.Fatal("the admin's message keeps its buttons")
	}
}

// One address asking without end leaves the others their logins, whether its device is the same or new each time.
func TestCodesOfOneAddress(t *testing.T) {
	for _, same := range []bool{true, false} {
		w := newWorld(t)
		got := 0
		for i := range codesPerMinute * 2 {
			dev := "d"
			if !same {
				dev += strconv.Itoa(i)
			}
			if c, _ := w.m.newCode("login", dev, "", "203.0.113.1", "", false); c != "" {
				got++
			}
		}
		if most := map[bool]int{true: codesPerIPMinute, false: codesPerIP}[same]; got != most {
			t.Fatal(same, got)
		}
		if same && len(w.m.codes) != 1 {
			t.Fatal("the refused lost the code it had")
		}
		if c, _ := w.m.newCode("login", "tv", "", "198.51.100.7", "", false); c == "" {
			t.Fatal("another address is refused", same)
		}
	}
}

// People writing without end do not keep a payment's question waiting; one person is answered in order.
func TestPreCheckoutInFlood(t *testing.T) {
	w := newWorld(t)
	SetSeller(&fakeSeller{})
	t.Cleanup(func() { seller.Store(nil) })
	w.bot.mu.Lock()
	w.bot.onSend = func() { time.Sleep(500 * time.Millisecond) }
	id := int64(0)
	for range 20 {
		for p := range int64(3) {
			id++
			from := tgUser{ID: 700 + p}
			w.bot.queue = append(w.bot.queue, tgUpdate{ID: id, Message: &tgMessage{ID: id, From: &from, Chat: tgChat{ID: from.ID, Type: "private"}, Text: "/terms"}})
		}
	}
	w.bot.mu.Unlock()
	time.Sleep(700 * time.Millisecond) // the bot is at them
	w.bot.mu.Lock()
	w.bot.queue = append(w.bot.queue, tgUpdate{ID: id + 1, PreCheckout: &tgPreCheckout{ID: "q", From: annTG, Currency: "XTR", Total: 100, Payload: "rent:1"}})
	w.bot.mu.Unlock()
	for stop := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		w.bot.mu.Lock()
		n := len(w.bot.calls)
		w.bot.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(stop) {
			t.Fatal("the payment's question waits behind everybody's messages")
		}
	}
	w.bot.mu.Lock()
	w.bot.onSend = nil
	w.bot.mu.Unlock()
}

func TestLanes(t *testing.T) {
	var l lanes
	var mu sync.Mutex
	var at, most atomic.Int32
	got := map[int64][]int{}
	for i := range 20 {
		for p := range int64(8) {
			l.add(p, func() {
				if n := at.Add(1); n > most.Load() {
					most.Store(n)
				}
				time.Sleep(time.Millisecond)
				mu.Lock()
				got[p] = append(got[p], i)
				mu.Unlock()
				at.Add(-1)
			})
		}
	}
	l.wait(context.Background())
	mu.Lock()
	defer mu.Unlock()
	for p := range int64(8) {
		if len(got[p]) != 20 {
			t.Fatal(p, got[p])
		}
		for i, x := range got[p] {
			if x != i {
				t.Fatal("out of order", got[p])
			}
		}
	}
	if m := most.Load(); m < 2 || m > laneCount {
		t.Fatal("at once:", m)
	}
}

// Telegram is the only way in of one with no password of their own: they unlink it after setting one.
func TestUnlinkNeedsPassword(t *testing.T) {
	w := newWorld(t)
	w.acc.users["ann"] = core.Account{Name: "ann", NoPass: true}
	w.m.links["ann"], w.m.byTG[501] = &link{User: "ann", TG: tgUser{ID: 501}}, "ann"
	ann := core.Viewer{Name: "ann"}
	if r := w.do("POST", "/m/telegram/unlink", "{}", "a", ann); r.Code != 409 || w.m.links["ann"] == nil {
		t.Fatalf("unlinked with no password: %d %s", r.Code, r.Body)
	}
	if r := w.do("GET", "/m/telegram/me", "", "a", ann); !strings.Contains(r.Body.String(), `"no_pass":true`) {
		t.Fatalf("me: %s", r.Body)
	}
	w.acc.users["ann"] = core.Account{Name: "ann"}
	if r := w.do("POST", "/m/telegram/unlink", "{}", "a", ann); r.Code != 200 || w.m.links["ann"] != nil {
		t.Fatalf("not unlinked with a password: %d", r.Code)
	}
}
