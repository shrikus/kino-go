package web

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"
)

// static serves our client's build — the one built into the binary, or a folder (web.client_dir, for development):
// hashed assets (/assets/*-<hash>.js) are immutable, everything else is revalidated by its ETag; files are kept in
// memory with their gzip (made once); unknown paths without an extension get index.html (client-side routes).
// index.html is served with the owner's analytics in its <head> (analytics.go): a variant made once per page and
// snippet, its ETag marked by the snippet so a changed setting is fetched again.
type static struct {
	fsys fs.FS
	log  *slog.Logger

	mu      sync.Mutex
	files   map[string]*file // name -> the file as of its mtime
	an      Analytics        // the analytics in force
	snippet string           // its code for <head>
	tag     string           // its mark ("" — none)
	page    struct {
		base *file // the index.html it was made from
		tag  string
		out  *file
	}
}

func (s *static) analytics() Analytics {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.an
}

// setAnalytics: the counters from now on (the next request of the page gets them)
func (s *static) setAnalytics(a Analytics) {
	sn := a.snippet()
	s.mu.Lock()
	s.an, s.snippet, s.tag = a, sn, tagOf(sn)
	s.mu.Unlock()
}

// withAnalytics: the page with the snippet in it (f itself when there is none)
func (s *static) withAnalytics(f *file) *file {
	s.mu.Lock()
	sn, tag := s.snippet, s.tag
	if tag == "" {
		s.mu.Unlock()
		return f
	}
	if s.page.base == f && s.page.tag == tag {
		out := s.page.out
		s.mu.Unlock()
		return out
	}
	s.mu.Unlock()
	out := &file{mod: f.mod, raw: inject(f.raw, sn), etag: strings.TrimSuffix(f.etag, `"`) + "-" + tag + `"`}
	out.gz = gzipped(out.raw)
	s.mu.Lock()
	s.page.base, s.page.tag, s.page.out = f, tag, out
	s.mu.Unlock()
	return out
}

func gzipped(raw []byte) []byte {
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	zw.Write(raw)
	zw.Close()
	return buf.Bytes()
}

type file struct {
	mod  time.Time // zero for the built-in client: it never changes
	raw  []byte
	gz   []byte // nil: not worth compressing
	etag string
}

func newStatic(fsys fs.FS, log *slog.Logger) *static {
	return &static{fsys: fsys, log: log, files: map[string]*file{}}
}

var compressible = map[string]bool{".js": true, ".css": true, ".html": true, ".svg": true, ".json": true, ".txt": true,
	".webmanifest": true, ".map": true}

func (s *static) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := path.Clean("/" + r.URL.Path)
	// an API path nobody serves (a module that is off): a JSON 404, never the client's page in its place
	if strings.HasPrefix(p, "/m/") || strings.HasPrefix(p, "/api/") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":"not found"}`))
		return
	}
	name := strings.TrimPrefix(p, "/")
	st, err := fs.Stat(s.fsys, name)
	if name == "" || err != nil || st.IsDir() || strings.HasPrefix(path.Base(name), ".") {
		if path.Ext(p) != "" && p != "/" {
			http.NotFound(w, r)
			return
		}
		p, name = "/index.html", "index.html"
		if st, err = fs.Stat(s.fsys, name); err != nil {
			http.Error(w, "the web client is not built in", http.StatusServiceUnavailable)
			return
		}
	}
	f, err := s.load(name, st.ModTime())
	if err != nil {
		s.log.Warn("client file", "name", name, "err", err)
		http.Error(w, "cannot read "+name, http.StatusInternalServerError)
		return
	}
	if name == "index.html" {
		f = s.withAnalytics(f)
	}
	ext := strings.ToLower(path.Ext(p))
	if ext == ".webmanifest" {
		w.Header().Set("Content-Type", "application/manifest+json") // not in every system's mime list
	} else if ct := mime.TypeByExtension(ext); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if strings.HasPrefix(p, "/assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	body, etag := f.raw, f.etag
	if f.gz != nil {
		w.Header().Set("Vary", "Accept-Encoding")
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			body, etag = f.gz, strings.TrimSuffix(f.etag, `"`)+`-gz"`
		}
	}
	w.Header().Set("ETag", etag)
	http.ServeContent(w, r, "", f.mod, bytes.NewReader(body))
}

// load reads a file (again when a folder's file changed) and compresses it when it is text.
func (s *static) load(name string, mod time.Time) (*file, error) {
	s.mu.Lock()
	f, ok := s.files[name]
	s.mu.Unlock()
	if ok && f.mod.Equal(mod) {
		return f, nil
	}
	raw, err := fs.ReadFile(s.fsys, name)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	f = &file{mod: mod, raw: raw, etag: `"` + hex.EncodeToString(sum[:8]) + `"`}
	if compressible[strings.ToLower(path.Ext(name))] {
		f.gz = gzipped(raw)
	}
	s.mu.Lock()
	s.files[name] = f
	s.mu.Unlock()
	return f, nil
}
