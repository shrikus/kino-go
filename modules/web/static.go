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
type static struct {
	fsys fs.FS
	log  *slog.Logger

	mu    sync.Mutex
	files map[string]*file // name -> the file as of its mtime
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
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		zw.Write(raw)
		zw.Close()
		f.gz = buf.Bytes()
	}
	s.mu.Lock()
	s.files[name] = f
	s.mu.Unlock()
	return f, nil
}
