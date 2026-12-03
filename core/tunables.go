package core

// Timeouts and limits an admin sets in Settings → Таймауты: each is a field of a module's config, and the admin's
// value lies over the config file's, which lies over the module's own default. They are kept in the core's store
// ("tune/<module>.<path>") and laid over the module's config section when it starts (Host.Config) — applied by a
// restart of the server (the button next to them; systemd starts it again). "client" ones go to the web client.
//
//	GET  /api/tunables           [{key, group, name, hint, kind, default, config, value, set}]   (admin)
//	POST /api/tunables           {"key", "value"}  ("" — back to the config's or the default)   (admin)
//	POST /api/restart            the server stops; its service starts it again                   (admin)
//	GET  /api/tunables/client    {"file_list": seconds, "probe": seconds}  the client's own waits

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// Tunable: a timeout or a limit shown to admins
type Tunable struct {
	Key     string `json:"key"`   // "<module>.<path in its config>", e.g. "trackers.cache.fresh"
	Group   string `json:"group"` // the section it is shown in
	Name    string `json:"name"`
	Hint    string `json:"hint,omitempty"`
	Kind    string `json:"kind"`    // duration | int
	Default string `json:"default"` // the module's own default ("20s", "40")
}

var tunables = []Tunable{
	{"trackers.timeout", "Трекеры", "Запрос к трекеру", "Сколько ждать один ответ сайта трекера", "duration", "20s"},
	{"trackers.cache.fresh", "Трекеры", "Результаты поиска свежие", "Столько повторный поиск того же отдаётся из кеша", "duration", "15m"},
	{"trackers.cache.stale", "Трекеры", "…потом отдаются и обновляются в фоне", "Ещё столько кеш отдаётся сразу, а трекер спрашивается фоном", "duration", "2h"},
	{"trackers.cache.keep", "Трекеры", "Запас, когда трекер лежит", "Столько хранится последний ответ на случай, если трекер не отвечает", "duration", "168h"},
	{"watch.deadline", "Смотреть", "Ожидание трекеров", "Сколько «Смотреть» ждёт ответы трекеров, медленные дальше не ждёт", "duration", "15s"},
	{"watch.limit", "Смотреть", "Раздач в списке, не больше", "Сколько лучших раздач отдавать (список показывает их по 20, фильтры считают по всем)", "int", "300"},
	{"client.file_list", "Смотреть", "Ожидание списка файлов", "Сколько ждать, пока TorrServer найдёт пиров и получит список файлов", "duration", "30s"},
	{"client.probe", "Смотреть", "Проверка дорожек: на раздачу", "Сколько ждать одну раздачу при «Проверить дорожки»", "duration", "40s"},
	// the catalog (the tmdb module): asked of kino-db through the master database's address, kept here
	{"tmdb.timeout", "Каталог", "Ожидание мастер-базы", "Сколько ждать ответ мастер-базы на каталог и постеры", "duration", "8s"},
	{"tmdb.api_fresh", "Каталог", "Каталог свежий", "Столько подборки и карточки отдаются из кеша сервера, не спрашивая мастер-базу", "duration", "6h"},
	{"tmdb.image_fresh", "Каталог", "Картинки свежие", "Столько постеры и кадры не запрашиваются снова", "duration", "720h"},
	{"iptv.refresh", "ТВ", "Обновление плейлистов и программы", "Как часто перечитываются плейлисты и программа передач", "duration", "24h"},
	// the core's own: the cache (laid over the config's "cache" when the server starts, App.New)
	{"core.cache.disk_mb", "Кеш", "Предел кеша на диске, МБ", "Постеры, каталог и ответы трекеров. Сверх предела удаляется то, что давно не открывали", "int", "4096"},
	{"core.cache.memory_mb", "Кеш", "Кеш в памяти, МБ", "Самое частое держится в памяти: быстрее, но занимает оперативную память", "int", "64"},
}

const tuneKV = "tune/"

func (a *App) tuneStore() *Store { return &Store{DB: a.db, Dir: a.cfg.DataDir, ns: "core.tune"} }

// tuneOf: the admin's value for a key ("" — none)
func (a *App) tuneOf(ctx context.Context, key string) string {
	b, ok, _ := a.tuneStore().KV(ctx, tuneKV+key)
	if !ok {
		return ""
	}
	return string(b)
}

// overlay: the module's config section with the admin's values laid over it
func (a *App) overlay(ctx context.Context, id string, raw json.RawMessage) json.RawMessage {
	var doc map[string]any
	for _, t := range tunables {
		mod, path, _ := strings.Cut(t.Key, ".")
		if mod != id {
			continue
		}
		v := a.tuneOf(ctx, t.Key)
		if v == "" {
			continue
		}
		if doc == nil {
			doc = map[string]any{}
			if len(raw) > 0 {
				json.Unmarshal(raw, &doc)
			}
		}
		setPath(doc, strings.Split(path, "."), tuneValue(t.Kind, v))
	}
	if doc == nil {
		return raw
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return raw
	}
	return b
}

func tuneValue(kind, v string) any {
	if kind == "int" {
		n, _ := strconv.Atoi(v)
		return n
	}
	return v
}

func setPath(doc map[string]any, path []string, v any) {
	for len(path) > 1 {
		next, ok := doc[path[0]].(map[string]any)
		if !ok {
			next = map[string]any{}
			doc[path[0]] = next
		}
		doc, path = next, path[1:]
	}
	doc[path[0]] = v
}

// configValue: what the config file says for a key ("" — nothing)
func (a *App) configValue(key string) string {
	switch key { // the core's own: the config file's "cache" as it was read
	case "core.cache.disk_mb":
		return positive(a.fileCache.DiskMB)
	case "core.cache.memory_mb":
		return positive(a.fileCache.MemoryMB)
	}
	mod, path, _ := strings.Cut(key, ".")
	raw := a.cfg.Modules[mod]
	if len(raw) == 0 {
		return ""
	}
	var cur any
	if json.Unmarshal(raw, &cur) != nil {
		return ""
	}
	for _, p := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = m[p]
	}
	switch x := cur.(type) {
	case string:
		return x
	case float64:
		if strings.HasSuffix(key, "req_minute") || strings.HasSuffix(key, "limit") {
			return strconv.Itoa(int(x))
		}
		return (time.Duration(x * float64(time.Second))).String()
	}
	return ""
}

func validTune(kind, v string) bool {
	if kind == "int" {
		n, err := strconv.Atoi(v)
		return err == nil && n > 0 && n < 100000
	}
	d, err := time.ParseDuration(v)
	return err == nil && d >= time.Second && d <= 400*24*time.Hour
}

func (a *App) tuneRoutes() {
	a.mux.HandleFunc("GET /api/tunables", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := adminOf(w, r); !ok {
			return
		}
		type row struct {
			Tunable
			Config string `json:"config,omitempty"`
			Value  string `json:"value"`
			Set    bool   `json:"set"`
		}
		out := make([]row, 0, len(tunables))
		for _, t := range tunables {
			x := row{Tunable: t, Config: a.configValue(t.Key)}
			v := a.tuneOf(r.Context(), t.Key)
			x.Set = v != ""
			x.Value = cmpOr(v, x.Config, t.Default)
			out = append(out, x)
		}
		w.Header().Set("Cache-Control", "no-store")
		WriteJSON(w, 200, out)
	})
	a.mux.HandleFunc("POST /api/tunables", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := adminOf(w, r); !ok {
			return
		}
		var req struct{ Key, Value string }
		if readJSON(r, &req) != nil {
			WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
			return
		}
		var t *Tunable
		for i := range tunables {
			if tunables[i].Key == req.Key {
				t = &tunables[i]
			}
		}
		if t == nil {
			WriteJSON(w, http.StatusNotFound, map[string]string{"error": "нет такой настройки"})
			return
		}
		st := a.tuneStore()
		v := strings.TrimSpace(req.Value)
		if v == "" {
			st.DeleteKV(r.Context(), tuneKV+t.Key)
		} else {
			if t.Kind == "duration" && !strings.ContainsAny(v, "smhµn") {
				v += "s" // a bare number: seconds
			}
			if !validTune(t.Kind, v) {
				WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "нужно число, или время вида 30s, 15m, 6h"})
				return
			}
			if t.Kind == "duration" {
				d, _ := time.ParseDuration(v)
				v = d.String()
			}
			st.SetKV(r.Context(), tuneKV+t.Key, []byte(v))
		}
		a.log.Info("tunable set", "key", t.Key, "value", v)
		WriteJSON(w, 200, map[string]string{"key": t.Key, "value": v})
	})
	a.mux.HandleFunc("POST /api/restart", func(w http.ResponseWriter, r *http.Request) {
		v, ok := adminOf(w, r)
		if !ok {
			return
		}
		a.log.Warn("restart asked", "by", v.Name)
		WriteJSON(w, 200, map[string]bool{"ok": true})
		go func() {
			time.Sleep(500 * time.Millisecond) // the answer leaves first
			os.Exit(0)                         // the service (systemd Restart=always, a container's restart policy) starts it again
		}()
	})
	a.mux.HandleFunc("GET /api/tunables/client", func(w http.ResponseWriter, r *http.Request) {
		out := map[string]float64{}
		for _, t := range tunables {
			if mod, path, _ := strings.Cut(t.Key, "."); mod == "client" {
				d, _ := time.ParseDuration(cmpOr(a.tuneOf(r.Context(), t.Key), a.configValue(t.Key), t.Default))
				out[path] = d.Seconds()
			}
		}
		WriteJSON(w, 200, out)
	})
}

func cmpOr(v ...string) string {
	for _, x := range v {
		if x != "" {
			return x
		}
	}
	return ""
}

func positive(n int) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// tuneCache: the admin's cache sizes over the config's, before the cache opens
func tuneCache(ctx context.Context, a *App) {
	for key, dst := range map[string]*int{"core.cache.disk_mb": &a.cfg.Cache.DiskMB, "core.cache.memory_mb": &a.cfg.Cache.MemoryMB} {
		if n, err := strconv.Atoi(a.tuneOf(ctx, key)); err == nil && n > 0 {
			*dst = n
		}
	}
}
