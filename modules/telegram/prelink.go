package telegram

// An admin links an existing account to a Telegram they know (Settings → Администрирование → Пользователи → a user → Telegram): by its
// numeric id at once, or by its @username in advance — a pre-link. Whoever with that username Starts the bot first is
// bound to the account by their id (usernames change; the id does not) and logs in without a request; the admins hear
// of it in the bot.

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// prelink: a Telegram username waiting for its first Start, for an account
type prelink struct {
	User     string `json:"user"`
	Username string `json:"username"` // lower case, no @
	By       string `json:"by"`
	At       int64  `json:"at"`
}

// normUsername: a Telegram username as an admin typed it ("@Name", "name", "https://t.me/name") — lower case, no @;
// false when it cannot be one (5–32 of a-z, 0-9, _)
func normUsername(s string) (string, bool) {
	s = strings.TrimSpace(s)
	for _, p := range []string{"https://t.me/", "http://t.me/", "t.me/", "@"} {
		s = strings.TrimPrefix(s, p)
	}
	s = strings.ToLower(s)
	if len(s) < 5 || len(s) > 32 {
		return "", false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return "", false
		}
	}
	return s, true
}

func (m *Module) savePre(ctx context.Context, p *prelink) {
	b, _ := json.Marshal(p)
	m.store.SetKV(ctx, "prelink/"+p.Username, b)
}

// preOf: the user's pre-link (m.mu held)
func (m *Module) preOf(user string) *prelink {
	for _, p := range m.pre {
		if p.User == user {
			return p
		}
	}
	return nil
}

// setTelegram: an admin's «Telegram» of a user — a numeric id (linked now), an @username (a pre-link), "" (neither).
// Whatever the user had is replaced.
func (m *Module) setTelegram(ctx context.Context, user, value, by string) error {
	a, ok := m.acc.Get(user)
	if !ok {
		return fmt.Errorf("нет такого пользователя")
	}
	if a.Kids {
		return fmt.Errorf("детскому профилю Telegram не привязывается")
	}
	value = strings.TrimSpace(value)
	var id int64
	var uname string
	if value != "" {
		if n, err := strconv.ParseInt(value, 10, 64); err == nil {
			if n <= 0 {
				return fmt.Errorf("id Telegram — положительное число")
			}
			id = n
		} else if u, ok := normUsername(value); ok {
			uname = u
		} else {
			return fmt.Errorf("нужен числовой id Telegram или @username (5–32 латинских букв, цифр, _)")
		}
	}
	m.mu.Lock()
	switch {
	case id != 0:
		if other := m.byTG[id]; other != "" && other != user {
			m.mu.Unlock()
			return fmt.Errorf("Telegram %d уже привязан к пользователю %s", id, other)
		}
	case uname != "":
		if p := m.pre[uname]; p != nil && p.User != user {
			m.mu.Unlock()
			return fmt.Errorf("@%s уже ждёт первого входа как %s", uname, p.User)
		}
		for u, l := range m.links {
			if u != user && strings.EqualFold(l.TG.Username, uname) {
				m.mu.Unlock()
				return fmt.Errorf("@%s уже привязан к пользователю %s", uname, u)
			}
		}
	}
	// what the user had goes (a link kept when it is the very Telegram given)
	dropLink, dropPre := false, ""
	if l := m.links[user]; l != nil && (id == 0 || l.TG.ID != id) && (uname == "" || !strings.EqualFold(l.TG.Username, uname)) {
		delete(m.links, user)
		delete(m.byTG, l.TG.ID)
		dropLink = true
	}
	if p := m.preOf(user); p != nil && p.Username != uname {
		delete(m.pre, p.Username)
		dropPre = p.Username
	}
	var newLink *link
	var newPre *prelink
	var q *request
	waiting := false
	switch {
	case id != 0 && m.links[user] == nil:
		tg := tgUser{ID: id}
		if q = m.requests[id]; q != nil { // they asked already: their request is answered by this
			tg = q.TG
			delete(m.requests, id)
			m.gc()
			if x := m.codes[q.code]; q.code != "" && x != nil && x.state == "pending" {
				x.user, x.state = user, "ok"
				waiting = true
			}
		} else if x := m.rejected[id]; x != nil {
			tg = x.TG
		}
		delete(m.rejected, id)
		newLink = &link{User: user, TG: tg, At: time.Now().Unix()}
		m.links[user], m.byTG[id] = newLink, user
	case uname != "" && m.links[user] == nil && m.pre[uname] == nil:
		newPre = &prelink{User: user, Username: uname, By: by, At: time.Now().Unix()}
		m.pre[uname] = newPre
	}
	m.mu.Unlock()

	if dropLink {
		m.store.DeleteKV(ctx, "link/"+user)
	}
	if dropPre != "" {
		m.store.DeleteKV(ctx, "prelink/"+dropPre)
	}
	if newPre != nil {
		m.savePre(ctx, newPre)
	}
	if newLink != nil {
		m.saveLink(ctx, newLink)
		m.store.DeleteKV(ctx, "rejected/"+idKey(id))
		if q != nil {
			m.store.DeleteKV(ctx, "request/"+idKey(id))
			m.decided(ctx, q, "Заявка: "+q.TG.name()+" — привязан к "+user+" ("+by+").")
			text := "Telegram привязан к пользователю " + user + "."
			if waiting {
				text += " Устройство сейчас войдёт само."
			}
			m.notify(ctx, id, text)
		}
	}
	m.log.Info("telegram: set by admin", "user", user, "id", id != 0, "username", uname != "", "by", by)
	return nil
}

// claimPre binds a Telegram whose username an admin pre-linked (m.mu held): the user, "" when none
func (m *Module) claimPre(ctx context.Context, from tgUser) (string, *link) {
	if from.Username == "" || m.byTG[from.ID] != "" {
		return "", nil
	}
	p := m.pre[strings.ToLower(from.Username)]
	if p == nil || m.links[p.User] != nil {
		return "", nil
	}
	if a, ok := m.acc.Get(p.User); !ok || a.Kids {
		return "", nil
	}
	delete(m.pre, p.Username)
	delete(m.requests, from.ID)
	delete(m.rejected, from.ID)
	l := &link{User: p.User, TG: from, At: time.Now().Unix()}
	m.links[p.User], m.byTG[from.ID] = l, p.User
	return p.User, l
}

// claimed stores a claimed pre-link (m.mu not held) and tells the admins
func (m *Module) claimed(ctx context.Context, api *botAPI, l *link, uname string, loggedIn bool) {
	m.saveLink(ctx, l)
	m.store.DeleteKV(ctx, "prelink/"+uname)
	m.store.DeleteKV(ctx, "request/"+idKey(l.TG.ID))
	m.store.DeleteKV(ctx, "rejected/"+idKey(l.TG.ID))
	m.log.Info("telegram: pre-link claimed", "user", l.User)
	text := l.User + " привязал Telegram: " + l.TG.name() + "."
	if loggedIn {
		text = l.User + " вошёл через Telegram: " + l.TG.name() + "."
	}
	m.mu.Lock()
	admins := m.adminChats()
	m.mu.Unlock()
	for _, a := range admins {
		if a != l.TG.ID {
			m.say(ctx, api, a, text)
		}
	}
}
