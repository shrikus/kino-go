package core

// Devices: each browser or app the users come from is a device — a cookie of its own (kg_device), a record here. A
// device has a name (its own — the app's model, the browser and system — or one a user gave it), when and from where
// it was last seen, who uses it, and its own settings: what depends on the place and the screen rather than on the
// person — its TorrServer, its IPTV playlists, the player, the interface size, whether it syncs what is watched. The
// client keeps them as one JSON document (the server does not read it), so a user can set a box up from a laptop,
// and a new device can take over another's.
//
// A device can be a children's one: whoever uses it (a parent's account, the home network's pass, a guest) is a
// children's profile there — the device, not the account, is the child's (a tablet, a box in the nursery). Turning it
// off takes the parents' PIN (or an admin elsewhere).
//
// A device's users see it in their list and can rename it, change its settings, copy another device's settings onto
// it, or unlink it: its session ends, it asks for a name and a password again (at home too: the home network's pass
// stops for it until somebody logs in there).
//
//	GET  /api/device                 {id, name, auto, settings}  this device
//	PUT  /api/device                 {"settings"}  this device's settings (up to 256 KB)
//	GET  /api/devices[?all=1]        [{id, name, auto, ip, seen, users, current, settings}]  the user's devices
//	                                 (all=1: everybody's, for admins — they set up anybody's: a parent's box)
//	POST /api/devices/{id}           {"name"?, "settings"?, "copy_from"?, "kids"?, "age"?, "pin"?}  change one of the
//	                                 user's devices; kids: a children's device (anybody on it sees what a children's
//	                                 profile of that age sees) — turning it off or changing its age takes an admin
//	                                 (not on a children's device) or the parents' PIN
//	POST /api/devices/{id}/unlink    {"user"?, "pin"?}  log the user (an admin: any user) out of the device (from a
//	                                 children's profile: with the parents' PIN)

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const deviceCookie = "kg_device"

type deviceCtxKey struct{}

type Device struct {
	ID       string           `json:"id"`
	Name     string           `json:"name,omitempty"` // given by a user
	Auto     string           `json:"auto"`           // from the app's or the browser's own name
	Kind     string           `json:"kind,omitempty"` // phone, tablet, tv (a box, our app), computer
	IP       string           `json:"ip"`
	Created  int64            `json:"created"`
	Seen     int64            `json:"seen"`
	Users    map[string]int64 `json:"users"`              // who uses it: when they were last seen on it
	NoHome   bool             `json:"no_home,omitempty"`  // unlinked: the home network's pass does not apply to it
	Kids     bool             `json:"kids,omitempty"`     // a children's device: whoever uses it sees children's things only
	KidsAge  int              `json:"kids_age,omitempty"` // its age limit, as User.KidsAge: -1 (0+), 6, 12, 16 (none set: 12)
	Left     string           `json:"left,omitempty"`     // unlinked, nobody's now: whose it was last
	LeftAt   int64            `json:"left_at,omitempty"`  // and since when
	Settings json.RawMessage  `json:"settings,omitempty"`
}

type devices struct {
	mu      sync.Mutex
	list    map[string]*Device
	touched map[string]time.Time // device|user -> last written (seen is written at most every few minutes)
}

var validDeviceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// deviceOf: the request's device id ("" — none yet)
func deviceOf(r *http.Request) string {
	if c, err := r.Cookie(deviceCookie); err == nil && validDeviceID.MatchString(c.Value) {
		return c.Value
	}
	return ""
}

// ensureDevice: the request's device id, a new one (and its cookie) when it has none
func ensureDevice(w http.ResponseWriter, r *http.Request) string {
	if id := deviceOf(r); id != "" {
		return id
	}
	b := make([]byte, 16)
	rand.Read(b)
	id := hex.EncodeToString(b)
	http.SetCookie(w, &http.Cookie{Name: deviceCookie, Value: id, Path: "/", Expires: time.Now().Add(sessionLife), HttpOnly: true,
		Secure: secure(r), SameSite: sameSite(r)})
	r.AddCookie(&http.Cookie{Name: deviceCookie, Value: id}) // this request already counts as the device's
	return id
}

var (
	androidModel = regexp.MustCompile(`Android [\d.]+; ([^;)]+?)(?: Build/|\))`)
	browsers     = []struct{ re, name string }{{`Edg/`, "Edge"}, {`OPR/|Opera`, "Opera"}, {`YaBrowser`, "Яндекс Браузер"},
		{`Firefox/`, "Firefox"}, {`Chrome/`, "Chrome"}, {`Safari/`, "Safari"}}
	systems = []struct{ re, name string }{{`Windows`, "Windows"}, {`iPhone`, "iPhone"}, {`iPad`, "iPad"}, {`Mac OS X|Macintosh`, "Mac"},
		{`Android`, "Android"}, {`Linux`, "Linux"}}
)

// kindOf: what a device is, from its User-Agent
func kindOf(ua string) string {
	switch {
	case strings.Contains(ua, "KinoGo") || strings.Contains(ua, "; wv)") || regexp.MustCompile(`(?i)Android TV|AFT[A-Z]|BRAVIA|SHIELD|SmartTV|Tizen|Web0S|Zidoo`).MatchString(ua):
		return "tv"
	case strings.Contains(ua, "iPhone") || (strings.Contains(ua, "Android") && strings.Contains(ua, "Mobile")):
		return "phone"
	case strings.Contains(ua, "iPad") || strings.Contains(ua, "Android"):
		return "tablet"
	}
	return "computer"
}

// autoName: a device's name from its User-Agent: the model for our app (and Android), the browser and the system
func autoName(ua string) string {
	app := strings.Contains(ua, "KinoGo") || strings.Contains(ua, "; wv)")
	model := ""
	if m := androidModel.FindStringSubmatch(ua); m != nil && m[1] != "K" {
		model = strings.TrimSpace(m[1])
	}
	if app {
		if strings.Contains(ua, "Apple TV") {
			return "Apple TV · приложение"
		}
		if model != "" {
			return model + " · приложение"
		}
		return "Приложение KinoGo"
	}
	// a TV's own browser says "Safari" (Samsung's has no "Chrome/" in it): the TV is the name
	switch {
	case strings.Contains(ua, "Tizen"):
		return "Телевизор Samsung"
	case strings.Contains(ua, "Web0S"):
		return "Телевизор LG"
	}
	browser, system := "", ""
	for _, b := range browsers {
		if regexp.MustCompile(b.re).MatchString(ua) {
			browser = b.name
			break
		}
	}
	for _, s := range systems {
		if regexp.MustCompile(s.re).MatchString(ua) {
			system = s.name
			break
		}
	}
	if model != "" {
		system = model
	}
	switch {
	case browser != "" && system != "":
		return browser + " · " + system
	case browser != "":
		return browser
	case system != "":
		return system
	}
	return "Устройство"
}

// maxDevices: how many devices a user is noted on; past it the longest unseen is forgotten (it is noted again when
// it comes back), so a client making up a new device each time fills nothing
const maxDevices = 200

// maxLeft: how many unlinked devices nobody uses are remembered per user they were of; past it the longest unlinked
// is forgotten (a children's one last)
const maxLeft = 50

// spareLeft (dev.mu held): the unlinked device of user's to forget ("" — none)
func (a *Auth) spareLeft(user string) string {
	var old *Device
	n := 0
	for _, d := range a.dev.list {
		if d.Left != user || len(d.Users) > 0 {
			continue
		}
		n++
		if old == nil || (old.Kids && !d.Kids) || (old.Kids == d.Kids && d.LeftAt < old.LeftAt) {
			old = d
		}
	}
	if n <= maxLeft {
		return ""
	}
	return old.ID
}

// oneOff: a one-off client (a script, a health check): one visit, nothing of its own — forgotten after a day (an
// unlinked one is not: the home network's pass would come back to it)
func (d *Device) oneOff() bool {
	return d.Name == "" && d.Settings == nil && !d.Kids && !d.NoHome && d.Seen-d.Created < 60 && time.Since(time.Unix(d.Seen, 0)) > 24*time.Hour
}

// sweepDevices forgets the one-off devices and the marks touch no longer needs
func (a *Auth) sweepDevices(ctx context.Context) error {
	var gone []string
	a.dev.mu.Lock()
	for id, d := range a.dev.list {
		if d.oneOff() {
			delete(a.dev.list, id)
			gone = append(gone, id)
		}
	}
	for k, at := range a.dev.touched {
		if time.Since(at) >= touchEvery {
			delete(a.dev.touched, k)
		}
	}
	a.dev.mu.Unlock()
	for _, id := range gone {
		if err := a.store.DeleteKV(ctx, "device/"+id); err != nil {
			return err
		}
	}
	return nil
}

// spare (dev.mu held): user has more than maxDevices — the one to forget: their longest unseen, nobody else's, with
// no settings, not a children's nor an unlinked one; one with a name only when there is no other. full: over the
// limit with none to forget
func (a *Auth) spare(user, but string) (id string, full bool) {
	var plain, named *Device
	n := 0
	for id, d := range a.dev.list {
		if d.Users[user] == 0 {
			continue
		}
		n++
		if id == but || len(d.Users) > 1 || d.Settings != nil || d.Kids || d.NoHome {
			continue
		}
		p := &plain
		if d.Name != "" {
			p = &named
		}
		if *p == nil || d.Seen < (*p).Seen {
			*p = d
		}
	}
	switch {
	case n <= maxDevices:
		return "", false
	case plain != nil:
		return plain.ID, false
	case named != nil:
		return named.ID, false
	}
	return "", true
}

func (a *Auth) loadDevices(ctx context.Context) error {
	a.dev.list, a.dev.touched = map[string]*Device{}, map[string]time.Time{}
	all, err := a.store.KVPrefix(ctx, "device/")
	if err != nil {
		return err
	}
	for _, b := range all {
		var d Device
		if json.Unmarshal(b, &d) == nil && d.ID != "" {
			if d.oneOff() {
				a.store.DeleteKV(ctx, "device/"+d.ID)
				continue
			}
			if d.Users == nil {
				d.Users = map[string]int64{}
			}
			a.dev.list[d.ID] = &d
		}
	}
	a.imgHighOnce(ctx)
	return nil
}

// imgHighOnce: «Качество картинок» became «высокое» by default on a TV as well — every device's choice is set
// to it once, a TV's «среднее» too; a device picks another again on its own afterwards
func (a *Auth) imgHighOnce(ctx context.Context) {
	const mark = "once/device-img-high"
	if _, ok, err := a.store.KV(ctx, mark); err != nil || ok {
		return
	}
	for _, d := range a.dev.list {
		var s map[string]any
		if len(d.Settings) == 0 || json.Unmarshal(d.Settings, &s) != nil || s == nil {
			continue
		}
		dev, _ := s["device"].(map[string]any)
		if dev == nil {
			dev = map[string]any{}
		}
		if dev["imgQuality"] == "high" {
			continue
		}
		dev["imgQuality"] = "high"
		s["device"] = dev
		if b, err := json.Marshal(s); err == nil {
			d.Settings = b
			a.saveDevice(ctx, d)
		}
	}
	a.store.SetKV(ctx, mark, []byte("1"))
}

// copied: the record with a Users map of its own (dev.mu held): one shared with the list would be read while another
// request writes it, which ends the whole process
func (d *Device) copied() Device {
	c := *d
	c.Users = maps.Clone(d.Users)
	return c
}

// saveDevice: the record is changed in memory already, so it is written whether the client still waits or not (a
// children's or an unlinked device is one after a restart too)
func (a *Auth) saveDevice(ctx context.Context, d *Device) {
	b, _ := json.Marshal(d)
	if err := a.store.SetKV(context.WithoutCancel(ctx), "device/"+d.ID, b); err != nil {
		a.log.Error("auth: device not saved", "device", d.ID, "err", err)
	}
}

// device: a device's record (nil — none)
func (a *Auth) device(id string) *Device {
	a.dev.mu.Lock()
	defer a.dev.mu.Unlock()
	if d := a.dev.list[id]; d != nil {
		c := d.copied()
		return &c
	}
	return nil
}

// touchEvery: how often "seen" is written
const touchEvery = 5 * time.Minute

// touch: the device was seen with user now (written at most every 5 minutes per user; a new user at once). A user
// whose devices are over the limit with none to forget gets no new one noted
func (a *Auth) touch(r *http.Request, id, user string) {
	if id == "" || user == "" {
		return
	}
	now := time.Now()
	a.dev.mu.Lock()
	k := id + "|" + user
	d := a.dev.list[id]
	if d != nil && d.Users[user] != 0 && now.Sub(a.dev.touched[k]) < touchEvery {
		a.dev.mu.Unlock()
		return
	}
	made := d == nil
	if made {
		d = &Device{ID: id, Created: now.Unix(), Users: map[string]int64{}}
		a.dev.list[id] = d
	}
	old := ""
	if d.Users[user] == 0 {
		d.Users[user] = now.Unix()
		var full bool
		if old, full = a.spare(user, id); full {
			delete(d.Users, user)
			if made {
				delete(a.dev.list, id)
			}
			a.dev.mu.Unlock()
			return
		}
		delete(a.dev.list, old)
	}
	a.dev.touched[k] = now
	d.Auto, d.Kind = autoName(r.UserAgent()), kindOf(r.UserAgent())
	d.IP = ClientIP(r)
	d.Seen = now.Unix()
	d.Users[user] = now.Unix()
	c := d.copied()
	a.dev.mu.Unlock()
	if old != "" {
		a.store.DeleteKV(r.Context(), "device/"+old)
	}
	a.saveDevice(r.Context(), &c)
}

// change: fn changes the device's record, which is saved
func (a *Auth) changeDevice(ctx context.Context, id string, fn func(d *Device)) *Device {
	a.dev.mu.Lock()
	d := a.dev.list[id]
	if d == nil {
		d = &Device{ID: id, Created: time.Now().Unix(), Users: map[string]int64{}}
		a.dev.list[id] = d
	}
	fn(d)
	c := d.copied()
	a.dev.mu.Unlock()
	a.saveDevice(ctx, &c)
	return &c
}

// unlink: user's sessions on the device end; the device forgets them, and the home network's pass stops for it —
// whoever was unlinked, the device would otherwise fall back to the owner (until somebody logs in there). Their
// sessions from before devices (no device kept: not used since) cannot be told apart and end too: their devices
// log in again.
func (a *Auth) unlink(ctx context.Context, id, user string) error {
	n, err := a.dropSessions(ctx, func(name, dev string) bool { return name == user && (dev == id || dev == "") })
	a.changeDevice(ctx, id, func(d *Device) {
		if d.Users[user] != 0 || n > 0 {
			d.NoHome = true
		}
		delete(d.Users, user)
		if d.NoHome && len(d.Users) == 0 {
			d.Left, d.LeftAt = user, time.Now().Unix()
		}
	})
	if err != nil {
		return err
	}
	a.dev.mu.Lock()
	old := a.spareLeft(user)
	delete(a.dev.list, old)
	a.dev.mu.Unlock()
	if old != "" {
		err = a.store.DeleteKV(ctx, "device/"+old)
	}
	a.log.Info("auth: device unlinked", "user", user, "device", id)
	return err
}

// devicesOf: the devices user uses (all: every device somebody uses), the latest seen first
func (a *Auth) devicesOf(user string, all bool) []Device {
	a.dev.mu.Lock()
	defer a.dev.mu.Unlock()
	var out []Device
	for _, d := range a.dev.list {
		if (all && len(d.Users) > 0) || d.Users[user] != 0 {
			out = append(out, d.copied())
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seen > out[j].Seen })
	return out
}

// lastSeen: when each user was last seen, on whichever device — or logged in, by their sessions: a device used for
// a moment is forgotten in a day (oneOff), its session is not
func (a *Auth) lastSeen(ctx context.Context) map[string]int64 {
	out := map[string]int64{}
	all, err := a.store.KVPrefix(ctx, "session/")
	if err != nil {
		a.log.Warn("users: sessions not read", "err", err)
	}
	now := time.Now()
	for _, v := range all {
		exp, rest, _ := strings.Cut(string(v), "|")
		user, _, _ := strings.Cut(rest, "|")
		n, _ := strconv.ParseInt(exp, 10, 64)
		if at := time.Unix(n, 0).Add(-sessionLife); n > 0 && user != GuestName && at.Unix() > 0 && !at.After(now) {
			out[user] = max(out[user], at.Unix())
		}
	}
	a.dev.mu.Lock()
	defer a.dev.mu.Unlock()
	for _, d := range a.dev.list {
		for u, at := range d.Users {
			out[u] = max(out[u], at)
		}
	}
	return out
}

// deviceUserRemoved / deviceUserRenamed: the devices follow the users
func (a *Auth) deviceUserRemoved(ctx context.Context, user string) {
	for _, d := range a.devicesOf(user, false) {
		a.changeDevice(ctx, d.ID, func(d *Device) { delete(d.Users, user) })
	}
}

func (a *Auth) deviceUserRenamed(ctx context.Context, from, to string) {
	for _, d := range a.devicesOf(from, false) {
		a.changeDevice(ctx, d.ID, func(d *Device) {
			d.Users[to] = d.Users[from]
			delete(d.Users, from)
		})
	}
}

type deviceView struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Auto     string          `json:"auto"`
	Kind     string          `json:"kind"`
	IP       string          `json:"ip"`
	Seen     int64           `json:"seen"`
	Users    []string        `json:"users"`
	Current  bool            `json:"current"`
	Kids     bool            `json:"kids,omitempty"`
	Age      int             `json:"age,omitempty"` // a children's device's age limit (0 — 0+)
	Settings json.RawMessage `json:"settings,omitempty"`
}

func viewDevice(d Device, current string, settings bool) deviceView {
	v := deviceView{ID: d.ID, Name: d.Name, Auto: d.Auto, Kind: d.Kind, IP: d.IP, Seen: d.Seen, Current: d.ID == current, Users: []string{},
		Kids: d.Kids, Age: kidsAgeOf(d.KidsAge)}
	if v.Name == "" {
		v.Name = d.Auto
	}
	for u := range d.Users {
		v.Users = append(v.Users, u)
	}
	sort.Strings(v.Users)
	if settings {
		v.Settings = d.Settings
	}
	return v
}

// lookLike: how the user last set up a device of the same kind and name (a TV that came back as a new one: another
// address of the server, its cookie gone) — the "device" part alone: the look and the player. Its TorrServer and
// playlists may be another home's. nil — none
func (a *Auth) lookLike(d *Device, user string) json.RawMessage {
	a.dev.mu.Lock()
	defer a.dev.mu.Unlock()
	var last *Device
	for _, x := range a.dev.list {
		if x.ID != d.ID && x.Settings != nil && x.Kind == d.Kind && x.Auto == d.Auto && (x.Users[user] != 0 || x.Left == user) &&
			(last == nil || x.Seen > last.Seen) {
			last = x
		}
	}
	if last == nil {
		return nil
	}
	var s struct{ Device json.RawMessage }
	if json.Unmarshal(last.Settings, &s) != nil || !validSettings(s.Device) {
		return nil
	}
	return s.Device
}

// maxDevicesWithSettings: the devices one user keeps settings on
const maxDevicesWithSettings = 50

const errManyDevices = "слишком много устройств: удалите старые (Профиль → Мои устройства)"

// settingsDevices: how many of user's devices keep settings
func (a *Auth) settingsDevices(user string) int {
	a.dev.mu.Lock()
	defer a.dev.mu.Unlock()
	n := 0
	for _, d := range a.dev.list {
		if d.Users[user] != 0 && d.Settings != nil {
			n++
		}
	}
	return n
}

func validSettings(b json.RawMessage) bool {
	if len(b) == 0 || len(b) > 256<<10 {
		return false
	}
	var m map[string]any
	return json.Unmarshal(b, &m) == nil
}

func (a *Auth) deviceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/device", func(w http.ResponseWriter, r *http.Request) {
		id := ensureDevice(w, r)
		out := map[string]any{"id": id, "settings": nil}
		if d := a.device(id); d != nil {
			v := viewDevice(*d, id, true)
			out["name"], out["auto"], out["settings"] = v.Name, v.Auto, d.Settings
			out["kids"], out["age"] = v.Kids, v.Age
			// a guest keeps settings on the device itself (they cannot be saved here): what a user left on the box
			// is not handed back to overwrite them
			if who, _ := ViewerOf(r.Context()); who.Name == "" || who.Guest {
				out["settings"] = nil
			} else if d.Settings == nil {
				if look := a.lookLike(d, who.Name); look != nil {
					out["look"] = look
				}
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		WriteJSON(w, 200, out)
	})
	mux.HandleFunc("PUT /api/device", func(w http.ResponseWriter, r *http.Request) {
		id := ensureDevice(w, r)
		var req struct{ Settings json.RawMessage }
		if json.NewDecoder(io.LimitReader(r.Body, 300<<10)).Decode(&req) != nil || !validSettings(req.Settings) {
			WriteJSON(w, 400, map[string]string{"error": "bad request"})
			return
		}
		// a device of a user's own (a guest's settings stay on the device): the record is theirs since this
		// request (touch), and a user keeps settings on at most maxDevicesWithSettings devices — a script making
		// up a new device each time fills nothing
		v, _ := ViewerOf(r.Context())
		if v.Name == "" || v.Guest {
			WriteJSON(w, 403, map[string]string{"error": "настройки устройства хранятся на сервере только для пользователя"})
			return
		}
		a.touch(r, id, v.Name)
		if d := a.device(id); d == nil || d.Users[v.Name] == 0 {
			WriteJSON(w, 403, map[string]string{"error": "не ваше устройство"})
			return
		}
		if d := a.device(id); d.Settings == nil && a.settingsDevices(v.Name) >= maxDevicesWithSettings {
			WriteJSON(w, 429, map[string]string{"error": errManyDevices})
			return
		}
		a.changeDevice(r.Context(), id, func(d *Device) { d.Settings = req.Settings })
		WriteJSON(w, 200, map[string]any{})
	})
	mux.HandleFunc("GET /api/devices", func(w http.ResponseWriter, r *http.Request) {
		v, _ := ViewerOf(r.Context())
		all := r.URL.Query().Get("all") == "1" && v.Admin
		cur := deviceOf(r)
		out := []deviceView{}
		for _, d := range a.devicesOf(v.Name, all) {
			out = append(out, viewDevice(d, cur, d.Users[v.Name] != 0 || v.Admin))
		}
		w.Header().Set("Cache-Control", "no-store")
		WriteJSON(w, 200, out)
	})
	// mine: a device the viewer uses (an admin: any device)
	mine := func(w http.ResponseWriter, r *http.Request) (*Device, Viewer, bool) {
		v, _ := ViewerOf(r.Context())
		d := a.device(r.PathValue("id"))
		if d == nil || v.Guest || (d.Users[v.Name] == 0 && !v.Admin) {
			WriteJSON(w, 404, map[string]string{"error": "нет такого устройства"})
			return nil, v, false
		}
		return d, v, true
	}
	mux.HandleFunc("POST /api/devices/{id}", func(w http.ResponseWriter, r *http.Request) {
		d, v, ok := mine(w, r)
		if !ok {
			return
		}
		var req struct {
			Name     *string
			Settings json.RawMessage
			CopyFrom string `json:"copy_from"`
			Kids     *bool
			Age      *int
			Pin      string
		}
		if json.NewDecoder(io.LimitReader(r.Body, 300<<10)).Decode(&req) != nil {
			WriteJSON(w, 400, map[string]string{"error": "bad request"})
			return
		}
		kids, age := d.Kids, d.KidsAge
		if req.Kids != nil || req.Age != nil {
			if v.Guest {
				WriteJSON(w, 403, map[string]string{"error": "войдите своим именем"})
				return
			}
			if req.Kids != nil {
				kids = *req.Kids
			}
			if req.Age != nil {
				switch *req.Age {
				case 0:
					age = -1 // 0+, as opposed to "not chosen"
				case 6, 12, 16:
					age = *req.Age
				default:
					WriteJSON(w, 400, map[string]string{"error": "возраст — 0, 6, 12 или 16"})
					return
				}
			}
			if kids && !a.pinSet(r.Context()) {
				WriteJSON(w, 400, map[string]string{"error": "сначала задайте родительский PIN (Администрирование → Пользователи)"})
				return
			}
			// making a device a children's one needs nothing; out of it, or a looser limit, is leaving it: an admin
			// (not on a children's device: there the viewer is no admin) or the parents' PIN
			loosened := d.Kids && (!kids || kidsAgeOf(age) > kidsAgeOf(d.KidsAge))
			if loosened && !v.Admin && !a.pinOK(r, req.Pin) {
				WriteJSON(w, 403, map[string]string{"error": "нужен родительский PIN"})
				return
			}
		}
		var settings json.RawMessage
		switch {
		case req.CopyFrom != "":
			src := a.device(req.CopyFrom)
			if src == nil || (src.Users[v.Name] == 0 && !v.Admin) {
				WriteJSON(w, 404, map[string]string{"error": "нет такого устройства"})
				return
			}
			settings = src.Settings
		case req.Settings != nil:
			if !validSettings(req.Settings) {
				WriteJSON(w, 400, map[string]string{"error": "bad settings"})
				return
			}
			settings = req.Settings
		}
		if settings != nil && d.Settings == nil && d.Users[v.Name] != 0 && a.settingsDevices(v.Name) >= maxDevicesWithSettings {
			WriteJSON(w, 429, map[string]string{"error": errManyDevices})
			return
		}
		nd := a.changeDevice(r.Context(), d.ID, func(d *Device) {
			if req.Name != nil {
				d.Name = strings.TrimSpace(*req.Name)
				if len([]rune(d.Name)) > 40 {
					d.Name = string([]rune(d.Name)[:40])
				}
			}
			if settings != nil {
				d.Settings = settings
			}
			d.Kids, d.KidsAge = kids, age
			if !kids {
				d.KidsAge = 0
			}
		})
		if req.Kids != nil && *req.Kids != d.Kids {
			a.log.Info("auth: children's device", "device", d.ID, "on", *req.Kids, "by", v.Name)
		}
		WriteJSON(w, 200, viewDevice(*nd, deviceOf(r), true))
	})
	mux.HandleFunc("POST /api/devices/{id}/unlink", func(w http.ResponseWriter, r *http.Request) {
		d, v, ok := mine(w, r)
		if !ok {
			return
		}
		var req struct{ User, Pin string }
		readJSON(r, &req)
		if v.Kids && !a.pinOK(r, req.Pin) {
			// ending a children's profile's session (here or on another device) is leaving it
			WriteJSON(w, 403, map[string]string{"error": "нужен родительский PIN"})
			return
		}
		user := v.Name
		if req.User != "" && req.User != v.Name {
			if !v.Admin {
				WriteJSON(w, 403, map[string]string{"error": "только для администратора"})
				return
			}
			user = req.User
		}
		ctx, stop := kept(r.Context())
		defer stop()
		if err := a.unlink(ctx, d.ID, user); err != nil {
			WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		if d.ID == deviceOf(r) && user == v.Name {
			// this very device: as a logout — another user logged in on it (if any) becomes current
			tokens, users := a.deviceSessions(r)
			rest := []string{}
			for i, tok := range tokens {
				if users[i] != user {
					rest = append(rest, tok)
				}
			}
			next := ""
			if len(rest) > 0 {
				next = rest[0]
			}
			a.setCookies(w, r, next, rest)
		}
		WriteJSON(w, 200, map[string]any{})
	})
}
