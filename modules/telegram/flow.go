package telegram

// What the bot does with what people send it: a login link's Start (log in, or ask to come in), a link to bind one's
// Telegram, an admin's buttons on a request.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// code: a link to the bot made for a device (a login) or for a user (binding their Telegram); used once, lives
// codeLife
type code struct {
	token   string // the device polls by it
	kind    string // "login" | "link"
	device  string // the device that asked
	ip      string
	created time.Time
	user    string // link: who binds; login: who the device logs in as (set when known)
	state   string // wait, pending (a request made), rejected, ok, taken (link: the Telegram is somebody else's)
	kidsOK  bool   // asked from a children's profile with the parents' PIN: it may replace that session
}

func random(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// gc drops codes past their life (m.mu held)
func (m *Module) gc() {
	for c, x := range m.codes {
		if time.Since(x.created) > codeLife {
			delete(m.codes, c)
		}
	}
}

// newCode makes a code for a device (a device has one live code of a kind: a new one replaces it); "" — too many
func (m *Module) newCode(kind, device, ip, user string, kidsOK bool) (string, *code) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gc()
	perIP := 0
	for c, y := range m.codes {
		switch {
		case y.device == device && y.kind == kind && (y.state == "wait" || y.state == "pending"):
			delete(m.codes, c)
		case y.ip == ip:
			perIP++
		}
	}
	if perIP >= codesPerIP || len(m.codes) >= codesMax {
		return "", nil
	}
	c := random(18) // 24 characters of A-Z a-z 0-9 _ - : what Telegram's start parameter allows
	x := &code{token: random(24), kind: kind, device: device, ip: ip, created: time.Now(), user: user, state: "wait", kidsOK: kidsOK}
	m.codes[c] = x
	return c, x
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

// handle: one update from Telegram
func (m *Module) handle(ctx context.Context, api *botAPI, u tgUpdate) {
	switch {
	case u.Message != nil:
		msg := u.Message
		if msg.Chat.Type != "private" || msg.From == nil || msg.From.IsBot {
			return // groups and channels: not ours
		}
		text := strings.TrimSpace(msg.Text)
		if text == "/start" || strings.HasPrefix(text, "/start ") {
			m.start(ctx, api, *msg.From, msg.Chat.ID, strings.TrimSpace(strings.TrimPrefix(text, "/start")))
			return
		}
		m.say(ctx, api, msg.Chat.ID, m.hello(msg.From.ID))
	case u.Callback != nil:
		m.button(ctx, api, u.Callback)
	}
}

func (m *Module) say(ctx context.Context, api *botAPI, chat int64, text string, buttons ...button) int64 {
	id, err := api.send(ctx, chat, text, buttons...)
	if err != nil {
		m.log.Warn("telegram: send", "err", err)
	}
	return id
}

// hello: what the bot says to a Start without a link, or to anything else
func (m *Module) hello(id int64) string {
	m.mu.Lock()
	user := m.byTG[id]
	m.mu.Unlock()
	if user != "" {
		return "Вы — " + user + ". Чтобы войти на устройстве, нажмите там «Войти через Telegram»."
	}
	return "Чтобы войти, откройте сервер и нажмите «Войти через Telegram» на экране входа. Ваш id в Telegram: " +
		strconv.FormatInt(id, 10) + "."
}

// start: a Start with a code — a login (log in, or a request) or binding a Telegram
func (m *Module) start(ctx context.Context, api *botAPI, from tgUser, chat int64, c string) {
	m.mu.Lock()
	m.gc()
	x := m.codes[c]
	valid := c != "" && x != nil && (x.state == "wait" || x.state == "pending")
	// an admin pre-linked this username to an account: bound now, and in without a request
	if !valid || x.kind == "login" {
		if user, l := m.claimPre(ctx, from); l != nil {
			if valid {
				x.user, x.state = user, "ok"
			}
			m.mu.Unlock()
			m.claimed(ctx, api, l, strings.ToLower(from.Username), valid)
			if valid {
				m.say(ctx, api, chat, "Вход выполнен: вы — "+user+". Вернитесь к устройству.")
			} else {
				m.say(ctx, api, chat, "Telegram привязан к пользователю "+user+". Чтобы войти, нажмите «Войти через Telegram» на устройстве.")
			}
			return
		}
	}
	if !valid {
		m.mu.Unlock()
		if c == "" {
			m.say(ctx, api, chat, m.hello(from.ID))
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
		if old := m.links[user]; old != nil {
			delete(m.byTG, old.TG.ID)
		}
		l := &link{User: user, TG: from, At: time.Now().Unix()}
		m.links[user], m.byTG[from.ID] = l, user
		x.state = "ok"
		delete(m.requests, from.ID) // a request of theirs is moot now
		pre := ""
		if p := m.preOf(user); p != nil { // the user's own pre-link is moot too
			delete(m.pre, p.Username)
			pre = p.Username
		}
		m.mu.Unlock()
		if pre != "" {
			m.store.DeleteKV(ctx, "prelink/"+pre)
		}
		m.saveLink(ctx, l)
		m.store.DeleteKV(ctx, "request/"+idKey(from.ID))
		m.log.Info("telegram: linked", "user", user)
		m.say(ctx, api, chat, "Telegram привязан к пользователю "+user+".")
		return
	}
	// a login
	if user := m.byTG[from.ID]; user != "" {
		if a, ok := m.acc.Get(user); ok && !a.Kids {
			x.user, x.state = user, "ok"
			// linked by an admin with the id only, or their name changed: what Telegram says now
			var fresh *link
			if l := m.links[user]; l != nil && l.TG != from {
				l.TG = from
				fresh = l
			}
			m.mu.Unlock()
			if fresh != nil {
				m.saveLink(ctx, fresh)
			}
			m.say(ctx, api, chat, "Вход выполнен: вы — "+user+". Вернитесь к устройству.")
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
		q.code, x.state = c, "pending"
		m.mu.Unlock()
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
	x.state = "pending"
	admins := m.adminChats()
	m.mu.Unlock()
	m.log.Info("telegram: a request to come in", "tg", from.ID)
	m.say(ctx, api, chat, "Заявка отправлена. Как только администратор её одобрит, я напишу сюда.")
	text := "Заявка на вход: " + from.name() + "."
	id := strconv.FormatInt(from.ID, 10)
	notes := []note{}
	for _, a := range admins {
		if msg := m.say(ctx, api, a, text, button{Text: "Пустить", Data: "ok:" + id}, button{Text: "Отклонить", Data: "no:" + id}); msg != 0 {
			notes = append(notes, note{Chat: a, Msg: msg})
		}
	}
	m.mu.Lock()
	q.Notes = notes
	still := m.requests[from.ID] == q
	m.mu.Unlock()
	if still {
		m.saveRequest(ctx, q)
	}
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
	m.mu.Unlock()
	if api == nil {
		return
	}
	for _, n := range q.Notes {
		api.edit(ctx, n.Chat, n.Msg, text)
	}
}

// notify writes to a person, when the bot works
func (m *Module) notify(ctx context.Context, chat int64, text string) {
	m.mu.Lock()
	api := m.api
	m.mu.Unlock()
	if api != nil {
		m.say(ctx, api, chat, text)
	}
}

// approve lets a request in: a new regular user linked to that Telegram; its device logs in if it still waits
func (m *Module) approve(ctx context.Context, id int64, by string) (string, error) {
	m.mu.Lock()
	q := m.requests[id]
	m.mu.Unlock()
	if q == nil {
		return "", fmt.Errorf("заявки уже нет")
	}
	wanted := q.TG.Username
	if wanted == "" {
		wanted = strings.TrimSpace(q.TG.First + " " + q.TG.Last)
	}
	user, err := m.acc.Create(ctx, wanted)
	if err != nil {
		return "", err
	}
	l := &link{User: user, TG: q.TG, At: time.Now().Unix()}
	m.mu.Lock()
	delete(m.requests, id)
	m.links[user], m.byTG[id] = l, user
	m.gc()
	waiting := false
	if x := m.codes[q.code]; q.code != "" && x != nil && x.state == "pending" {
		x.user, x.state = user, "ok"
		waiting = true
	}
	m.mu.Unlock()
	m.saveLink(ctx, l)
	m.store.DeleteKV(ctx, "request/"+idKey(id))
	m.log.Info("telegram: request let in", "user", user, "by", by)
	m.decided(ctx, q, "Заявка: "+q.TG.name()+" — пущен как "+user+" ("+by+").")
	text := "Заявка одобрена: вы — " + user + "."
	if waiting {
		text += " Устройство сейчас войдёт само."
	} else {
		text += " Нажмите «Войти через Telegram» на устройстве ещё раз."
	}
	m.notify(ctx, id, text)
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
	delete(m.requests, id)
	x := &rejectedMark{TG: q.TG, At: time.Now().Unix(), By: by}
	m.rejected[id] = x
	m.gc()
	if c := m.codes[q.code]; q.code != "" && c != nil && c.state == "pending" {
		c.state = "rejected"
	}
	m.mu.Unlock()
	m.saveRejected(ctx, x)
	m.store.DeleteKV(ctx, "request/"+idKey(id))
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
	m.store.DeleteKV(ctx, "rejected/"+idKey(id))
	return nil
}
