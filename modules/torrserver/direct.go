package torrserver

// What the server does for a client that works with TorrServer itself (client/src/torr.ts): nothing that needs
// TorrServer, only what follows from what the client read from it.
//
//	GET  /m/torrserver/where   {"url", "auth"?, "stream", "save_db", "backup"?} the user's TorrServer as this client
//	                           reaches it — the home address, or the public one from outside; "auth" for its API,
//	                           "stream" (the login inside) for players; "backup": their backup one, the same way
//	POST /m/torrserver/pick    {"files": [TorrServer's file_stats], "season", "episode", "file"?}
//	                           -> {"files": [File], "file": id}; 404 {"files", "error"} when no file fits
//	POST /m/torrserver/tracks  {"probe": TorrServer's /ffp answer, "files": [file_stats], "shared": bool} -> Tracks;
//	                           "remux" only for the user's TorrServer (not a device's own), with ffmpeg here

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os/exec"

	"kino-go/core"
)

func (m *Module) handleWhere(w http.ResponseWriter, r *http.Request) {
	c := m.confOf(r.Context())
	if c.URL == "" {
		core.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": errNoAddress.Error()})
		return
	}
	out := reach(c, r)
	out["save_db"] = c.SaveDB
	// remux: whether this server reaches it for this client (remux.go's rules) — a TorrServer at the client's home
	// that the server cannot reach is not offered a remux that would only fail
	v, _ := core.ViewerOf(r.Context())
	home, allow := core.HomeClient(r), m.ownerTorrServers(r.Context())
	out["remux"] = core.Reachable(r.Context(), c.URL, v.Admin, home, allow)
	if c.Backup != nil {
		b := reach(*c.Backup, r)
		b["remux"] = core.Reachable(r.Context(), c.Backup.URL, v.Admin, home, allow)
		out["backup"] = b
	}
	w.Header().Set("Cache-Control", "no-store")
	core.WriteJSON(w, 200, out)
}

// reach: a TorrServer as this client reaches it — {"url", "auth"?, "stream", "public"?, "rented"?}
func reach(c conf, r *http.Request) map[string]any {
	base, user, pw := c.URL, c.User, c.Password
	out := map[string]any{"url": base, "stream": withLogin(base, user, pw)}
	if c.Rented {
		out["rented"] = true // takes the login in a stream's link too (?auth=), which a browser's <video> needs
	}
	if pub := c.Public; pub != "" && !core.IsPrivate(core.ClientIP(r)) {
		out["url"], out["stream"] = pub, pub // the public address carries its own access (a key path)
	} else {
		if user != "" {
			out["auth"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pw))
		}
		if pub != "" {
			// at home too: a browser page on https may not call the http home address (Safari never lets it), the
			// client takes this one then
			out["public"] = pub
		}
	}
	return out
}

func (m *Module) handlePick(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Files   []tsFile `json:"files"`
		Season  int      `json:"season"`
		Episode int      `json:"episode"`
		File    *int     `json:"file"`
		// Ask: a play («Смотреть») — no episode named (a season may be: the card's chosen one) and several big videos
		// in the release (a season, a few films under one card): the viewer chooses (404 with the files), not the
		// biggest file or the season's first guessed
		Ask bool `json:"ask"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil || len(req.Files) == 0 {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "files are required"})
		return
	}
	files := describe(req.Files)
	var pick *File
	if req.File != nil {
		for i := range files {
			if files[i].ID == *req.File {
				pick = &files[i]
			}
		}
	} else if req.Ask && req.Episode == 0 && severalVideos(files) {
		pick = nil
	} else {
		pick = pickFile(files, req.Season, req.Episode)
	}
	if pick == nil {
		core.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "no fitting video file", "files": files})
		return
	}
	core.WriteJSON(w, 200, map[string]any{"files": files, "file": pick.ID})
}

func (m *Module) handleTracksFrom(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Probe  json.RawMessage `json:"probe"`
		Files  []tsFile        `json:"files"`
		Shared bool            `json:"shared"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil || len(req.Probe) == 0 {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "probe is required"})
		return
	}
	_, ffErr := exec.LookPath("ffmpeg")
	core.WriteJSON(w, 200, tracksFrom(req.Probe, req.Files, req.Shared && ffErr == nil && m.confOf(r.Context()).URL != ""))
}
