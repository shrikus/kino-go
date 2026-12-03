package kinodb

// The master database (a Supabase one kino-db publishes into: modules/replica talks to it): on a KinoGo, KinoDB
// is its lazy replica. A title asked for comes from it when not here (or taken long ago) and is kept here as it was
// handed (its syncTitle, Import); what a title lacks (its people, a season's episodes, markers, a schedule) is asked
// for there — kino-db fetches it, softly, and it comes with the title the next time. Nothing is asked of the
// aggregator, TMDB or Kinopoisk here.

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Remote: the master database (modules/replica implements it)
type Remote interface {
	// Title: the title of an id (sys: uid, tmdb:movie, tmdb:tv, kp, imdb) as a syncTitle; nil — the master has none
	// (asked for: it is fetched soon)
	Title(ctx context.Context, sys, val string) (json.RawMessage, error)
	// Search: titles by name, as /m/kinodb/search answers
	Search(ctx context.Context, q string, limit int) ([]SearchHit, error)
	// People: people by name, those in the most titles first, as /m/kinodb/people answers
	People(ctx context.Context, q string, limit int) ([]PersonHit, error)
	// Want: what a title (KinoDB's id) lacks, asked of the master: credits, seasons, episodes:<n>, marks:<season>,
	// schedule
	Want(ctx context.Context, uid, what string) error
	// Schedule: a series' episodes to come (KinoDB's id), when they were asked there (0: never)
	Schedule(ctx context.Context, uid string) ([]SchedEp, int64, error)
}

// SearchHit: a title found by name (/m/kinodb/search's item)
type SearchHit struct {
	UID    string  `json:"uid"`
	Kind   string  `json:"kind"`
	Ru     string  `json:"ru"`
	En     string  `json:"en"`
	Orig   string  `json:"orig"`
	Year   int     `json:"year"`
	Poster string  `json:"poster"`
	Rating float64 `json:"rating"`
	TMDB   int     `json:"tmdb"`
	KP     int     `json:"kp"`
}

// PersonHit: a person found by name (/m/kinodb/people's item); Titles — how many titles they are in
type PersonHit struct {
	TMDB   int    `json:"tmdb"`
	Ru     string `json:"ru"`
	En     string `json:"en"`
	Photo  string `json:"photo"`
	Titles int    `json:"titles"`
}

var remote atomic.Pointer[remoteBox]

type remoteBox struct{ r Remote }

// SetRemote: the master this KinoDB replicates — its source too (nil — none)
func SetRemote(r Remote) {
	if r == nil {
		remote.Store(nil)
		SetSource(nil)
		return
	}
	remote.Store(&remoteBox{r})
	SetSource(replicaSource{r})
}

func theRemote() Remote {
	if b := remote.Load(); b != nil {
		return b.r
	}
	return nil
}

// remoteFresh: a title taken from the master is asked again after this when opened (a changes feed, with a key, takes
// the ones that changed sooner: Stale)
var remoteFresh = 12 * time.Hour

// remoteMiss: an id the master had not is asked again after this (it fetches it meanwhile)
const remoteMiss = time.Minute

var pulled struct {
	sync.Mutex
	at   map[string]time.Time // an id's (sys|val) last ask
	miss map[string]time.Time
}

// Stale: titles of these KinoDB ids changed on the master — taken again when next opened
func Stale(uids []string) {
	m := current.Load()
	if m == nil {
		return
	}
	pulled.Lock()
	defer pulled.Unlock()
	for _, u := range uids {
		delete(pulled.at, "uid|"+u)
		if t, err := m.db.ByUID(context.Background(), u); err == nil && t != 0 {
			if ids, err := m.db.IDs(context.Background(), t); err == nil {
				for _, i := range ids {
					delete(pulled.at, i.Sys+"|"+i.Val)
				}
			}
		}
	}
}

// Held: whether this replica holds a title of that KinoDB id (the changes feed takes only those)
func Held(ctx context.Context, uid string) bool {
	m := current.Load()
	if m == nil {
		return false
	}
	t, err := m.db.ByUID(ctx, uid)
	return err == nil && t != 0
}

// resolve: the title of an id here — with a master, taken from it when not here or not lately
func (m *Module) resolve(ctx context.Context, i ID) (int64, error) {
	t, err := m.db.Resolve(ctx, i)
	r := theRemote()
	if r == nil || err != nil || !i.ok() && i.Sys != "uid" {
		return t, err
	}
	key := i.Sys + "|" + i.Val
	now := time.Now()
	pulled.Lock()
	if pulled.at == nil {
		pulled.at, pulled.miss = map[string]time.Time{}, map[string]time.Time{}
	}
	fresh := now.Sub(pulled.at[key]) < remoteFresh
	missed := now.Sub(pulled.miss[key]) < remoteMiss
	pulled.Unlock()
	if (t != 0 && fresh) || (t == 0 && missed) {
		return t, nil
	}
	if t != 0 {
		// here already: taken again behind, the viewer does not wait for it
		go func() {
			bg, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			m.pull(bg, r, i)
		}()
		return t, nil
	}
	if !m.pull(ctx, r, i) {
		return 0, nil
	}
	return m.db.Resolve(ctx, i)
}

// pull: the title of an id from the master, into this KinoDB (true: the master had it)
func (m *Module) pull(ctx context.Context, r Remote, i ID) bool {
	key := i.Sys + "|" + i.Val
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	raw, err := r.Title(ctx, i.Sys, i.Val)
	now := time.Now()
	pulled.Lock()
	defer func() { pulled.Unlock() }()
	if err != nil {
		m.log.Warn("kinodb: the master did not answer", "id", key, "err", err)
		pulled.miss[key] = now
		return false
	}
	if len(raw) == 0 || string(raw) == "null" {
		pulled.miss[key] = now
		return false
	}
	var x syncTitle
	if json.Unmarshal(raw, &x) != nil || !isUID(x.UID) {
		pulled.miss[key] = now
		return false
	}
	pulled.Unlock()
	_, err = m.db.Import(ctx, []syncTitle{x})
	pulled.Lock()
	if err != nil {
		m.log.Warn("kinodb: a title from the master not kept", "id", key, "err", err)
		return false
	}
	pulled.at[key] = now
	pulled.at["uid|"+x.UID] = now
	for _, id := range x.IDs {
		pulled.at[id.Sys+"|"+id.Val] = now
	}
	delete(pulled.miss, key)
	return true
}

// remoteSearch: titles by name from the master (/m/kinodb/search's answer); false — no master, or it failed
func remoteSearch(ctx context.Context, q string, limit int) ([]map[string]any, bool) {
	r := theRemote()
	if r == nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	hits, err := r.Search(ctx, q, limit)
	if err != nil {
		return nil, false
	}
	out := make([]map[string]any, 0, len(hits))
	for _, h := range hits {
		it := map[string]any{"uid": h.UID, "kind": h.Kind, "ru": h.Ru, "en": h.En, "orig": h.Orig, "year": h.Year, "poster": h.Poster, "rating": h.Rating}
		ids := map[string]any{}
		if h.TMDB > 0 {
			ids["tmdb"] = h.TMDB
		}
		if h.KP > 0 {
			ids["kp"] = h.KP
			if h.Poster == "" {
				it["poster"] = "/m/ratings/kp/poster/" + strconv.Itoa(h.KP)
			}
		}
		it["ids"] = ids
		out = append(out, it)
	}
	return out, true
}

// --- the replica as KinoDB's source

// replicaSource: what a title lacks, from the master — asked for there, and the title taken again (what the master
// has now comes with it; what it fetches meanwhile, the next time)
type replicaSource struct{ r Remote }

func (s replicaSource) Title(ctx context.Context, i ID) (int64, error) {
	m := current.Load()
	if m == nil || !m.pull(ctx, s.r, i) {
		return 0, nil
	}
	return m.db.Resolve(ctx, i)
}

// want: what title t lacks asked of the master, the title taken again from it
func (s replicaSource) want(ctx context.Context, t int64, what string) error {
	m := current.Load()
	if m == nil {
		return nil
	}
	uid, err := m.db.UID(ctx, t)
	if err != nil {
		return err
	}
	if err := s.r.Want(ctx, uid, what); err != nil {
		return err
	}
	m.pull(ctx, s.r, ID{"uid", uid})
	return nil
}

func (s replicaSource) Credits(ctx context.Context, t int64) error { return s.want(ctx, t, "credits") }

func (s replicaSource) Seasons(ctx context.Context, t int64) error { return s.want(ctx, t, "seasons") }

func (s replicaSource) Episodes(ctx context.Context, t int64, n int) error {
	return s.want(ctx, t, "episodes:"+strconv.Itoa(n))
}

func (s replicaSource) Marks(ctx context.Context, t int64, kind string, season int, durationMS int64) error {
	what := "marks:" + strconv.Itoa(season)
	if kind != "tv" && durationMS > 0 {
		what = "marks:0:" + strconv.FormatInt(durationMS, 10)
	}
	err := s.want(ctx, t, what)
	if m := current.Load(); err == nil && m != nil && kind == "tv" {
		m.db.noteAsked(ctx, t, season) // asked: not again within a week from here (the master's answer comes with the title)
	}
	return err
}

func (s replicaSource) Schedule(ctx context.Context, t int64) error {
	m := current.Load()
	if m == nil {
		return nil
	}
	uid, err := m.db.UID(ctx, t)
	if err != nil {
		return err
	}
	list, at, err := s.r.Schedule(ctx, uid)
	if err != nil {
		return err
	}
	if at == 0 {
		at = time.Now().Unix() // none there yet: asked for (the master fetches it), not again here for twelve hours
		s.r.Want(ctx, uid, "schedule")
	}
	return m.db.PutSchedule(ctx, t, list, at)
}

// TakeCalendar: the master's calendar — its titles kept here (syncTitle, as handed), each day's kept as it is there
func TakeCalendar(ctx context.Context, days []CalendarDay, titles []json.RawMessage) error {
	m := current.Load()
	if m == nil {
		return nil
	}
	var list []syncTitle
	for _, raw := range titles {
		var x syncTitle
		if json.Unmarshal(raw, &x) == nil && isUID(x.UID) {
			list = append(list, x)
		}
	}
	if _, err := m.db.Import(ctx, list); err != nil {
		return err
	}
	for _, d := range days {
		var ts []int64
		for _, u := range d.UIDs {
			if t, err := m.db.ByUID(ctx, u); err == nil && t != 0 {
				ts = append(ts, t)
			}
		}
		if err := m.db.PutCalendar(ctx, d.Day, d.Kind, ts); err != nil {
			return err
		}
	}
	return nil
}
