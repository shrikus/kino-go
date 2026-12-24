package gate

import (
	"bytes"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"kino-go/core"
)

const maxTorrent = 16 << 20

var (
	errPrivate = errors.New("раздача закрытого трекера: на арендованном TorrServer играют только открытые, иначе трекер может заблокировать ваш аккаунт")
	errNotTorr = errors.New("по ссылке не .torrent-файл")
)

// fetcher: a client for .torrent files; check refuses the addresses it may not reach, redirects' too
func fetcher(check func(string, string, syscall.RawConn) error) *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: check}
	return &http.Client{
		Timeout:   40 * time.Second,
		Transport: &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: time.Minute},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// a link may lead to a magnet: the caller reads the Location
			if len(via) >= 5 || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

// magnetHash: a magnet's info hash in lower-case hex ("" — none)
func magnetHash(link string) string {
	u, err := url.Parse(link)
	if err != nil || !strings.EqualFold(u.Scheme, "magnet") {
		return ""
	}
	for _, xt := range u.Query()["xt"] {
		h, ok := strings.CutPrefix(strings.ToLower(xt), "urn:btih:")
		if !ok {
			continue
		}
		if len(h) == 32 {
			if b, err := base32.StdEncoding.DecodeString(strings.ToUpper(h)); err == nil {
				h = hex.EncodeToString(b)
			}
		}
		if reHash.MatchString(h) {
			return h
		}
	}
	return ""
}

const maxTrackers = 50

// httpTrackers: the http trackers TorrServer may call (with their subdomains). It calls whatever a torrent names, its
// own network too, and reads the answer whole into memory; a name says nothing of where it leads. A udp one gets no
// request anything would act on, and answers in one packet.
var httpTrackers = []string{"t-ru.org", "rutracker.org", "rutracker.cc", "rutracker.net", "nnm-club.info", "nnm-club.me",
	"nnm-club.cc", "nnm-club.ws", "nnmclub.to", "torrent4me.com", "tor4me.info", "tor2me.info", "tapochek.net", "megapeer.vip", "megapeer.ru",
	"rutor.info", "rutor.is", "opentor.net", "opentor.org", "torrent.by", "bitru.org", "tracktor.site", "tracktor.in", "lostfilm.tv",
	"selezen.org", "ultradox.org", "opentrackr.org", "openbittorrent.com", "gbitt.info", "tamersunion.org"}

func goodTracker(tr string) bool {
	t, err := url.Parse(tr)
	if err != nil || len(tr) > 500 {
		return false
	}
	h := strings.ToLower(t.Hostname())
	switch t.Scheme {
	case "udp":
		return net.ParseIP(h) == nil && strings.Contains(strings.Trim(h, "."), ".")
	case "http", "https":
		if p := t.Port(); p == "8090" { // TorrServer's own
			return false
		}
		for _, x := range httpTrackers {
			if h == x || strings.HasSuffix(h, "."+x) {
				return true
			}
		}
	}
	return false
}

// cleanTorrent: the .torrent with only what is needed — its info and good trackers
func cleanTorrent(b []byte) []byte {
	root := bdict{b: b}
	info, _ := root.find("info")
	var trs []string
	add := func(raw []byte) {
		if s, e, ok := bstring(raw, 0); ok && e == len(raw) && len(trs) < maxTrackers {
			if tr := string(raw[s:e]); goodTracker(tr) && !slices.Contains(trs, tr) {
				trs = append(trs, tr)
			}
		}
	}
	if x, ok := root.find("announce"); ok {
		add(x)
	}
	if x, ok := root.find("announce-list"); ok {
		for _, tier := range blist(x) {
			for _, tr := range blist(tier) {
				add(tr)
			}
		}
	}
	str := func(s string) string { return strconv.Itoa(len(s)) + ":" + s }
	var out bytes.Buffer
	out.Grow(len(info) + 1024)
	out.WriteByte('d')
	if len(trs) > 0 {
		out.WriteString(str("announce") + str(trs[0]) + str("announce-list") + "l")
		for _, tr := range trs {
			out.WriteString("l" + str(tr) + "e")
		}
		out.WriteByte('e')
	}
	out.WriteString(str("info"))
	out.Write(info)
	out.WriteByte('e')
	return out.Bytes()
}

// blist: the raw values of a bencoded list (none: not a list)
func blist(b []byte) (out [][]byte) {
	if len(b) == 0 || b[0] != 'l' {
		return nil
	}
	for i := 1; i < len(b) && b[i] != 'e'; {
		end := bskip(b, i, 0)
		if end < 0 {
			return out
		}
		out = append(out, b[i:end])
		i = end
	}
	return out
}

// cleanMagnet: the magnet with only what is needed — its hash, name and trackers at public names; web seeds and
// sources are addresses TorrServer would call
func cleanMagnet(link string) (clean, hash string) {
	hash = magnetHash(link)
	if hash == "" {
		return "", ""
	}
	u, _ := url.Parse(link)
	in := u.Query()
	out := url.Values{}
	if dn := in.Get("dn"); dn != "" {
		out.Set("dn", dn)
	}
	for i, tr := range in["tr"] {
		if i < maxTrackers && goodTracker(tr) {
			out.Add("tr", tr)
		}
	}
	clean = "magnet:?xt=urn:btih:" + hash
	if len(out) > 0 {
		clean += "&" + out.Encode()
	}
	return clean, hash
}

// load: what link leads to — a .torrent's bytes, or a clean magnet; done (never nil) once the bytes are not needed
func (g *Gate) load(r *http.Request, login, link string) (file []byte, magnet string, done func(), err error) {
	done = func() {}
	link = strings.ReplaceAll(strings.TrimSpace(link), "&amp;", "&")
	if h := strings.ToLower(link); reHash.MatchString(h) {
		return nil, "magnet:?xt=urn:btih:" + h, done, nil
	}
	if strings.HasPrefix(strings.ToLower(link), "magnet:") {
		m, h := cleanMagnet(link)
		if h == "" {
			return nil, "", done, errors.New("в magnet-ссылке нет хеша раздачи")
		}
		return nil, m, done, nil
	}
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, "", done, errors.New("нужна magnet-ссылка или адрес .torrent-файла")
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, link, nil)
	if err != nil {
		return nil, "", done, errNotTorr
	}
	res, err := g.fetch.Do(req)
	if err != nil {
		if errors.Is(err, core.ErrPrivate) {
			return nil, "", done, errors.New("арендованный TorrServer не достаёт до домашних адресов: файл раздачи лежит в домашней сети")
		}
		// the error names the link, and the link holds the viewer's key
		return nil, "", done, errors.New("файл раздачи не скачался")
	}
	defer res.Body.Close()
	if loc := res.Header.Get("Location"); strings.HasPrefix(strings.ToLower(loc), "magnet:") {
		if m, h := cleanMagnet(loc); h != "" {
			return nil, m, done, nil
		}
	}
	if res.StatusCode != 200 {
		return nil, "", done, errors.New("файл раздачи не скачался: HTTP " + strconv.Itoa(res.StatusCode))
	}
	file, done, err = g.readTorrent(login, res.Body)
	return file, "", done, err
}

type torrentsReq struct {
	Action string `json:"action"`
	Link   string `json:"link"`
	Hash   string `json:"hash"`
	Title  string `json:"title"`
	Poster string `json:"poster"`
	Save   bool   `json:"save_to_db"`
}

func (g *Gate) torrents(w http.ResponseWriter, r *http.Request, a Account) {
	var q torrentsReq
	if err, ok := g.body(w, r, a, &q); !ok {
		return
	} else if err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	q.Hash = strings.ToLower(q.Hash)
	switch q.Action {
	case "list":
		if done, ok := g.asked(w, a); ok {
			defer done()
			g.list(w, r, a)
		}
		return
	case "wipe":
		for h := range g.own.of(a.Login) {
			g.remove(a, h)
		}
		w.WriteHeader(200)
		return
	case "add":
		done, ok := g.busy.take(a.Login+" add", maxAdd)
		if !ok {
			fail(w, http.StatusTooManyRequests, "слишком много раздач сразу")
			return
		}
		defer done()
		file, magnet, read, err := g.load(r, a.Login, q.Link)
		defer read()
		if err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		g.add(w, r, a, file, magnet, q.Title, q.Poster, q.Save)
		return
	case "get", "set", "rem", "drop":
	default:
		fail(w, http.StatusBadRequest, "unknown action")
		return
	}
	if !g.own.has(a.Login, q.Hash) {
		fail(w, http.StatusNotFound, "нет такой раздачи")
		return
	}
	switch q.Action {
	case "get":
		done, ok := g.asked(w, a)
		if !ok {
			return
		}
		defer done()
		code, b, err := g.ask(r, "/torrents", map[string]any{"action": "get", "hash": q.Hash})
		if err != nil {
			g.down(w, r, err)
			return
		}
		if code == 200 {
			if err := g.seen(r.Context(), a.Login, q.Hash, b); err != nil {
				fail(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		g.replyTorrent(w, code, b, a)
	case "set":
		g.own.set(a.Login, q.Hash, q.Title, q.Poster)
		w.WriteHeader(200)
	case "rem":
		g.remove(a, q.Hash)
		w.WriteHeader(200)
	case "drop":
		// the torrent stops for everybody: only when nobody else has it or watches it
		defer g.locks.lock(q.Hash)()
		if !g.own.shared(a.Login, q.Hash) && !g.live.watched(q.Hash, "") {
			if code, _, err := g.ask(r, "/torrents", map[string]any{"action": "drop", "hash": q.Hash}); err == nil && code == 200 {
				g.fresh.done(q.Hash)
			}
		}
		w.WriteHeader(200)
	}
}

// remove: out of the account's list, and off TorrServer when it was the last one's
func (g *Gate) remove(a Account, hash string) {
	defer g.locks.lock(hash)()
	if !g.own.remove(a.Login, hash) && g.rem(hash) != nil {
		g.drop([]string{hash}) // later, then
	}
}

// add: a .torrent (or a magnet) given to TorrServer, noted as the account's
func (g *Gate) add(w http.ResponseWriter, r *http.Request, a Account, file []byte, magnet, title, poster string, save bool) {
	var code int
	var b []byte
	var err error
	title = cut(title, maxTitle)
	hash := magnetHash(magnet)
	if magnet == "" {
		h, pieces, err := readInfo(file)
		if err == nil && !g.large.add(a.Login, h, pieces) {
			err = errHeavy
		}
		if err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		hash = h
		g.sizes.set(h, size{pieces: pieces})
		g.fresh.done(h)
	} else if err := g.mayAdd(a.Login, hash); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	unlock := sync.OnceFunc(g.locks.lock(hash))
	defer unlock()
	if magnet != "" {
		code, b, err = g.ask(r, "/torrents", map[string]any{"action": "add", "link": magnet, "title": title, "save_to_db": save})
	} else {
		var body bytes.Buffer
		body.Grow(len(file) + 4096)
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("file", "a.torrent")
		fw.Write(cleanTorrent(file))
		mw.WriteField("title", title)
		if save {
			mw.WriteField("save", "true")
		}
		mw.Close()
		var res *http.Response
		if res, err = g.send(r, http.MethodPost, "/torrent/upload", nil, mw.FormDataContentType(), &body); err == nil {
			code = res.StatusCode
			b, err = io.ReadAll(io.LimitReader(res.Body, 32<<20))
			res.Body.Close()
		}
	}
	if err != nil {
		g.down(w, r, err)
		return
	}
	var got struct {
		Hash string `json:"hash"`
	}
	if code != 200 {
		g.fresh.done(hash) // it has not taken it
		reply(w, code, b)  // TorrServer's own words (the client knows some of them)
		return
	}
	if json.Unmarshal(b, &got) != nil || !reHash.MatchString(strings.ToLower(got.Hash)) {
		fail(w, http.StatusBadRequest, "TorrServer не принял раздачу")
		return
	}
	gone := g.own.add(a.Login, strings.ToLower(got.Hash), title, poster)
	unlock()
	g.drop(gone)
	g.replyTorrent(w, code, b, a)
}

func (g *Gate) upload(w http.ResponseWriter, r *http.Request, a Account) {
	done, ok := g.busy.take(a.Login+" add", maxAdd)
	if !ok {
		fail(w, http.StatusTooManyRequests, "слишком много раздач сразу")
		return
	}
	defer done()
	r.Body = http.MaxBytesReader(w, r.Body, maxTorrent+1<<20)
	http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Minute)) // one sent by drops holds a turn
	mr, err := r.MultipartReader()
	if err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	// part by part: the fields come before the file or after it
	var file []byte
	fields := map[string]string{}
	for range 32 {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			fail(w, http.StatusBadRequest, "bad request")
			return
		}
		if p.FileName() == "" {
			v, _ := io.ReadAll(io.LimitReader(p, 8<<10))
			fields[p.FormName()] = string(v)
		} else if file == nil { // one: the clients send one
			b, read, err := g.readTorrent(a.Login, p)
			defer read()
			if err != nil {
				fail(w, http.StatusBadRequest, err.Error())
				return
			}
			file = b
		}
	}
	if len(file) == 0 {
		fail(w, http.StatusBadRequest, errNotTorr.Error())
		return
	}
	g.add(w, r, a, file, "", fields["title"], fields["poster"], fields["save"] != "")
}

// mine: a torrent as TorrServer gives it, with the account's own title and poster; what others wrote is dropped
func mine(t map[string]any, x owned) map[string]any {
	if x.Title != "" {
		t["title"] = x.Title
	} else {
		t["title"] = t["name"]
	}
	t["poster"] = x.Poster
	delete(t, "data")
	delete(t, "category")
	delete(t, "torrs_hash") // packs the trackers of whoever added it first, their key among them
	return t
}

func (g *Gate) replyTorrent(w http.ResponseWriter, code int, b []byte, a Account) {
	var t map[string]any
	if code != 200 || json.Unmarshal(b, &t) != nil {
		reply(w, code, b)
		return
	}
	h, _ := t["hash"].(string)
	core.WriteJSON(w, 200, mine(t, g.own.of(a.Login)[strings.ToLower(h)]))
}

func (g *Gate) list(w http.ResponseWriter, r *http.Request, a Account) {
	res, err := g.send(r, http.MethodPost, "/torrents", nil, "application/json", strings.NewReader(`{"action":"list"}`))
	if err != nil {
		g.down(w, r, err)
		return
	}
	defer res.Body.Close()
	// everybody's, one by one: only the account's own are kept, however long the others make the list
	dec, own, out := json.NewDecoder(res.Body), g.own.of(a.Login), []map[string]any{}
	_, err = dec.Token()
	for err == nil && dec.More() {
		var t map[string]any
		if err = dec.Decode(&t); err != nil {
			break
		}
		h, _ := t["hash"].(string)
		if x, ok := own[strings.ToLower(h)]; ok {
			out = append(out, mine(t, x))
		}
	}
	if err != nil || res.StatusCode != 200 {
		fail(w, http.StatusBadGateway, "TorrServer на сервере не отдал список")
		return
	}
	core.WriteJSON(w, 200, out)
}

// bdict: a bencoded dictionary
type bdict struct{ b []byte }

// find: the raw value of a key
func (d bdict) find(key string) ([]byte, bool) {
	b := d.b
	if len(b) == 0 || b[0] != 'd' {
		return nil, false
	}
	for i := 1; i < len(b) && b[i] != 'e'; {
		ks, ke, ok := bstring(b, i)
		if !ok {
			return nil, false
		}
		end := bskip(b, ke, 0)
		if end < 0 {
			return nil, false
		}
		if string(b[ks:ke]) == key {
			return b[ke:end], true
		}
		i = end
	}
	return nil, false
}

func bstring(b []byte, i int) (start, end int, ok bool) {
	c := bytes.IndexByte(b[i:min(len(b), i+12)], ':')
	if c <= 0 {
		return 0, 0, false
	}
	n, err := strconv.Atoi(string(b[i : i+c]))
	start = i + c + 1
	if err != nil || n < 0 || n > len(b)-start {
		return 0, 0, false
	}
	return start, start + n, true
}

// bskip: where the value at i ends (-1: not bencode)
func bskip(b []byte, i, depth int) int {
	if i >= len(b) || depth > 64 {
		return -1
	}
	switch c := b[i]; {
	case c == 'i':
		e := bytes.IndexByte(b[i:], 'e')
		if e < 0 {
			return -1
		}
		return i + e + 1
	case c == 'l' || c == 'd':
		for i++; i < len(b) && b[i] != 'e'; {
			if i = bskip(b, i, depth+1); i < 0 {
				return -1
			}
		}
		if i >= len(b) {
			return -1
		}
		return i + 1
	case c >= '0' && c <= '9':
		if _, e, ok := bstring(b, i); ok {
			return e
		}
	}
	return -1
}
