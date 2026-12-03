package torrserver

// The tracks kept, in tables of kino.db: a torrent's (torrserver_probes, by the info hash) with its sound and
// subtitle tracks (torrserver_tracks), and the releases pointing at them (torrserver_refs: sha1 of "<source>|<path>"
// -> the hash). TorrServer's whole ffprobe answer is kept beside them as a file (raw/<hash>.json.gz in the module's
// folder): what is read from it later needs no new reading, and it is no row of the database.

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"kino-go/core"
)

const probesSchema = `
CREATE TABLE IF NOT EXISTS torrserver_probes (
	hash     TEXT    PRIMARY KEY,
	file     TEXT    NOT NULL DEFAULT '',
	clpi     INTEGER NOT NULL DEFAULT 0,   -- a Blu-ray's: its clip information was read (bdmv.go)
	duration REAL    NOT NULL DEFAULT 0,
	video    TEXT    NOT NULL DEFAULT '',
	at       INTEGER NOT NULL DEFAULT 0,   -- read
	videos   INTEGER NOT NULL DEFAULT 0,   -- the release's video files
	season_from INTEGER NOT NULL DEFAULT 0, season_to INTEGER NOT NULL DEFAULT 0,
	episode_from INTEGER NOT NULL DEFAULT 0, episode_to INTEGER NOT NULL DEFAULT 0,
	episodes INTEGER NOT NULL DEFAULT 0,   -- distinct episodes
	stored   INTEGER NOT NULL DEFAULT 0    -- written here (the export's cursor)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS torrserver_probes_stored ON torrserver_probes(stored, hash);
CREATE TABLE IF NOT EXISTS torrserver_tracks (
	hash     TEXT    NOT NULL,
	kind     TEXT    NOT NULL CHECK (kind IN ('audio', 'sub')),
	ord      INTEGER NOT NULL,
	n        INTEGER NOT NULL DEFAULT 0,  -- ordinal among tracks of its kind (ffmpeg's 0:a:N); for files — the file id
	lang     TEXT    NOT NULL DEFAULT '',
	title    TEXT    NOT NULL DEFAULT '',
	voice    TEXT    NOT NULL DEFAULT '',
	codec    TEXT    NOT NULL DEFAULT '',
	channels INTEGER NOT NULL DEFAULT 0,
	kbps     INTEGER NOT NULL DEFAULT 0,
	profile  TEXT    NOT NULL DEFAULT '',
	dflt     INTEGER NOT NULL DEFAULT 0,
	file     INTEGER NOT NULL DEFAULT 0,  -- a separate subtitle file
	forced   INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (hash, kind, ord)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS torrserver_refs (
	ref  TEXT PRIMARY KEY,  -- sha1 of "<source>|<path>", hex
	hash TEXT NOT NULL
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS torrserver_refs_hash ON torrserver_refs(hash);
`

func (m *Module) probeMigrations() []core.Migration {
	return []core.Migration{
		{Version: 1, Name: "the tracks in tables, out of the key-value store (store.go)", Up: func(ctx context.Context, q core.Execer) error {
			if _, err := q.ExecContext(ctx, probesSchema); err != nil {
				return err
			}
			return m.probesOutOfKV(ctx, q)
		}},
	}
}

func (m *Module) logger() *slog.Logger {
	if m.log != nil {
		return m.log
	}
	return slog.Default()
}

// ready: the tables there (made once; a module made in a test is not Init'ed)
func (m *Module) ready(ctx context.Context) error {
	m.tablesOnce.Do(func() {
		m.tablesErr = core.Migrate(ctx, m.store.DB, "kino.db", "torrserver", m.probeMigrations(), m.logger())
	})
	return m.tablesErr
}

// probesOutOfKV: the tracks kept before as JSON in the key-value store (probe/<hash>, probe/ref/<sha1>, the answers
// probe/raw/<hash>) into the tables and the answers' files
func (m *Module) probesOutOfKV(ctx context.Context, q core.Execer) error {
	rows, err := q.QueryContext(ctx, `SELECT key, value, updated FROM kv WHERE ns = 'torrserver' AND key LIKE 'probe/%'`)
	if err != nil {
		return err
	}
	type kv struct {
		key     string
		value   []byte
		updated int64
	}
	var all []kv
	for rows.Next() {
		var r kv
		if rows.Scan(&r.key, &r.value, &r.updated) == nil {
			all = append(all, r)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range all {
		switch k := strings.TrimPrefix(r.key, "probe/"); {
		case strings.HasPrefix(k, "ref/"):
			if _, err := q.ExecContext(ctx, `INSERT OR REPLACE INTO torrserver_refs (ref, hash) VALUES (?, ?)`,
				strings.TrimPrefix(k, "ref/"), string(r.value)); err != nil {
				return err
			}
		case strings.HasPrefix(k, "raw/"):
			if hash := strings.TrimPrefix(k, "raw/"); hashRe.MatchString(hash) {
				m.keepRaw(hash, r.value)
			}
		case hashRe.MatchString(k):
			var p Probe
			if json.Unmarshal(r.value, &p) == nil {
				p.Hash = k
				if err := putProbe(ctx, q, p, r.updated); err != nil {
					return err
				}
			}
		}
	}
	_, err = q.ExecContext(ctx, `DELETE FROM kv WHERE ns = 'torrserver' AND key LIKE 'probe/%'`)
	return err
}

// putProbe: a torrent's tracks in place of the kept ones, written at stored
func putProbe(ctx context.Context, q core.Execer, p Probe, stored int64) error {
	if _, err := q.ExecContext(ctx, `INSERT OR REPLACE INTO torrserver_probes (hash, file, clpi, duration, video, at, videos,
	season_from, season_to, episode_from, episode_to, episodes, stored) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		p.Hash, p.File, p.Clpi, p.Duration, p.Video, p.At, p.Videos, p.Seasons[0], p.Seasons[1], p.Episodes[0], p.Episodes[1],
		p.EpCount, stored); err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM torrserver_tracks WHERE hash = ?`, p.Hash); err != nil {
		return err
	}
	for kind, list := range map[string][]Track{"audio": p.Audio, "sub": p.Subs} {
		for i, t := range list {
			if _, err := q.ExecContext(ctx, `INSERT INTO torrserver_tracks (hash, kind, ord, n, lang, title, voice, codec,
	channels, kbps, profile, dflt, file, forced) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, p.Hash, kind, i, t.N, t.Lang, t.Title,
				t.Voice, t.Codec, t.Channels, t.Kbps, t.Profile, t.Default, t.File, t.Forced); err != nil {
				return err
			}
		}
	}
	return nil
}

// probe: a torrent's tracks as kept (false: none)
func probe(ctx context.Context, q core.Execer, hash string) (Probe, bool, error) {
	p := Probe{Hash: hash, Audio: []Track{}, Subs: []Track{}}
	err := q.QueryRowContext(ctx, `SELECT file, clpi, duration, video, at, videos, season_from, season_to, episode_from,
	episode_to, episodes FROM torrserver_probes WHERE hash = ?`, hash).Scan(&p.File, &p.Clpi, &p.Duration, &p.Video, &p.At,
		&p.Videos, &p.Seasons[0], &p.Seasons[1], &p.Episodes[0], &p.Episodes[1], &p.EpCount)
	if err == sql.ErrNoRows {
		return p, false, nil
	}
	if err != nil {
		return p, false, err
	}
	rows, err := q.QueryContext(ctx, `SELECT kind, n, lang, title, voice, codec, channels, kbps, profile, dflt, file, forced
	FROM torrserver_tracks WHERE hash = ? ORDER BY kind, ord`, hash)
	if err != nil {
		return p, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var t Track
		if err := rows.Scan(&kind, &t.N, &t.Lang, &t.Title, &t.Voice, &t.Codec, &t.Channels, &t.Kbps, &t.Profile,
			&t.Default, &t.File, &t.Forced); err != nil {
			return p, false, err
		}
		if kind == "audio" {
			p.Audio = append(p.Audio, t)
		} else {
			p.Subs = append(p.Subs, t)
		}
	}
	return p, true, rows.Err()
}

// refID: a release's ref as kept (sha1, hex)
func refID(ref string) string {
	h := sha1.Sum([]byte(ref))
	return hex.EncodeToString(h[:])
}

// storeProbe: a torrent's tracks, its release's ref and TorrServer's whole answer, kept
func (m *Module) storeProbe(ctx context.Context, p Probe, ref string, raw []byte) error {
	if err := m.ready(ctx); err != nil {
		return err
	}
	tx, err := m.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := putProbe(ctx, tx, p, time.Now().Unix()); err != nil {
		return err
	}
	if ref != "" && len(ref) < 2048 {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO torrserver_refs (ref, hash) VALUES (?, ?)`, refID(ref), p.Hash); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	m.keepRaw(p.Hash, raw)
	return nil
}

// keepProbe: a torrent's tracks as the master has them (no answer of TorrServer with them), kept
func (m *Module) keepProbe(ctx context.Context, p Probe) error {
	if err := m.ready(ctx); err != nil {
		return err
	}
	tx, err := m.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := putProbe(ctx, tx, p, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// keptProbe: a torrent's tracks as kept (false: none)
func (m *Module) keptProbe(ctx context.Context, hash string) (Probe, bool) {
	if m.ready(ctx) != nil {
		return Probe{}, false
	}
	p, ok, err := probe(ctx, m.store.DB, hash)
	return p, ok && err == nil
}

// refHash: the torrent a release's ref points at ("" — none known)
func (m *Module) refHash(ctx context.Context, ref string) string {
	if m.ready(ctx) != nil {
		return ""
	}
	var h string
	m.store.DB.QueryRowContext(ctx, `SELECT hash FROM torrserver_refs WHERE ref = ?`, refID(ref)).Scan(&h)
	return h
}

// keepRaw: TorrServer's whole answer of a torrent, a file of its own (gzipped)
func (m *Module) keepRaw(hash string, raw []byte) {
	if len(raw) == 0 || m.store.Dir == "" {
		return
	}
	dir := filepath.Join(m.store.Dir, "raw")
	if os.MkdirAll(dir, 0o755) != nil {
		return
	}
	var b bytes.Buffer
	w, _ := gzip.NewWriterLevel(&b, gzip.BestSpeed)
	w.Write(raw)
	w.Close()
	tmp := filepath.Join(dir, hash+".tmp")
	if os.WriteFile(tmp, b.Bytes(), 0o644) == nil {
		os.Rename(tmp, filepath.Join(dir, hash+".json.gz"))
	}
}
