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
// index.html is served with the owner's analytics in its <head> (analytics.go) and the server's name and logo
// (brand.go), the manifest with the name and logo: a variant made once per file and setting, its ETag marked by the
// setting so a change is fetched again.
type static struct {
	fsys fs.FS
	log  *slog.Logger

	mu       sync.Mutex
	files    map[string]*file // name -> the file as of its mtime
	an       Analytics        // the analytics in force
	snippet  string           // its code for <head>
	tag      string           // its mark ("" — none)
	br       Brand            // the server's name and logo
	variants map[string]variant
}

// variant: a file as the settings have it, made from base
type variant struct {
	base *file
	tag  string
	out  *file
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

func (s *static) brand() Brand {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.br
}

// setBrand: the name and logo from now on (the next request of the page gets them)
func (s *static) setBrand(b Brand) {
	s.mu.Lock()
	s.br = b
	s.mu.Unlock()
	shown.Store(&b)
}

// isPage: a page served with the analytics and the brand
func isPage(name string) bool {
	return name == "index.html" || name == "apps.html"
}

// variant: a page or the manifest as the settings have it (f itself when nothing is set)
func (s *static) variant(name string, f *file) *file {
	s.mu.Lock()
	sn, br := s.snippet, s.br
	tag := br.tag()
	if isPage(name) && s.tag != "" {
		tag = s.tag + "." + tag
	}
	if tag == "" {
		s.mu.Unlock()
		return f
	}
	if v, ok := s.variants[name]; ok && v.base == f && v.tag == tag {
		s.mu.Unlock()
		return v.out
	}
	s.mu.Unlock()
	raw := f.raw
	if isPage(name) {
		raw = brandPage(inject(raw, sn), br)
	} else {
		raw = brandManifest(raw, br)
	}
	out := &file{mod: f.mod, raw: raw, etag: strings.TrimSuffix(f.etag, `"`) + "-" + tag + `"`}
	out.gz = gzipped(out.raw)
	s.mu.Lock()
	s.variants[name] = variant{base: f, tag: tag, out: out}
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
	return &static{fsys: fsys, log: log, files: map[string]*file{}, variants: map[string]variant{}}
}

var compressible = map[string]bool{".js": true, ".css": true, ".html": true, ".svg": true, ".json": true, ".txt": true,
	".webmanifest": true, ".map": true}

func (s *static) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff") // a file is what its type says, never a guess of the browser's
	p := path.Clean("/" + r.URL.Path)
	// an API path nobody serves (a module that is off): a JSON 404, never the client's page in its place
	if strings.HasPrefix(p, "/m/") || strings.HasPrefix(p, "/api/") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":"not found"}`))
		return
	}
	if p == "/apps" {
		p += ".html" // the guide to the TV apps and TorrServer, a page of its own (client/public)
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
	if isPage(name) || name == "manifest.webmanifest" {
		f = s.variant(name, f)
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
