package core

// Users and their own data. The first user, an admin, is set on the first visit; admins add and remove users and
// make them admins or not.
//
//	GET    /api/users                {"guest", "signup", "pin", "owner", "users": [{"name", "admin", "created", "me", "owner"}]}
//	                                 (admin) owner: the oldest admin — the server's own tracker accounts, the owner's
//	                                 TorrServer from the config and the home network's pass go with them, so removing
//	                                 or demoting them hands those to the next oldest admin
//	POST   /api/users/guest          {"on"}  the guest login (no password, public trackers only)  (admin)
//	POST   /api/users/signup         {"on"}  anybody may make an account, a name and a password     (admin)
//	POST   /api/users/pin            {"pin"}  the parents' PIN, 4–8 digits: leaving a children's profile (admin)
//	POST   /api/users                {"name", "password", "admin", "kids"}  add                  (admin)
//	POST   /api/users/{name}         {"name"?, "password"?, "admin"?, "kids"?, "age"?, "avatar"?}  change (admin)
//	                                 age: a children's profile's limit — 0, 6, 12 or 16
//	DELETE /api/users/{name}         remove, with all their data                                 (admin)
//	GET    /api/users/{name}/history the user's history document as they keep it (null when none) — read only,
//	                                 a user's card shows what they watched                       (admin)
//
// Each user's own data — settings, bookmarks, history, resume points — is kept here as JSON documents, the same on
// every device they log in from; the client reads them on start and writes back what changes (a guest's are not
// kept: they stay on the guest's device):
//
//	GET  /api/me/{kind}   the document (null when none yet)
//	PUT  /api/me/{kind}   replaces it (kind: settings, bookmarks, history, timecodes, tv; up to 4 MB)
//
// Several devices write the same document, and a page may outlive its session, so a client says (an older one says
// neither, and is served as before):
//
//	X-KinoGo-User      whose document it means (percent-encoded): 409 when the session is another user's
//	X-KinoGo-Version   the version it has — in every answer; "-": there is no document. A PUT made from another
//	                   version than the server's is refused with 412: read again, merge, send. A GET of the same
//	                   version answers 204, no body

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

var (
	removedMu sync.Mutex
	removed   []func(ctx context.Context, user string)
	renamed   []func(ctx context.Context, from, to string)
)

// OnUserRenamed: fn is called when a user gets another name (a module moves what it keeps for them).
func OnUserRenamed(fn func(ctx context.Context, from, to string)) {
	removedMu.Lock()
	renamed = append(renamed, fn)
	removedMu.Unlock()
}

// rename gives a user another name: their record, sessions, own data and what modules keep move along.
func (a *Auth) rename(ctx context.Context, from, to string) error {
	if !validName(to) {
		return fmt.Errorf("имя — буквы, цифры, «.», «-», «_», до 32 знаков")
	}
	if from == to {
		return nil
	}
	if a.user(to) != nil {
		return fmt.Errorf("пользователь %s уже есть", to)
	}
	a.saveMu.Lock()
	var saved sync.Once
	defer saved.Do(a.saveMu.Unlock) // on an early return
	a.mu.Lock()
	u := a.users[from]
	if u == nil {
		a.mu.Unlock()
		return fmt.Errorf("нет пользователя %s", from)
	}
	if a.users[to] != nil {
		a.mu.Unlock()
		return errTaken(to)
	}
	if a.renaming[from] != "" {
		a.mu.Unlock()
		return fmt.Errorf("пользователя %s сейчас переименовывают", from)
	}
	a.renaming[from] = to
	defer func() {
		a.mu.Lock()
		delete(a.renaming, from)
		a.mu.Unlock()
	}()
	next := *u
	next.Name = to
	a.users[to] = &next // the new name held while it is saved
	a.mu.Unlock()
	ctx, stop := kept(ctx)
	defer stop()
	moved, err := a.moveStored(ctx, &next, from)
	if err != nil {
		a.mu.Lock()
		if a.users[to] == &next {
			delete(a.users, to)
		}
		a.mu.Unlock()
		return err
	}
	a.mu.Lock()
	delete(a.users, from)
	a.users[to] = &next
	a.keys[next.Key] = to
	for k, s := range a.sessions {
		if s.user == from {
			s.user = to
			a.sessions[k] = s
		}
	}
	a.mu.Unlock()
	saved.Do(a.saveMu.Unlock)
	for _, k := range moved {
		a.forgetSession(strings.TrimPrefix(k, "session/")) // a request may have read the old name just before
	}
	a.deviceUserRenamed(ctx, from, to)
	removedMu.Lock()
	hooks := append([]func(context.Context, string, string){}, renamed...)
	removedMu.Unlock()
	for _, fn := range hooks {
		hctx, stop := kept(ctx)
		fn(hctx, from, to)
		stop()
	}
	a.log.Info("auth: user renamed", "from", from, "to", to)
	return nil
}

// moveStored: next's record saved under its new name in place of from's, and with it from's sessions ("exp|name|device")
// and own documents — all of it or nothing; the sessions' keys moved
func (a *Auth) moveStored(ctx context.Context, next *User, from string) ([]string, error) {
	tx, err := a.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ns, now := a.store.ns, time.Now().Unix()
	b, _ := json.Marshal(next)
	// a write first: the database is locked from here on, nothing read below changes meanwhile
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO kv (ns, key, value, updated) VALUES (?,?,?,?)`, ns, "user/"+next.Name, b, now); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM kv WHERE ns = ? AND key = ?`, ns, "user/"+from); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT key, value FROM kv WHERE ns = ? AND key >= 'session/' AND key < 'session0'`, ns)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := map[string]string{}
	var moved []string
	for rows.Next() {
		var k string
		var v []byte
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		exp, rest, _ := strings.Cut(string(v), "|")
		if name, dev, hasDev := strings.Cut(rest, "|"); name == from {
			nv := exp + "|" + next.Name
			if hasDev {
				nv += "|" + dev
			}
			sessions[k], moved = nv, append(moved, k)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for k, v := range sessions {
		if _, err := tx.ExecContext(ctx, `UPDATE kv SET value = ?, updated = ? WHERE ns = ? AND key = ?`, []byte(v), now, ns, k); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE OR REPLACE kv SET key = ? || substr(key, length(?) + 1) WHERE ns = ? AND key >= ? AND key < ?`,
		next.Name, from, a.me().ns, from+"/", from+"0"); err != nil { // "0" is the character after "/"
		return nil, err
	}
	return moved, tx.Commit()
}

// OnUserRemoved: fn is called when a user is removed (a module drops what it keeps for them).
func OnUserRemoved(fn func(ctx context.Context, user string)) {
	removedMu.Lock()
	removed = append(removed, fn)
	removedMu.Unlock()
}

var meKinds = map[string]bool{"settings": true, "bookmarks": true, "history": true, "timecodes": true, "tv": true}

// the documents' headers (see the top)
const (
	meUserHeader    = "X-KinoGo-User"
	meVersionHeader = "X-KinoGo-Version"
)

// meVersion: a document's version ("-": none)
func meVersion(b []byte, found bool) string {
	if !found {
		return "-"
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// meStranger: the request means another user's document than its session's — answered 409
func meStranger(w http.ResponseWriter, r *http.Request, v Viewer) bool {
	h := r.Header.Get(meUserHeader)
	if h == "" {
		return false
	}
	if name, err := url.PathUnescape(h); err == nil && name == v.Name {
		return false
	}
	WriteJSON(w, http.StatusConflict, map[string]string{"error": "на этом устройстве уже другой пользователь"})
	return true
}

func (a *Auth) me() *Store { return &Store{DB: a.store.DB, Dir: a.store.Dir, ns: "core.me"} }

func adminOf(w http.ResponseWriter, r *http.Request) (Viewer, bool) {
	v, ok := ViewerOf(r.Context())
	if !ok || !v.Admin {
		WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только для администратора"})
		return v, false
	}
	return v, true
}

func (a *Auth) adminsBesides(name string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, u := range a.users {
		if u.Admin && u.Name != name {
			n++
		}
	}
	return n
}

var errLastAdmin = errors.New("должен остаться хотя бы один администратор")

// changeFailed answers a change of a user that was not made
func changeFailed(w http.ResponseWriter, err error) {
	code := 500
	if errors.Is(err, errLastAdmin) {
		code = 400
	}
	WriteJSON(w, code, map[string]string{"error": err.Error()})
}

func (a *Auth) userRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/users", func(w http.ResponseWriter, r *http.Request) {
		v, ok := adminOf(w, r)
		if !ok {
			return
		}
		type item struct {
			Name    string `json:"name"`
			Admin   bool   `json:"admin"`
			Created int64  `json:"created"`
			Seen    int64  `json:"seen,omitempty"`    // on any of their devices, or logged in; 0: never, or logged out everywhere
			NoPass  bool   `json:"no_pass,omitempty"` // made by the bot, no password set yet
			Me      bool   `json:"me"`
			Avatar  string `json:"avatar,omitempty"`
			Kids    bool   `json:"kids,omitempty"`
			Age     int    `json:"age,omitempty"`
			Owner   bool   `json:"owner,omitempty"`
		}
		owner := Owner()
		seen := a.lastSeen(r.Context())
		list := []item{}
		for _, u := range a.usersSorted() {
			list = append(list, item{u.Name, u.Admin, u.Created, seen[u.Name], u.NoPass, u.Name == v.Name, u.Avatar, u.Kids, viewer(&u).Age, u.Name == owner})
		}
		w.Header().Set("Cache-Control", "no-store")
		WriteJSON(w, 200, map[string]any{"guest": a.guestOn(r.Context()), "signup": a.signupOn(r.Context()), "pin": a.pinSet(r.Context()), "owner": owner, "users": list})
	})
	mux.HandleFunc("POST /api/users/pin", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := adminOf(w, r); !ok {
			return
		}
		var req struct{ Pin string }
		if readJSON(r, &req) != nil || !validPIN(req.Pin) {
			WriteJSON(w, 400, map[string]string{"error": "PIN — от 4 до 8 цифр"})
			return
		}
		h, err := hashPassword(req.Pin)
		if err != nil {
			WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		if err := a.store.SetKV(r.Context(), "kids_pin", []byte(h)); err != nil {
			WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		a.log.Info("auth: the parents' PIN set")
		WriteJSON(w, 200, map[string]any{})
	})
	mux.HandleFunc("POST /api/users/guest", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := adminOf(w, r); !ok {
			return
		}
		var req struct{ On bool }
		if readJSON(r, &req) != nil {
			WriteJSON(w, 400, map[string]string{"error": "bad request"})
			return
		}
		val := "0"
		if req.On {
			val = "1"
		}
		if err := a.store.SetKV(r.Context(), "guest", []byte(val)); err != nil {
			WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		a.log.Info("auth: guest login", "on", req.On)
		WriteJSON(w, 200, map[string]any{"guest": req.On})
	})
	mux.HandleFunc("POST /api/users/signup", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := adminOf(w, r); !ok {
			return
		}
		var req struct{ On bool }
		if readJSON(r, &req) != nil {
			WriteJSON(w, 400, map[string]string{"error": "bad request"})
			return
		}
		val := "0"
		if req.On {
			val = "1"
		}
		if err := a.store.SetKV(r.Context(), "signup", []byte(val)); err != nil {
			WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		a.log.Info("auth: signup", "on", req.On)
		WriteJSON(w, 200, map[string]any{"signup": req.On})
	})
	mux.HandleFunc("POST /api/users", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := adminOf(w, r); !ok {
			return
		}
		var req struct {
			Name, Password string
			Admin, Kids    bool
		}
		if readJSON(r, &req) != nil {
			WriteJSON(w, 400, map[string]string{"error": "bad request"})
			return
		}
		if req.Kids && !a.pinSet(r.Context()) {
			WriteJSON(w, 400, map[string]string{"error": "сначала задайте родительский PIN"})
			return
		}
		u, err := a.createUser(r.Context(), strings.TrimSpace(req.Name), req.Password, req.Admin, req.Kids)
		if err != nil {
			WriteJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		a.log.Info("auth: user added", "user", u.Name, "admin", u.Admin)
		WriteJSON(w, 200, map[string]any{"name": u.Name})
	})
	mux.HandleFunc("POST /api/users/{name}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := adminOf(w, r); !ok {
			return
		}
		name := r.PathValue("name")
		var req struct {
			Name     *string
			Password *string
			Admin    *bool
			Kids     *bool
			Age      *int
			Avatar   *string
		}
		if readJSON(r, &req) != nil || a.user(name) == nil {
			WriteJSON(w, 400, map[string]string{"error": "bad request"})
			return
		}
		ctx, stop := kept(r.Context())
		defer stop()
		r = r.WithContext(ctx)
		if req.Name != nil && strings.TrimSpace(*req.Name) != name {
			to := strings.TrimSpace(*req.Name)
			if err := a.rename(r.Context(), name, to); err != nil {
				WriteJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			name = to
		}
		if req.Avatar != nil {
			if err := a.setAvatar(r.Context(), name, *req.Avatar); err != nil {
				WriteJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
		}
		if req.Password != nil {
			if len(*req.Password) < 6 {
				WriteJSON(w, 400, map[string]string{"error": "пароль — хотя бы 6 символов"})
				return
			}
			if err := a.setPassword(r.Context(), name, *req.Password); err != nil {
				WriteJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
			// a new password ends that user's sessions everywhere (the admin's own, on this device, stays)
			keep := ""
			if v, ok := ViewerOf(r.Context()); ok && v.Name == name {
				keep = deviceOf(r)
			}
			_, err := a.dropSessions(r.Context(), func(user, dev string) bool { return user == name && (keep == "" || dev != keep) })
			a.pairs.drop(name)
			if err != nil {
				a.log.Error("auth: password changed, its sessions not all ended", "user", name, "err", err)
				WriteJSON(w, 500, map[string]string{"error": errSessionsLeft})
				return
			}
		}
		if req.Kids != nil {
			if *req.Kids && !a.pinSet(r.Context()) {
				WriteJSON(w, 400, map[string]string{"error": "сначала задайте родительский PIN"})
				return
			}
			if err := a.changeUser(r.Context(), name, func(u *User) error {
				if *req.Kids && u.Admin && a.adminsBesides(name) == 0 {
					return errLastAdmin
				}
				u.Kids = *req.Kids
				if u.Kids {
					u.Admin = false // a children's profile is never an admin
				}
				return nil
			}); err != nil {
				changeFailed(w, err)
				return
			}
		}
		if req.Age != nil {
			age := *req.Age
			if age != 0 && age != 6 && age != 12 && age != 16 {
				WriteJSON(w, 400, map[string]string{"error": "возраст — 0, 6, 12 или 16"})
				return
			}
			if age == 0 {
				age = -1 // 0+, as opposed to "not chosen"
			}
			if err := a.changeUser(r.Context(), name, func(u *User) error { u.KidsAge = age; return nil }); err != nil {
				changeFailed(w, err)
				return
			}
		}
		if req.Admin != nil {
			if err := a.changeUser(r.Context(), name, func(u *User) error {
				if !*req.Admin && a.adminsBesides(name) == 0 {
					return errLastAdmin
				}
				u.Admin = *req.Admin
				if u.Admin {
					u.Kids = false
				}
				return nil
			}); err != nil {
				changeFailed(w, err)
				return
			}
		}
		WriteJSON(w, 200, map[string]any{})
	})
	mux.HandleFunc("DELETE /api/users/{name}", func(w http.ResponseWriter, r *http.Request) {
		v, ok := adminOf(w, r)
		if !ok {
			return
		}
		name := r.PathValue("name")
		a.saveMu.Lock()
		var saved sync.Once
		defer saved.Do(a.saveMu.Unlock) // on an early return
		u := a.user(name)
		switch {
		case u == nil:
			WriteJSON(w, 404, map[string]string{"error": "нет такого пользователя"})
			return
		case name == v.Name:
			WriteJSON(w, 400, map[string]string{"error": "себя удалить нельзя"})
			return
		case u.Admin && a.adminsBesides(name) == 0:
			WriteJSON(w, 400, map[string]string{"error": "должен остаться хотя бы один администратор"})
			return
		}
		ctx, stop := kept(r.Context())
		defer stop()
		// their sessions and documents go with them: a user added later under the same name must not find them. Before
		// the record: a failure leaves the user there, to be removed again
		mine := func(user, _ string) bool { return user == name }
		if _, err := a.dropSessions(ctx, mine); err != nil {
			WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		if err := a.me().DeletePrefix(ctx, name+"/"); err != nil {
			WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		if err := a.store.DeleteKV(ctx, "user/"+name); err != nil {
			WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		a.mu.Lock()
		delete(a.keys, u.Key)
		delete(a.users, name)
		a.mu.Unlock()
		saved.Do(a.saveMu.Unlock)
		a.pairs.drop(name)
		_, err := a.dropSessions(ctx, mine) // what came meanwhile
		err = errors.Join(err, a.me().DeletePrefix(ctx, name+"/"))
		a.deviceUserRemoved(ctx, name)
		removedMu.Lock()
		hooks := append([]func(context.Context, string){}, removed...)
		removedMu.Unlock()
		for _, fn := range hooks {
			hctx, stop := kept(ctx)
			fn(hctx, name)
			stop()
		}
		a.log.Info("auth: user removed", "user", name)
		if err != nil {
			a.log.Error("auth: user removed, not all of their data", "user", name, "err", err)
			WriteJSON(w, 500, map[string]string{"error": "пользователь удалён, но его данные удалены не все: " + err.Error()})
			return
		}
		WriteJSON(w, 200, map[string]any{})
	})

	mux.HandleFunc("GET /api/users/{name}/history", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := adminOf(w, r); !ok {
			return
		}
		name := r.PathValue("name")
		if a.user(name) == nil {
			WriteJSON(w, http.StatusNotFound, map[string]string{"error": "нет такого пользователя"})
			return
		}
		b, found, err := a.me().KV(r.Context(), name+"/history")
		if err != nil {
			WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		if !found {
			w.Write([]byte("null"))
			return
		}
		w.Write(b)
	})
	mux.HandleFunc("GET /api/me/{kind}", func(w http.ResponseWriter, r *http.Request) {
		v, ok := ViewerOf(r.Context())
		kind := r.PathValue("kind")
		if !ok || !meKinds[kind] {
			http.NotFound(w, r)
			return
		}
		if meStranger(w, r, v) {
			return
		}
		b, found, err := a.me().KV(r.Context(), v.Name+"/"+kind)
		if err != nil {
			WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		version := meVersion(b, found)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set(meVersionHeader, version)
		if r.Header.Get(meVersionHeader) == version {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if !found {
			w.Write([]byte("null"))
			return
		}
		w.Write(b)
	})
	var meMu sync.Mutex // a version compared and the document written: one at a time
	mux.HandleFunc("PUT /api/me/{kind}", func(w http.ResponseWriter, r *http.Request) {
		v, ok := ViewerOf(r.Context())
		kind := r.PathValue("kind")
		if !ok || !meKinds[kind] {
			http.NotFound(w, r)
			return
		}
		if meStranger(w, r, v) {
			return
		}
		if v.Guest {
			WriteJSON(w, 200, map[string]any{}) // guests keep their things on their device
			return
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, 4<<20+1))
		if err != nil || len(b) > 4<<20 || !json.Valid(b) {
			WriteJSON(w, 400, map[string]string{"error": "a JSON document up to 4 MB"})
			return
		}
		meMu.Lock()
		defer meMu.Unlock()
		if from := r.Header.Get(meVersionHeader); from != "" {
			was, found, err := a.me().KV(r.Context(), v.Name+"/"+kind)
			if err != nil {
				WriteJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
			if now := meVersion(was, found); now != from {
				w.Header().Set(meVersionHeader, now)
				WriteJSON(w, http.StatusPreconditionFailed, map[string]string{"error": "изменено на другом устройстве"})
				return
			}
		}
		if err := a.me().SetKV(r.Context(), v.Name+"/"+kind, b); err != nil {
			WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set(meVersionHeader, meVersion(b, true))
		WriteJSON(w, 200, map[string]any{})
	})
}
