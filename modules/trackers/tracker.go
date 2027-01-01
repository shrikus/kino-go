package trackers

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"kino-go/core"
	"kino-go/core/cache"
	"kino-go/core/source"
	"kino-go/modules/limit"
	"kino-go/modules/telegram"
)

type TrackerConfig struct {
	Enabled   *bool    `json:"enabled"`
	Site      string   `json:"site"`
	Username  string   `json:"username"`
	Password  string   `json:"password"`
	Cookie    string   `json:"cookie"`
	UserAgent string   `json:"user_agent"`
	Tags      []string `json:"tags"`
	Index     *bool    `json:"index"`      // the index keeps this tracker's releases, default on
	IndexCats []int    `json:"index_cats"` // overrides the module's index scope
}

// Tracker wraps a driver with its session, login, caching and health; it is a source.Source.
type Tracker struct {
	drv    Driver
	info   Info
	s      *Session
	tags   []string
	log    *slog.Logger
	search *cache.Namespace
	files  *cache.Namespace
	pol    cache.Policy     // search results
	dlPol  cache.Policy     // .torrent / magnet
	cats   map[string][]int // tracker category -> Newznab categories

	index     *Index
	others    func(id string) *Tracker       // the other trackers (gone.go); nil in a test
	indexOn   bool                           // this tracker is indexed (the config)
	useIndex  func(ctx context.Context) bool // whether the searching user takes the index's releases (their own switch)
	indexCats []int

	own     *acct    // the owner's side: the server's own account and session (s is its session)
	users   sync.Map // user -> *acct: their own accounts of a private tracker (users.go)
	enabled sync.Map // user -> bool: their own switch (nil: none set, the default)
	allow   sync.Map // user -> bool: a private tracker opened to them by an admin
	lend    *lends   // users the server's accounts are lent to (lend.go)

	health health
	on     atomic.Bool // the owner's switch: searched and indexed (the config, or switched on the device)

	dlSecret []byte // signs a guest's links to this tracker's files (public trackers: dlSig)

	// a site that may ask for a code (codeAsker): its requests one after another, codeGap apart
	turnMu sync.Mutex
	turnAt time.Time  // when the next one may go
	tellMu sync.Mutex // one message to the admins at a time (codes.go: tellOwn)
	// codes.go: the master's walk waits for the code since (0: it does not); when a person last typed one here
	masterCode, codeTyped atomic.Int64
	found                 foundRefs // what its searches gave lately

	// failover: the last time another address was looked for (sites.go), once in 10 minutes at most
	failMu sync.Mutex
	failAt time.Time
}

func (t *Tracker) ID() string          { return t.info.ID }
func (t *Tracker) Name() string        { return t.info.Name }
func (t *Tracker) Kind() source.Kind   { return source.Torrent }
func (t *Tracker) Tags() []string      { return t.tags }
func (t *Tracker) Adult() bool         { return hasTag(t.tags, "adult") }
func (t *Tracker) On() bool            { return t.on.Load() }
func (t *Tracker) Healthy() bool       { return t.health.healthy() }
func (t *Tracker) Status() HealthState { return t.health.state(t) }

// indexed: the tracker's catalog is kept in the index now (the index exists, the tracker is in it, the switch is on)
func (t *Tracker) indexed() bool {
	return t.index != nil && t.indexOn
}

func hasTag(tags []string, tag string) bool {
	for _, x := range tags {
		if x == tag {
			return true
		}
	}
	return false
}

// IndexOnly: a search with ctx asks no tracker's site (its viewer has searched too often: watch)
func IndexOnly(ctx context.Context) context.Context {
	return context.WithValue(ctx, indexOnlyKey{}, true)
}

type indexOnlyKey struct{}

func isIndexOnly(ctx context.Context) bool { o, _ := ctx.Value(indexOnlyKey{}).(bool); return o }

// errTooOften: a viewer over their searches or files for now
var errTooOften = errors.New("слишком много запросов подряд — подождите немного")

// Search implements source.Source: for ctx's user, with their switch and account.
func (t *Tracker) Search(ctx context.Context, q source.Query) ([]source.Item, error) {
	if !t.onFor(ctx) {
		return nil, nil
	}
	var rels []Release
	indexed := false
	if text := clean(q.Text); text != "" && t.masterOnly() {
		var err error
		if rels, err = t.index.Search(ctx, t.info.ID, text, 300); err != nil {
			return nil, err
		}
		indexed = true
	} else if q.IndexFirst || isIndexOnly(ctx) {
		rels, indexed = t.fromIndex(ctx, q.Text, q.Categories)
	}
	if !indexed {
		if isIndexOnly(ctx) {
			return nil, errTooOften
		}
		var err error
		// the viewer waits: a Cloudflare challenge is solved behind, not during this search (Session.Do)
		if rels, _, err = t.query(withQuick(ctx), q.Text, q.Categories); err != nil {
			return nil, err
		}
	}
	set := expandCats(q.Categories)
	if t.mayAskCode() {
		t.noteFound(rels)
	}
	flOnly := t.flOnlyFor(ctx)
	items := make([]source.Item, 0, len(rels))
	for _, r := range rels {
		if t.index.Gone(t.info.ID, r.Ref) {
			continue // still in the site's search or in the cache, its page says it is no more (gone.go)
		}
		if flOnly && r.Extra["fl"] == "" {
			continue // the user takes only what does not cost them ratio here
		}
		it := t.item(r)
		if matchCats(it.Torrent.Categories, set) {
			it.Torrent.Link += t.keylessQuery(ctx, r.Ref) // a guest's: the file's own signature (their key: the caller's)
			items = append(items, it)
		}
	}
	return items, nil
}

// siteCats maps requested Newznab categories to the tracker's own ones for filtering on the site.
func (t *Tracker) siteCats(req []int) []string {
	if !t.info.SiteCats || len(req) == 0 {
		return nil
	}
	set := expandCats(req)
	seen := map[string]bool{}
	var out []string
	for _, c := range t.info.Cats {
		if (set[c.Newznab] || set[customBase+atoi(c.ID)]) && !seen[c.ID] {
			seen[c.ID] = true
			out = append(out, c.ID)
		}
	}
	sort.Slice(out, func(i, j int) bool { return atoi(out[i]) < atoi(out[j]) })
	return out
}

// query returns the tracker's releases for text, cached per tracker so that one slow tracker
// does not hold back or invalidate the others.
//
// The results are the same for everybody: the cache is shared and stands for the owner's side. An opened user's
// own account may fill it — when it can search at all (usable); when it fails, the owner's side tries, so a user's
// broken account is not remembered as the tracker's failure for everybody. A user whose shared search failed
// without them (another's fetch, a remembered failure) searches on their own. A private tracker not opened to the
// user is theirs alone: their cache only, their searches not taught to the index — but with an account of their own
// there they see the index too (the master's crawl: no passkeys in it; a .torrent comes with their account).
func (t *Tracker) query(ctx context.Context, text string, cats []int) ([]Release, cache.Meta, error) {
	q := Query{Text: clean(text), Cats: t.siteCats(cats)}
	key := strconv.Itoa(t.info.Rev) + "|" + strings.ToLower(q.Text) + "|" + strings.Join(q.Cats, ",")
	a := t.side(ctx)
	alone := a != t.own && !t.shared(ctx)
	var (
		live []Release
		meta cache.Meta
		err  error
	)
	if alone {
		live, meta, err = t.cached(ctx, key+"|@"+a.user, q, a, nil, false, nil)
	} else {
		by, then := a, (*acct)(nil) // who fills the shared cache, and who tries when they fail
		if a != t.own {
			if a.usable() {
				then = t.own
			} else {
				by = t.own
			}
		}
		var ran atomic.Bool
		live, meta, err = t.cached(ctx, key, q, by, then, true, &ran)
		if err != nil && !ran.Load() && ctx.Err() == nil && a != t.own && a.usable() {
			live, meta, err = t.cached(ctx, key+"|@"+a.user, q, a, nil, false, nil)
		}
	}
	if (alone && !a.hasAccount()) || !t.indexed() || q.Text == "" || (t.useIndex != nil && !t.useIndex(ctx)) {
		return live, meta, err // no index, no account of their own there, or this user searches live only
	}
	indexed, ierr := t.index.Search(ctx, t.info.ID, q.Text, 300)
	if ierr != nil {
		t.log.Warn("index search", "err", ierr)
	}
	if err != nil && len(indexed) > 0 {
		// the tracker is down or slow: the index answers
		return indexed, cache.Meta{Hit: true, Stale: true, Fallback: true}, nil
	}
	return mergeReleases(live, indexed), meta, err
}

// masterOnly: a site that may ask this server's address for a code, whose releases the master walks: a search never goes
// to it, whoever asks and however (a card shows the index and then asks everything live: that is what the site took for
// suspicious). The master has its new releases within a couple of hours. Until the master's counts are known: taken so.
func (t *Tracker) masterOnly() bool {
	if !t.mayAskCode() || !t.indexed() || theMaster() == nil {
		return false
	}
	n, _ := counts(t.info.ID)
	masterCounts.Lock()
	defer masterCounts.Unlock()
	return n > 0 || masterCounts.n == nil
}

// fromIndex: the index's releases for text (none too), when this user's search goes through it (false — it does
// not: searched live); the live search runs behind, filling the cache and the index for the next time (one at a time
// per text: the cache's own)
func (t *Tracker) fromIndex(ctx context.Context, text string, cats []int) ([]Release, bool) {
	text = clean(text)
	if a := t.side(ctx); text == "" || !t.indexed() || (a != t.own && !t.shared(ctx) && !a.hasAccount()) || (t.useIndex != nil && !t.useIndex(ctx)) {
		return nil, false
	}
	rels, err := t.index.Search(ctx, t.info.ID, text, 300)
	if err != nil {
		t.log.Warn("index search, searching live", "query", text, "err", err)
		return nil, false
	}
	if isIndexOnly(ctx) {
		return rels, true
	}
	go func() {
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
		defer cancel()
		t.query(bg, text, cats)
	}()
	return rels, true
}

// cached: the releases for q under key, fetched by side a when not cached (then, when a fails, by side then);
// shared: the results go into the index too. ran (when given) is set when this call's fetch ran, not another's.
func (t *Tracker) cached(ctx context.Context, key string, q Query, a, then *acct, shared bool, ran *atomic.Bool) ([]Release, cache.Meta, error) {
	quick := isQuick(ctx) // the cache fetches with a context of its own
	return cache.JSON(ctx, t.search, key, t.pol, func(ctx context.Context) ([]Release, error) {
		if quick {
			ctx = withQuick(ctx)
		}
		if ran != nil {
			ran.Store(true)
		}
		rels, err := t.fetch(ctx, a, q, shared)
		if err != nil && then != nil && then != a && then.usable() {
			rels, err = t.fetch(ctx, then, q, shared)
		}
		return rels, err
	})
}

// errCaptcha: the site asks this server's address for a code from a picture, one a person types
var errCaptcha = errors.New("captcha: the site asks for a code from a picture")

// codeAsker: a site that may ask this server's address for such a code. A person types it in the server's own browser
// (remote.go): the site then lets the address in.
type codeAsker interface {
	AsksCode(ctx context.Context, s *Session) (bool, error) // whether it asks for one now
}

func (t *Tracker) mayAskCode() bool {
	_, ok := t.drv.(codeAsker)
	return ok
}

// tellAdmins: the bot's message to the admins (a test's own)
var tellAdmins = telegram.TellAdmins

// captchaRest: how long a site that asked for a code is left alone (searches go by the index meanwhile)
const captchaRest = 24 * time.Hour

// captcha notes the site's asking for a code: the tracker rests from now
func (t *Tracker) captcha() {
	if t.health.restFor(captchaRest) {
		t.log.Warn("captcha: the site asks for a code from a picture, not asked for a day", "until", time.Now().Add(captchaRest).Format(time.DateTime))
		if t.mayAskCode() && codeHere() && t.masterCode.Load() == 0 { // the master's asking told already: one code for both
			go t.tellOwn(context.Background()) // not told now: askCodes tells it later
		}
	}
}

// codeGap: between two requests to a site that may ask for a code. A card's search is two at once (the Russian title
// and the original one): torrent.by asked for a code on such pairs.
var codeGap = 4 * time.Second

// turnWait: the longest wait for a turn; a request further back is refused at once, so a flood of them never holds up
// the ones after it
const turnWait = 15 * time.Second

// errBusy: too many requests wait for their turn already
var errBusy = errors.New("the site is asked slowly, too many requests wait already")

// turn waits for this request's turn, on a site that may ask for a code; errCaptcha while the site rests, errBusy when
// its turn would come too late
func (t *Tracker) turn(ctx context.Context) error {
	if t.mayAskCode() {
		t.turnMu.Lock()
		at := time.Now()
		if t.turnAt.After(at) {
			at = t.turnAt
		}
		if until, ok := ctx.Deadline(); ctx.Err() != nil || time.Until(at) > turnWait || ok && at.After(until) {
			t.turnMu.Unlock()
			if err := ctx.Err(); err != nil {
				return err
			}
			return errBusy
		}
		t.turnAt = at.Add(codeGap)
		t.turnMu.Unlock()
		select {
		case <-time.After(time.Until(at)):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if t.health.resting() { // asked last: the request before may have met the code's page
		return errCaptcha
	}
	return nil
}

// fetch searches the site as side a
func (t *Tracker) fetch(ctx context.Context, a *acct, q Query, shared bool) ([]Release, error) {
	if q.Text != "" && a.s.enc != nil && len(a.s.known(q.Text)) == 0 {
		return nil, nil // a title in letters the site's charset has not (Japanese in cp1251): only «????» would be asked
	}
	if t.health.resting() {
		return nil, errCaptcha
	}
	if err := t.turn(ctx); err != nil {
		return nil, err
	}
	start := time.Now()
	rels, err := withLogin(ctx, t, a, func() ([]Release, error) { return t.drv.Search(ctx, a.s, q) })
	if errors.Is(err, ErrSolving) {
		t.log.Info("search skipped: Cloudflare challenge being solved", "query", q.Text, "user", a.user)
		return nil, err // the site is up: not its failure (no failover)
	}
	if errors.Is(err, errCaptcha) {
		t.health.record(err, time.Since(start), 0)
		t.captcha()
		return nil, err // the site is up and knows our address: no failover
	}
	if a == t.own {
		t.health.record(err, time.Since(start), len(rels))
		if err != nil && t.health.failing() >= 2 {
			go t.failover(context.Background()) // the site may be down: another known address (sites.go)
		}
	}
	if err != nil {
		t.log.Warn("search failed", "query", q.Text, "user", a.user, "err", err)
		return nil, err
	}
	a.s.saveCookies(ctx)
	rels = t.index.dropGone(t.info.ID, rels)
	t.log.Debug("search", "query", q.Text, "cats", len(q.Cats), "results", len(rels), "ms", time.Since(start).Milliseconds())
	if t.indexed() && shared {
		// every live search teaches the index (titles users look for are covered before the walk gets there)
		keep := t.indexable(rels)
		if err := t.index.Upsert(ctx, t.info.ID, keep); err != nil {
			t.log.Warn("index upsert", "err", err)
		}
		noteReleases(t.info.ID, keep, t.log) // and the master's: every KinoGo sees them (submit.go)
	}
	noteSeeds(t.info.ID, rels, t.log) // the seeders now, to the master's index (seeds.go)
	if rels == nil {
		rels = []Release{}
	}
	return rels, nil
}

// download returns the .torrent or magnet for ref: the tracker's own file, else the same torrent from another tracker
// (gone.go), else the index's magnet — the site gives no file (the release removed there, the site down or resting), but
// its peers may still be there. The last is not kept in the cache: the file is asked for again the next time. A private
// tracker's torrent works only with a file, its own or a public tracker's.
func (t *Tracker) download(ctx context.Context, ref string) (*Download, error) {
	d, err := t.file(ctx, ref)
	if err == nil || errors.Is(err, errTooOften) || errors.Is(err, errNotFound) || errors.Is(err, errBadRef) {
		return d, err
	}
	if d := t.elsewhere(ctx, ref); d != nil {
		return d, nil
	}
	if !t.private() {
		if m := t.indexMagnet(ctx, ref); m != "" {
			t.log.Info("no file from the site, the magnet instead", "ref", ref, "err", err)
			return &Download{Magnet: m}, nil
		}
	}
	return nil, err
}

var errBadRef = errors.New("bad ref")

// file: the tracker's own .torrent or magnet for ref, with ctx's user's account (a private tracker's file carries the
// passkey of whoever downloads it); .torrent files are cached on disk, per user and per the release's title as the
// index has it: a release updated in place (a new episode) gets a new title and so is fetched again, not the old file.
func (t *Tracker) file(ctx context.Context, ref string) (*Download, error) {
	if strings.ContainsAny(ref, "@#|") {
		return nil, errBadRef // no tracker has such: it would read as another's key of the cache below
	}
	a := t.side(ctx)
	key := ref
	if t.index != nil {
		if title := t.index.Title(ctx, t.info.ID, ref); title != "" {
			sum := sha256.Sum256([]byte(title))
			key += "#" + hex.EncodeToString(sum[:6])
		}
	}
	if a.user != "" {
		key += "@" + a.user // last: dropCached finds a user's files by it
	}
	if t.index.Gone(t.info.ID, ref) { // the site is not asked again: a file kept here, or none
		if data, _, ok := t.files.Peek(key, t.dlPol); ok {
			return asDownload(data), nil
		}
		return nil, ErrGone
	}
	if t.mayAskCode() && !t.private() {
		// a site that may ask for a code is spared: a file kept here, else the index's magnet, and only then its file
		if data, _, ok := t.files.Peek(key, t.dlPol); ok {
			return asDownload(data), nil
		}
		if m := t.indexMagnet(ctx, ref); m != "" {
			return &Download{Magnet: m}, nil
		}
	}
	// not kept here: the site will be asked, which a viewer may only so often (asker) — of a site that may ask for a code
	// only for a release somebody found
	if who, ok := ctx.Value(askerKey{}).(asker); ok {
		if _, _, kept := t.files.Peek(key, t.dlPol); !kept {
			if err := t.mayFetch(ctx, who, ref); err != nil {
				if m := t.indexMagnet(ctx, ref); m != "" && !t.private() {
					return &Download{Magnet: m}, nil
				}
				return nil, err
			}
		}
	}
	data, _, err := t.files.Get(ctx, key, t.dlPol, func(ctx context.Context) ([]byte, error) {
		if t.health.resting() {
			return nil, errCaptcha
		}
		if err := t.turn(ctx); err != nil {
			return nil, err
		}
		d, err := withLogin(ctx, t, a, func() (*Download, error) { return t.drv.Download(ctx, a.s, ref) })
		if errors.Is(err, errCaptcha) {
			t.captcha()
		}
		if err != nil {
			t.log.Warn("download failed", "ref", ref, "err", err)
			if errors.Is(err, ErrGone) {
				t.markGone(ctx, ref)
			}
			return nil, err
		}
		if d.Magnet != "" {
			return []byte(d.Magnet), nil
		}
		if !bytes.HasPrefix(d.Torrent, []byte("d")) {
			t.log.Warn("download: not a torrent file", "ref", ref, "bytes", len(d.Torrent))
			return nil, fmt.Errorf("download %s: not a torrent file", ref)
		}
		return d.Torrent, nil
	})
	if err != nil {
		return nil, err
	}
	return asDownload(data), nil
}

// asker: the viewer a file is asked for by (none: the server itself, an admin) — who their requests count for, and
// whether the link was signed here (the release was found then)
type asker struct {
	who    string
	signed bool
}

type askerKey struct{}

// fileRate, codeFileRate: files asked of the sites for one viewer; of the sites that may ask for a code
var (
	fileRate     = limit.Rate{Burst: 120, Every: 5 * time.Second}
	codeFileRate = limit.Rate{Burst: 20, Every: 30 * time.Second}
)

// errNotFound: a release nobody found, on a site that is not asked for such
var errNotFound = errors.New("раздача не найдена")

func (t *Tracker) mayFetch(ctx context.Context, who asker, ref string) error {
	rate := &fileRate
	if t.mayAskCode() {
		rate = &codeFileRate
		if !who.signed && !t.found.has(ref) && (t.index == nil || t.index.Title(ctx, t.info.ID, ref) == "") {
			return errNotFound
		}
	}
	if !rate.Allow(who.who) {
		return errTooOften
	}
	return nil
}

// foundRefs: the releases the last searches gave, the index's or not (a live one is written there behind, or not at
// all): foundMax at least, twice that at most
type foundRefs struct {
	mu       sync.Mutex
	now, old map[string]bool
}

const foundMax = 20000

func (t *Tracker) noteFound(rels []Release) {
	f := &t.found
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range rels {
		if f.now == nil || len(f.now) >= foundMax {
			f.old, f.now = f.now, map[string]bool{}
		}
		f.now[r.Ref] = true
	}
}

func (f *foundRefs) has(ref string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now[ref] || f.old[ref]
}

// asDownload: what the files' cache keeps — a .torrent or a magnet
func asDownload(data []byte) *Download {
	if bytes.HasPrefix(data, []byte("magnet:")) {
		return &Download{Magnet: string(data)}
	}
	return &Download{Torrent: data}
}

// indexMagnet: the index's magnet for ref ("" none), also when the caller's time has just run out on the site
func (t *Tracker) indexMagnet(ctx context.Context, ref string) string {
	if t.index == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	return t.index.Magnet(ctx, t.info.ID, ref)
}

// withLogin runs fn; when the driver reports a lost session it logs side a in once and retries.
func withLogin[T any](ctx context.Context, t *Tracker, a *acct, fn func() (T, error)) (T, error) {
	v, err := fn()
	if !errors.Is(err, ErrLoggedOut) {
		if err == nil {
			a.lost.Store(false)
		}
		return v, err
	}
	if lerr := t.login(ctx, a); lerr != nil {
		a.lost.Store(true)
		return v, lerr
	}
	if v, err = fn(); err == nil {
		a.lost.Store(false)
	}
	return v, err
}

func (t *Tracker) login(ctx context.Context, a *acct) error {
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	now := time.Now()
	if now.Sub(a.loginAt) < 30*time.Second {
		return nil // another request has just logged in
	}
	if now.Before(a.loginBlocked) {
		return fmt.Errorf("login failed recently, next try after %s: %w", a.loginBlocked.Format("15:04"), a.loginErr)
	}
	l, ok := t.drv.(Loginer)
	if !ok {
		return errors.New("session rejected by the site (cookie expired?)")
	}
	if a.s.Account.Username == "" || a.s.Account.Password == "" {
		return errors.New("login required, no credentials")
	}
	a.s.clearCookies(ctx)
	log := t.log.With("user", a.user)
	// a login has its own time (a browser's takes up to a minute and a half): a search waiting on it may give up, the
	// login goes on and the next search has the session; it waits for a Cloudflare challenge too (not quick)
	lctx, cancel := context.WithTimeout(context.WithValue(context.WithoutCancel(ctx), quickKey{}, false), 2*time.Minute)
	defer cancel()
	if err := l.Login(lctx, a.s); err != nil {
		// don't hammer the login form: a wrong password or a captcha won't fix itself
		a.loginBlocked = now.Add(15 * time.Minute)
		a.loginErr = err
		if a == t.own {
			t.health.loginFailed(err)
		}
		log.Error("login failed", "err", err)
		return fmt.Errorf("login: %w", err)
	}
	a.loginAt = time.Now()
	a.loginErr = nil
	a.s.saveCookies(ctx)
	// a browser's cookie kept from before would go out over the new session: the login is the session now
	if acc := a.s.account(); acc.Cookie != "" {
		acc.Cookie = ""
		a.s.setAccount(acc)
		t.saveAccount(ctx, a, acc)
	}
	if a == t.own {
		t.health.loggedIn()
	}
	log.Info("logged in")
	return nil
}

// setSession installs session cookies from outside (the owner's side) and lifts a login block.
func (t *Tracker) setSession(ctx context.Context, cookies []*http.Cookie) {
	a := t.own
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	for _, c := range cookies {
		c.Path = "/"
	}
	a.s.jar.SetCookies(a.s.Base(), cookies)
	a.s.saveCookies(ctx)
	a.loginBlocked = time.Time{}
	a.lost.Store(false)
	a.loginAt = time.Now()
	t.health.loggedIn()
	t.log.Info("session cookies set from outside", "cookies", len(cookies))
}

// ---- a guest's links ----
//
// TorrServer fetches a .torrent without a session, so a /dl link carries a key — the user's own. A guest has none
// (and must not get anybody's): their link to a public tracker's file carries that one file's signature instead
// (?apikey=pub-…). It opens nothing else — no search, no private tracker, nobody's account: a public tracker's
// files come from its one shared session anyway.

const sigPrefix = "pub-"

// loadDLSecret: the signing key, made once and kept in the module's store
func loadDLSecret(ctx context.Context, st *core.Store) ([]byte, error) {
	b, ok, err := st.KV(ctx, "dl/secret")
	if err != nil {
		return nil, err
	}
	if k, derr := hex.DecodeString(string(b)); ok && derr == nil && len(k) >= 32 {
		return k, nil
	}
	k := make([]byte, 32)
	rand.Read(k)
	return k, st.SetKV(ctx, "dl/secret", []byte(hex.EncodeToString(k)))
}

// dlSig: the signature of file ref of the tracker
func (t *Tracker) dlSig(ref string) string {
	mac := hmac.New(sha256.New, t.dlSecret)
	mac.Write([]byte(t.info.ID + "/" + ref))
	return sigPrefix + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:18])
}

// signed: sig is file ref's own signature (a public tracker's)
func (t *Tracker) signed(sig, ref string) bool {
	return len(t.dlSecret) > 0 && !t.private() && strings.HasPrefix(sig, sigPrefix) && hmac.Equal([]byte(sig), []byte(t.dlSig(ref)))
}

// keylessQuery: the query a /dl link to file ref carries for ctx's user when the request holds no key of theirs (a
// guest; whoever the home network's pass let in: the core hands them none): the file's signature, a public tracker's
// only; "" for anybody else (their key is the caller's to add). A TorrServer at home gets in by the pass anyway.
func (t *Tracker) keylessQuery(ctx context.Context, ref string) string {
	v, ok := core.ViewerOf(ctx)
	if !ok || v.Key != "" || t.private() || len(t.dlSecret) == 0 {
		return ""
	}
	return "?apikey=" + t.dlSig(ref)
}

// keyInURL: an address with a personal key in it (a release's page never has one)
var keyInURL = regexp.MustCompile(`(?i)[?&;](passkey|authkey|torrent_pass|apikey|uk|pk|key)=`)

// item converts a release into the common model; Link is relative (/dl/...), the API makes it absolute.
func (t *Tracker) item(r Release) source.Item {
	if t.private() {
		// the results are everybody's: the passkey of whoever searched never leaves in them
		r.Magnet = bareMagnet(r.Magnet)
		if keyInURL.MatchString(r.Details) {
			r.Details = ""
		}
	}
	return source.Item{
		Source: t.info.ID,
		Title:  r.Title,
		Torrent: &source.TorrentInfo{
			Size:       r.Size,
			Seeders:    r.Seeders,
			Leechers:   r.Leechers,
			Grabs:      r.Grabs,
			Date:       r.Date,
			Details:    r.Details,
			Link:       "/dl/" + t.info.ID + "/" + url.PathEscape(r.Ref),
			Magnet:     r.Magnet,
			InfoHash:   r.InfoHash,
			Categories: t.categories(r.Cat),
			Category:   r.Cat,
			Freeleech:  r.Extra["fl"],
		},
	}
}

// categories: Newznab categories of a tracker category plus the custom 100000+id, as Jackett reports them.
// Unknown categories give an empty list (such results pass any category filter).
func (t *Tracker) categories(cat string) []int {
	nz, ok := t.cats[cat]
	if !ok {
		return nil
	}
	out := append([]int(nil), nz...)
	if n, err := strconv.Atoi(cat); err == nil {
		out = append(out, customBase+n)
	}
	return out
}

func matchCats(cats []int, set map[int]bool) bool {
	if len(set) == 0 || len(cats) == 0 {
		return true
	}
	for _, c := range cats {
		if set[c] {
			return true
		}
	}
	return false
}

// ---- health ----

type health struct {
	mu        sync.Mutex
	lastOK    time.Time
	lastErrAt time.Time
	lastErr   string
	fails     int
	lastMs    int64
	lastCount int
	searches  int64
	errors    int64
	login     string    // "" | ok | failed: ...
	rest      time.Time // not asked until then: the site wants a code from a picture
	dirty     bool      // changed since it was last saved (health_store.go)
}

type HealthState struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Site      string    `json:"site"`
	Tags      []string  `json:"tags,omitempty"`
	Healthy   bool      `json:"healthy"`
	LastOK    time.Time `json:"last_ok,omitzero"`
	LastError string    `json:"last_error,omitempty"`
	LastErrAt time.Time `json:"last_error_at,omitzero"`
	Fails     int       `json:"consecutive_fails"`
	RestUntil time.Time `json:"rest_until,omitzero"` // the site asked for a code: left alone until then
	LastMs    int64     `json:"last_ms"`
	LastCount int       `json:"last_results"`
	Searches  int64     `json:"searches"`
	Errors    int64     `json:"errors"`
	Login     string    `json:"login,omitempty"`
	Enabled   bool      `json:"enabled"`
	Master    *int      `json:"master,omitempty"` // its releases in the master's index (not known yet: none)
	Kept      int       `json:"kept"`             // of them kept here (taken as viewers searched)
}

var urlRest = regexp.MustCompile(`(https?://[^/\s"'?#]+)[^\s"']*`)

// noURLs: an error with its addresses cut to the site (the rest is what a viewer searched for)
func noURLs(s string) string { return urlRest.ReplaceAllString(s, "$1") }

func (h *health) record(err error, d time.Duration, n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.searches++
	h.dirty = true
	h.lastMs = d.Milliseconds()
	if err != nil {
		h.errors++
		h.fails++
		h.lastErr = noURLs(err.Error())
		h.lastErrAt = time.Now()
		return
	}
	h.fails = 0
	h.lastOK = time.Now()
	h.lastCount = n
}

func (h *health) loggedIn() {
	h.mu.Lock()
	h.login = "ok"
	h.mu.Unlock()
}

func (h *health) loginFailed(err error) {
	h.mu.Lock()
	h.login = "failed: " + err.Error()
	h.mu.Unlock()
}

// reset: a fresh start (another address of the site)
func (h *health) reset() {
	h.mu.Lock()
	h.fails, h.lastErr, h.login, h.rest, h.dirty = 0, "", "", time.Time{}, true
	h.mu.Unlock()
}

// restFor leaves the site alone for d from now; false when it already is
func (h *health) restFor(d time.Duration) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if time.Now().Before(h.rest) {
		return false
	}
	h.rest, h.dirty = time.Now().Add(d), true
	return true
}

// restUntil: when its rest ends (zero: it does not rest)
func (h *health) restUntil() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	if time.Now().Before(h.rest) {
		return h.rest
	}
	return time.Time{}
}

func (h *health) resting() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return time.Now().Before(h.rest)
}

// failing: failures in a row now
func (h *health) failing() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.fails
}

// healthy: fewer than 3 failures in a row.
func (h *health) healthy() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.fails < 3
}

func (h *health) state(t *Tracker) HealthState {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := HealthState{
		ID: t.info.ID, Name: t.info.Name, Site: t.s.Base().String(), Tags: t.tags, Healthy: h.fails < 3,
		LastOK: h.lastOK, LastError: h.lastErr, LastErrAt: h.lastErrAt, Fails: h.fails, LastMs: h.lastMs,
		LastCount: h.lastCount, Searches: h.searches, Errors: h.errors, Login: h.login, Enabled: t.On(),
	}
	if time.Now().Before(h.rest) {
		st.RestUntil = h.rest
	}
	return st
}
