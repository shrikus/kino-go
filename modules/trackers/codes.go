package trackers

// The master's walk meets torrent.by's code from a picture too, and rests from the site for a day. It stands at this
// server's address when it is the admin's own: the code typed here opens the site to both. So its waiting is told to
// the admins like our own, and a typed code sends the walk on.

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"kino-go/core"
)

// codeHere: a code can be typed on this server (a test's own)
var codeHere = hasFirefox

const codesKV = "codes/told" // tracker -> the asking (its time) the admins were told of

// ownCodeKV: the rest of ours (its end) the admins were told of
func ownCodeKV(id string) string { return "codes/own/" + id }

// masterCodes: which trackers ask the master for a code, and the admins told of what they were not told yet; a job
func (m *Module) masterCodes(ctx context.Context) error { return m.askCodes(ctx, m.h.Store()) }

func (m *Module) askCodes(ctx context.Context, store *core.Store) error {
	if !codeHere() { // no browser here to type it in
		return nil
	}
	now, known := map[string]int64{}, true // no master, or an older one without the call: nothing waits there
	if mm := theMaster(); mm != nil {
		asked, err := mm.Codes(ctx)
		known = err == nil || errors.Is(err, ErrNoCall) // else it is down (Settings shows that): as it was last
		for _, c := range asked {
			now[c.Tracker] = c.At
		}
	}
	told := map[string]int64{}
	b, ok, err := store.KV(ctx, codesKV)
	if err != nil {
		return err
	}
	if ok {
		json.Unmarshal(b, &told)
	}
	changed := false
	for _, t := range m.trackers {
		if !t.mayAskCode() {
			continue
		}
		at := now[t.ID()]
		if !known {
			at = t.masterCode.Load()
		} else if at != 0 && at <= t.codeTyped.Load() { // typed since, the master did not hear it then
			m.codeTyped(ctx, t)
			at = 0
		} else {
			t.masterCode.Store(at)
		}
		waits := at != 0 && told[t.ID()] != at
		// one code for both: told of one asking, they are told of the other too
		if t.health.resting() && (at == 0 || waits) {
			if t.tellOwn(ctx) != nil {
				continue // the bot is off, or no admin linked their Telegram: again the next time
			}
		} else if waits && tellAdmins(ctx, t.info.Name+" просит код с картинки у kinoapi, новые раздачи оттуда пока не приходят. "+
			"Введите код: Настройки → Трекеры → "+t.info.Name+" → «Ввести код с картинки», дальше всё продолжится само.") != nil {
			continue
		}
		if waits {
			told[t.ID()], changed = at, true
		}
	}
	if changed {
		b, _ := json.Marshal(told)
		return store.SetKV(ctx, codesKV, b)
	}
	return nil
}

// tellOwn tells the admins that the site asks this server for a code, once a rest; an error: nobody was told
func (t *Tracker) tellOwn(ctx context.Context) error {
	t.tellMu.Lock()
	defer t.tellMu.Unlock()
	until := t.health.restUntil()
	if until.IsZero() {
		return nil // typed meanwhile
	}
	st, end := t.own.s.store, strconv.FormatInt(until.Unix(), 10)
	if b, _, err := st.KV(ctx, ownCodeKV(t.ID())); err != nil || string(b) == end {
		return err
	}
	if err := tellAdmins(ctx, t.info.Name+" просит код с картинки и пока не пускает KinoGo, раздачи берутся из базы. "+
		"Введите код: Настройки → Трекеры → "+t.info.Name+" → «Ввести код с картинки»."); err != nil {
		return err
	}
	return st.SetKV(ctx, ownCodeKV(t.ID()), []byte(end))
}

// codeTyped: a person typed the code here (the site lets this address in): the master's walk goes on
func (m *Module) codeTyped(ctx context.Context, t *Tracker) {
	waited := false
	if mm := theMaster(); mm != nil {
		var err error
		if waited, err = mm.CodeTyped(ctx, t.ID()); err != nil && !errors.Is(err, ErrNoCall) { // masterCodes says it again
			t.log.Warn("the master not told that the code is typed", "err", err)
			return
		}
	}
	t.masterCode.Store(0)
	if waited {
		t.log.Info("the code typed: the master's walk goes on")
	}
}

// noteTyped: the code typed now
func (t *Tracker) noteTyped() { t.codeTyped.Store(time.Now().Unix()) }
