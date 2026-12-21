package trackers

// The server's browser seen and moved as a person at its screen would: through the X server of its virtual screen
// (Xvfb), not through any browser protocol. The screen is read with GetImage and the mouse is moved with XTEST's
// fake input, so the events the page gets are a real mouse's and no page is ever touched by a script. The X11
// protocol is spoken directly (the setup, QueryExtension, GetImage, XTestFakeInput, GetInputFocus) over the
// display's local socket; Xvfb runs here without authorization.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	mrand "math/rand/v2"
	"net"
	"strings"
	"time"
)

// xScreen: a connection to a display, able to read its screen, move its pointer and type on its keyboard
type xScreen struct {
	conn         net.Conn
	root         uint32 // the first screen's root window
	w, h         int
	opcode       byte            // XTEST's major opcode on this server
	minKC, maxKC byte            // the keyboard's keycodes
	keymap       map[uint32]byte // a keysym to the keycode that gives it unshifted
	spare        []byte          // keycodes with no keysym: any character is typed through them
	typed        int
}

// dialX: a display's X server (":N"), with its XTEST extension
func dialX(display string) (*xScreen, error) {
	n := strings.TrimPrefix(display, ":")
	if n == "" || strings.ContainsAny(n, "/.") {
		return nil, fmt.Errorf("display %q", display)
	}
	conn, err := net.DialTimeout("unix", "/tmp/.X11-unix/X"+n, 3*time.Second)
	if err != nil {
		return nil, err
	}
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	x := &xScreen{conn: conn}
	if err := x.setup(); err != nil {
		conn.Close()
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	return x, nil
}

// Close: after the server has taken every event sent (a round trip: GetInputFocus, 43): a connection closed at once
// may lose the last of them (the button's release)
func (x *xScreen) Close() error {
	x.conn.SetDeadline(time.Now().Add(3 * time.Second))
	x.sync()
	return x.conn.Close()
}

// setup: the connection's opening (little-endian, protocol 11.0, no authorization), the first screen's root and
// size, then XTEST's opcode
func (x *xScreen) setup() error {
	if _, err := x.conn.Write([]byte{'l', 0, 11, 0, 0, 0, 0, 0, 0, 0, 0, 0}); err != nil {
		return err
	}
	head := make([]byte, 8)
	if _, err := io.ReadFull(x.conn, head); err != nil {
		return err
	}
	rest := make([]byte, int(binary.LittleEndian.Uint16(head[6:]))*4)
	if _, err := io.ReadFull(x.conn, rest); err != nil {
		return err
	}
	if head[0] != 1 || len(rest) < 32 {
		return errors.New("X server refused the connection")
	}
	// the fixed part (32 bytes), the vendor's name (padded to 4), the pixmap formats (8 bytes each), then the screens
	vendor := int(binary.LittleEndian.Uint16(rest[16:]))
	formats := int(rest[21])
	at := 32 + (vendor+3)/4*4 + 8*formats
	if len(rest) < at+24 {
		return errors.New("X server: a short setup")
	}
	x.minKC, x.maxKC = rest[26], rest[27]
	x.root = binary.LittleEndian.Uint32(rest[at:])
	x.w = int(binary.LittleEndian.Uint16(rest[at+20:]))
	x.h = int(binary.LittleEndian.Uint16(rest[at+22:]))
	// QueryExtension (98): the name's length, the name padded to 4 bytes
	name := "XTEST"
	q := make([]byte, 8+(len(name)+3)/4*4)
	q[0] = 98
	binary.LittleEndian.PutUint16(q[2:], uint16(len(q)/4))
	binary.LittleEndian.PutUint16(q[4:], uint16(len(name)))
	copy(q[8:], name)
	if _, err := x.conn.Write(q); err != nil {
		return err
	}
	reply, err := x.readReply()
	if err != nil {
		return err
	}
	if reply[8] == 0 {
		return errors.New("X server without XTEST")
	}
	x.opcode = reply[9]
	return nil
}

// readReply: the answer to the last request, the events the server sends every client meanwhile (MappingNotify after
// a keyboard's change) passed over
func (x *xScreen) readReply() ([]byte, error) {
	for {
		head := make([]byte, 32)
		if _, err := io.ReadFull(x.conn, head); err != nil {
			return nil, err
		}
		switch head[0] {
		case 0:
			return nil, fmt.Errorf("X server: error %d", head[1])
		case 1:
			extra := make([]byte, int(binary.LittleEndian.Uint32(head[4:]))*4)
			if _, err := io.ReadFull(x.conn, extra); err != nil {
				return nil, err
			}
			return append(head, extra...), nil
		}
	}
}

// sync: a round trip (GetInputFocus, 43): every request sent before is done
func (x *xScreen) sync() error {
	x.conn.SetDeadline(time.Now().Add(3 * time.Second))
	defer x.conn.SetDeadline(time.Time{})
	if _, err := x.conn.Write([]byte{43, 0, 1, 0}); err != nil {
		return err
	}
	_, err := x.readReply()
	return err
}

// shot: the whole screen as it shows now (GetImage, 73, ZPixmap: 32 bits a pixel, blue first, at 24 bits' depth)
func (x *xScreen) shot() (*image.RGBA, error) {
	req := make([]byte, 20)
	req[0], req[1] = 73, 2
	binary.LittleEndian.PutUint16(req[2:], 5)
	binary.LittleEndian.PutUint32(req[4:], x.root)
	binary.LittleEndian.PutUint16(req[12:], uint16(x.w))
	binary.LittleEndian.PutUint16(req[14:], uint16(x.h))
	binary.LittleEndian.PutUint32(req[16:], 0xffffffff)
	x.conn.SetDeadline(time.Now().Add(10 * time.Second))
	defer x.conn.SetDeadline(time.Time{})
	if _, err := x.conn.Write(req); err != nil {
		return nil, err
	}
	reply, err := x.readReply()
	if err != nil {
		return nil, err
	}
	head, data := reply[:32], reply[32:]
	n := len(data)
	if n < x.w*x.h*4 {
		return nil, fmt.Errorf("X server: an image of %d bytes for %dx%d (depth %d)", n, x.w, x.h, head[1])
	}
	img := image.NewRGBA(image.Rect(0, 0, x.w, x.h))
	for i := 0; i < x.w*x.h; i++ {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = data[i*4+2], data[i*4+1], data[i*4], 255
	}
	return img, nil
}

// fake: one XTestFakeInput (minor 2): an event of type (4 press, 5 release, 6 motion) with detail (a button; for a
// motion 0 = absolute) at x, y of the screen
func (x *xScreen) fake(typ, detail byte, px, py int) error {
	b := make([]byte, 36)
	b[0], b[1] = x.opcode, 2
	binary.LittleEndian.PutUint16(b[2:], 9)
	b[4], b[5] = typ, detail
	// time 0 (now), root None (the pointer's screen)
	binary.LittleEndian.PutUint16(b[24:], uint16(int16(px)))
	binary.LittleEndian.PutUint16(b[26:], uint16(int16(py)))
	_, err := x.conn.Write(b)
	return err
}

func (x *xScreen) move(px, py float64) error { return x.fake(6, 0, int(px+0.5), int(py+0.5)) }
func (x *xScreen) down() error               { return x.fake(4, 1, 0, 0) }
func (x *xScreen) up() error                 { return x.fake(5, 1, 0, 0) }

// wheel: the mouse's wheel turned n notches, down (button 5) or up (4)
func (x *xScreen) wheel(down bool, n int) error {
	b := byte(4)
	if down {
		b = 5
	}
	for i := 0; i < n; i++ {
		if err := x.fake(4, b, 0, 0); err != nil {
			return err
		}
		if err := x.fake(5, b, 0, 0); err != nil {
			return err
		}
	}
	return x.sync()
}

// loadKeymap: the keyboard's keysyms (GetKeyboardMapping, 101): which keycode gives a keysym unshifted, and which
// keycodes give none (spare ones, for any character)
func (x *xScreen) loadKeymap() error {
	if x.keymap != nil {
		return nil
	}
	count := int(x.maxKC) - int(x.minKC) + 1
	x.conn.SetDeadline(time.Now().Add(5 * time.Second))
	defer x.conn.SetDeadline(time.Time{})
	if _, err := x.conn.Write([]byte{101, 0, 2, 0, x.minKC, byte(count), 0, 0}); err != nil {
		return err
	}
	reply, err := x.readReply()
	if err != nil {
		return err
	}
	per := int(reply[1])
	syms := reply[32:]
	x.keymap = map[uint32]byte{}
	for i := 0; i < count && (i+1)*per*4 <= len(syms); i++ {
		kc := byte(int(x.minKC) + i)
		empty := true
		for j := 0; j < per; j++ {
			ks := binary.LittleEndian.Uint32(syms[(i*per+j)*4:])
			if ks != 0 {
				empty = false
			}
			if j == 0 && ks != 0 {
				if _, ok := x.keymap[ks]; !ok {
					x.keymap[ks] = kc
				}
			}
		}
		if empty && kc > 8 && len(x.spare) < 4 {
			x.spare = append(x.spare, kc)
		}
	}
	if len(x.spare) < 2 {
		return errors.New("X server: no spare keycodes for typing")
	}
	return nil
}

// keysym: the X keysym of a character — Latin-1 ones are their code, the rest Unicode's (0x01000000 + code)
func keysym(r rune) uint32 {
	if (r >= 0x20 && r <= 0x7e) || (r >= 0xa0 && r <= 0xff) {
		return uint32(r)
	}
	return 0x01000000 + uint32(r)
}

// press: a key down and up
func (x *xScreen) press(kc byte) error {
	if err := x.fake(2, kc, 0, 0); err != nil {
		return err
	}
	time.Sleep(15 * time.Millisecond)
	return x.fake(3, kc, 0, 0)
}

// typeSym: a keysym typed — on its own key when the keyboard has one unshifted, else on a spare key given that keysym
// for the moment (ChangeKeyboardMapping, 100), as xdotool types
func (x *xScreen) typeSym(ks uint32) error {
	if err := x.loadKeymap(); err != nil {
		return err
	}
	if kc, ok := x.keymap[ks]; ok {
		if err := x.press(kc); err != nil {
			return err
		}
		return x.sync()
	}
	kc := x.spare[x.typed%len(x.spare)] // keys taken in turn: a client's mapping of the last one may still be old
	x.typed++
	b := make([]byte, 16)
	b[0], b[1] = 100, 1
	binary.LittleEndian.PutUint16(b[2:], 4)
	b[4], b[5] = kc, 2
	binary.LittleEndian.PutUint32(b[8:], ks)
	binary.LittleEndian.PutUint32(b[12:], ks)
	if _, err := x.conn.Write(b); err != nil {
		return err
	}
	if err := x.sync(); err != nil {
		return err
	}
	time.Sleep(40 * time.Millisecond) // the browser takes the new mapping (MappingNotify) before the key comes
	if err := x.press(kc); err != nil {
		return err
	}
	return x.sync()
}

// typeText: text typed character by character
func (x *xScreen) typeText(text string) error {
	for _, r := range text {
		if r == '\n' {
			r = '\r'
		}
		ks := keysym(r)
		if r == '\r' {
			ks = 0xff0d
		}
		if err := x.typeSym(ks); err != nil {
			return err
		}
		time.Sleep(time.Duration(20+mrand.IntN(40)) * time.Millisecond)
	}
	return nil
}

// xKeys: the keys a page needs that are not text, by the names the client sends
var xKeys = map[string]uint32{
	"Enter": 0xff0d, "Backspace": 0xff08, "Tab": 0xff09, "Escape": 0xff1b, "Delete": 0xffff,
	"ArrowLeft": 0xff51, "ArrowUp": 0xff52, "ArrowRight": 0xff53, "ArrowDown": 0xff54,
}

// modifiers and keys for chords
const (
	xKeyControl uint32 = 0xffe3
	xKeyAlt     uint32 = 0xffe9
	xKeyLeft    uint32 = 0xff51
)

// chord: a modifier held while a key (a keysym, or a character as its keysym) is pressed — Ctrl+W, Alt+Left
func (x *xScreen) chord(mod uint32, key uint32) error {
	if err := x.loadKeymap(); err != nil {
		return err
	}
	mk, ok1 := x.keymap[mod]
	kk, ok2 := x.keymap[key]
	if !ok1 || !ok2 {
		return errors.New("X server: no key for the chord")
	}
	if err := x.fake(2, mk, 0, 0); err != nil {
		return err
	}
	x.press(kk)
	x.fake(3, mk, 0, 0)
	return x.sync()
}
