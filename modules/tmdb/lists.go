package tmdb

// Lists behind the side menu: a paged grid of a discover query (releases, a filter), popular persons
// and a person's page, and the catalog of genres (each opens its own rows: see sections.go, genreSections).
//
//	GET /m/tmdb/discover/{movie|tv}?page=&<discover filters>  -> {"items", "more", "pages"}
//	GET /m/tmdb/persons?page=                                   -> {"persons": [{id, name, photo, known}], "more", "pages"}
//	GET /m/tmdb/person/{id}                                     -> {id, name, photo, bio, born, died, place, rows,
//	                                                               roles: [{id, title, items (role: the note)}]}
//	GET /m/tmdb/genres                                          -> {"movie": [{id, title, backdrop}], "tv": [...]}

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"kino-go/core"
	"kino-go/modules/kinodb"
)

// discoverKeys are the discover filters a client may pass through
var discoverKeys = map[string]bool{
	"with_genres": true, "without_genres": true, "with_keywords": true, "without_keywords": true, "sort_by": true,
	"with_original_language": true, "with_origin_country": true, "with_release_type": true, "region": true,
	"primary_release_year": true, "first_air_date_year": true, "vote_average.gte": true, "vote_average.lte": true,
	"vote_count.gte": true, "release_date.gte": true, "release_date.lte": true, "primary_release_date.gte": true,
	"primary_release_date.lte": true, "first_air_date.gte": true, "first_air_date.lte": true,
}

var filterValue = regexp.MustCompile(`^[0-9A-Za-z.,|_-]{1,64}$`)

func pageOf(r *http.Request) int {
	p, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if p < 0 || p > 400 {
		p = 0
	}
	return p
}

func (m *Module) handleDiscover(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	if kind != "movie" && kind != "tv" {
		http.NotFound(w, r)
		return
	}
	params := url.Values{}
	for k, vs := range r.URL.Query() {
		if discoverKeys[k] && len(vs) > 0 && filterValue.MatchString(vs[0]) {
			params.Set(k, vs[0])
		}
	}
	page := pageOf(r)
	if kidsOf(r.Context()) {
		params = kidsParams(params, kind == "movie", kidsAge(r.Context()))
	}
	params.Set("page", strconv.Itoa(page+1))
	var res struct {
		Results []tmdbItem `json:"results"`
		Pages   int        `json:"total_pages"`
	}
	if err := m.call(r.Context(), "discover/"+kind, params, &res); err != nil {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": clientErr(err)})
		return
	}
	items := []Item{}
	for _, t := range res.Results {
		if !t.Adult && t.PosterPath != "" {
			items = append(items, t.item(kind))
		}
	}
	withKinoDBPictures(r.Context(), items)
	pages := min(res.Pages, 500)
	core.WriteJSON(w, 200, map[string]any{"items": items, "more": page+1 < pages, "pages": pages})
}

type person struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Photo string `json:"photo,omitempty"`
	Known string `json:"known,omitempty"` // what they are known for: a few titles
}

func (m *Module) handlePersons(w http.ResponseWriter, r *http.Request) {
	if kidsOf(r.Context()) {
		core.WriteJSON(w, 200, map[string]any{"persons": []person{}, "more": false})
		return
	}
	page := pageOf(r)
	var res struct {
		Results []struct {
			ID         int    `json:"id"`
			Name       string `json:"name"`
			Profile    string `json:"profile_path"`
			Department string `json:"known_for_department"`
			KnownFor   []struct {
				Title string `json:"title"`
				Name  string `json:"name"`
			} `json:"known_for"`
		} `json:"results"`
		Pages int `json:"total_pages"`
	}
	if err := m.call(r.Context(), "person/popular", url.Values{"page": {strconv.Itoa(page + 1)}}, &res); err != nil {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": clientErr(err)})
		return
	}
	out := []person{}
	for _, p := range res.Results {
		if p.Profile == "" {
			continue
		}
		var known []string
		for _, k := range p.KnownFor {
			if t := k.Title + k.Name; t != "" && len(known) < 3 {
				known = append(known, t)
			}
		}
		out = append(out, person{ID: p.ID, Name: p.Name, Photo: p.Profile, Known: strings.Join(known, ", ")})
	}
	pages := min(res.Pages, 500)
	core.WriteJSON(w, 200, map[string]any{"persons": out, "more": page+1 < pages, "pages": pages})
}

type credits = personCredits

type personCredits struct {
	Cast []struct {
		tmdbItem
		Character string `json:"character"`
		Episodes  int    `json:"episode_count"`
	} `json:"cast"`
	Crew []struct {
		tmdbItem
		Job string `json:"job"`
	} `json:"crew"`
}

// a person's filmography by role: the crew jobs a role takes, its title, and the note a work gets ("" — none)
var jobRole = map[string]string{
	"Director": "director", "Co-Director": "director",
	"Screenplay": "writer", "Writer": "writer", "Story": "writer", "Novel": "writer", "Teleplay": "writer",
	"Characters": "writer", "Author": "writer", "Original Story": "writer",
	"Creator":  "creator",
	"Producer": "producer", "Executive Producer": "producer", "Co-Producer": "producer",
	"Original Music Composer": "composer", "Music": "composer",
	"Director of Photography": "camera", "Editor": "editor",
}

var jobNote = map[string]string{
	"Screenplay": "Сценарий", "Writer": "Сценарий", "Teleplay": "Сценарий", "Story": "Сюжет", "Novel": "Роман",
	"Characters": "Персонажи", "Author": "Книга", "Original Story": "Сюжет",
	"Executive Producer": "Исполнительный продюсер", "Co-Producer": "Сопродюсер", "Co-Director": "Сорежиссёр",
}

var roleTitles = map[string]string{
	"director": "Режиссёр", "writer": "Сценарист", "creator": "Создатель", "producer": "Продюсер",
	"composer": "Композитор", "camera": "Оператор", "editor": "Монтажёр",
}

// the person's own department goes first
var deptRole = map[string]string{
	"Acting": "acting", "Directing": "director", "Writing": "writer", "Creator": "creator", "Production": "producer",
	"Sound": "composer", "Camera": "camera", "Editing": "editor",
}

// RoleRow: one role's works, newest first (the announced ones without a date first)
type RoleRow struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Items []Item `json:"items"`
}

type personDetails struct {
	ID         int           `json:"id"`
	Name       string        `json:"name"`
	Profile    string        `json:"profile_path"`
	Bio        string        `json:"biography"`
	Birthday   string        `json:"birthday"`
	Deathday   string        `json:"deathday"`
	Place      string        `json:"place_of_birth"`
	Gender     int           `json:"gender"` // 1 a woman, 2 a man, 0 not said, 3 non-binary
	Department string        `json:"known_for_department"`
	Movies     personCredits `json:"movie_credits"`
	TV         personCredits `json:"tv_credits"`
}

// personName: the page's name — KinoDB's Russian one before TMDB's (TMDB gives most people only in Latin letters) —
// and the original under it ("" — the same, or none)
func personName(tmdb string, card kinodb.PersonCard) (name, original string) {
	tmdb = strings.TrimSpace(tmdb)
	name = tmdb
	if c := strings.TrimSpace(card.Name); c != "" && (name == "" || (cyrillic(c) && !cyrillic(name))) {
		name = c
	}
	for _, o := range []string{tmdb, card.En} {
		if o != "" && !cyrillic(o) && !strings.EqualFold(o, name) {
			return name, o
		}
	}
	return name, ""
}

func cyrillic(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Cyrillic, r) {
			return true
		}
	}
	return false
}

func (m *Module) handlePerson(w http.ResponseWriter, r *http.Request) {
	if kidsOf(r.Context()) {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "недоступно в детском профиле"})
		return
	}
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	// the acting and directing from KinoDB (Russian names and roles, the titles it has their credits of), the rest and
	// what it lacks from TMDB; TMDB down — KinoDB's alone, without the biography
	// — both asked at once: one after the other the page opened twice as long
	var card kinodb.PersonCard
	var kworks []kinodb.Work
	var kok bool
	fromDB := make(chan struct{})
	go func() {
		defer close(fromDB)
		card, kworks, kok = kinodb.Works(r.Context(), id)
	}()
	var d personDetails
	err = m.call(r.Context(), "person/"+strconv.Itoa(id), url.Values{"append_to_response": {"movie_credits,tv_credits"}}, &d)
	<-fromDB
	if err != nil {
		if !kok || len(kworks) == 0 {
			core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": clientErr(err)})
			return
		}
		d = personDetails{ID: id, Name: card.Name, Profile: card.Photo, Birthday: card.Birth, Deathday: card.Died, Place: card.Place}
	} else if strings.TrimSpace(d.Bio) == "" {
		// no Russian biography: the English one
		var en struct {
			Bio string `json:"biography"`
		}
		if m.call(r.Context(), "person/"+strconv.Itoa(id), url.Values{"language": {"en-US"}}, &en) == nil {
			d.Bio = en.Bio
		}
	}
	works := func(list []tmdbItem, kind string) []tmdbItem {
		seen := map[int]bool{}
		var out []tmdbItem
		for _, t := range list {
			if t.PosterPath == "" || t.Adult || seen[t.ID] || hasGenre(t, 10767, 10763) {
				continue
			}
			seen[t.ID] = true
			out = append(out, t)
		}
		return out
	}
	plain := func(list []struct {
		tmdbItem
		Character string `json:"character"`
		Episodes  int    `json:"episode_count"`
	}) []tmdbItem {
		out := make([]tmdbItem, 0, len(list))
		for _, c := range list {
			out = append(out, c.tmdbItem)
		}
		return out
	}
	movies := works(plain(d.Movies.Cast), "movie")
	tv := works(plain(d.TV.Cast), "tv")
	if d.Department != "Acting" {
		// directors, writers: their crew work counts among the known ones
		var crew []tmdbItem
		for _, c := range d.Movies.Crew {
			crew = append(crew, c.tmdbItem)
		}
		movies = works(append(movies, crew...), "movie")
	}
	// the best known first, then the filmography by role
	known := append(append([]tmdbItem(nil), movies...), tv...)
	sort.SliceStable(known, func(i, j int) bool { return known[i].VoteCount > known[j].VoteCount })
	var knownItems []Item
	if len(known) == 0 { // TMDB down: KinoDB's, the most voted (Works' order)
		for _, w := range kworks {
			if it, ok := workItem(w); ok && it.Poster != "" && !slices.ContainsFunc(knownItems, func(x Item) bool { return x.ID == it.ID && x.Type == it.Type }) {
				knownItems = append(knownItems, it)
				if len(knownItems) == 20 {
					break
				}
			}
		}
	}
	for _, t := range known {
		kind := "movie"
		if t.Name != "" && t.Title == "" {
			kind = "tv"
		}
		knownItems = append(knownItems, t.item(kind))
		if len(knownItems) == 20 {
			break
		}
	}
	rows := []Row{}
	if len(knownItems) > 0 {
		rows = append(rows, Row{ID: "known", Title: "Известные работы", Icon: "star", Items: knownItems})
	}
	name, original := personName(d.Name, card)
	if d.Birthday == "" {
		d.Birthday = card.Birth
	}
	if d.Deathday == "" {
		d.Deathday = card.Died
	}
	if d.Place == "" {
		d.Place = card.Place
	}
	core.WriteJSON(w, 200, map[string]any{
		"id": d.ID, "name": name, "original": original, "photo": d.Profile, "bio": personBio(d.Bio), "born": d.Birthday,
		"died": d.Deathday, "place": d.Place, "gender": d.Gender, "rows": rows, "roles": filmography(d, kworks),
	})
}

type genreTile struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Backdrop string `json:"backdrop,omitempty"`
}

// catalogGenres: the genres of the catalog screen (animation too, which the section mixes leave out)
func catalogGenres(kind string) []genre {
	if kind == "tv" {
		return append([]genre{{"16", "Мультсериалы"}}, tvGenres...)
	}
	return append([]genre{{"16", "Мультфильмы"}}, movieGenres...)
}

// handleGenres lists the catalog's genres, each with a backdrop of a popular title of its own (a title popular in
// two genres pictures only the first)
func (m *Module) handleGenres(w http.ResponseWriter, r *http.Request) {
	out := map[string][]genreTile{}
	used := map[string]bool{}
	for _, kind := range []string{"movie", "tv"} {
		list := catalogGenres(kind)
		candidates := make([][]string, len(list))
		var wg sync.WaitGroup
		for i, g := range list {
			wg.Add(1)
			go func() {
				defer wg.Done()
				candidates[i] = m.genreBackdrops(r.Context(), kind, g.id)
			}()
		}
		wg.Wait()
		tiles := make([]genreTile, len(list))
		for i, g := range list {
			tiles[i] = genreTile{ID: g.id, Title: g.title}
			for _, b := range candidates[i] {
				if !used[b] {
					used[b] = true
					tiles[i].Backdrop = b
					break
				}
			}
		}
		out[kind] = tiles
	}
	core.WriteJSON(w, 200, out)
}

// genreBackdrops: the backdrops of a genre's most popular titles
func (m *Module) genreBackdrops(ctx context.Context, kind, id string) []string {
	var res struct {
		Results []tmdbItem `json:"results"`
	}
	if m.call(ctx, "discover/"+kind, discover("with_genres", id, "sort_by", "popularity.desc", "vote_count.gte", "200"), &res) != nil {
		return nil
	}
	var out []string
	for _, t := range res.Results {
		if t.BackdropPath != "" && !t.Adult {
			out = append(out, t.BackdropPath)
		}
	}
	return out
}

// genreName finds a catalog genre's title
func genreName(kind, id string) string {
	for _, g := range catalogGenres(kind) {
		if g.id == id {
			return g.title
		}
	}
	return ""
}

// filmography: the person's works by role — what they played (with whom), directed, wrote, produced… — each work once
// per role with its notes joined ("Сценарий, Роман"), a role's works newest first; the person's own department first,
// then the roles with more works. KinoDB's (kdb: acting and directing) go first — its Russian names, roles and
// ratings; TMDB's add the titles KinoDB has no credits of yet, and the other roles
func filmography(d personDetails, kdb []kinodb.Work) []RoleRow {
	type work struct {
		it    Item
		when  string // its date (TMDB's) or year (KinoDB's): the order
		kdb   bool   // KinoDB's: its role in Russian already
		notes []string
	}
	roles := map[string][]*work{}
	index := map[string]*work{}
	note := func(w *work, n string) {
		if n != "" && !slices.Contains(w.notes, n) {
			w.notes = append(w.notes, n)
		}
	}
	for _, k := range kdb {
		role := map[string]string{"actor": "acting", "director": "director", "writer": "writer", "creator": "creator"}[k.Job]
		it, ok := workItem(k)
		if role == "" || !ok {
			continue
		}
		key := role + "/" + it.Type + "/" + strconv.Itoa(it.ID)
		if index[key] == nil {
			w := &work{it: it, when: it.Year, kdb: true}
			index[key] = w
			roles[role] = append(roles[role], w)
			note(w, k.Role)
		}
	}
	add := func(role string, t tmdbItem, kind, n, episodes string) {
		if t.Adult || hasGenre(t, 10767, 10763) { // no adult titles, no talk and news shows
			return
		}
		key := role + "/" + kind + "/" + strconv.Itoa(t.ID)
		w := index[key]
		if w == nil {
			w = &work{it: t.item(kind), when: date(t)}
			index[key] = w
			roles[role] = append(roles[role], w)
		} else if dt := date(t); len(dt) > len(w.when) {
			w.when = dt // the whole date over KinoDB's year: the order within a year
		}
		if w.kdb && role == "acting" && len(w.notes) > 0 { // the character in Russian is there: only the episodes to it
			if episodes != "" && !strings.Contains(w.notes[0], " эп.") {
				w.notes[0] += " · " + episodes
			}
			return
		}
		parts := []string{}
		for _, x := range []string{n, episodes} {
			if x != "" {
				parts = append(parts, x)
			}
		}
		note(w, strings.Join(parts, " · "))
	}
	acting := func(kind string, c credits) {
		for _, x := range c.Cast {
			episodes := ""
			if kind == "tv" && x.Episodes > 0 {
				episodes = strconv.Itoa(x.Episodes) + " эп."
			}
			add("acting", x.tmdbItem, kind, strings.TrimSpace(x.Character), episodes)
		}
		for _, x := range c.Crew {
			if role, ok := jobRole[x.Job]; ok {
				add(role, x.tmdbItem, kind, jobNote[x.Job], "")
			}
		}
	}
	acting("movie", d.Movies)
	acting("tv", d.TV)

	out := []RoleRow{}
	for role, list := range roles {
		sort.SliceStable(list, func(i, j int) bool {
			a, b := list[i].when, list[j].when
			if (a == "") != (b == "") {
				return a == "" // announced, no date yet: on top
			}
			return a > b
		})
		items := make([]Item, 0, len(list))
		for _, w := range list {
			it := w.it
			it.Role = strings.Join(w.notes, ", ")
			items = append(items, it)
		}
		title := roleTitles[role]
		if role == "acting" {
			title = "Актёр"
			if d.Gender == 1 {
				title = "Актриса"
			}
		}
		out = append(out, RoleRow{ID: role, Title: title, Items: items})
	}
	own := deptRole[d.Department]
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].ID == own) != (out[j].ID == own) {
			return out[i].ID == own
		}
		if len(out[i].Items) != len(out[j].Items) {
			return len(out[i].Items) > len(out[j].Items)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// workItem: a KinoDB work as a list's card — its Russian name first; false — no name to show (one without a picture:
// the card draws its own)
func workItem(w kinodb.Work) (Item, bool) {
	it := Item{ID: w.TMDB, Type: w.Kind, Title: w.Ru, Poster: w.Poster, Rating: round1(w.Rating)}
	if it.Title == "" {
		it.Title = w.En
	}
	if it.Title == "" {
		it.Title = w.Orig
	}
	if w.Orig != it.Title {
		it.Original = w.Orig
	}
	if w.Year > 0 {
		it.Year = strconv.Itoa(w.Year)
	}
	return it, it.Title != ""
}
