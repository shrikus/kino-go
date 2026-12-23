package gate

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What a torrent says of its pieces and files goes into TorrServer's arithmetic as it is: a piece length of 0 is a
// division by zero that ends the whole process, a million pieces are half a gigabyte of its memory, and a piece is
// kept on the disk whole, past the cache's limit.
const (
	maxPiece  = 64 << 20
	maxPieces = 1 << 18  // 256 GB in pieces of 1 MB, 16 TB in the largest
	maxTotal  = 1 << 50  // bytes: sums stay far from the end of int64
	maxPairs  = 4 << 30  // pieces × files: TorrServer goes over the files for each piece
	manyHeavy = 40 << 14 // pieces of large torrents one account may add in heavyFor (some 300 MB in TorrServer)
	heavy     = 1 << 14  // a torrent of fewer pieces is not counted
	heavyFor  = 2 * time.Minute
)

var (
	errBroken = errors.New("файл раздачи повреждён: размеры в нём не сходятся")
	errLarge  = errors.New("раздача слишком большая для арендованного TorrServer")
	errHeavy  = errors.New("слишком много больших раздач подряд, попробуйте через пару минут")
	errPiece  = errors.New("у раздачи слишком большие части: арендованный TorrServer такие не принимает")
)

// fields: a dictionary's values; nil: not one, or a key is there twice (TorrServer would take the other one)
func (d bdict) fields() map[string][]byte {
	b := d.b
	if len(b) == 0 || b[0] != 'd' {
		return nil
	}
	out := map[string][]byte{}
	for i := 1; i < len(b); {
		if b[i] == 'e' {
			return out
		}
		ks, ke, ok := bstring(b, i)
		if !ok {
			return nil
		}
		end := bskip(b, ke, 0)
		if end < 0 {
			return nil
		}
		k := string(b[ks:ke])
		if _, twice := out[k]; twice {
			return nil
		}
		out[k] = b[ke:end]
		i = end
	}
	return nil
}

// bint: an integer's value; one that is not there is 0
func bint(raw []byte) (int64, bool) {
	if raw == nil {
		return 0, true
	}
	if len(raw) < 3 || raw[0] != 'i' {
		return 0, false
	}
	n, err := strconv.ParseInt(string(raw[1:len(raw)-1]), 10, 64)
	return n, err == nil
}

// checkTorrent: a .torrent TorrServer can take, and not a private tracker's (its info says private: 1; a client on a
// shared server's address with a viewer's passkey is what such trackers ban for)
func checkTorrent(b []byte) error {
	_, _, err := readInfo(b)
	return err
}

// readInfo: checkTorrent, and the torrent's hash and number of pieces
func readInfo(b []byte) (hash string, pieces int, err error) {
	raw, ok := bdict{b: b}.find("info")
	if !ok {
		return "", 0, errNotTorr
	}
	in := bdict{b: raw}.fields()
	if in == nil || in["name"] == nil {
		return "", 0, errNotTorr
	}
	if p := in["private"]; p != nil && string(p) != "i0e" {
		return "", 0, errPrivate
	}
	lengths := []int64{0}
	if files := in["files"]; files != nil {
		if files[0] != 'l' {
			return "", 0, errBroken
		}
		if l := blist(files); len(l) > 0 { // an empty one is a single file's, as TorrServer reads it
			lengths = lengths[:0]
			for _, f := range l {
				x := bdict{b: f}.fields()
				n, ok := bint(x["length"])
				if x == nil || !ok {
					return "", 0, errBroken
				}
				lengths = append(lengths, n)
			}
		}
	}
	if _, ok := bint(in["length"]); !ok {
		return "", 0, errBroken
	}
	if len(blist(in["files"])) == 0 {
		lengths[0], _ = bint(in["length"])
	}
	piece, ok := bint(in["piece length"])
	if !ok {
		return "", 0, errBroken
	}
	if raw := in["pieces"]; raw != nil {
		s, e, ok := bstring(raw, 0)
		if !ok || (e-s)%20 != 0 {
			return "", 0, errBroken
		}
		pieces = (e - s) / 20
	}
	total, err := checkSizes(piece, pieces, lengths)
	if err != nil {
		return "", 0, err
	}
	// a v2 torrent without the v1 part lists its files elsewhere: nothing to count here, and TorrServer sees it empty
	if v, _ := bint(in["meta version"]); total == 0 && (v != 2 || in["file tree"] == nil) {
		return "", 0, errBroken
	}
	if int64(pieces) != (total+piece-1)/piece {
		return "", 0, errBroken
	}
	h := sha1.Sum(raw)
	return hex.EncodeToString(h[:]), pieces, nil
}

// checkSizes: the numbers TorrServer counts with; files of no length beside real ones are fine
func checkSizes(piece int64, pieces int, lengths []int64) (total int64, err error) {
	if piece <= 0 {
		return 0, errBroken
	}
	if piece > maxPiece {
		return 0, errPiece
	}
	for _, n := range lengths {
		if n < 0 {
			return 0, errBroken
		}
		if n > maxTotal || total+n > maxTotal {
			return 0, errLarge
		}
		total += n
	}
	if pieces > maxPieces || int64(pieces)*int64(len(lengths)) > maxPairs {
		return 0, errLarge
	}
	return total, nil
}

// known: the torrents whose sizes were looked at (a hash says what is in it: once is enough)
type known struct {
	mu sync.Mutex
	m  map[string]error
}

func (k *known) get(hash string) (err error, ok bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	err, ok = k.m[hash]
	return err, ok
}

func (k *known) set(hash string, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.m == nil || len(k.m) >= 20000 {
		k.m = map[string]error{}
	}
	k.m[hash] = err
}

// weights: large torrents each account added lately
type weights struct {
	mu sync.Mutex
	m  map[string]map[string]weight // login -> hash
}

type weight struct {
	pieces int
	at     time.Time
}

// add: whether the account may add one more of so many pieces; the same one again is not counted twice
func (x *weights) add(login, hash string, pieces int) bool {
	if pieces < heavy {
		return true
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.m == nil {
		x.m = map[string]map[string]weight{}
	}
	sum := pieces
	for l, hs := range x.m {
		for h, w := range hs {
			if time.Since(w.at) > heavyFor {
				delete(hs, h)
			} else if l == login && h != hash {
				sum += w.pieces
			}
		}
		if len(hs) == 0 {
			delete(x.m, l)
		}
	}
	if sum > manyHeavy {
		return false
	}
	if x.m[login] == nil {
		x.m[login] = map[string]weight{}
	}
	x.m[login][hash] = weight{pieces, time.Now()}
	return true
}

// ready: a magnet's sizes come from other peers, past checkTorrent: they are looked at before anything reads the
// torrent (nothing in TorrServer counts with them until then). The wait for them is the one the stream itself would
// have; a torrent once looked at, or added as a file, costs nothing. false: answered already.
func (g *Gate) ready(ctx context.Context, w http.ResponseWriter, r *http.Request, hash string) bool {
	err, ok := g.sizes.get(hash)
	if !ok {
		var code int
		var b []byte
		if err, code, b = g.look(ctx, hash); code != 0 {
			reply(w, code, b)
			return false
		}
		if errors.Is(err, errBroken) || errors.Is(err, errPiece) || errors.Is(err, errLarge) {
			g.sizes.set(hash, err)
			g.rem(hash) // it holds TorrServer's memory for nothing, whoever has it in a list
		} else if err != nil {
			g.down(w, r, err)
			return false
		} else {
			g.sizes.set(hash, nil)
		}
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

// look: the sizes as TorrServer has them; code: its refusal, handed over as it is
func (g *Gate) look(ctx context.Context, hash string) (err error, code int, b []byte) {
	r := (&http.Request{Header: http.Header{}}).WithContext(ctx)
	res, err := g.send(r, http.MethodGet, "/stream", url.Values{"link": {hash}, "stat": {""}}, "", nil)
	if err != nil {
		return err, 0, nil
	}
	b, err = io.ReadAll(io.LimitReader(res.Body, 32<<20))
	res.Body.Close()
	if err != nil {
		return err, 0, nil
	}
	if res.StatusCode != 200 {
		return nil, res.StatusCode, b
	}
	var st struct {
		Files []struct {
			Length int64 `json:"length"`
		} `json:"file_stats"`
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return err, 0, nil
	}
	lengths := make([]int64, 0, len(st.Files))
	for _, f := range st.Files {
		lengths = append(lengths, f.Length)
	}
	for try := 0; ; try++ {
		var c struct{ PiecesLength, PiecesCount *int64 }
		code, b, err := g.ask(r, "/cache", map[string]any{"action": "get", "hash": hash})
		if err != nil {
			return err, 0, nil
		}
		if code == 200 && json.Unmarshal(b, &c) == nil && c.PiecesLength != nil && c.PiecesCount != nil {
			_, err := checkSizes(*c.PiecesLength, int(min(max(*c.PiecesCount, 0), maxPieces+1)), lengths)
			return err, 0, nil
		}
		if try == 4 { // dropped meanwhile: not let through unseen
			return errors.New("TorrServer does not tell the torrent's pieces"), 0, nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err(), 0, nil
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// bigFile: a .torrent larger than this waits for its turn: read, cleaned and sent on it is in memory a few times over
const (
	bigFile = 1 << 20
	maxBig  = 4
)

// readTorrent: a .torrent's bytes; done (never nil) once they are not needed
func (g *Gate) readTorrent(login string, src io.Reader) (b []byte, done func(), err error) {
	done = func() {}
	var buf bytes.Buffer
	if n, err := io.CopyN(&buf, src, bigFile); err == io.EOF {
		return buf.Bytes(), done, nil
	} else if err != nil || n < bigFile {
		return nil, done, errNotTorr
	}
	own, ok := g.busy.take(login+" big", 1)
	if !ok {
		return nil, done, errBusy
	}
	all, ok := g.busy.take(" big", maxBig) // no login begins with a space
	if !ok {
		own()
		return nil, done, errBusy
	}
	done = func() { all(); own() }
	if _, err := io.Copy(&buf, io.LimitReader(src, maxTorrent+1-bigFile)); err != nil || buf.Len() > maxTorrent {
		done()
		return nil, func() {}, errNotTorr
	}
	return buf.Bytes(), done, nil
}

var errBusy = errors.New("слишком много больших файлов раздач сразу, попробуйте ещё раз")

// hashLocks: one torrent is added to and taken off TorrServer one after another: taken off for its last owner while
// another adds it, it would be gone for the new one
type hashLocks struct {
	mu sync.Mutex
	m  map[string]*hashLock
}

type hashLock struct {
	mu sync.Mutex
	n  int
}

func (l *hashLocks) lock(hash string) (unlock func()) {
	hash = strings.ToLower(hash)
	l.mu.Lock()
	if l.m == nil {
		l.m = map[string]*hashLock{}
	}
	x := l.m[hash]
	if x == nil {
		x = &hashLock{}
		l.m[hash] = x
	}
	x.n++
	l.mu.Unlock()
	x.mu.Lock()
	return func() {
		x.mu.Unlock()
		l.mu.Lock()
		if x.n--; x.n == 0 {
			delete(l.m, hash)
		}
		l.mu.Unlock()
	}
}
