package telegram

// What the bot shows of what is sold, to anybody: a menu with the product, the papers and the support, each a button
// of its own; and the support itself: a person's message goes to the admins, an admin answers it with Telegram's
// «Ответить», and the answer comes back through the bot.

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// Doc: a paper the seller publishes
type Doc struct{ ID, Title, Text string }

// Shop: what the seller shows to anybody
type Shop struct {
	Site  string // the site's address ("" — not known)
	Title string // the product's name, on its button
	About string
	Docs  []Doc // on the site too: Site + "/rent/" + ID
}

func (m *Module) shop(ctx context.Context) *Shop {
	if s := theSeller(); s != nil {
		return s.Shop(ctx)
	}
	return nil
}

// Bot: the bot's username ("" — none works now)
func Bot() string {
	if m := live.Load(); m != nil {
		if on, name := m.on(); on {
			return name
		}
	}
	return ""
}

// menu: the bot's sections, a button on each row (nil — nothing is sold here)
func menu(s *Shop) [][]button {
	if s == nil {
		return nil
	}
	rows := [][]button{{{Text: s.Title, Data: "m:rent"}}}
	rows = append(rows, docRows(s)...)
	if s.Site != "" {
		rows = append(rows, []button{{Text: "Открыть сайт", URL: s.Site}})
	}
	return rows
}

func docRows(s *Shop) (rows [][]button) {
	for _, d := range s.Docs {
		rows = append(rows, []button{{Text: d.Title, Data: "m:doc:" + d.ID}})
	}
	return append(rows, []button{{Text: "Поддержка", Data: "m:help"}})
}

func (m *Module) sayRows(ctx context.Context, api *botAPI, chat int64, text string, rows [][]button) int64 {
	id, err := api.sendRows(ctx, chat, text, rows)
	if err != nil {
		m.log.Warn("telegram: send", "err", err)
	}
	return id
}

// pieces: a long text in messages Telegram takes (4096 UTF-16 units), cut between lines
func pieces(text string) (out []string) {
	const most = 4000
	cur, size := "", 0
	for _, line := range strings.SplitAfter(text, "\n") {
		n := len(utf16.Encode([]rune(line)))
		if size+n > most && cur != "" {
			out = append(out, strings.TrimSpace(cur))
			cur, size = "", 0
		}
		cur += line
		size += n
	}
	if cur = strings.TrimSpace(cur); cur != "" {
		out = append(out, cur)
	}
	return out
}

// sayLong: a long text, the buttons under its last message
func (m *Module) sayLong(ctx context.Context, api *botAPI, chat int64, text string, rows [][]button) {
	list := pieces(text)
	for i, t := range list {
		if i < len(list)-1 {
			m.sayRows(ctx, api, chat, t, nil)
		} else {
			m.sayRows(ctx, api, chat, t, rows)
		}
	}
}

// showRent: the product whole, then its plans to choose from
func (m *Module) showRent(ctx context.Context, api *botAPI, from, chat int64) {
	s := theSeller()
	if s == nil {
		return
	}
	shop := s.Shop(ctx)
	if shop != nil {
		m.sayLong(ctx, api, chat, shop.Title+"\n\n"+shop.About, nil)
	}
	words, offers := s.Offers(ctx, m.userOf(from))
	rows := offerRows(offers)
	if shop != nil {
		rows = append(rows, docRows(shop)...)
	}
	m.sayRows(ctx, api, chat, words, rows)
}

func (m *Module) showDoc(ctx context.Context, api *botAPI, chat int64, id string) {
	s := m.shop(ctx)
	if s == nil {
		m.say(ctx, api, chat, "Сейчас здесь ничего не продаётся.")
		return
	}
	for _, d := range s.Docs {
		if d.ID == id {
			var rows [][]button
			if s.Site != "" {
				rows = [][]button{{{Text: "Открыть на сайте", URL: s.Site + "/rent/" + d.ID}}}
			}
			m.sayLong(ctx, api, chat, d.Text, rows)
		}
	}
}

// menuButton: a press in the menu
func (m *Module) menuButton(ctx context.Context, api *botAPI, cb *tgCallback) {
	api.answer(ctx, cb.ID, "")
	switch act := strings.TrimPrefix(cb.Data, "m:"); {
	case act == "rent":
		m.showRent(ctx, api, cb.From.ID, cb.From.ID)
	case act == "help":
		m.askHelp(ctx, api, cb.From.ID)
	case strings.HasPrefix(act, "doc:"):
		m.showDoc(ctx, api, cb.From.ID, strings.TrimPrefix(act, "doc:"))
	}
}

// helpWait: how long after «Поддержка» a person's messages are taken for their question
const helpWait = time.Hour

func (m *Module) askHelp(ctx context.Context, api *botAPI, id int64) {
	m.mu.Lock()
	if m.helping == nil {
		m.helping = map[int64]time.Time{}
	}
	for k, t := range m.helping {
		if time.Since(t) > helpWait {
			delete(m.helping, k)
		}
	}
	m.helping[id] = time.Now()
	m.mu.Unlock()
	m.say(ctx, api, id, "Поддержка на связи. Напишите вопрос следующим сообщением, можно приложить снимок экрана. Ответ придёт сюда, в этот чат.")
}

func (m *Module) helpOpen(id int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.helping[id]
	return ok && time.Since(t) < helpWait
}

// asker: who a message in an admin's chat is from (kept by the message's id: «Ответить» names it)
type asker struct {
	ID int64 `json:"id"`
	At int64 `json:"at"`
}

// askKey: with the bot's id — another bot numbers its messages anew
func askKey(api *botAPI, chat, msg int64) string {
	return "ask/" + botID(api.token) + "/" + strconv.FormatInt(chat, 10) + "/" + strconv.FormatInt(msg, 10)
}

// askLife: how long an answer to a question finds its way
const askLife = 90 * 24 * time.Hour

func (m *Module) forgetAsks(ctx context.Context) {
	all, _ := m.store.KVPrefix(ctx, "ask/")
	for k, b := range all {
		var a asker
		if json.Unmarshal(b, &a) != nil || time.Since(time.Unix(a.At, 0)) > askLife {
			m.store.DeleteKV(ctx, k)
		}
	}
}

// help passes a question to the admins: the words (rest), or — nothing in words — the message itself (a picture)
func (m *Module) help(ctx context.Context, api *botAPI, msg *tgMessage, rest string) {
	if !m.mayAsk(msg.From.ID) {
		m.say(ctx, api, msg.Chat.ID, "Сообщений слишком много за один час. Все прежние администратор уже получил, подождите ответа.")
		return
	}
	who := msg.From.name() + ", id " + strconv.FormatInt(msg.From.ID, 10)
	if u := m.userOf(msg.From.ID); u != "" {
		who += ", пользователь " + u
	}
	head := "Вопрос в поддержку от " + who + "."
	if rest != "" {
		if r := []rune(rest); len(r) > 3000 {
			rest = string(r[:3000]) + "…"
		}
		head += "\n\n" + rest
	}
	head += "\n\nЧтобы ответить, нажмите на это сообщение → «Ответить»."
	mark, _ := json.Marshal(asker{msg.From.ID, time.Now().Unix()})
	m.mu.Lock()
	admins := m.adminChats()
	m.mu.Unlock()
	passed := false
	for _, chat := range admins {
		id := m.say(ctx, api, chat, head)
		if id == 0 {
			continue
		}
		m.store.SetKV(ctx, askKey(api, chat, id), mark)
		if rest == "" {
			id, err := api.copyTo(ctx, chat, msg.Chat.ID, msg.ID)
			if err != nil {
				m.log.Warn("telegram: a question's picture", "err", err)
				continue
			}
			m.store.SetKV(ctx, askKey(api, chat, id), mark)
		}
		passed = true
	}
	if !passed {
		m.log.Error("telegram: a question reached no admin", "from", msg.From.ID)
		m.say(ctx, api, msg.Chat.ID, "Не получилось передать вопрос. Попробуйте ещё раз через несколько минут.")
		return
	}
	m.say(ctx, api, msg.Chat.ID, "Передал в поддержку. Ответ придёт сюда. Можете дописать подробности следующим сообщением.")
}

// helpReply: an admin's «Ответить» to a question goes to who asked it; false — it is not one
func (m *Module) helpReply(ctx context.Context, api *botAPI, msg *tgMessage) bool {
	if msg.Reply == nil {
		return false
	}
	b, ok, _ := m.store.KV(ctx, askKey(api, msg.Chat.ID, msg.Reply.ID))
	var a asker
	if !ok || json.Unmarshal(b, &a) != nil || a.ID == 0 {
		return false
	}
	if acc, ok := m.acc.Get(m.userOf(msg.From.ID)); !ok || !acc.Admin {
		return false // an admin no more
	}
	rows := [][]button{{{Text: "Написать ещё", Data: "m:help"}}}
	var err error
	if t := strings.TrimSpace(msg.Text); t != "" {
		for _, p := range pieces("Ответ поддержки:\n\n" + t) {
			if _, err = api.sendRows(ctx, a.ID, p, rows); err != nil {
				break
			}
		}
	} else if _, err = api.sendRows(ctx, a.ID, "Ответ поддержки:", rows); err == nil {
		_, err = api.copyTo(ctx, a.ID, msg.Chat.ID, msg.ID)
	}
	if err != nil {
		m.say(ctx, api, msg.Chat.ID, "Ответ не доставлен: "+err.Error())
		return true
	}
	m.say(ctx, api, msg.Chat.ID, "Ответ отправлен.")
	return true
}

// commands: the list behind the chat's «Меню» button
func (m *Module) commands(ctx context.Context, api *botAPI) {
	m.cmdMu.Lock() // the last one asked for is the last one Telegram gets
	defer m.cmdMu.Unlock()
	list := []map[string]string{{"command": "start", "description": "Начало"}}
	if m.shop(ctx) != nil {
		list = append(list, map[string]string{"command": "rent", "description": "Аренда TorrServer: описание и цены"},
			map[string]string{"command": "terms", "description": "Пользовательское соглашение"},
			map[string]string{"command": "privacy", "description": "Политика конфиденциальности"},
			map[string]string{"command": "support", "description": "Поддержка"})
	}
	if err := api.call(ctx, "setMyCommands", map[string]any{"commands": list}, nil); err != nil {
		m.log.Warn("telegram: commands", "err", err)
	} else if api.frozen.Swap(false) {
		m.log.Info("telegram: the bot is not frozen any more")
	}
}
