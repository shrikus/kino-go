package telegram

import (
	"context"
	"encoding/json"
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
	rows, _ := json.Marshal(last(newTG.ID).Rows)
	for _, want := range []string{"m:rent", "m:doc:terms", "m:doc:privacy", "m:help", "https://kino.example.com"} {
		if !strings.Contains(string(rows), want) {
			t.Fatal("the menu lacks", want, string(rows))
		}
	}
	if len(last(newTG.ID).Rows) != 5 {
		t.Fatal(string(rows))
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
	if l := w.bot.to(newTG.ID)[n:]; len(l) != 2 || !strings.Contains(l[0].Text, "Описание") || len(l[1].Rows) != 3 {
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
