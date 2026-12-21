package trackers

import (
	"image"
	"image/draw"
	"image/png"
	"os"
	"strings"
	"testing"
)

// Turnstile's widget as Firefox draws it, with its box to tick: found on a screen wherever it is, and not on one
// without it
func TestTurnstileCheckbox(t *testing.T) {
	f, err := os.Open("testscreens/turnstile_box.png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	widget, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	screen := image.NewRGBA(image.Rect(0, 0, 1280, 900))
	draw.Draw(screen, screen.Bounds(), image.White, image.Point{}, draw.Src)
	at := image.Pt(500, 300)
	draw.Draw(screen, widget.Bounds().Add(at), widget, image.Point{}, draw.Src)
	x, y, ok := turnstileCheckbox(screen)
	// the box's centre in the picture: 41, 47
	if !ok || abs(x-(at.X+41)) > 2 || abs(y-(at.Y+47)) > 2 {
		t.Fatalf("box at %d,%d (%v), want ~%d,%d", x, y, ok, at.X+41, at.Y+47)
	}
	blank := image.NewRGBA(image.Rect(0, 0, 1280, 900))
	draw.Draw(blank, blank.Bounds(), image.White, image.Point{}, draw.Src)
	if _, _, ok := turnstileCheckbox(blank); ok {
		t.Fatal("a box on a blank screen")
	}
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func TestFirefoxPrefs(t *testing.T) {
	p := firefoxPrefs("127.0.0.1:4567", "Mozilla/5.0 (X11; Linux x86_64; rv:153.0) Gecko/20100101 Firefox/153.0")
	for _, want := range []string{`user_pref("network.proxy.ssl_port", 4567);`, `user_pref("network.proxy.http", "127.0.0.1");`,
		`user_pref("general.useragent.override", "Mozilla/5.0 (X11; Linux x86_64; rv:153.0) Gecko/20100101 Firefox/153.0");`} {
		if !strings.Contains(p, want) {
			t.Errorf("no %s in\n%s", want, p)
		}
	}
}
