package trackers

import (
	"context"
	"errors"
	"testing"
	"time"
)

type codesMaster struct {
	Master
	asked []CodeAsked
	typed []string
	down  bool
}

func (c *codesMaster) Codes(context.Context) ([]CodeAsked, error) { return c.asked, nil }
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
	defer func(f func(context.Context, string), g func() bool) { tellAdmins, codeHere = f, g; SetMaster(nil) }(tellAdmins, codeHere)
	tellAdmins, codeHere = func(context.Context, string) { told++ }, func() bool { return true }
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
	if told != 1 {
		t.Fatal("one code told twice")
	}
	mm.asked[0].At++
	w.pub.health.reset()
	ask()
	if told != 2 {
		t.Fatal("the new asking not told")
	}
}
