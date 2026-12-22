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
	"strconv"
	"strings"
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
		t, err := url.Parse(tr)
		if err != nil || i >= 50 || (t.Scheme != "udp" && t.Scheme != "http" && t.Scheme != "https") {
			continue
		}
		if h := t.Hostname(); net.ParseIP(h) == nil && strings.Contains(h, ".") {
			out.Add("tr", tr)
		}
	}
	clean = "magnet:?xt=urn:btih:" + hash
	if len(out) > 0 {
		clean += "&" + out.Encode()
	}
	return clean, hash
}

// load: what link leads to — a .torrent's bytes, or a clean magnet
func (g *Gate) load(r *http.Request, link string) (file []byte, magnet string, err error) {
	link = strings.ReplaceAll(strings.TrimSpace(link), "&amp;", "&")
	if h := strings.ToLower(link); reHash.MatchString(h) {
		return nil, "magnet:?xt=urn:btih:" + h, nil
	}
	if strings.HasPrefix(strings.ToLower(link), "magnet:") {
		m, h := cleanMagnet(link)
		if h == "" {
			return nil, "", errors.New("в magnet-ссылке нет хеша раздачи")
		}
		return nil, m, nil
	}
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, "", errors.New("нужна magnet-ссылка или адрес .torrent-файла")
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, link, nil)
	if err != nil {
		return nil, "", errNotTorr
	}
	res, err := g.fetch.Do(req)
	if err != nil {
		if errors.Is(err, core.ErrPrivate) {
			return nil, "", errors.New("арендованный TorrServer не достаёт до домашних адресов: файл раздачи лежит в домашней сети")
		}
		// the error names the link, and the link holds the viewer's key
		return nil, "", errors.New("файл раздачи не скачался")
	}
	defer res.Body.Close()
	if loc := res.Header.Get("Location"); strings.HasPrefix(strings.ToLower(loc), "magnet:") {
		if m, h := cleanMagnet(loc); h != "" {
			return nil, m, nil
		}
	}
	if res.StatusCode != 200 {
		return nil, "", errors.New("файл раздачи не скачался: HTTP " + strconv.Itoa(res.StatusCode))
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxTorrent+1))
	if err != nil || len(b) > maxTorrent {
		return nil, "", errNotTorr
	}
	return b, "", nil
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
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&q); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	q.Hash = strings.ToLower(q.Hash)
	switch q.Action {
	case "list":
		g.list(w, r, a)
		return
	case "wipe":
		for h := range g.own.of(a.Login) {
			g.remove(r, a, h)
		}
		w.WriteHeader(200)
		return
	case "add":
		file, magnet, err := g.load(r, q.Link)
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
		code, b, err := g.ask(r, "/torrents", map[string]any{"action": "get", "hash": q.Hash})
		if err != nil {
			g.down(w, r, err)
			return
		}
		g.replyTorrent(w, code, b, a)
	case "set":
		g.own.set(a.Login, q.Hash, q.Title, q.Poster)
		w.WriteHeader(200)
	case "rem":
		g.remove(r, a, q.Hash)
		w.WriteHeader(200)
	case "drop":
		// the torrent stops for everybody: only when nobody else has it or watches it
		if !g.own.shared(a.Login, q.Hash) && !g.live.watched(q.Hash) {
			g.ask(r, "/torrents", map[string]any{"action": "drop", "hash": q.Hash})
		}
		w.WriteHeader(200)
	}
}

// remove: out of the account's list, and off TorrServer when it was the last one's
func (g *Gate) remove(r *http.Request, a Account, hash string) {
	if !g.own.remove(a.Login, hash) {
		g.ask(r, "/torrents", map[string]any{"action": "rem", "hash": hash})
	}
}

// add: a .torrent (or a magnet) given to TorrServer, noted as the account's
func (g *Gate) add(w http.ResponseWriter, r *http.Request, a Account, file []byte, magnet, title, poster string, save bool) {
	var code int
	var b []byte
	var err error
	if magnet != "" {
		code, b, err = g.ask(r, "/torrents", map[string]any{"action": "add", "link": magnet, "title": title, "save_to_db": save})
	} else {
		if err := checkTorrent(file); err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("file", "a.torrent")
		fw.Write(file)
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
		reply(w, code, b) // TorrServer's own words (the client knows some of them)
		return
	}
	if json.Unmarshal(b, &got) != nil || !reHash.MatchString(strings.ToLower(got.Hash)) {
		fail(w, http.StatusBadRequest, "TorrServer не принял раздачу")
		return
	}
	g.own.add(a.Login, strings.ToLower(got.Hash), title, poster)
	g.replyTorrent(w, code, b, a)
}

func (g *Gate) upload(w http.ResponseWriter, r *http.Request, a Account) {
	r.Body = http.MaxBytesReader(w, r.Body, maxTorrent+1<<20)
	if err := r.ParseMultipartForm(maxTorrent); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	defer r.MultipartForm.RemoveAll()
	for _, fhs := range r.MultipartForm.File {
		for _, fh := range fhs { // one: the clients send one
			f, err := fh.Open()
			if err != nil {
				break
			}
			b, err := io.ReadAll(io.LimitReader(f, maxTorrent))
			f.Close()
			if err != nil {
				break
			}
			g.add(w, r, a, b, "", r.FormValue("title"), r.FormValue("poster"), r.FormValue("save") != "")
			return
		}
	}
	fail(w, http.StatusBadRequest, errNotTorr.Error())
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
	code, b, err := g.ask(r, "/torrents", map[string]any{"action": "list"})
	if err != nil {
		g.down(w, r, err)
		return
	}
	var all []map[string]any
	if code != 200 || json.Unmarshal(b, &all) != nil {
		fail(w, http.StatusBadGateway, "TorrServer на сервере не отдал список")
		return
	}
	own, out := g.own.of(a.Login), []map[string]any{}
	for _, t := range all {
		h, _ := t["hash"].(string)
		if x, ok := own[strings.ToLower(h)]; ok {
			out = append(out, mine(t, x))
		}
	}
	core.WriteJSON(w, 200, out)
}

// checkTorrent: a .torrent, and not a private tracker's (its info says private: 1; a client on a shared server's
// address with a viewer's passkey is what such trackers ban for)
func checkTorrent(b []byte) error {
	root := bdict{b: b}
	info, ok := root.find("info")
	if !ok {
		return errNotTorr
	}
	in := bdict{b: info}
	if _, ok := in.find("name"); !ok {
		return errNotTorr
	}
	if p, ok := in.find("private"); ok && string(p) == "i1e" {
		return errPrivate
	}
	return nil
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
