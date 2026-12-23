package trackers

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type codesMaster struct {
	Master
	asked []CodeAsked
	typed []string
	down  bool
	old   bool // has no such calls
}

func (c *codesMaster) Codes(context.Context) ([]CodeAsked, error) {
	if c.old {
		return nil, ErrNoCall
	}
	if c.down {
		return nil, errors.New("down")
	}
	return c.asked, nil
}
func (c *codesMaster) CodeTyped(_ context.Context, id string) (bool, error) {
	if c.down {
		return false, errors.New("down")
	}
	c.typed = append(c.typed, id)
	c.asked = nil
	return true, nil
}

// the master's walk waits for a code: the admins told once, the tracker marked, the code typed here sends the walk on
func TestMasterCodes(t *testing.T) {
	w := newWorld(t)
	w.pub.drv = askingDrv{&captchaDrv{fakeDrv: w.drv}}
	mm := &codesMaster{}
	SetMaster(mm)
	told := 0
	stubTell(t, func() error { told++; return nil })
	bg := context.Background()
	ask := func() {
		t.Helper()
		if err := w.m.askCodes(bg, w.st); err != nil {
			t.Fatal(err)
		}
	}
	ask()
	if told != 0 || w.pub.masterCode.Load() != 0 {
		t.Fatal("told of nothing")
	}
	at := time.Now().Unix() - 60
	mm.asked = []CodeAsked{{"pub", at}, {"priv", at}, {"other", at}} // only a tracker whose code can be typed here
	ask()
	ask()
	if told != 1 || w.pub.masterCode.Load() != at || w.priv.masterCode.Load() != 0 {
		t.Fatal("told", told, w.pub.masterCode.Load())
	}
	mm.down = true // the code typed while the master is down: said again by the job
	w.pub.noteTyped()
	w.m.codeTyped(bg, w.pub)
	if len(mm.typed) != 0 || w.pub.masterCode.Load() == 0 {
		t.Fatal("taken as told")
	}
	mm.down = false
	ask()
	if len(mm.typed) != 1 || mm.typed[0] != "pub" || w.pub.masterCode.Load() != 0 || told != 1 {
		t.Fatal(mm.typed, told)
	}
	mm.asked = []CodeAsked{{"pub", time.Now().Unix() + 60}} // asked anew: told anew, unless we rest and told it ourselves
	w.pub.health.restFor(time.Hour)
	ask()
	ask()
	if told != 2 {
		t.Fatal("one code for both: told", told)
	}
	mm.asked[0].At++
	w.pub.health.reset()
	ask()
	if told != 3 {
		t.Fatal("the new asking not told")
	}
}

// stubTell: a code can be typed here, and the bot's messages to the admins are the test's
func stubTell(t *testing.T, tell func() error) {
	f, g := tellAdmins, codeHere
	t.Cleanup(func() { tellAdmins, codeHere = f, g; SetMaster(nil) })
	tellAdmins, codeHere = func(context.Context, string) error { return tell() }, func() bool { return true }
}

// nobody told (the bot off, no admin linked): told again by the job until somebody is, then not again
func TestCodeNoticeRetried(t *testing.T) {
	w := newWorld(t)
	w.pub.drv = askingDrv{&captchaDrv{fakeDrv: w.drv}}
	var told atomic.Int32
	var off atomic.Bool
	stubTell(t, func() error {
		if off.Load() {
			return errors.New("off")
		}
		told.Add(1)
		return nil
	})
	bg := context.Background()
	ask := func(want int32) {
		t.Helper()
		if err := w.m.askCodes(bg, w.st); err != nil {
			t.Fatal(err)
		}
		if n := told.Load(); n != want {
			t.Fatalf("told %d times, want %d", n, want)
		}
	}
	off.Store(true)
	w.pub.health.restFor(time.Hour) // our own, no master at all
	ask(0)
	off.Store(false)
	ask(1)
	ask(1)
	w.pub.health.reset()
	off.Store(true)
	mm := &codesMaster{asked: []CodeAsked{{"pub", time.Now().Unix()}}}
	SetMaster(mm)
	ask(1)
	off.Store(false)
	mm.down = true // told of though the master is down now
	ask(2)
	mm.down = false
	ask(2)
}

// a master that is gone, or has no such call, waits for no code; one merely down still does
func TestMasterCodeCleared(t *testing.T) {
	w := newWorld(t)
	w.pub.drv = askingDrv{&captchaDrv{fakeDrv: w.drv}}
	stubTell(t, func() error { return nil })
	bg := context.Background()
	at := time.Now().Unix() - 60
	waits := func(mm Master, want bool) {
		t.Helper()
		SetMaster(mm)
		if err := w.m.askCodes(bg, w.st); err != nil {
			t.Fatal(err)
		}
		if got := w.pub.masterCode.Load() != 0; got != want {
			t.Fatalf("waits %v, want %v", got, want)
		}
	}
	waits(&codesMaster{asked: []CodeAsked{{"pub", at}}}, true)
	waits(&codesMaster{down: true}, true)
	waits(&codesMaster{old: true}, false)
	waits(&codesMaster{asked: []CodeAsked{{"pub", at}}}, true)
	waits(nil, false)
	w.pub.masterCode.Store(at)
	w.m.codeTyped(bg, w.pub)
	if w.pub.masterCode.Load() != 0 {
		t.Fatal("typed with no master: still waits")
	}
}

// the texts asked of the master are forgotten once they may be asked again
func TestAskedForgotten(t *testing.T) {
	x, _ := testIndex(t)
	SetMaster(countsMaster{})
	defer SetMaster(nil)
	bg := context.Background()
	asked.Lock()
	asked.at, asked.swept = map[string]time.Time{"old": time.Now().Add(-time.Second)}, time.Time{}
	asked.Unlock()
	x.fromMaster(bg, "pub", "film", &searchTimes{})
	x.fromMaster(bg, "pub", strings.Repeat("a", maxText+1), &searchTimes{})
	asked.Lock()
	defer asked.Unlock()
	if len(asked.at) != 1 || asked.at["pub|film"].IsZero() {
		t.Fatal(asked.at)
	}
}
