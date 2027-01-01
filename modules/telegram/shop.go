package telegram

// What the bot shows of what is sold, to anybody: a menu with the product, the papers and the support, each a button
// of its own; and the support itself: a person's message goes to the admins, an admin answers it with Telegram's
// «Ответить», and the answer comes back through the bot.

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"kino-go/modules/web"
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

// screen: a page of the bot's menu: the words under the picture (HTML) and the buttons
type screen func(ctx context.Context, id int64) (string, [][]button)

// show: a screen in the place of message msg, or (0, or it cannot be changed) as a new message
func (m *Module) show(ctx context.Context, api *botAPI, id, msg int64, page screen) {
	text, rows := page(ctx, id)
	if msg != 0 {
		err := api.caption(ctx, id, msg, text, rows)
		if err == nil || strings.Contains(err.Error(), "not modified") {
			return
		}
		if !errors.Is(err, ErrRefused) {
			m.log.Warn("telegram: a screen", "err", err)
			return
		}
	}
	err := api.cover(ctx, id, text, rows)
	if err != nil { // without the picture then
		_, err = api.sendHTML(ctx, id, text, rows)
	}
	if err != nil {
		m.log.Warn("telegram: a screen", "err", err)
	}
}

// menu: where to go from the chat (nil — nowhere)
func (m *Module) menu(ctx context.Context) (rows [][]button) {
	site := m.site(ctx)
	if u := m.appURL(ctx); u != "" {
		rows = append(rows, []button{{Text: "🚀 Открыть приложение", App: &webApp{u}, Style: "success"}})
	}
	if m.shop(ctx) != nil {
		rows = append(rows, []button{{Text: "🧲 Аренда", Data: "m:rent"}, {Text: "💬 Поддержка", Data: "m:help"}})
	}
	if site != "" {
		rows = append(rows, []button{{Text: "🎬 Сайт", URL: site}, {Text: "📺 Приложения", URL: site + "/apps"}})
	}
	return rows
}

// docName: a paper on half a row
var docName = map[string]string{"terms": "📄 Соглашение", "privacy": "🔒 Политика"}

func (m *Module) homeScreen(ctx context.Context, id int64) (string, [][]button) {
	name, _ := web.Shown()
	return "<b>" + html.EscapeString(name) + "</b>\n\n" + m.hello(id), m.menu(ctx)
}

func (m *Module) rentScreen(ctx context.Context, id int64) (string, [][]button) {
	back := []button{{Text: "‹ Назад", Data: "m:home"}, {Text: "💬 Поддержка", Data: "m:help"}}
	s := theSeller()
	if s == nil {
		return "Сейчас здесь ничего не продаётся.", [][]button{back[:1]}
	}
	user, shop := m.userOf(id), s.Shop(ctx)
	words, offers := s.Offers(ctx, user)
	text, site := "", false
	if shop != nil {
		text = "🧲 <b>" + html.EscapeString(shop.Title) + "</b>\n\n"
	}
	if w := s.Window(ctx, user); w != nil {
		for _, p := range w.Plans {
			cost := []string{}
			if p.Price != "" {
				cost = append(cost, p.Price)
			}
			if p.Stars > 0 {
				cost = append(cost, strconv.Itoa(p.Stars)+" ⭐")
			}
			if len(cost) > 0 {
				text += p.Period + " — <b>" + strings.Join(cost, " или ") + "</b>\n"
			}
			site = site || p.Pay != ""
		}
		if len(w.Plans) > 0 {
			text += "\n"
		}
	}
	rows := offerRows(offers)
	if shop != nil {
		if site && shop.Site != "" {
			rows = append(rows, []button{{Text: "💳 Оплатить на сайте", URL: shop.Site + "/rent", Style: "success"}})
		}
		rows = append(rows, []button{{Text: "📖 Подробнее", Data: "m:about"}})
		papers := []button{}
		for _, d := range shop.Docs {
			t := docName[d.ID]
			if t == "" {
				t = d.Title
			}
			papers = append(papers, button{Text: t, Data: "m:doc:" + d.ID})
		}
		if len(papers) > 0 {
			rows = append(rows, papers)
		}
	}
	return text + html.EscapeString(words), append(rows, back)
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

// showAbout: the product whole, in words
func (m *Module) showAbout(ctx context.Context, api *botAPI, chat int64) {
	if s := m.shop(ctx); s != nil {
		m.sayLong(ctx, api, chat, s.Title+"\n\n"+s.About, [][]button{{{Text: "🧲 Цены", Data: "m:rent"}, {Text: "💬 Поддержка", Data: "m:help"}}})
	}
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
				rows = [][]button{{{Text: "🌐 Открыть на сайте", URL: s.Site + "/rent/" + d.ID}}}
			}
			m.sayLong(ctx, api, chat, d.Text, rows)
		}
	}
}

// menuButton: a press in the menu
func (m *Module) menuButton(ctx context.Context, api *botAPI, cb *tgCallback) {
	api.answer(ctx, cb.ID, "")
	msg := int64(0)
	if cb.Message != nil && cb.Message.Chat.ID == cb.From.ID {
		msg = cb.Message.ID
	}
	switch act := strings.TrimPrefix(cb.Data, "m:"); {
	case act == "home":
		m.show(ctx, api, cb.From.ID, msg, m.homeScreen)
	case act == "rent":
		m.show(ctx, api, cb.From.ID, msg, m.rentScreen)
	case act == "about":
		m.showAbout(ctx, api, cb.From.ID)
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
	if _, err := api.sendHTML(ctx, id, "💬 <b>Поддержка на связи</b>\n\nНапишите вопрос следующим сообщением, можно приложить снимок экрана. Ответ придёт сюда, в этот чат.\n\n"+
		"Если вопрос об оплате, укажите дату и сумму. Пароли и коды входа не присылайте.", nil); err != nil {
		m.log.Warn("telegram: send", "err", err)
	}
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
	rows := [][]button{{{Text: "💬 Написать ещё", Data: "m:help"}}}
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
	err := api.call(ctx, "setMyCommands", map[string]any{"commands": list}, nil)
	if err != nil {
		m.log.Warn("telegram: commands", "err", err)
		return
	}
	if api.frozen.Swap(false) {
		m.log.Info("telegram: the bot is not frozen any more")
	}
	// the button left of the message's field: the mini app, or the commands
	door := map[string]any{"type": "commands"}
	if u := m.appURL(ctx); u != "" {
		door = map[string]any{"type": "web_app", "text": "Открыть", "web_app": webApp{u}}
	}
	if err := api.call(ctx, "setChatMenuButton", map[string]any{"menu_button": door}, nil); err != nil {
		m.log.Warn("telegram: the menu's button", "err", err)
	}
	m.describe(ctx, api)
}

// describe: the bot's words of itself, when its owner gave it none
func (m *Module) describe(ctx context.Context, api *botAPI) {
	name, _ := web.Shown()
	does := "вход без пароля"
	if m.shop(ctx) != nil {
		does += ", аренда TorrServer и поддержка"
	}
	for _, x := range []struct{ of, field, text string }{
		{"MyShortDescription", "short_description", name + ": " + does},
		{"MyDescription", "description", "Бот " + name + ": " + does + ".\n\nНажмите «Запустить», чтобы начать."},
	} {
		var has map[string]string
		if err := api.call(ctx, "get"+x.of, map[string]any{}, &has); err != nil || has[x.field] != "" {
			continue
		}
		if err := api.call(ctx, "set"+x.of, map[string]any{x.field: x.text}, nil); err != nil {
			m.log.Warn("telegram: the bot's words of itself", "err", err)
		}
	}
}
