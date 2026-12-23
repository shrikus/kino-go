package trackers

// The master's walk meets torrent.by's code from a picture too, and rests from the site for a day. It stands at this
// server's address when it is the admin's own: the code typed here opens the site to both. So its waiting is told to
// the admins like our own, and a typed code sends the walk on.

import (
	"context"
	"encoding/json"
	"time"

	"kino-go/core"
)

// codeHere: a code can be typed on this server (a test's own)
var codeHere = hasFirefox

const codesKV = "codes/told" // tracker -> the asking (its time) the admins were told of

// masterCodes: which trackers ask the master for a code; a job
func (m *Module) masterCodes(ctx context.Context) error { return m.askCodes(ctx, m.h.Store()) }

func (m *Module) askCodes(ctx context.Context, store *core.Store) error {
	mm := theMaster()
	if mm == nil || !codeHere() { // no browser here to type it in
		return nil
	}
	asked, err := mm.Codes(ctx)
	if err != nil {
		return nil // an older master, or it is down: Settings shows that
	}
	now := map[string]int64{}
	for _, c := range asked {
		now[c.Tracker] = c.At
	}
	told := map[string]int64{}
	if b, ok, _ := store.KV(ctx, codesKV); ok {
		json.Unmarshal(b, &told)
	}
	changed := false
	for _, t := range m.trackers {
		if !t.mayAskCode() {
			continue
		}
		at := now[t.ID()]
		if at != 0 && at <= t.codeTyped.Load() { // typed since, the master did not hear it then
			m.codeTyped(ctx, t)
			continue
		}
		t.masterCode.Store(at)
		if at == 0 || told[t.ID()] == at {
			continue
		}
		told[t.ID()], changed = at, true
		if !t.health.resting() { // our own asking is told already: one code for both
			tellAdmins(ctx, t.info.Name+" просит код с картинки у kinoapi, новые раздачи оттуда пока не приходят. "+
				"Введите код: Настройки → Трекеры → "+t.info.Name+" → «Ввести код с картинки», дальше всё продолжится само.")
		}
	}
	if changed {
		b, _ := json.Marshal(told)
		return store.SetKV(ctx, codesKV, b)
	}
	return nil
}

// codeTyped: a person typed the code here (the site lets this address in): the master's walk goes on
func (m *Module) codeTyped(ctx context.Context, t *Tracker) {
	mm := theMaster()
	if mm == nil {
		return
	}
	waited, err := mm.CodeTyped(ctx, t.ID())
	if err != nil { // masterCodes says it again
		t.log.Warn("the master not told that the code is typed", "err", err)
		return
	}
	t.masterCode.Store(0)
	if waited {
		t.log.Info("the code typed: the master's walk goes on")
	}
}

// noteTyped: the code typed now
func (t *Tracker) noteTyped() { t.codeTyped.Store(time.Now().Unix()) }
