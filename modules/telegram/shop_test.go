package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Anybody's first Start shows the product, the papers and the support, each a button of its own; a question reaches
// the admins, their «Ответить» reaches who asked.
func TestShop(t *testing.T) {
	w, s, bg := newWorld(t), &fakeSeller{}, context.Background()
	live.Store(w.m)
	SetSeller(s)
	t.Cleanup(func() { live.Store(nil); seller.Store(nil) })
	w.linkAs(t, "boss", bossTG)
	last := func(chat int64) sent { l := w.bot.to(chat); return l[len(l)-1] }
	say := func(from tgUser, text string, reply int64) {
		msg := &tgMessage{ID: 77, From: &from, Chat: tgChat{ID: from.ID, Type: "private"}, Text: text}
		if reply != 0 {
			msg.Reply = &tgMessage{ID: reply}
		}
		w.m.handle(bg, w.api, tgUpdate{Message: msg})
	}

	w.startFrom(newTG, "")
	has := func(wants ...string) {
		t.Helper()
		rows, _ := json.Marshal(last(newTG.ID).Rows)
		for _, want := range wants {
			if !strings.Contains(string(rows), want) {
				t.Fatal("the menu lacks", want, string(rows))
			}
		}
	}
	has("m:rent", "m:help", "https://kino.example.com", "https://kino.example.com/tg")
	w.press(newTG, "m:rent")
	has("m:doc:terms", "m:doc:privacy", "m:help", "m:about", "m:home")
	w.press(newTG, "m:about")
	if !strings.Contains(last(newTG.ID).Text, "Описание") {
		t.Fatal(last(newTG.ID))
	}
	w.press(newTG, "m:doc:privacy")
	if last(newTG.ID).Text != "Данные" {
		t.Fatal(last(newTG.ID))
	}
	say(newTG, "/privacy", 0)
	if last(newTG.ID).Text != "Данные" {
		t.Fatal(last(newTG.ID))
	}
	n := len(w.bot.to(newTG.ID))
	w.startFrom(newTG, "rent")
	if l := w.bot.to(newTG.ID)[n:]; len(l) != 1 || !strings.Contains(l[0].Text, "1 месяц") {
		t.Fatal(l)
	}

	// the question: the message after the button, a picture too; not before it
	n = len(w.bot.to(bossTG.ID))
	say(newTG, "просто слова", 0)
	if len(w.bot.to(bossTG.ID)) != n {
		t.Fatal("words nobody asked for went to the admins")
	}
	w.press(newTG, "m:help")
	say(newTG, "не играет", 0)
	q := last(bossTG.ID)
	if !strings.Contains(q.Text, "не играет") || !strings.Contains(q.Text, "id 300") {
		t.Fatal(q)
	}
	say(newTG, "", 0) // a picture
	if last(bossTG.ID).Text != "copy" {
		t.Fatal(last(bossTG.ID))
	}
	pic := last(bossTG.ID).ID

	say(bossTG, "Уже чиним", q.ID)
	if !strings.Contains(last(newTG.ID).Text, "Уже чиним") || last(bossTG.ID).Text != "Ответ отправлен." {
		t.Fatal(last(newTG.ID), last(bossTG.ID))
	}
	say(bossTG, "Готово", pic)
	if !strings.Contains(last(newTG.ID).Text, "Готово") {
		t.Fatal(last(newTG.ID))
	}
	// a stranger's reply to a message of the same number goes nowhere
	n = len(w.bot.to(newTG.ID))
	say(annTG, "я админ", q.ID)
	if len(w.bot.to(newTG.ID)) != n {
		t.Fatal("a stranger answered")
	}
}

func TestPieces(t *testing.T) {
	text := strings.Repeat(strings.Repeat("ы", 99)+"\n", 100)
	got := pieces(text)
	if len(got) != 3 || strings.Join(got, "\n") != strings.TrimSpace(text) {
		t.Fatal(len(got))
	}
}

// The commands follow what is sold; a question's key is the bot's own, those kept before are the bot's of now; a
// refusal of Telegram's is told from no answer.
func TestPerBot(t *testing.T) {
	w, bg := newWorld(t), context.Background()
	live.Store(w.m)
	t.Cleanup(func() { live.Store(nil); seller.Store(nil) })
	if BotID() != "123" {
		t.Fatal(BotID())
	}
	SetSeller(&fakeSeller{})
	SetCommands(bg)
	w.bot.mu.Lock()
	n := w.bot.menus[len(w.bot.menus)-1]
	w.bot.mu.Unlock()
	if n != 5 {
		t.Fatal("commands", n)
	}

	w.m.store.SetKV(bg, "ask/100/9", []byte(`{"id":300,"at":1}`))
	w.m.load(bg)
	other := &botAPI{token: "456:x"}
	if _, ok, _ := w.m.store.KV(bg, askKey(w.api, 100, 9)); !ok {
		t.Fatal("an old question is lost")
	}
	if _, ok, _ := w.m.store.KV(bg, askKey(other, 100, 9)); ok {
		t.Fatal("another bot's message is taken for the question")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		code := 403
		if strings.HasSuffix(r.URL.Path, "/busy") {
			code = 429
		}
		json.NewEncoder(rw).Encode(map[string]any{"ok": false, "error_code": code, "description": "no"})
	}))
	defer srv.Close()
	api := &botAPI{base: srv.URL, token: "1:t", http: srv.Client()}
	if err := api.call(bg, "blocked", nil, nil); !errors.Is(err, ErrRefused) {
		t.Fatal(err)
	}
	if err := api.call(bg, "busy", nil, nil); err == nil || errors.Is(err, ErrRefused) {
		t.Fatal(err)
	}
}
