package telegram

// Payments in Telegram Stars through the server's bot, and words to people, for a module that sells something
// (modules/rent). The seller makes an order and gets a link that anybody may pay (a TV shows it as a QR code); the
// bot asks the seller before the money is taken and tells it when it is. What the bot missed (a crash between the
// two) the seller finds in Transactions.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// Payer: a person on Telegram who pays
type Payer struct {
	ID   int64
	Name string
}

// Payment: Stars received
type Payment struct {
	Charge  string // Telegram's id of it: unique, needed to give it back
	Payload string // the order's, as the seller named it
	Stars   int
	Payer   Payer
	At      int64
	Back    bool // in Transactions: the Stars went back to the payer at At, whoever gave them back
}

// Offer: something a person may pay for from the chat
type Offer struct {
	Text string
	Data string // the seller's name of it
}

// Seller: who the payments are for
type Seller interface {
	// Check: the order still stands ("" — it does; else why not, for the payer)
	Check(ctx context.Context, payload string, stars int) string
	// Paid: the money is here. Called again for the same Charge it changes nothing. text — for the payer.
	Paid(ctx context.Context, p Payment) (text string, err error)
	// Offers: what the bot says to /rent of a user ("" — the Telegram is nobody's), and what they may buy
	Offers(ctx context.Context, user string) (string, []Offer)
	// Order: a link to pay an offer
	Order(ctx context.Context, user, data string) (link string, err error)
	// Shop: what anybody may read: the product, the papers (nil — nothing is sold now)
	Shop(ctx context.Context) *Shop
	// Window: the same for the mini app (app.go): what the user has and may take (nil — neither)
	Window(ctx context.Context, user string) *Window
	// Try: the free try for the user
	Try(ctx context.Context, user string) error
	// Sums: how it sells, for the admins (nil — nothing to tell)
	Sums(ctx context.Context) (*Sums, error)
}

// Window: what the mini app shows of the product
type Window struct {
	Active  bool         `json:"active"`
	Trial   bool         `json:"trial,omitempty"`
	Until   int64        `json:"until,omitempty"` // in the past: it was, and ended
	Streams int          `json:"streams"`
	IPs     int          `json:"ips"`
	Plans   []WindowPlan `json:"plans"`
	Why     string       `json:"why,omitempty"` // no plan can be taken now
	Try     string       `json:"try,omitempty"` // «1 день»: a free try is there for them
}

// WindowPlan: days and what they cost
type WindowPlan struct {
	Days   int    `json:"days"`
	Period string `json:"period"`
	Price  string `json:"price,omitempty"` // «300 ₽»
	Pay    string `json:"pay,omitempty"`   // where on the site it is paid in roubles
	Stars  int    `json:"stars,omitempty"` // 0 — not paid by Stars
}

// Sums: the admins' numbers; the money is of the last 30 days
type Sums struct {
	Rented  int   `json:"rented"`
	Trials  int   `json:"trials"`
	Servers int   `json:"servers"`
	Alive   int   `json:"alive"`
	Stars   int   `json:"stars"`
	Roubles int   `json:"roubles"`
	Last    []Sum `json:"last"`
}

// Sum: a payment
type Sum struct {
	User string `json:"user"`
	For  string `json:"for"`
	Sum  string `json:"sum"`
	At   int64  `json:"at"`
}

var (
	live   atomic.Pointer[Module]
	seller atomic.Pointer[Seller]
)

// SetSeller: the module that sells through the bot
func SetSeller(s Seller) { seller.Store(&s) }

func theSeller() Seller {
	if p := seller.Load(); p != nil {
		return *p
	}
	return nil
}

// ErrOff: the server has no bot, or it does not work now
var ErrOff = errors.New("бот сервера в Telegram не работает")

func liveAPI() (*Module, *botAPI, error) {
	m := live.Load()
	if m == nil {
		return nil, nil, ErrOff
	}
	on, _ := m.on()
	m.mu.Lock()
	defer m.mu.Unlock()
	if !on || m.api == nil {
		return nil, nil, ErrOff
	}
	return m, m.api, nil
}

// On: the bot works
func On() bool { _, _, err := liveAPI(); return err == nil }

// BotID: the bot's own id, the same whatever it is called ("" — none works now)
func BotID() string {
	_, api, err := liveAPI()
	if err != nil {
		return ""
	}
	return botID(api.token)
}

// SetCommands: the bot's list of commands anew, when what is sold changed
func SetCommands(ctx context.Context) {
	if m, api, err := liveAPI(); err == nil {
		m.commands(ctx, api)
	}
}

// Invoice: a link to pay so many Stars
func Invoice(ctx context.Context, title, descr, payload string, stars int) (string, error) {
	_, api, err := liveAPI()
	if err != nil {
		return "", err
	}
	var link string
	err = api.call(ctx, "createInvoiceLink", map[string]any{"title": title, "description": descr, "payload": payload,
		"provider_token": "", "currency": "XTR", "prices": []map[string]any{{"label": title, "amount": stars}}}, &link)
	return link, err
}

// Refund gives a payment back
func Refund(ctx context.Context, payer int64, charge string) error {
	_, api, err := liveAPI()
	if err != nil {
		return err
	}
	return api.call(ctx, "refundStarPayment", map[string]any{"user_id": payer, "telegram_payment_charge_id": charge}, nil)
}

// Transactions: the bot's payments received and given back, from the offset-th (the oldest are first); n — how many of all kinds
// there were in the answer
func Transactions(ctx context.Context, offset int) (list []Payment, n int, err error) {
	_, api, err := liveAPI()
	if err != nil {
		return nil, 0, err
	}
	var out struct {
		Transactions []struct {
			ID     string `json:"id"`
			Amount int    `json:"amount"`
			Date   int64  `json:"date"`
			Source *struct {
				Type    string `json:"type"`
				User    tgUser `json:"user"`
				Payload string `json:"invoice_payload"`
			} `json:"source"`
			Receiver *struct {
				Type string `json:"type"`
				User tgUser `json:"user"`
			} `json:"receiver"`
		} `json:"transactions"`
	}
	if err := api.call(ctx, "getStarTransactions", map[string]any{"offset": offset, "limit": 100}, &out); err != nil {
		return nil, 0, err
	}
	for _, t := range out.Transactions {
		if t.Source != nil && t.Source.Type == "user" && t.Source.Payload != "" {
			list = append(list, Payment{Charge: t.ID, Payload: t.Source.Payload, Stars: t.Amount,
				Payer: Payer{t.Source.User.ID, t.Source.User.name()}, At: t.Date})
		} else if t.Receiver != nil && t.Receiver.Type == "user" { // a refund has the id of its payment
			list = append(list, Payment{Charge: t.ID, Stars: t.Amount,
				Payer: Payer{t.Receiver.User.ID, t.Receiver.User.name()}, At: t.Date, Back: true})
		}
	}
	return list, len(out.Transactions), nil
}

// IDOf: the Telegram a user linked (0 — none)
func IDOf(user string) int64 {
	m := live.Load()
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if l := m.links[user]; l != nil {
		return l.TG.ID
	}
	return 0
}

// Tell writes to a person, with what they may buy under it
func Tell(ctx context.Context, id int64, text string, offers ...Offer) error {
	_, api, err := liveAPI()
	if err != nil {
		return err
	}
	return sendOffers(ctx, api, id, text, offers)
}

// TellAdmins writes to the admins who linked their Telegram; an error: none of them got it
func TellAdmins(ctx context.Context, text string) error {
	m, api, err := liveAPI()
	if err != nil {
		return err
	}
	m.mu.Lock()
	chats := m.adminChats()
	m.mu.Unlock()
	err = errors.New("no admin linked their Telegram")
	told := false
	for _, c := range chats {
		if _, e := api.send(ctx, c, text); e != nil {
			m.log.Warn("telegram: send", "err", e)
			err = e
		} else {
			told = true
		}
	}
	if told {
		return nil
	}
	return err
}

// sendOffers: a message with a button per offer, each on a row of its own
func sendOffers(ctx context.Context, api *botAPI, chat int64, text string, offers []Offer) error {
	_, err := api.sendRows(ctx, chat, text, offerRows(offers))
	return err
}

func offerRows(offers []Offer) (rows [][]button) {
	for _, o := range offers {
		rows = append(rows, []button{{Text: "💳 " + o.Text, Data: "pay:" + o.Data, Style: "success"}})
	}
	return rows
}

func (m *Module) userOf(id int64) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.byTG[id]
}

// asksPerHour: a person's messages to the support: far more than anybody needs, a flood is stopped
const asksPerHour = 30

// mayAsk: anybody may write to a bot, but not without end
func (m *Module) mayAsk(id int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.asked == nil {
		m.asked = map[int64][]time.Time{}
	}
	for k, list := range m.asked {
		if list = slices.DeleteFunc(list, func(t time.Time) bool { return time.Since(t) > time.Hour }); len(list) == 0 {
			delete(m.asked, k)
		} else {
			m.asked[k] = list
		}
	}
	if len(m.asked[id]) >= asksPerHour {
		return false
	}
	m.asked[id] = append(m.asked[id], time.Now())
	return true
}

// payCommand: /rent, /terms, /privacy, /support, /paysupport (Telegram asks a bot that takes Stars for /terms and
// /paysupport); a link t.me/bot?start=rent or =support is the same
func (m *Module) payCommand(ctx context.Context, api *botAPI, msg *tgMessage, text string) bool {
	if theSeller() == nil {
		return false
	}
	cmd, rest, _ := strings.Cut(text, " ")
	rest = strings.TrimSpace(rest)
	if cmd == "/start" && (rest == "rent" || rest == "support") {
		cmd, rest = "/"+rest, ""
	}
	switch cmd {
	case "/rent":
		m.show(ctx, api, msg.From.ID, 0, m.rentScreen)
	case "/terms", "/privacy":
		m.showDoc(ctx, api, msg.Chat.ID, cmd[1:])
	case "/paysupport", "/support":
		if rest == "" {
			m.askHelp(ctx, api, msg.From.ID)
		} else {
			m.help(ctx, api, msg, rest)
		}
	default:
		return false
	}
	return true
}

// payButton: an offer's button in the chat — a link to pay it
func (m *Module) payButton(ctx context.Context, api *botAPI, cb *tgCallback) {
	s, user := theSeller(), m.userOf(cb.From.ID)
	if s == nil {
		api.answer(ctx, cb.ID, "Сейчас не продаётся")
		return
	}
	if user == "" { // the days go to an account of the site
		api.answer(ctx, cb.ID, "")
		var rows [][]button
		if shop := s.Shop(ctx); shop != nil && shop.Site != "" {
			rows = [][]button{{{Text: "🎬 Открыть сайт", URL: shop.Site}}}
		}
		m.sayRows(ctx, api, cb.From.ID, "Доступ выдаётся аккаунту на сайте, а этот Telegram пока ни к какому не привязан.\n\n"+
			"1. Откройте сайт и нажмите «Войти через Telegram». Если аккаунт у вас уже есть, войдите и привяжите Telegram: «Настройки» → «Telegram».\n"+
			"2. Вернитесь сюда и выберите срок ещё раз: /rent.", rows)
		return
	}
	link, err := s.Order(ctx, user, strings.TrimPrefix(cb.Data, "pay:"))
	if err != nil {
		api.answer(ctx, cb.ID, err.Error())
		return
	}
	api.answer(ctx, cb.ID, "")
	m.say(ctx, api, cb.From.ID, "Счёт для пользователя "+user+". Действует час.", button{Text: "⭐ Оплатить", URL: link, Style: "success"})
}

func (m *Module) preCheckout(ctx context.Context, api *botAPI, q *tgPreCheckout) {
	why := "Сейчас оплата не принимается."
	if s := theSeller(); s != nil && q.Currency == "XTR" {
		why = s.Check(ctx, q.Payload, q.Total)
	}
	in := map[string]any{"pre_checkout_query_id": q.ID, "ok": why == ""}
	if why != "" {
		in["error_message"] = why
	}
	if err := api.call(ctx, "answerPreCheckoutQuery", in, nil); err != nil {
		m.log.Warn("telegram: pre-checkout", "err", err)
	}
}

func (m *Module) paid(ctx context.Context, api *botAPI, msg *tgMessage) {
	s := theSeller()
	if s == nil || msg.Paid.Currency != "XTR" {
		m.log.Error("telegram: a payment nobody takes", "charge", msg.Paid.Charge)
		return
	}
	p := Payment{Charge: msg.Paid.Charge, Payload: msg.Paid.Payload, Stars: msg.Paid.Total,
		Payer: Payer{msg.From.ID, msg.From.name()}, At: time.Now().Unix()}
	text, err := s.Paid(ctx, p)
	if err != nil {
		m.log.Error("telegram: a payment not taken in", "charge", p.Charge, "err", err)
		text = "Оплата получена, но зачислить её сразу не вышло. Попробуем ещё раз через несколько минут; если не получится — /paysupport."
	}
	m.say(ctx, api, msg.Chat.ID, text)
}
