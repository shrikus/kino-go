package trackers

// A tracker's address: the driver's default, the config's "site", or — over both — the one an admin chose in
// Settings → Трекеры (a known mirror or any address), kept in the store and applied at once: every user's session
// of the tracker moves to it (cookies are per address, so the login is done again there by itself). When searches
// fail in a row and the address itself does not answer, the tracker moves by itself to a known address that does
// (failover) — kept the same way.
//
//	POST /m/trackers/{tracker}/site   {"site": "https://kinozal.guru/" | ""}  (admin; "" — the config's or the driver's)
//	GET  /m/trackers/{tracker}/sites  [{"site", "state": ok|cloudflare|down, "ms", "status"}]  each known address asked
//	                                  from this server now (admin): where searches go from, not the viewer's device

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"kino-go/core"
)

// mirrors: the addresses a tracker is known to answer at, its usual one first
var mirrors = map[string][]string{
	"kinozal":     {"https://kinozal.me/", "https://kinozal.tv/", "https://kinozal.guru/"},
	"rutracker":   {"https://rutracker.org/", "https://rutracker.net/", "https://rutracker.nl/"},
	"rutor":       {"https://rutor.info/", "https://rutor.is/"},
	"noname-club": {"https://nnmclub.to/", "https://nnm-club.me/"},
	"pornolab":    {"https://pornolab.cc/", "https://pornolab.net/"},
}

func siteKey(id string) string { return "site/" + id }

// siteURL: an address as a tracker's base ("https://host/"), or nil when it is not one
func siteURL(s string) *url.URL {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(strings.TrimRight(s, "/") + "/")
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil
	}
	return u
}

// setSite moves the tracker and every user's side of it to the address (a login refused at the old one is not held
// against the new one)
func (t *Tracker) setSite(u *url.URL) {
	t.own.s.base.Store(u) // the users' sessions share it
	move := func(a *acct) {
		a.loginMu.Lock()
		a.loginBlocked, a.loginErr = time.Time{}, nil
		a.lost.Store(false)
		a.loginMu.Unlock()
	}
	move(t.own)
	t.users.Range(func(_, v any) bool {
		move(v.(*acct))
		return true
	})
}

// applySite: the address an admin chose earlier, over the config (at start)
func (t *Tracker) applySite(ctx context.Context) {
	if b, ok, _ := t.own.s.store.KV(ctx, siteKey(t.ID())); ok {
		if u := siteURL(string(b)); u != nil {
			t.setSite(u)
		}
	}
}

func (m *Module) handleSite(w http.ResponseWriter, r *http.Request) {
	if v, ok := core.ViewerOf(r.Context()); !ok || !v.Admin {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только для администратора"})
		return
	}
	t := m.byID[r.PathValue("tracker")]
	if t == nil {
		http.NotFound(w, r)
		return
	}
	var req struct {
		Site string `json:"site"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req) != nil {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	ctx := r.Context()
	if strings.TrimSpace(req.Site) == "" {
		t.own.s.store.DeleteKV(ctx, siteKey(t.ID()))
		def := t.info.Site
		if tc, ok := m.cfg.Trackers[t.ID()]; ok && tc.Site != "" {
			def = tc.Site
		}
		if u := siteURL(def); u != nil {
			t.setSite(u)
		}
	} else {
		u := siteURL(req.Site)
		if u == nil {
			core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "адрес вида https://kinozal.guru/"})
			return
		}
		t.own.s.store.SetKV(ctx, siteKey(t.ID()), []byte(u.String()))
		t.setSite(u)
	}
	t.health.reset()
	core.WriteJSON(w, 200, t.accountView(ctx))
}

// siteState: how an address answers this server — one plain request for its front page, as a browser would, a few
// seconds at most
type siteState struct {
	Site   string `json:"site"`
	State  string `json:"state"` // ok | cloudflare (a challenge first) | down
	Ms     int64  `json:"ms,omitempty"`
	Status int    `json:"status,omitempty"`
}

func (t *Tracker) probeSite(ctx context.Context, site string) siteState {
	st := siteState{Site: site, State: "down"}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, site, nil)
	if err != nil {
		return st
	}
	start := time.Now()
	resp, err := t.s.client.Do(req)
	if err != nil {
		return st
	}
	defer resp.Body.Close()
	io.CopyN(io.Discard, resp.Body, 64<<10)
	st.Ms, st.Status = time.Since(start).Milliseconds(), resp.StatusCode
	switch {
	case (resp.StatusCode == 403 || resp.StatusCode == 503) && (resp.Header.Get("Cf-Mitigated") != "" || strings.Contains(strings.ToLower(resp.Header.Get("Server")), "cloudflare")):
		st.State = "cloudflare"
	case resp.StatusCode < 500:
		st.State = "ok"
	}
	return st
}

func (m *Module) handleSites(w http.ResponseWriter, r *http.Request) {
	if v, ok := core.ViewerOf(r.Context()); !ok || !v.Admin {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только для администратора"})
		return
	}
	t := m.byID[r.PathValue("tracker")]
	if t == nil {
		http.NotFound(w, r)
		return
	}
	sites := append([]string{}, mirrors[t.ID()]...)
	if cur := t.s.Base().String(); !contains(sites, cur) {
		sites = append([]string{cur}, sites...)
	}
	out := make([]siteState, len(sites))
	var wg sync.WaitGroup
	for i, site := range sites {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = t.probeSite(r.Context(), site)
		}()
	}
	wg.Wait()
	w.Header().Set("Cache-Control", "no-store")
	core.WriteJSON(w, 200, out)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// failover: the address does not answer — the first known one that does takes its place (a Cloudflare-challenged
// one only with a browser on the server to solve it); asked once in 10 minutes at most
func (t *Tracker) failover(ctx context.Context) {
	list := mirrors[t.ID()]
	if len(list) < 2 {
		return
	}
	t.failMu.Lock()
	if time.Since(t.failAt) < 10*time.Minute {
		t.failMu.Unlock()
		return
	}
	t.failAt = time.Now()
	t.failMu.Unlock()
	cur := t.s.Base().String()
	if t.probeSite(ctx, cur).State == "ok" {
		return // the site answers: the failures are something else (a login, a page change)
	}
	states := make([]siteState, len(list))
	var wg sync.WaitGroup
	for i, site := range list {
		if site == cur {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			states[i] = t.probeSite(ctx, site)
		}()
	}
	wg.Wait()
	pick := ""
	for _, st := range states {
		if st.State == "ok" {
			pick = st.Site
			break
		}
	}
	if pick == "" && t.s.solver != nil {
		for _, st := range states {
			if st.State == "cloudflare" {
				pick = st.Site
				break
			}
		}
	}
	if pick == "" {
		t.log.Warn("site down, no other address answers", "site", cur)
		return
	}
	u := siteURL(pick)
	t.own.s.store.SetKV(ctx, siteKey(t.ID()), []byte(u.String()))
	t.setSite(u)
	t.health.reset()
	t.log.Warn("site down: moved to another address", "from", cur, "to", u.String())
}
