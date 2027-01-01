package telegram

// The Telegram Bot API, the few methods the bot uses. Requests carry the bot's token in their path: no error that
// leaves here holds it (logs, answers).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

type botAPI struct {
	base  string // https://api.telegram.org, or a fake one in tests
	token string
	http  *http.Client
	// frozen: Telegram froze the bot: it takes the token and gives updates, but does nothing else (FROZEN_METHOD_INVALID)
	frozen atomic.Bool
	// picture: the cover's id at Telegram (string), once it was sent there
	picture atomic.Value
}

type tgUser struct {
	ID       int64  `json:"id"`
	IsBot    bool   `json:"is_bot,omitempty"`
	Username string `json:"username,omitempty"`
	First    string `json:"first_name,omitempty"`
	Last     string `json:"last_name,omitempty"`
}

// name: how a person is shown — their name, their @username beside it
func (u tgUser) name() string {
	n := strings.TrimSpace(u.First + " " + u.Last)
	switch {
	case n == "" && u.Username != "":
		return "@" + u.Username
	case u.Username != "":
		return n + " (@" + u.Username + ")"
	case n == "":
		return fmt.Sprintf("id %d", u.ID)
	}
	return n
}

type tgChat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"` // private, group, supergroup, channel
}

type tgMessage struct {
	ID   int64   `json:"message_id"`
	From *tgUser `json:"from"`
	Chat tgChat  `json:"chat"`
	Text string  `json:"text"`
	Paid *tgPaid `json:"successful_payment"`

	Reply *tgMessage `json:"reply_to_message"`
}

// tgPaid: a payment that went through (Stars: currency XTR)
type tgPaid struct {
	Currency string `json:"currency"`
	Total    int    `json:"total_amount"`
	Payload  string `json:"invoice_payload"`
	Charge   string `json:"telegram_payment_charge_id"`
}

// tgPreCheckout: Telegram asks, before it takes the money, whether the invoice still stands (10 s to answer)
type tgPreCheckout struct {
	ID       string `json:"id"`
	From     tgUser `json:"from"`
	Currency string `json:"currency"`
	Total    int    `json:"total_amount"`
	Payload  string `json:"invoice_payload"`
}

type tgCallback struct {
	ID      string     `json:"id"`
	From    tgUser     `json:"from"`
	Message *tgMessage `json:"message"`
	Data    string     `json:"data"`
}

type tgUpdate struct {
	ID       int64       `json:"update_id"`
	Message  *tgMessage  `json:"message"`
	Callback *tgCallback `json:"callback_query"`

	PreCheckout *tgPreCheckout `json:"pre_checkout_query"`
}

// button: an inline keyboard's button
type button struct {
	Text string  `json:"text"`
	Data string  `json:"callback_data,omitempty"`
	URL  string  `json:"url,omitempty"`     // instead of Data: opens it
	App  *webApp `json:"web_app,omitempty"` // instead of both: a page inside Telegram (app.go)
	// Style: success (green), danger (red), primary (blue); an older Telegram draws a plain one
	Style string `json:"style,omitempty"`
}

type webApp struct {
	URL string `json:"url"`
}

// call makes one Bot API call; out gets its result
func (b *botAPI) call(ctx context.Context, method string, in, out any) error {
	body, _ := json.Marshal(in)
	return b.post(ctx, method, "application/json", body, out)
}

func (b *botAPI) post(ctx context.Context, method, kind string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.base+"/bot"+b.token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return b.clean(err)
	}
	req.Header.Set("Content-Type", kind)
	resp, err := b.http.Do(req)
	if err != nil {
		return b.clean(err)
	}
	defer resp.Body.Close()
	var r struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Description string          `json:"description"`
		Code        int             `json:"error_code"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&r); err != nil {
		return b.clean(fmt.Errorf("telegram %s: HTTP %d", method, resp.StatusCode))
	}
	if !r.OK {
		err := &cleaned{text: b.clean(fmt.Errorf("telegram %s: %s", method, r.Description)).Error()}
		if r.Code == http.StatusBadRequest || r.Code == http.StatusForbidden {
			err.cause = ErrRefused
		}
		if r.Code == http.StatusUnauthorized {
			err.cause = errToken
		}
		if strings.Contains(r.Description, "FROZEN") {
			b.frozen.Store(true)
		}
		return err
	}
	if out != nil {
		return b.clean(json.Unmarshal(r.Result, out))
	}
	return nil
}

// ErrRefused: Telegram said no, and will again (the person blocked the bot, there is no such chat): not worth a retry
var ErrRefused = errors.New("telegram refused")

// errToken: Telegram knows no such bot any more: it was banned or deleted, or its token was changed
var errToken = errors.New("telegram: the token is not accepted")

// clean: err without the token (a URL error holds the whole address) — every error, a cancelled call's too; what it
// was is still told by errors.Is (context.Canceled, context.DeadlineExceeded), its text no longer holds the token
func (b *botAPI) clean(err error) error {
	if err == nil {
		return nil
	}
	x := &cleaned{text: err.Error()}
	if b.token != "" {
		x.text = strings.ReplaceAll(x.text, b.token, "<token>")
	}
	for _, c := range []error{context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, c) {
			x.cause = c
		}
	}
	return x
}

// cleaned: an error with the token taken out; it unwraps to the context's error, ErrRefused or errToken only, never to what held the token
type cleaned struct {
	text  string
	cause error
}

func (e *cleaned) Error() string { return e.text }
func (e *cleaned) Unwrap() error { return e.cause }

func (b *botAPI) getMe(ctx context.Context) (tgUser, error) {
	var u tgUser
	err := b.call(ctx, "getMe", map[string]any{}, &u)
	return u, err
}

// updates waits up to wait for what came after offset
func (b *botAPI) updates(ctx context.Context, offset int64, wait time.Duration) ([]tgUpdate, error) {
	var u []tgUpdate
	err := b.call(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": int(wait.Seconds()),
		"allowed_updates": []string{"message", "callback_query", "pre_checkout_query"}}, &u)
	return u, err
}

// send writes to a chat (buttons: one row of them, or none); the message's id
func (b *botAPI) send(ctx context.Context, chat int64, text string, buttons ...button) (int64, error) {
	if len(buttons) == 0 {
		return b.sendRows(ctx, chat, text, nil)
	}
	return b.sendRows(ctx, chat, text, [][]button{buttons})
}

// sendRows: send with the buttons in rows
func (b *botAPI) sendRows(ctx context.Context, chat int64, text string, rows [][]button) (int64, error) {
	return b.message(ctx, map[string]any{"chat_id": chat, "text": text}, rows)
}

// sendHTML: the same with Telegram's own marks in the text (<b>, <code>): whatever a person named goes through html.EscapeString
func (b *botAPI) sendHTML(ctx context.Context, chat int64, text string, rows [][]button) (int64, error) {
	return b.message(ctx, map[string]any{"chat_id": chat, "text": text, "parse_mode": "HTML"}, rows)
}

func (b *botAPI) message(ctx context.Context, in map[string]any, rows [][]button) (int64, error) {
	if len(rows) > 0 {
		in["reply_markup"] = map[string]any{"inline_keyboard": rows}
	}
	var m tgMessage
	err := b.call(ctx, "sendMessage", in, &m)
	return m.ID, err
}

// cover: a message with the bot's picture over the words (HTML, 1024 characters at most). Sent to Telegram once: then it is known by its id there
func (b *botAPI) cover(ctx context.Context, chat int64, text string, rows [][]button) error {
	fields := map[string]any{"chat_id": chat, "caption": text, "parse_mode": "HTML", "reply_markup": map[string]any{"inline_keyboard": rows}}
	if id, _ := b.picture.Load().(string); id != "" {
		fields["photo"] = id
		return b.call(ctx, "sendPhoto", fields, nil)
	}
	body := &bytes.Buffer{}
	form := multipart.NewWriter(body)
	for k, v := range fields {
		s, ok := v.(string)
		if !ok {
			j, _ := json.Marshal(v)
			s = string(j)
		}
		form.WriteField(k, s)
	}
	file, _ := form.CreateFormFile("photo", "cover.jpg")
	file.Write(coverJPG)
	form.Close()
	var m struct {
		Photo []struct {
			ID string `json:"file_id"`
		} `json:"photo"`
	}
	err := b.post(ctx, "sendPhoto", form.FormDataContentType(), body.Bytes(), &m)
	if n := len(m.Photo); err == nil && n > 0 {
		b.picture.Store(m.Photo[n-1].ID)
	}
	return err
}

// caption: other words and buttons under that picture
func (b *botAPI) caption(ctx context.Context, chat, msg int64, text string, rows [][]button) error {
	return b.call(ctx, "editMessageCaption", map[string]any{"chat_id": chat, "message_id": msg, "caption": text, "parse_mode": "HTML",
		"reply_markup": map[string]any{"inline_keyboard": rows}}, nil)
}

// copyTo copies a message of any kind to another chat; the copy's id
func (b *botAPI) copyTo(ctx context.Context, chat, from, msg int64) (int64, error) {
	var m tgMessage
	err := b.call(ctx, "copyMessage", map[string]any{"chat_id": chat, "from_chat_id": from, "message_id": msg}, &m)
	return m.ID, err
}

// edit replaces a message's text (its buttons go)
func (b *botAPI) edit(ctx context.Context, chat, msg int64, text string) error {
	return b.call(ctx, "editMessageText", map[string]any{"chat_id": chat, "message_id": msg, "text": text}, nil)
}

// answer closes a button's spinner (text: a short notice shown over the chat)
func (b *botAPI) answer(ctx context.Context, id, text string) error {
	return b.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text}, nil)
}
