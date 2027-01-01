package telegram

// What the bot does with what people send it: a login link's Start, a link to bind one's Telegram, the person's own
// «Да, это я» / «Это не я», an admin's buttons on a request.
//
// A Start never logs a device in by itself: a link can be sent to somebody else (somebody's own device waits on it),
// so the bot first shows the person what is about to log in — the device, its address, the time and the check code
// on its screen — and only their «Да, это я» lets it in. The same goes for binding a Telegram to an account.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"kino-go/core"
)

// code: a link to the bot made for a device (a login) or for a user (binding their Telegram); used once, lives
// codeLife
type code struct {
	token   string // the device polls by it
	kind    string // "login" | "link"
	device  string // the device that asked
	devName string // what it is, from its User-Agent: shown to the person who confirms
	ip      string
	check   string // 4 digits on the device's screen, the same in the bot's question
	created time.Time
	user    string // link: who binds; login: who the device logs in as (set when known)
	tg      int64  // the Telegram that Started it: only they answer the question
	// wait; pending (a request made); confirm (the bot asked the person); ok; rejected (by an admin); denied (the
	// person said «Это не я»); taken (link: the Telegram is somebody else's)
	state  string
	kidsOK bool // asked from a children's profile with the parents' PIN: it may replace that session
}

func random(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// checkCode: 4 random digits
func checkCode() string {
	var b [4]byte
	rand.Read(b[:])
	return fmt.Sprintf("%04d", binary.BigEndian.Uint32(b[:])%10000)
}

// live: the code is still waiting for its Start or its answer
func (x *code) live() bool { return x.state == "wait" || x.state == "pending" || x.state == "confirm" }

// gc drops codes past their life (m.mu held)
func (m *Module) gc() {
	for c, x := range m.codes {
		if time.Since(x.created) > codeLife {
			delete(m.codes, c)
		}
	}
}

// newCode makes a code for a device (a device has one live code of a kind: a new one replaces it); "" — too many
// from that address (an IPv6 one counted by its /64; those replaced count for a minute) or too many made lately in all:
// one refused to an address takes nothing from the others. With codesMax live, a code
// nobody has Started for codeIdle goes to make room; a younger one, or one somebody is answering, never does — a
// flood from many addresses is refused rather than throwing out other people's logins.
func (m *Module) newCode(kind, device, devName, ip, user string, kidsOK bool) (string, *code) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gc()
	now := time.Now()
	group := core.AddrGroup(ip)
	perIP, old := 0, []string{}
	for c, y := range m.codes {
		switch {
		case y.device == device && y.kind == kind && y.live():
			old = append(old, c)
		case core.AddrGroup(y.ip) == group:
			perIP++
		}
	}
	if w := m.madeBy[group]; perIP >= codesPerIP || w != nil && now.Sub(w.start) < time.Minute && w.n >= codesPerIPMinute {
		return "", nil
	}
	if !m.made.allow(now, codesPerMinute) {
		return "", nil
	}
	for k, w := range m.madeBy { // as many as codesPerMinute lets in
		if now.Sub(w.start) >= time.Minute {
			delete(m.madeBy, k)
		}
	}
	if m.madeBy == nil {
		m.madeBy = map[string]*window{}
	}
	if m.madeBy[group] == nil {
		m.madeBy[group] = &window{}
	}
	m.madeBy[group].allow(now, codesPerIPMinute)
	for _, c := range old {
		delete(m.codes, c)
	}
	for len(m.codes) >= codesMax {
		oldest := ""
		for c, y := range m.codes {
			if y.state == "wait" && now.Sub(y.created) > codeIdle && (oldest == "" || y.created.Before(m.codes[oldest].created)) {
				oldest = c
			}
		}
		if oldest == "" {
			return "", nil
		}
		delete(m.codes, oldest)
	}
	c := random(18) // 24 characters of A-Z a-z 0-9 _ - : what Telegram's start parameter allows
	x := &code{token: random(24), kind: kind, device: device, devName: devName, ip: ip, check: checkCode(),
		created: now, user: user, state: "wait", kidsOK: kidsOK}
	m.codes[c] = x
	return c, x
}

// window: events counted per minute (a fixed window; the module's mu held)
type window struct {
	start time.Time
	n     int
}

// allow counts one more now; false: there were most of them already this minute
func (w *window) allow(now time.Time, most int) bool {
	if now.Sub(w.start) >= time.Minute {
		w.start, w.n = now, 0
	}
	if w.n >= most {
		return false
	}
	w.n++
	return true
}

// byToken: the code a device polls (m.mu held)
func (m *Module) byToken(token string) (string, *code) {
	m.gc()
	for c, x := range m.codes {
		if x.token == token {
			return c, x
		}
	}
	return "", nil
}

// holdOne: a Telegram holds one live code at a time (m.mu held) — taking c, the others it Started go; one person
// cannot keep many devices waiting
func (m *Module) holdOne(tg int64, c string) {
	for k, y := range m.codes {
		if k != c && y.tg == tg && y.live() {
			delete(m.codes, k)
		}
	}
}

// handle: one update from Telegram
// saysPerMinute: messages and presses of one person the bot answers. The updates are taken one by one, and each
// answer is a request to Telegram: a flood from one would keep the others waiting. The rest is dropped in silence;
// payments are never counted.
const saysPerMinute = 30

// floods counts a message or a press of a person; true: too many this minute
func (m *Module) floods(id int64) bool {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.says == nil {
		m.says = map[int64]*window{}
	}
	w := m.says[id]
	if w == nil {
		if len(m.says) >= 1000 {
			for k, x := range m.says {
				if now.Sub(x.start) >= time.Minute {
					delete(m.says, k)
				}
			}
		}
		w = &window{}
		m.says[id] = w
	}
	return !w.allow(now, saysPerMinute)
}

func (m *Module) handle(ctx context.Context, api *botAPI, u tgUpdate) {
	switch {
	case u.Message != nil:
		msg := u.Message
		if msg.Chat.Type != "private" || msg.From == nil || msg.From.IsBot {
			return // groups and channels: not ours
		}
		if msg.Paid != nil {
			m.paid(ctx, api, msg)
			return
		}
		if m.floods(msg.From.ID) {
			return
		}
		text := strings.TrimSpace(msg.Text)
		if m.helpReply(ctx, api, msg) {
			return
		}
		if m.payCommand(ctx, api, msg, text) {
			return
		}
		if text == "/start" || strings.HasPrefix(text, "/start ") {
			m.start(ctx, api, *msg.From, msg.Chat.ID, strings.TrimSpace(strings.TrimPrefix(text, "/start")))
			return
		}
		if !strings.HasPrefix(text, "/") && m.helpOpen(msg.From.ID) {
			m.help(ctx, api, msg, text)
			return
		}
		m.show(ctx, api, msg.From.ID, 0, m.homeScreen)
	case u.Callback != nil:
		if m.floods(u.Callback.From.ID) {
			return
		}
		if d := u.Callback.Data; strings.HasPrefix(d, "y:") || strings.HasPrefix(d, "n:") {
			m.answer(ctx, api, u.Callback)
			return
		}
		if strings.HasPrefix(u.Callback.Data, "pay:") {
			m.payButton(ctx, api, u.Callback)
			return
		}
		if strings.HasPrefix(u.Callback.Data, "m:") {
			m.menuButton(ctx, api, u.Callback)
			return
		}
		m.button(ctx, api, u.Callback)
	case u.PreCheckout != nil:
		m.preCheckout(ctx, api, u.PreCheckout)
	}
}

func (m *Module) say(ctx context.Context, api *botAPI, chat int64, text string, buttons ...button) int64 {
	id, err := api.send(ctx, chat, text, buttons...)
	if err != nil {
		m.log.Warn("telegram: send", "err", err)
	}
	return id
}

// hello: what the bot says to a Start without a link, or to anything else (HTML)
func (m *Module) hello(id int64) string {
	m.mu.Lock()
	user := m.byTG[id]
	m.mu.Unlock()
	if user != "" {
		return "Вы вошли как <b>" + html.EscapeString(user) + "</b>.\nЧтобы войти на другом устройстве, нажмите там «Войти через Telegram»."
	}
	return "Я пока не знаю, на каком устройстве вы входите: сообщение пришло без ссылки с экрана входа.\n\n" +
		"1. Откройте сайт и нажмите «Войти через Telegram».\n" +
		"2. Нажмите там «Открыть Telegram» или наведите камеру телефона на QR-код.\n" +
		"3. Здесь, внизу чата, нажмите кнопку «Запустить» (Start). Набирать /start руками не нужно.\n\n" +
		"Ваш id в Telegram: <code>" + strconv.FormatInt(id, 10) + "</code>"
}

// question: what the bot asks (HTML) before a code takes effect (m.mu held): x is set to wait for tg's answer
func (m *Module) question(c string, x *code, tg int64, user string) (string, []button) {
	x.user, x.tg, x.state = user, tg, "confirm"
	m.holdOne(tg, c)
	dev := x.devName
	if dev == "" {
		dev = "неизвестное устройство"
	}
	esc := html.EscapeString
	what := "🔐 <b>Войти как " + esc(user) + "?</b>"
	if x.kind == "link" {
		what = "🔗 <b>Привязать этот Telegram к пользователю " + esc(user) + "?</b>"
	}
	text := what + "\n\nКод на экране: <b>" + x.check + "</b>\nУстройство: " + esc(dev) + "\nАдрес: " + esc(x.ip) +
		"\nЗапрошено: " + x.created.Format("02.01 15:04") +
		"\n\nСверьте код с экраном. Если вы не нажимали «Войти через Telegram» сами или код другой — нажмите «Это не я»."
	return text, []button{{Text: "✅ Да, это я", Data: "y:" + c, Style: "success"}, {Text: "Это не я", Data: "n:" + c, Style: "danger"}}
}

// ask sends a question
func (m *Module) ask(ctx context.Context, api *botAPI, chat int64, text string, buttons []button) {
	if _, err := api.sendHTML(ctx, chat, text, [][]button{buttons}); err != nil {
		m.log.Warn("telegram: send", "err", err)
	}
}

// start: a Start with a code — a login (a question, or a request) or binding a Telegram (a question)
func (m *Module) start(ctx context.Context, api *botAPI, from tgUser, chat int64, c string) {
	m.mu.Lock()
	m.gc()
	x := m.codes[c]
	// a code nobody Started yet, or one this very Telegram Started (a second tap on the link asks again)
	valid := c != "" && x != nil && (x.state == "wait" || x.live() && x.tg == from.ID)
	// an admin pre-linked this username to an account: bound now (it is them, by the username), without a request;
	// a device still logs in only on their «Да»
	if !valid || x.kind == "login" {
		if user, l := m.claimPre(from); l != nil {
			var text string
			var buttons []button
			if valid {
				text, buttons = m.question(c, x, from.ID, user)
			}
			m.mu.Unlock()
			m.claimed(ctx, api, l, strings.ToLower(from.Username))
			if valid {
				m.ask(ctx, api, chat, text, buttons)
			} else {
				m.say(ctx, api, chat, "Telegram привязан к пользователю "+user+". Чтобы войти, нажмите «Войти через Telegram» на устройстве.")
			}
			return
		}
	}
	if !valid {
		m.mu.Unlock()
		if c == "" {
			m.show(ctx, api, chat, 0, m.homeScreen)
		} else {
			m.say(ctx, api, chat, "Эта ссылка устарела. Нажмите «Войти через Telegram» на устройстве ещё раз.")
		}
		return
	}
	if x.kind == "link" {
		user := x.user
		if other := m.byTG[from.ID]; other != "" && other != user {
			x.state = "taken"
			m.mu.Unlock()
			m.say(ctx, api, chat, "Этот Telegram уже привязан к другому пользователю.")
			return
		}
		text, buttons := m.question(c, x, from.ID, user)
		m.mu.Unlock()
		m.ask(ctx, api, chat, text, buttons)
		return
	}
	// a login
	if user := m.byTG[from.ID]; user != "" {
		if a, ok := m.acc.Get(user); ok && !a.Kids {
			// linked by an admin with the id only, or their name changed: what Telegram says now
			var fresh *link
			if l := m.links[user]; l != nil && l.TG != from {
				l.TG = from
				fresh = l
			}
			text, buttons := m.question(c, x, from.ID, user)
			m.mu.Unlock()
			if fresh != nil {
				m.persist(ctx, []string{user}, nil, nil)
			}
			m.ask(ctx, api, chat, text, buttons)
			return
		}
	}
	if m.rejected[from.ID] != nil {
		x.state = "rejected"
		m.mu.Unlock()
		m.say(ctx, api, chat, "Администратор отклонил вашу заявку.")
		return
	}
	if q := m.requests[from.ID]; q != nil {
		// their earlier device stops waiting: one person, one waiting device
		x.tg, x.state = from.ID, "pending"
		m.holdOne(from.ID, c)
		q.code = c
		auto := m.autoNow(from.ID)
		m.mu.Unlock()
		if auto && m.letInAuto(ctx, api, from) {
			return
		}
		m.say(ctx, api, chat, "Заявка уже отправлена — ждём администратора. Как только он ответит, я напишу сюда.")
		return
	}
	if len(m.requests) >= maxRequests {
		m.mu.Unlock()
		m.say(ctx, api, chat, "Сейчас слишком много заявок. Попробуйте позже.")
		return
	}
	q := &request{TG: from, At: time.Now().Unix(), code: c}
	m.requests[from.ID] = q
	x.tg, x.state = from.ID, "pending"
	m.holdOne(from.ID, c)
	admins := m.adminChats()
	auto := m.autoNow(from.ID)
	m.mu.Unlock()
	m.log.Info("telegram: a request to come in", "tg", from.ID)
	if auto && m.letInAuto(ctx, api, from) {
		return
	}
	m.sayRows(ctx, api, chat, "Заявка отправлена. Как только администратор её одобрит, я напишу сюда.", m.menu(ctx))
	text := "Заявка на вход: " + from.name() + "."
	id := strconv.FormatInt(from.ID, 10)
	notes := []note{}
	for _, a := range admins {
		if msg := m.say(ctx, api, a, text, button{Text: "✅ Пустить", Data: "ok:" + id, Style: "success"}, button{Text: "Отклонить", Data: "no:" + id, Style: "danger"}); msg != 0 {
			notes = append(notes, note{Chat: a, Msg: msg})
		}
	}
	m.mu.Lock()
	q.Notes = notes
	done := q.done
	m.mu.Unlock()
	if done != "" { // decided in Settings while the admins were being told
		for _, n := range notes {
			api.edit(ctx, n.Chat, n.Msg, done)
		}
	}
	m.persist(ctx, nil, nil, []int64{from.ID})
}

// autoNow: a person asking now is let in without an admin (m.mu held); it counts them. Above autoPerHour — no: a
// flood of new Telegrams waits for an admin. Once per Telegram: one whose account was removed, or who unlinked to
// get another, asks an admin
func (m *Module) autoNow(id int64) bool {
	if !m.set.Auto || m.autoOnce[id] {
		return false
	}
	now := time.Now()
	for len(m.autoed) > 0 && now.Sub(m.autoed[0]) >= time.Hour {
		m.autoed = m.autoed[1:]
	}
	if len(m.autoed) >= autoPerHour {
		return false
	}
	m.autoed = append(m.autoed, now)
	return true
}

// letInAuto lets a request just made in, and tells the admins; false: it could not be — the request waits for an
// admin as usual
func (m *Module) letInAuto(ctx context.Context, api *botAPI, from tgUser) bool {
	if _, err := m.approve(ctx, from.ID, ""); err != nil {
		m.log.Warn("telegram: not let in by itself", "tg", from.ID, "err", err)
		return false
	}
	m.store.SetKV(ctx, "auto/"+idKey(from.ID), []byte("1"))
	m.mu.Lock()
	m.autoOnce[from.ID] = true
	user, admins := m.byTG[from.ID], m.adminChats()
	m.mu.Unlock()
	for _, a := range admins {
		m.say(ctx, api, a, "Новый пользователь: "+from.name()+" — пущен как "+user+" автоматически.")
	}
	return true
}

// answer: the person's «Да, это я» (y:<code>) or «Это не я» (n:<code>) — only the Telegram that Started the code,
// while it lives
func (m *Module) answer(ctx context.Context, api *botAPI, cb *tgCallback) {
	yes, c := cb.Data[0] == 'y', cb.Data[2:]
	done := func(notice, text string) {
		api.answer(ctx, cb.ID, notice)
		if cb.Message != nil && text != "" {
			api.edit(ctx, cb.Message.Chat.ID, cb.Message.ID, text)
		}
	}
	m.mu.Lock()
	m.gc()
	x := m.codes[c]
	if x == nil || x.state != "confirm" || x.tg != cb.From.ID {
		m.mu.Unlock()
		if x != nil && x.tg != cb.From.ID {
			done("Это не ваш вход", "")
			return
		}
		done("Ссылка устарела", "Ссылка устарела: нажмите «Войти через Telegram» на устройстве ещё раз.")
		return
	}
	user := x.user
	if !yes {
		x.state = "denied"
		m.mu.Unlock()
		m.log.Warn("telegram: turned down by its Telegram", "kind", x.kind, "user", user, "ip", x.ip)
		done("Отклонено", "Отклонено: устройство не вошло. Код больше не действует.")
		return
	}
	if x.kind == "link" {
		if a, ok := m.acc.Get(user); !ok || a.Kids { // removed or renamed since: a later user of the name is another
			x.state = "denied"
			m.mu.Unlock()
			done("", "Пользователя "+user+" больше нет: Telegram не привязан.")
			return
		}
		if other := m.byTG[cb.From.ID]; other != "" && other != user {
			x.state = "taken"
			m.mu.Unlock()
			done("", "Этот Telegram уже привязан к другому пользователю.")
			return
		}
		if q := m.requests[cb.From.ID]; q != nil && q.busy {
			m.mu.Unlock()
			done("Заявку сейчас решают — попробуйте через минуту", "")
			return
		}
		was := int64(0)
		if old := m.links[user]; old != nil {
			delete(m.byTG, old.TG.ID)
			if old.TG.ID != cb.From.ID {
				was = old.TG.ID
			}
		}
		l := &link{User: user, TG: cb.From, At: time.Now().Unix()}
		m.links[user], m.byTG[cb.From.ID] = l, user
		x.state = "ok"
		delete(m.requests, cb.From.ID) // a request of theirs is moot now
		pre := ""
		if p := m.preOf(user); p != nil { // the user's own pre-link is moot too
			delete(m.pre, p.Username)
			pre = p.Username
		}
		m.mu.Unlock()
		m.persist(ctx, []string{user}, []string{pre}, []int64{cb.From.ID})
		m.log.Info("telegram: linked", "user", user)
		done("Привязан", "Telegram привязан к пользователю "+user+".")
		if was != 0 {
			m.say(ctx, api, was, "К пользователю "+user+" привязан другой Telegram: "+cb.From.name()+". Через этот войти больше нельзя.\n\n"+
				"Если это сделали не вы, смените пароль и привяжите свой Telegram заново: Настройки → Telegram.")
		}
		return
	}
	// a login: still theirs, still a user who may log in so
	a, ok := m.acc.Get(user)
	if m.byTG[cb.From.ID] != user || !ok || a.Kids {
		x.state = "denied"
		m.mu.Unlock()
		done("", "Этот Telegram больше не привязан к "+user+": вход не выполнен.")
		return
	}
	x.state = "ok"
	m.mu.Unlock()
	m.log.Info("telegram: login confirmed", "user", user, "ip", x.ip)
	done("Вход подтверждён", "Вход подтверждён: вы — "+user+". Вернитесь к устройству.")
}

// adminChats: the private chats of the admins who linked their Telegram (m.mu held)
func (m *Module) adminChats() []int64 {
	out := []int64{}
	for user, l := range m.links {
		if a, ok := m.acc.Get(user); ok && a.Admin {
			out = append(out, l.TG.ID)
		}
	}
	return out
}

// button: an admin's answer to a request, from the bot
func (m *Module) button(ctx context.Context, api *botAPI, cb *tgCallback) {
	m.mu.Lock()
	admin := m.byTG[cb.From.ID]
	m.mu.Unlock()
	a, ok := m.acc.Get(admin)
	if admin == "" || !ok || !a.Admin {
		api.answer(ctx, cb.ID, "Только для администраторов")
		return
	}
	act, idS, _ := strings.Cut(cb.Data, ":")
	id, err := strconv.ParseInt(idS, 10, 64)
	if err != nil || (act != "ok" && act != "no") {
		api.answer(ctx, cb.ID, "")
		return
	}
	var res string
	if act == "ok" {
		res, err = m.approve(ctx, id, admin)
	} else {
		res, err = m.reject(ctx, id, admin)
	}
	if err != nil {
		api.answer(ctx, cb.ID, err.Error())
		if cb.Message != nil {
			api.edit(ctx, cb.Message.Chat.ID, cb.Message.ID, cb.Message.Text+"\n\n"+err.Error())
		}
		return
	}
	api.answer(ctx, cb.ID, res)
}

// decided edits the admins' messages about a request (its buttons go)
func (m *Module) decided(ctx context.Context, q *request, text string) {
	m.mu.Lock()
	api := m.api
	q.done = text
	notes := q.Notes
	m.mu.Unlock()
	if api == nil {
		return
	}
	for _, n := range notes {
		api.edit(ctx, n.Chat, n.Msg, text)
	}
}

// notify writes to a person, when the bot works
func (m *Module) notify(ctx context.Context, chat int64, text string, buttons ...button) {
	m.mu.Lock()
	api := m.api
	m.mu.Unlock()
	if api != nil {
		m.say(ctx, api, chat, text, buttons...)
	}
}

// askOf: a question, when the bot works
func (m *Module) askOf(ctx context.Context, chat int64, text string, buttons []button) {
	m.mu.Lock()
	api := m.api
	m.mu.Unlock()
	if api != nil {
		m.ask(ctx, api, chat, text, buttons)
	}
}

// letIn: a request answered by a link of that Telegram to user (m.mu held) — the device that waits with it gets
// the question; its text and buttons ("" — no device waits)
func (m *Module) letIn(q *request, user string) (string, []button) {
	m.gc()
	if x := m.codes[q.code]; q.code != "" && x != nil && x.state == "pending" && x.kind == "login" {
		return m.question(q.code, x, q.TG.ID, user)
	}
	return "", nil
}

// errBusy: an admin is letting that request in this very moment
var errBusy = fmt.Errorf("заявку сейчас одобряют — попробуйте через минуту")

// approve lets a request in: a new regular user linked to that Telegram; its device, if it still waits, is asked
// about in the bot. The request is marked busy while the user is made: a second approve, a reject, an admin's link
// of that id wait it out, so one request never makes two users. by: the admin, "" — nobody (settings.Auto).
func (m *Module) approve(ctx context.Context, id int64, by string) (string, error) {
	m.mu.Lock()
	q := m.requests[id]
	if q == nil {
		m.mu.Unlock()
		return "", fmt.Errorf("заявки уже нет")
	}
	if q.busy {
		m.mu.Unlock()
		return "", errBusy
	}
	q.busy = true
	m.mu.Unlock()
	wanted := q.TG.Username
	if wanted == "" {
		wanted = strings.TrimSpace(q.TG.First + " " + q.TG.Last)
	}
	user, err := m.acc.Create(ctx, wanted)
	m.mu.Lock()
	if err != nil {
		q.busy = false
		m.mu.Unlock()
		return "", err
	}
	if m.requests[id] != q || m.byTG[id] != "" {
		// lost to something that did not wait: the user made goes back
		q.busy = false
		m.mu.Unlock()
		m.acc.Discard(ctx, user)
		return "", fmt.Errorf("заявки уже нет")
	}
	l := &link{User: user, TG: q.TG, At: time.Now().Unix()}
	delete(m.requests, id)
	m.links[user], m.byTG[id] = l, user
	text, buttons := m.letIn(q, user)
	m.mu.Unlock()
	m.persist(ctx, []string{user}, nil, []int64{id})
	m.log.Info("telegram: request let in", "user", user, "by", by)
	done := "Заявка одобрена: вы — "
	if by == "" {
		by, done = "автоматически", "Аккаунт создан: вы — "
	}
	m.decided(ctx, q, "Заявка: "+q.TG.name()+" — пущен как "+user+" ("+by+").")
	if text != "" {
		m.notify(ctx, id, done+user+".")
		m.askOf(ctx, id, text, buttons)
	} else {
		m.notify(ctx, id, done+user+". Нажмите «Войти через Telegram» на устройстве ещё раз.")
	}
	return "Пущен как " + user, nil
}

// reject turns a request down: that person's Start no longer bothers the admins (until an admin clears the mark)
func (m *Module) reject(ctx context.Context, id int64, by string) (string, error) {
	m.mu.Lock()
	q := m.requests[id]
	if q == nil {
		m.mu.Unlock()
		return "", fmt.Errorf("заявки уже нет")
	}
	if q.busy {
		m.mu.Unlock()
		return "", errBusy
	}
	delete(m.requests, id)
	x := &rejectedMark{TG: q.TG, At: time.Now().Unix(), By: by}
	m.rejected[id] = x
	m.gc()
	if c := m.codes[q.code]; q.code != "" && c != nil && c.state == "pending" {
		c.state = "rejected"
	}
	m.mu.Unlock()
	m.persist(ctx, nil, nil, []int64{id})
	m.log.Info("telegram: request turned down", "tg", id, "by", by)
	m.decided(ctx, q, "Заявка: "+q.TG.name()+" — отклонена ("+by+").")
	m.notify(ctx, id, "Администратор отклонил вашу заявку.")
	return "Отклонена", nil
}

// clear forgets a turned-down request: that person may ask again
func (m *Module) clear(ctx context.Context, id int64) error {
	m.mu.Lock()
	x := m.rejected[id]
	delete(m.rejected, id)
	m.mu.Unlock()
	if x == nil {
		return fmt.Errorf("нет такой отклонённой заявки")
	}
	m.persist(ctx, nil, nil, []int64{id})
	return nil
}
