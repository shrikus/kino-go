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
	"net"
	"strings"
	"time"
)

// xScreen: a connection to a display, able to read its screen and move its pointer
type xScreen struct {
	conn   net.Conn
	root   uint32 // the first screen's root window
	w, h   int
	opcode byte // XTEST's major opcode on this server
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
	if _, err := x.conn.Write([]byte{43, 0, 1, 0}); err == nil {
		io.ReadFull(x.conn, make([]byte, 32))
	}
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
	reply := make([]byte, 32)
	if _, err := io.ReadFull(x.conn, reply); err != nil {
		return err
	}
	if reply[0] != 1 || reply[8] == 0 {
		return errors.New("X server without XTEST")
	}
	x.opcode = reply[9]
	return nil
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
	head := make([]byte, 32)
	if _, err := io.ReadFull(x.conn, head); err != nil {
		return nil, err
	}
	n := int(binary.LittleEndian.Uint32(head[4:])) * 4
	data := make([]byte, n)
	if _, err := io.ReadFull(x.conn, data); err != nil {
		return nil, err
	}
	if head[0] != 1 {
		return nil, fmt.Errorf("X server: GetImage refused (%d)", head[1])
	}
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
