// Package adult: «Клубничка» — ThePornDB's catalog (scenes, films, JAV, performers, studios) and the adult trackers'
// releases of it. ThePornDB is asked only through the master (kinoapi's /api/v1/kinogo/tpdb passthrough: its key, its
// cache shared by every KinoGo); the master also matches its adult tracker's releases to ThePornDB, and
// the section by itself shows only what has a release (rpc adult_items); a search, a performer's and a studio's scenes
// are ThePornDB's whole. The pictures are fetched by this server itself and kept in its cache, or for good in a folder
// (pictures_dir: a disk, a NAS share; picdir.go); a picture's address is one this module handed out (no open proxy).
// The releases of a card are the watch module's search over the adult trackers (/m/watch/search?adult=1).
//
// The section is a user's only when an adult tracker is switched on for them (their own account at PornoLab, or one an
// admin opened to them); never a children's profile's.
//
//	GET /m/adult/access                       {"on"}
//	GET /m/adult/home?cat=&tag=               {"rows": [{id, title, items}]}; cat: a section of the adult tracker (its
//	                                          forum's id), tag: ThePornDB's tag — only those of it
//	GET /m/adult/filters?cat=&tag=            {"cats": [{id, title, items}], "tags": [{id, title, items}]} — what has
//	                                          releases; the sections counted with the tag, the tags with the section
//	GET /m/adult/list?kind=&q=&performer=&site=&page=   {"items", "page", "pages"}; kind: scenes, movies, jav;
//	                                          the kind alone (or with cat=, tag=) — those that have a release on the
//	                                          adult tracker
//	GET /m/adult/item/{kind}/{id}             a scene's, a film's or a JAV title's card
//	GET /m/adult/search?q=                    {"scenes", "movies", "jav": items; "performers": [{id, name, photo}];
//	                                          "sites": [{id, name, logo}]} — the first page of each, asked at once
//	GET /m/adult/performer/{id}               a performer: name, photo, bio lines
//	GET /m/adult/img/{key}                    a picture handed out by this module
package adult

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"kino-go/core"
	"kino-go/core/cache"
	"kino-go/core/source"
	"kino-go/modules/kinoapi/api"
	"kino-go/modules/trackers"
)

func init() { core.Register("adult", func() core.Module { return &Module{} }) }

const ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

var (
	// the master's answers: a list an hour, an item a day (the master keeps them as long)
	listPol = cache.Policy{Fresh: time.Hour, Stale: 24 * time.Hour, Keep: 7 * 24 * time.Hour, Negative: time.Minute, Timeout: 25 * time.Second}
	itemPol = cache.Policy{Fresh: 24 * time.Hour, Stale: 7 * 24 * time.Hour, Keep: 30 * 24 * time.Hour, Negative: time.Minute, Timeout: 25 * time.Second}
	// what has a release: ten minutes
	freshPol = cache.Policy{Fresh: 10 * time.Minute, Stale: time.Hour, Keep: 24 * time.Hour, Negative: 30 * time.Second, Timeout: 20 * time.Second}
	imgPol   = cache.Policy{Fresh: 30 * 24 * time.Hour, Keep: 180 * 24 * time.Hour, Negative: time.Hour, Timeout: 20 * time.Second, File: true}
	urlPol   = cache.Policy{Fresh: 365 * 24 * time.Hour, Keep: 365 * 24 * time.Hour}
)

const maxPicture = 8 << 20

// tracker: the adult tracker the master matches to ThePornDB
const tracker = "pornolab"

// Config: modules.adult in /etc/kino.json
type Config struct {
	// PicturesDir: a folder (a disk, a NAS share) the pictures are kept in for good (picdir.go); "" — the cache
	PicturesDir string `json:"pictures_dir"`
}

type Module struct {
	h     *core.Host
	cfg   Config
	dir   *picDir          // the pictures' folder; nil — the cache
	lists *cache.Namespace // the answers about what has a release
	pics  *cache.Namespace // pictures
	urls  *cache.Namespace // a picture's key -> its address
	hc    *http.Client
}

func (m *Module) Manifest() core.Manifest {
	return core.Manifest{ID: "adult", Name: "Клубничка", Version: "1"}
}

func (m *Module) Init(ctx context.Context, h *core.Host) error {
	m.h = h
	if err := h.Config(&m.cfg); err != nil {
		return err
	}
	m.lists = h.Cache("lists")
	m.pics = h.Cache("img")
	m.urls = h.Cache("urls")
	if dir := strings.TrimSpace(m.cfg.PicturesDir); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		m.dir = &picDir{dir: dir}
		// the pictures kept in the cache before the folder came: fetched again into the folder (one copy, not two)
		go func() {
			if err := m.pics.Drop(); err != nil {
				h.Log().Warn("adult: the pictures' cache not dropped", "err", err)
			}
		}()
	}
	m.hc = core.OutboundFollow(false, 20*time.Second) // public addresses only
	r := h.HTTP()
	r.HandleFunc("GET /access", m.handleAccess)
	r.HandleFunc("GET /home", m.only(m.handleHome))
	r.HandleFunc("GET /filters", m.only(m.handleFilters))
	r.HandleFunc("GET /list", m.only(m.handleList))
	r.HandleFunc("GET /item/{kind}/{id}", m.only(m.handleItem))
	r.HandleFunc("GET /search", m.only(m.handleSearch))
	r.HandleFunc("GET /performer/{id}", m.only(m.handlePerformer))
	r.HandleFunc("GET /img/{key}", m.only(m.handleImg))
	return nil
}

// Allowed: ctx's user has the section — not a children's profile, and an adult tracker is on for them
func Allowed(ctx context.Context, sources *source.Registry) bool {
	v, ok := core.ViewerOf(ctx)
	if !ok || v.Kids {
		return false
	}
	return len(AdultSources(ctx, sources)) > 0
}

// AdultSources: the adult trackers switched on for ctx's user (none for a children's profile)
func AdultSources(ctx context.Context, sources *source.Registry) []source.Source {
	if v, ok := core.ViewerOf(ctx); ok && v.Kids {
		return nil
	}
	var out []source.Source
	for _, s := range sources.All() {
		if s.Kind() != source.Torrent || !source.HasTag(s, "adult") {
			continue
		}
		if o, ok := s.(interface{ OnFor(context.Context) bool }); ok && !o.OnFor(ctx) {
			continue
		}
		out = append(out, s)
	}
	return out
}

func (m *Module) only(f http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !Allowed(r.Context(), m.h.Sources()) {
			core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "раздел недоступен: включите PornoLab в Настройки → Трекеры"})
			return
		}
		f(w, r)
	}
}

func (m *Module) handleAccess(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	core.WriteJSON(w, 200, map[string]bool{"on": Allowed(r.Context(), m.h.Sources())})
}

// ---- ThePornDB's shapes (the fields used) ----

type tpdbPerson struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Image  string          `json:"image"`
	Thumb  string          `json:"thumbnail"`
	Face   string          `json:"face"`
	Bio    string          `json:"bio"`
	Parent json.RawMessage `json:"parent"`
	Whole  *bool           `json:"is_parent"` // false: a site's own performer, not the one kept whole
	Extras json.RawMessage `json:"extras"`
}

type tpdbItem struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	Type        string            `json:"type"`
	Description string            `json:"description"`
	Date        string            `json:"date"`
	Duration    int               `json:"duration"`
	Image       string            `json:"image"`
	Poster      string            `json:"poster"`
	Posters     map[string]string `json:"posters"`
	Background  map[string]string `json:"background"`
	Trailer     string            `json:"trailer"`
	ExternalID  string            `json:"external_id"`
	Site        struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	} `json:"site"`
	Performers []tpdbPerson `json:"performers"`
	Tags       []struct {
		Name string `json:"name"`
	} `json:"tags"`
	Directors []struct {
		Name string `json:"name"`
	} `json:"directors"`
}

// with: a performer of this name is in it
func (x tpdbItem) with(name string) bool {
	return slices.ContainsFunc(x.Performers, func(p tpdbPerson) bool {
		return strings.EqualFold(strings.TrimSpace(p.Name), strings.TrimSpace(name))
	})
}

type tpdbList struct {
	Data []tpdbItem `json:"data"`
	Meta struct {
		CurrentPage int `json:"current_page"`
		LastPage    int `json:"last_page"`
		Total       int `json:"total"`
	} `json:"meta"`
}

// Item: a tile of the section (a scene, a film, a JAV title)
type Item struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"` // scenes | movies | jav
	Title      string   `json:"title"`
	Poster     string   `json:"poster,omitempty"`
	Backdrop   string   `json:"backdrop,omitempty"`
	Date       string   `json:"date,omitempty"`
	Site       string   `json:"site,omitempty"`
	Performers []string `json:"performers,omitempty"`
	Duration   int      `json:"duration,omitempty"`
	Release    string   `json:"release,omitempty"` // its newest release's title on the tracker
}

// Card: an item's card
type Card struct {
	Item
	Overview   string   `json:"overview,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	Directors  []string `json:"directors,omitempty"`
	SiteID     int      `json:"site_id,omitempty"`
	Trailer    string   `json:"trailer,omitempty"`
	Cast       []Person `json:"cast,omitempty"`
	Search     []string `json:"search"` // what the trackers are searched by, most sure first
	Code       string   `json:"code,omitempty"`
	ExternalID string   `json:"external_id,omitempty"`
}

type Person struct {
	ID    string `json:"id"` // byName + the name: ThePornDB has no page of them
	Name  string `json:"name"`
	Photo string `json:"photo,omitempty"`
}

var kinds = map[string]bool{"scenes": true, "movies": true, "jav": true}

// rpcKinds: the same as the master's matches name them
var rpcKinds = map[string]string{"scenes": "scene", "movies": "movie", "jav": "jav"}

var idRe = regexp.MustCompile(`^[A-Za-z0-9-]{1,80}$`)

// pic: a picture's address as this server's /m/adult/img/{key}, its address kept for the key
func (m *Module) pic(u string) string {
	u = strings.TrimSpace(u)
	if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		return ""
	}
	sum := sha1.Sum([]byte(u))
	key := hex.EncodeToString(sum[:12])
	if _, _, ok := m.urls.Peek(key, urlPol); !ok {
		m.urls.Put(key, []byte(u), urlPol)
	}
	return "/m/adult/img/" + key
}

func first(m map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := m[k]; v != "" {
			return v
		}
	}
	return ""
}

func (m *Module) item(kind string, x tpdbItem) Item {
	poster := first(x.Posters, "large", "full", "medium")
	if poster == "" {
		poster = x.Poster
	}
	back := first(x.Background, "large", "full", "medium")
	if back == "" {
		back = x.Image
	}
	if poster == "" {
		poster = back
	}
	it := Item{ID: x.ID, Kind: kind, Title: strings.TrimSpace(x.Title), Poster: m.pic(poster), Backdrop: m.pic(back), Date: x.Date,
		Site: x.Site.Name, Duration: x.Duration}
	for _, p := range x.Performers {
		if p.Name != "" && len(it.Performers) < 6 {
			it.Performers = append(it.Performers, p.Name)
		}
	}
	return it
}

// tpdb: one of ThePornDB's lists or items, through the master
func (m *Module) tpdb(ctx context.Context, path string, q url.Values, p cache.Policy, out any) error {
	return api.Get(ctx, "/kinogo/tpdb/"+path, q, p, out)
}

// list: a page of a kind's items; by — only those with a performer of this name ("" — all): the search by a name is
// ThePornDB's loose one
func (m *Module) list(ctx context.Context, kind string, q url.Values, by string) ([]Item, int, int, error) {
	var l tpdbList
	if err := m.tpdb(ctx, kind, q, listPol, &l); err != nil {
		return nil, 0, 0, err
	}
	out := make([]Item, 0, len(l.Data))
	for _, x := range l.Data {
		if x.ID != "" && (by == "" || x.with(by)) {
			out = append(out, m.item(kind, x))
		}
	}
	return out, l.Meta.CurrentPage, l.Meta.LastPage, nil
}

// released: an item with its newest release on the adult tracker
type released struct {
	Title string `json:"title"`
	Item  *struct {
		ID         string   `json:"id"`
		Kind       string   `json:"kind"`
		Title      string   `json:"title"`
		Date       string   `json:"date"`
		Site       string   `json:"site"`
		Performers []string `json:"performers"`
		Poster     string   `json:"poster"`
		Background string   `json:"background"`
		Duration   int      `json:"duration"`
		Tags       []string `json:"tags"`
	} `json:"item"`
}

// having: ThePornDB's items of a kind that have a release on the adult tracker, the newest releases first — what the
// section shows by itself: a title nobody has released is of no use there. more: a page after this one
func (m *Module) having(ctx context.Context, kind string, f filter, limit, offset int) (items []Item, more bool, err error) {
	key := fmt.Sprintf("having/%s/%d/%d/%s/%s", kind, limit, offset, f.cat, f.tag)
	data, _, err := m.lists.Get(ctx, key, freshPol, func(ctx context.Context) ([]byte, error) {
		var rows json.RawMessage
		err := api.RPC(ctx, "adult_items", map[string]any{"p_tracker": tracker, "p_kind": rpcKinds[kind], "p_limit": limit + 1,
			"p_offset": offset, "p_cat": f.cat, "p_tag": f.tag}, &rows)
		return rows, err
	})
	if err != nil {
		return nil, false, err
	}
	var rows []released
	if err := json.Unmarshal(data, &rows); err != nil {
		m.lists.Delete(key)
		return nil, false, errors.New("мастер-база: непонятный ответ")
	}
	if len(rows) > limit {
		rows, more = rows[:limit], true
	}
	items = []Item{}
	for _, r := range rows {
		x := r.Item
		if x == nil || x.ID == "" {
			continue
		}
		if f.tag != "" && !slices.Contains(x.Tags, f.tag) {
			return nil, false, errors.New("мастер-база ещё не умеет отбирать по тегам: обновите kinoapi")
		}
		poster := x.Poster
		if poster == "" {
			poster = x.Background
		}
		items = append(items, Item{ID: x.ID, Kind: kind, Title: x.Title, Poster: m.pic(poster), Backdrop: m.pic(x.Background), Date: x.Date,
			Site: x.Site, Performers: x.Performers, Duration: x.Duration, Release: r.Title})
	}
	return items, more, nil
}

// filter: a section of the adult tracker (its forum's id) and a tag of ThePornDB, "" — any
type filter struct{ cat, tag string }

var catRe = regexp.MustCompile(`^[0-9]{1,8}$`)

func filterOf(q url.Values) (f filter, ok bool) {
	f = filter{cat: q.Get("cat"), tag: strings.TrimSpace(q.Get("tag"))}
	return f, (f.cat == "" || catRe.MatchString(f.cat)) && len(f.tag) <= 100
}

// Choice: a section or a tag to choose, and how many items it has
type Choice struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Items int    `json:"items"`
}

// choices: the sections or the tags that have releases (rpc adult_cats, adult_tags); none from a master that does not
// know the call yet
func (m *Module) choices(ctx context.Context, fn string, f filter) ([]Choice, error) {
	key := fmt.Sprintf("choices/%s/%s/%s", fn, f.cat, f.tag)
	data, _, err := m.lists.Get(ctx, key, freshPol, func(ctx context.Context) ([]byte, error) {
		var rows json.RawMessage
		err := api.RPC(ctx, fn, map[string]any{"p_tracker": tracker, "p_cat": f.cat, "p_tag": f.tag, "p_limit": 300}, &rows)
		if errors.Is(err, api.ErrNotFound) {
			return []byte("[]"), nil
		}
		return rows, err
	})
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Cat   string `json:"cat"`
		Tag   string `json:"tag"`
		Items int    `json:"items"`
	}
	if err := json.Unmarshal(data, &rows); err != nil {
		m.lists.Delete(key)
		return nil, errors.New("мастер-база: непонятный ответ")
	}
	out := []Choice{}
	for _, r := range rows {
		c := Choice{ID: r.Tag, Title: r.Tag, Items: r.Items}
		if r.Cat != "" {
			c = Choice{ID: r.Cat, Title: trackers.CatTitle(tracker, r.Cat), Items: r.Items}
			if c.Title == "" {
				c.Title = "Раздел " + r.Cat // new on the forum, not in our list
			}
		}
		if c.ID != "" {
			out = append(out, c)
		}
	}
	return out, nil
}

func (m *Module) handleFilters(w http.ResponseWriter, r *http.Request) {
	f, ok := filterOf(r.URL.Query())
	if !ok {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "cat or tag"})
		return
	}
	cats, err := m.choices(r.Context(), "adult_cats", filter{tag: f.tag})
	if err == nil {
		var tags []Choice
		if tags, err = m.choices(r.Context(), "adult_tags", filter{cat: f.cat}); err == nil {
			core.WriteJSON(w, 200, map[string]any{"cats": cats, "tags": tags})
			return
		}
	}
	core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
}

type row struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Items []Item `json:"items"`
}

func (m *Module) handleHome(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	f, ok := filterOf(r.URL.Query())
	if !ok {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "cat or tag"})
		return
	}
	rows := []row{}
	var errs []string
	for _, x := range []struct{ kind, title string }{{"scenes", "Сцены"}, {"jav", "JAV"}, {"movies", "Фильмы"}} {
		items, _, err := m.having(ctx, x.kind, f, homeRow, 0)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		rows = append(rows, row{x.kind, x.title, items})
	}
	if len(rows) == 0 && len(errs) > 0 {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": errs[0]})
		return
	}
	core.WriteJSON(w, 200, map[string]any{"rows": rows})
}

const (
	perPage = 24
	homeRow = 40
	// havingPage: a page of what has releases
	havingPage = 60
)

func (m *Module) handleList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := q.Get("kind")
	page, _ := strconv.Atoi(q.Get("page"))
	if page < 1 {
		page = 1
	}
	if kind == "fresh" { // a tab opened before: the row is no more
		kind = "scenes"
	}
	if kinds[kind] && q.Get("q") == "" && q.Get("performer") == "" && q.Get("site") == "" {
		f, ok := filterOf(q)
		if !ok {
			core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "cat or tag"})
			return
		}
		items, more, err := m.having(r.Context(), kind, f, havingPage, (page-1)*havingPage)
		if err != nil {
			core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		pages := page
		if more {
			pages = page + 1
		}
		core.WriteJSON(w, 200, map[string]any{"items": items, "page": page, "pages": pages})
		return
	}
	if !kinds[kind] {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "kind: scenes, movies or jav"})
		return
	}
	path := kind
	v := url.Values{"page": {strconv.Itoa(page)}, "per_page": {strconv.Itoa(perPage)}}
	by := ""
	if name, ok := strings.CutPrefix(q.Get("performer"), byName); ok {
		if name = strings.TrimSpace(name); name == "" || len(name) > 200 || kind != "scenes" {
			core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "performer"})
			return
		}
		by = name
		v.Set("q", name)
	} else if p := q.Get("performer"); p != "" {
		if !idRe.MatchString(p) || kind != "scenes" {
			core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "performer"})
			return
		}
		path = "performers/" + p + "/scenes"
	}
	if s := q.Get("site"); s != "" {
		if _, err := strconv.Atoi(s); err != nil {
			core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "site"})
			return
		}
		v.Set("site_id", s)
	}
	if t := strings.TrimSpace(q.Get("q")); t != "" {
		if len(t) > 200 {
			t = t[:200]
		}
		v.Set("q", t)
	}
	items, cur, last, err := m.list(r.Context(), path, v, by)
	if err != nil {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	for i := range items {
		items[i].Kind = kind
	}
	if cur == 0 {
		cur = page
	}
	core.WriteJSON(w, 200, map[string]any{"items": items, "page": cur, "pages": max(last, cur)})
}

var codeRe = regexp.MustCompile(`(?i)\b([a-z]{2,8}-\d{2,6}[a-z]{0,2})\b`)

// searches: what an item is looked for by on the trackers — a JAV title by its code; else its title, then the
// first performer with it (a short or common title)
func searches(kind string, x tpdbItem) ([]string, string) {
	title := strings.TrimSpace(x.Title)
	if kind == "jav" {
		code := strings.ToUpper(x.ExternalID)
		if !codeRe.MatchString(code) {
			code = ""
			if m := codeRe.FindStringSubmatch(title); m != nil {
				code = strings.ToUpper(m[1])
			}
		}
		if code != "" {
			return []string{code}, code
		}
	}
	out := []string{}
	if title != "" {
		out = append(out, title)
	}
	if len(x.Performers) > 0 && x.Performers[0].Name != "" && title != "" {
		out = append(out, x.Performers[0].Name+" "+title)
	}
	return out, ""
}

func (m *Module) handleItem(w http.ResponseWriter, r *http.Request) {
	kind, id := r.PathValue("kind"), r.PathValue("id")
	if !kinds[kind] || !idRe.MatchString(id) {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "kind or id"})
		return
	}
	var one struct {
		Data tpdbItem `json:"data"`
	}
	if err := m.tpdb(r.Context(), kind+"/"+id, nil, itemPol, &one); err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, api.ErrNotFound) {
			status = http.StatusNotFound
		}
		core.WriteJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	x := one.Data
	c := Card{Item: m.item(kind, x), Overview: strings.TrimSpace(x.Description), SiteID: x.Site.ID, Trailer: x.Trailer, ExternalID: x.ExternalID}
	for _, t := range x.Tags {
		if t.Name != "" {
			c.Tags = append(c.Tags, t.Name)
		}
	}
	for _, d := range x.Directors {
		if d.Name != "" {
			c.Directors = append(c.Directors, d.Name)
		}
	}
	for _, p := range x.Performers {
		id, photo := castOf(p)
		c.Cast = append(c.Cast, Person{ID: id, Name: p.Name, Photo: m.pic(photo)})
	}
	c.Search, c.Code = searches(kind, x)
	core.WriteJSON(w, 200, c)
}

// byName: an id that is a performer's name, for one ThePornDB has no page of: their scenes are found by it
const byName = "~"

// castOf: whose page a card's performer opens, and their photo. A site's performer has a parent, the performer
// ThePornDB keeps whole (their scenes everywhere); one without it has no page there (performers/<id> is a 404): their
// id is byName and the name.
func castOf(p tpdbPerson) (id, photo string) {
	var parent struct {
		ID    string `json:"id"`
		Image string `json:"image"`
		Face  string `json:"face"`
	}
	if len(p.Parent) > 0 {
		_ = json.Unmarshal(p.Parent, &parent) // null or an odd shape: no parent
	}
	id = p.ID
	if parent.ID != "" {
		id = parent.ID
	} else if p.Whole != nil && !*p.Whole {
		id = byName + p.Name
	}
	for _, photo = range []string{p.Face, p.Thumb, p.Image, parent.Face, parent.Image} {
		if photo != "" {
			break
		}
	}
	return id, photo
}

func (m *Module) handlePerformer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if name, ok := strings.CutPrefix(id, byName); ok {
		core.WriteJSON(w, 200, map[string]any{"id": id, "name": name}) // nothing more is known of them
		return
	}
	if !idRe.MatchString(id) {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "id"})
		return
	}
	var one struct {
		Data struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Bio     string `json:"bio"`
			Image   string `json:"image"`
			Face    string `json:"face"`
			Posters []struct {
				URL string `json:"url"`
			} `json:"posters"`
			Extras map[string]any `json:"extras"`
		} `json:"data"`
	}
	if err := m.tpdb(r.Context(), "performers/"+id, nil, itemPol, &one); err != nil {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	d := one.Data
	photo := d.Image
	if len(d.Posters) > 0 && d.Posters[0].URL != "" {
		photo = d.Posters[0].URL
	}
	var facts [][2]string
	for _, f := range []struct{ key, name string }{{"birthday", "Дата рождения"}, {"birthplace", "Место рождения"},
		{"nationality", "Национальность"}, {"ethnicity", "Этническая принадлежность"}, {"height", "Рост"},
		{"measurements", "Параметры"}, {"hair_colour", "Волосы"}, {"career_start_year", "Начало карьеры"}} {
		if v, ok := d.Extras[f.key]; ok && v != nil && fmt.Sprint(v) != "" {
			facts = append(facts, [2]string{f.name, fmt.Sprint(v)})
		}
	}
	core.WriteJSON(w, 200, map[string]any{"id": d.ID, "name": d.Name, "bio": strings.TrimSpace(d.Bio), "photo": m.pic(photo),
		"face": m.pic(d.Face), "facts": facts})
}

func (m *Module) handleImg(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	if !keyRe.MatchString(key) {
		http.NotFound(w, r)
		return
	}
	// the folder first: a picture laid down there needs no address any more
	if m.dir != nil {
		if data, ok := m.dir.read(key); ok {
			servePicture(w, data)
			return
		}
	}
	raw, _, ok := m.urls.Peek(key, urlPol)
	if !ok {
		http.NotFound(w, r)
		return
	}
	u := string(raw)
	fetch := func(ctx context.Context) ([]byte, error) { return m.fetchPicture(ctx, u) }
	var data []byte
	var err error
	if m.dir != nil {
		data, err = m.dir.get(r.Context(), key, fetch)
	} else {
		data, _, err = m.pics.Get(r.Context(), key, imgPol, fetch)
	}
	if err != nil {
		http.Error(w, "нет картинки", http.StatusBadGateway)
		return
	}
	servePicture(w, data)
}

var keyRe = regexp.MustCompile(`^[0-9a-f]{24}$`)

func servePicture(w http.ResponseWriter, data []byte) {
	w.Header().Set("Content-Type", http.DetectContentType(data))
	w.Header().Set("Cache-Control", "private, max-age=2592000")
	w.Write(data)
}

// fetchPicture: a picture from its address, only a picture and not too large
func (m *Module) fetchPicture(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", ua)
	resp, err := m.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPicture+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxPicture || !strings.HasPrefix(http.DetectContentType(body), "image/") {
		return nil, errors.New("not a picture")
	}
	return body, nil
}

// Studio: a studio (ThePornDB's site) found by a search
type Studio struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Logo string `json:"logo,omitempty"`
}

// searchRow: how many of each kind a search shows (the rest a «Ещё» away)
const searchRow = 20

// handleSearch: a search across the section — scenes, films, JAV, performers and studios at once; a kind that fails
// is only empty
func (m *Module) handleSearch(w http.ResponseWriter, r *http.Request) {
	t := strings.TrimSpace(r.URL.Query().Get("q"))
	if t == "" {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "q"})
		return
	}
	if len(t) > 200 {
		t = t[:200]
	}
	v := url.Values{"q": {t}, "page": {"1"}, "per_page": {strconv.Itoa(searchRow)}}
	out := map[string]any{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, kind := range []string{"scenes", "movies", "jav"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			items, _, _, err := m.list(r.Context(), kind, v, "")
			if err != nil {
				items = nil
			}
			for i := range items {
				items[i].Kind = kind
			}
			mu.Lock()
			out[kind] = items
			mu.Unlock()
		}()
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		var l struct {
			Data []tpdbPerson `json:"data"`
		}
		people := []Person{}
		if m.tpdb(r.Context(), "performers", v, listPol, &l) == nil {
			for _, p := range l.Data {
				if p.ID == "" || p.Name == "" {
					continue
				}
				photo := p.Face
				if photo == "" {
					photo = p.Thumb
				}
				if photo == "" {
					photo = p.Image
				}
				people = append(people, Person{ID: p.ID, Name: p.Name, Photo: m.pic(photo)})
			}
		}
		mu.Lock()
		out["performers"] = people
		mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		var l struct {
			Data []struct {
				ID      int    `json:"id"`
				Name    string `json:"name"`
				Logo    string `json:"logo"`
				Favicon string `json:"favicon"`
			} `json:"data"`
		}
		sites := []Studio{}
		if m.tpdb(r.Context(), "sites", v, listPol, &l) == nil {
			for _, s := range l.Data {
				if s.ID == 0 || s.Name == "" {
					continue
				}
				logo := s.Logo
				if logo == "" {
					logo = s.Favicon
				}
				sites = append(sites, Studio{ID: s.ID, Name: s.Name, Logo: m.pic(logo)})
			}
		}
		mu.Lock()
		out["sites"] = sites
		mu.Unlock()
	}()
	wg.Wait()
	core.WriteJSON(w, 200, out)
}
