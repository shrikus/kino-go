package trackers

// The releases the torrserver module's tracks walk reads (its probewalk.go): the index's releases of the public
// trackers that are on, whose info hash is known (a magnet in the listing, or the hash itself) — a private tracker's
// release is never fetched in the background (its passkey: the account's ratio and rules). The most seeded first
// (what is watched), real films and series only (3 seeders or more, 300 MB or more: no samples, no dead ones).

import (
	"context"
	"encoding/base32"
	"encoding/hex"
	"net/url"
	"strings"
	"sync/atomic"
)

var active atomic.Pointer[Module] // the running module (the tracks walk asks it)

// ProbeCandidate: a release whose tracks may be read
type ProbeCandidate struct {
	Tracker, Ref, Title string
	Magnet              string // to add to TorrServer: the listing's, else made of the hash
	Hash                string // lower-case hex
	Seeders             int
	Row                 int64 // the cursor's second part
}

const (
	probeMinSeeders = 3
	probeMinSize    = 300 << 20
)

// probeIndex: the releases with a hash by seeders (the walk's order; the index is millions of releases). The rowid,
// the order's second part, is in every index already (SQLite refuses it named in the columns)
const probeIndex = `CREATE INDEX IF NOT EXISTS trackers_releases_seeded ON trackers_releases(seeders DESC)
WHERE magnet != '' OR infohash != ''`

// ProbeCandidates: the next releases after the cursor (seeders, row: from the top — seeders math.MaxInt32)
func ProbeCandidates(ctx context.Context, seeders int, row int64, limit int) ([]ProbeCandidate, error) {
	m := active.Load()
	if m == nil || m.index == nil {
		return nil, nil
	}
	var ids []any
	for _, t := range m.trackers {
		if t.info.Type == "public" && t.On() {
			ids = append(ids, t.info.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	args := append(ids, probeMinSeeders, probeMinSize, seeders, seeders, row, limit)
	rows, err := m.index.db.QueryContext(ctx, `SELECT rowid, tracker, ref, title, magnet, infohash, seeders
FROM trackers_releases INDEXED BY trackers_releases_seeded
WHERE (magnet != '' OR infohash != '') AND tracker IN (?`+strings.Repeat(",?", len(ids)-1)+`)
	AND seeders >= ? AND size >= ? AND (seeders < ? OR (seeders = ? AND rowid > ?))
ORDER BY seeders DESC, rowid LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProbeCandidate
	for rows.Next() {
		var c ProbeCandidate
		var hash string
		if rows.Scan(&c.Row, &c.Tracker, &c.Ref, &c.Title, &c.Magnet, &hash, &c.Seeders) != nil {
			continue
		}
		c.Hash = strings.ToLower(hash)
		if c.Hash == "" {
			c.Hash = magnetHash(c.Magnet)
		}
		if len(c.Hash) != 40 {
			c.Hash, c.Magnet = "", "" // no hash to read it by: the walk passes it by (its cursor still moves past it)
			out = append(out, c)
			continue
		}
		if c.Magnet == "" {
			c.Magnet = "magnet:?xt=urn:btih:" + c.Hash
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// magnetHash: a magnet's info hash as lower-case hex ("" — none; base32 ones converted)
func magnetHash(magnet string) string {
	u, err := url.Parse(magnet)
	if err != nil || u.Scheme != "magnet" {
		return ""
	}
	for _, xt := range u.Query()["xt"] {
		h, ok := strings.CutPrefix(strings.ToLower(xt), "urn:btih:")
		if !ok {
			continue
		}
		switch len(h) {
		case 40:
			if _, err := hex.DecodeString(h); err == nil {
				return h
			}
		case 32:
			if b, err := base32.StdEncoding.DecodeString(strings.ToUpper(h)); err == nil {
				return hex.EncodeToString(b)
			}
		}
	}
	return ""
}

// PublicOn: the public trackers that are on (the tracks walk reads only theirs)
func PublicOn() []string {
	m := active.Load()
	if m == nil {
		return nil
	}
	var out []string
	for _, t := range m.trackers {
		if t.info.Type == "public" && t.On() {
			out = append(out, t.info.ID)
		}
	}
	return out
}
