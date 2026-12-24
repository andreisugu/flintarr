package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andreisugu/flintarr/internal/library"
	"github.com/andreisugu/flintarr/internal/metadata"
	"github.com/andreisugu/flintarr/internal/search"
	"github.com/andreisugu/flintarr/internal/watchlist"
)

// seerrMediaEntry caches discovered items (and library items) in memory so
// Atrium/Seerr clients can navigate from Discover/Search -> Detail -> Request
// and load artwork via /seerr/imageproxy without requiring a TMDB API key.
type seerrMediaEntry struct {
	ID        int
	MediaType string // "movie" | "tv"
	Kind      string // "movie" | "shows" | "anime"
	Title     string
	Year      int
	Overview  string
	PosterURL string
	IMDbID    string
	TVMazeID  int
	AniListID int
	Rating    float64
	Status    string
	Runtime   int
	Episodes  int
	Genres    []string
}

type seerrMediaCache struct {
	mu      sync.RWMutex
	byKey   map[string]seerrMediaEntry // "<type>:<id>" -> entry
	order   []string                   // bounded LRU-ish cap at 512 entries
	posters map[string]string          // filename ("flintarr-p-movie-123.jpg") -> remote PosterURL
}

func newSeerrMediaCache() *seerrMediaCache {
	return &seerrMediaCache{
		byKey:   make(map[string]seerrMediaEntry, 64),
		posters: make(map[string]string, 64),
	}
}

func (c *seerrMediaCache) put(e seerrMediaEntry) string {
	if c == nil || e.ID <= 0 {
		return ""
	}
	key := e.MediaType + ":" + strconv.Itoa(e.ID)
	posterFile := ""
	if e.PosterURL != "" {
		posterFile = fmt.Sprintf("flintarr-p-%s-%d.jpg", e.MediaType, e.ID)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.byKey[key]; !exists {
		c.order = append(c.order, key)
		if len(c.order) > 512 {
			evict := c.order[0]
			c.order = c.order[1:]
			if old, ok := c.byKey[evict]; ok {
				delete(c.posters, fmt.Sprintf("flintarr-p-%s-%d.jpg", old.MediaType, old.ID))
			}
			delete(c.byKey, evict)
		}
	}
	c.byKey[key] = e
	if posterFile != "" {
		c.posters[posterFile] = e.PosterURL
	}
	return posterFile
}

func (c *seerrMediaCache) get(mediaType string, id int) (seerrMediaEntry, bool) {
	if c == nil {
		return seerrMediaEntry{}, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	e, ok := c.byKey[mediaType+":"+strconv.Itoa(id)]
	return e, ok
}

func (c *seerrMediaCache) posterURL(file string) (string, bool) {
	if c == nil {
		return "", false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	u, ok := c.posters[strings.TrimPrefix(strings.TrimSpace(file), "/")]
	return u, ok
}

func (s *Server) registerSeerrRoutes() {
	reg := func(pattern string, h http.HandlerFunc) {
		s.mux.HandleFunc(pattern, s.requireAPIKey(h))
	}

	// Public settings & image proxy are unauthenticated per Seerr spec.
	s.mux.HandleFunc("GET /seerr/api/v1/settings/public", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"initialized":      true,
			"cacheImages":      true,
			"applicationTitle": "Flintarr",
			"localLogin":       false,
		})
	})
	s.mux.HandleFunc("GET /seerr/imageproxy/tmdb/t/p/{size}/{file}", s.handleSeerrImageProxy)
	s.mux.HandleFunc("GET /imageproxy/tmdb/t/p/{size}/{file}", s.handleSeerrImageProxy)

	reg("GET /seerr/api/v1/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"version":         "2.5.2",
			"commitTag":       s.version,
			"updateAvailable": false,
			"commitsBehind":   0,
		})
	})
	reg("GET /seerr/api/v1/auth/me", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"id":          1,
			"displayName": "Flintarr",
			"username":    "flintarr",
			"permissions": 2, // ADMIN bit
			"userType":    2,
		})
	})

	// Requests & counts
	reg("GET /seerr/api/v1/request", s.handleSeerrListRequests)
	reg("GET /seerr/api/v1/request/count", s.handleSeerrRequestCounts)
	reg("POST /seerr/api/v1/request", s.handleSeerrCreateRequest)
	reg("DELETE /seerr/api/v1/request/{id}", s.handleSeerrDeleteRequest)

	// Services (Radarr + Sonarr server/profile/rootFolder options)
	reg("GET /seerr/api/v1/service/radarr", s.handleSeerrServiceList)
	reg("GET /seerr/api/v1/service/sonarr", s.handleSeerrServiceList)
	reg("GET /seerr/api/v1/service/radarr/{id}", s.handleSeerrServiceDetail)
	reg("GET /seerr/api/v1/service/sonarr/{id}", s.handleSeerrServiceDetail)

	// Discover, Search & Details
	reg("GET /seerr/api/v1/search", s.handleSeerrSearch)
	reg("GET /seerr/api/v1/discover/trending", s.handleSeerrDiscoverTrending)
	reg("GET /seerr/api/v1/discover/movies", s.handleSeerrDiscoverMovies)
	reg("GET /seerr/api/v1/discover/movies/upcoming", s.handleSeerrDiscoverMovies)
	reg("GET /seerr/api/v1/discover/movies/genre/{id}", s.handleSeerrDiscoverMovies)
	reg("GET /seerr/api/v1/discover/tv", s.handleSeerrDiscoverTV)
	reg("GET /seerr/api/v1/discover/tv/upcoming", s.handleSeerrDiscoverTVUpcoming)
	reg("GET /seerr/api/v1/discover/tv/genre/{id}", s.handleSeerrDiscoverTV)
	reg("GET /seerr/api/v1/discover/watchlist", s.handleSeerrWatchlist)
	reg("POST /seerr/api/v1/watchlist", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	reg("DELETE /seerr/api/v1/watchlist/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	reg("GET /seerr/api/v1/genres/movie", s.handleSeerrGenresMovie)
	reg("GET /seerr/api/v1/genres/tv", s.handleSeerrGenresTV)

	reg("GET /seerr/api/v1/movie/{id}", s.handleSeerrGetMovie)
	reg("GET /seerr/api/v1/movie/{id}/recommendations", s.handleSeerrRelated)
	reg("GET /seerr/api/v1/movie/{id}/similar", s.handleSeerrRelated)
	reg("GET /seerr/api/v1/tv/{id}", s.handleSeerrGetTV)
	reg("GET /seerr/api/v1/tv/{id}/recommendations", s.handleSeerrRelated)
	reg("GET /seerr/api/v1/tv/{id}/similar", s.handleSeerrRelated)

	// Issues (empty clean stubs so Atrium's Issues tab renders with 0 issues)
	reg("GET /seerr/api/v1/issue", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"pageInfo": map[string]any{"pages": 1, "pageSize": 20, "results": 0, "page": 1},
			"results":  []any{},
		})
	})
	reg("GET /seerr/api/v1/issue/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "issue not found")
	})
	reg("POST /seerr/api/v1/issue", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusCreated, map[string]any{"id": 1, "status": 1, "issueType": 4})
	})
	reg("POST /seerr/api/v1/issue/{id}/comment", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusCreated, map[string]any{"id": 1, "message": ""})
	})
}

func (s *Server) handleSeerrImageProxy(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	if u, ok := s.seerrCache.posterURL(file); ok && u != "" {
		http.Redirect(w, r, u, http.StatusFound)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) seerrMovieStatus(title, imdbID string, year int) (int, int) {
	spec, _ := library.GetSpec(library.TypeMovie)
	scan := library.ScanTypeDir(s.mediaMountRoot, spec)
	for _, it := range s.stateStore.MediaItemsByType(library.TypeMovie) {
		match := (imdbID != "" && strings.EqualFold(externalID(it, "imdb"), imdbID)) ||
			(strings.EqualFold(it.Title, title) && (year == 0 || it.Year == 0 || it.Year == year))
		if !match {
			continue
		}
		files := diskFilesFromScan(scan, spec, it)
		if len(files) > 0 {
			return s.movieNumID(it.ID), 5 // AVAILABLE
		}
		return s.movieNumID(it.ID), 3 // PROCESSING
	}
	return 0, 1 // UNKNOWN
}

func (s *Server) seerrTVStatus(title, imdbID string, tvMazeID, aniListID int) (int, int) {
	wl, err := s.store.Load()
	if err != nil {
		return 0, 1
	}
	metaMap, _, _ := s.meta.Snapshot()
	for _, sr := range wl.All() {
		match := strings.EqualFold(sr.Title, title) ||
			(imdbID != "" && strings.EqualFold(sr.IMDbID, imdbID)) ||
			(tvMazeID > 0 && sr.TVMazeID == tvMazeID) ||
			(aniListID > 0 && sr.AniListID == aniListID)
		if !match {
			continue
		}
		sm := metaMap[sr.ID]
		if sm != nil && len(sm.Disk.Files) > 0 {
			if len(sm.Episodes) > 0 && len(sm.Disk.Files) >= len(sm.Episodes) {
				return s.seriesNumID(sr.ID), 5 // AVAILABLE
			}
			return s.seriesNumID(sr.ID), 4 // PARTIALLY_AVAILABLE
		}
		return s.seriesNumID(sr.ID), 3 // PROCESSING
	}
	return 0, 1
}

func (s *Server) seerrFormatEntry(e seerrMediaEntry, includeDetail bool) map[string]any {
	posterFile := s.seerrCache.put(e)
	var posterPath any
	if posterFile != "" {
		posterPath = "/" + posterFile
	}

	var mediaID, mediaStatus int
	if e.MediaType == "movie" {
		mediaID, mediaStatus = s.seerrMovieStatus(e.Title, e.IMDbID, e.Year)
	} else {
		mediaID, mediaStatus = s.seerrTVStatus(e.Title, e.IMDbID, e.TVMazeID, e.AniListID)
	}

	dateStr := ""
	if e.Year > 0 {
		dateStr = fmt.Sprintf("%04d-01-01", e.Year)
	}
	obj := map[string]any{
		"id":              e.ID,
		"mediaType":       e.MediaType,
		"overview":        e.Overview,
		"originalTitle":   e.Title,
		"imdbId":          e.IMDbID,
		"voteAverage":     e.Rating,
		"adult":           false,
		"posterPath":      posterPath,
		"backdropPath":    posterPath,
		"onUserWatchlist": mediaStatus >= 3,
	}
	if e.MediaType == "movie" {
		obj["title"] = e.Title
		if dateStr != "" {
			obj["releaseDate"] = dateStr
		}
	} else {
		obj["name"] = e.Title
		if dateStr != "" {
			obj["firstAirDate"] = dateStr
		}
	}
	if mediaStatus > 1 {
		obj["mediaInfo"] = map[string]any{
			"id":        mediaID,
			"mediaType": e.MediaType,
			"tmdbId":    e.ID,
			"status":    mediaStatus,
		}
	}
	if includeDetail {
		obj["status"] = e.Status
		if e.Runtime > 0 {
			obj["runtime"] = e.Runtime
		}
		if e.Episodes > 0 {
			obj["numberOfEpisodes"] = e.Episodes
		}
		genres := make([]map[string]any, 0, len(e.Genres))
		for i, g := range e.Genres {
			genres = append(genres, map[string]any{"id": i + 1, "name": g})
		}
		obj["genres"] = genres
		obj["credits"] = map[string]any{"cast": []any{}}
	}
	return obj
}

func (s *Server) seerrEntryFromCatalog(m search.CatalogMovie) seerrMediaEntry {
	id := s.stateStore.CompatID("seerr:movie:" + library.Slug(library.TypeMovie, m.Title, m.Year))
	if it, ok := s.findMovieByIMDbOrTitle(m.IMDbID, m.Title, m.Year); ok {
		if tmdb, err := strconv.Atoi(externalID(it, "tmdb")); err == nil && tmdb > 0 {
			id = tmdb
		} else {
			id = 80000000 + s.movieNumID(it.ID)
		}
	}
	return seerrMediaEntry{
		ID:        id,
		MediaType: "movie",
		Kind:      "movie",
		Title:     m.Title,
		Year:      m.Year,
		Overview:  m.Summary,
		PosterURL: m.PosterURL,
		IMDbID:    m.IMDbID,
		Rating:    m.Rating,
		Status:    "Released",
		Runtime:   m.Runtime,
	}
}

func (s *Server) seerrEntryFromMovieMeta(m metadata.MovieDiscoverResult) seerrMediaEntry {
	id := s.stateStore.CompatID("seerr:movie:" + library.Slug(library.TypeMovie, m.Title, m.Year))
	if it, ok := s.findMovieByIMDbOrTitle(m.IMDbID, m.Title, m.Year); ok {
		if tmdb, err := strconv.Atoi(externalID(it, "tmdb")); err == nil && tmdb > 0 {
			id = tmdb
		} else {
			id = 80000000 + s.movieNumID(it.ID)
		}
	}
	return seerrMediaEntry{
		ID:        id,
		MediaType: "movie",
		Kind:      "movie",
		Title:     m.Title,
		Year:      m.Year,
		Overview:  m.Overview,
		PosterURL: m.PosterURL,
		IMDbID:    m.IMDbID,
		AniListID: m.AniListID,
		Rating:    m.Rating,
		Status:    m.Status,
	}
}

func (s *Server) seerrEntryFromDiscoverItem(d metadata.DiscoverItem) seerrMediaEntry {
	slug := watchlist.Slug(watchlist.Kind(d.Kind), d.Title)
	id := s.stateStore.CompatID("seerr:tv:" + slug)
	if d.TVMazeID > 0 {
		id = 70000000 + d.TVMazeID
	} else if d.AniListID > 0 {
		id = 60000000 + d.AniListID
	}
	return seerrMediaEntry{
		ID:        id,
		MediaType: "tv",
		Kind:      string(d.Kind),
		Title:     d.Title,
		Year:      d.Year,
		Overview:  d.Overview,
		PosterURL: d.PosterURL,
		IMDbID:    d.IMDbID,
		TVMazeID:  d.TVMazeID,
		AniListID: d.AniListID,
		Status:    d.Status,
		Episodes:  d.Episodes,
	}
}

func (s *Server) findMovieByIMDbOrTitle(imdbID, title string, year int) (library.MediaItem, bool) {
	for _, it := range s.stateStore.MediaItemsByType(library.TypeMovie) {
		if (imdbID != "" && strings.EqualFold(externalID(it, "imdb"), imdbID)) ||
			(strings.EqualFold(it.Title, title) && (year == 0 || it.Year == 0 || it.Year == year)) {
			return it, true
		}
	}
	return library.MediaItem{}, false
}

// --- Seerr Handlers ---

func (s *Server) seerrAllRequests() []map[string]any {
	spec, _ := library.GetSpec(library.TypeMovie)
	scan := library.ScanTypeDir(s.mediaMountRoot, spec)
	reqs := make([]map[string]any, 0)
	owner := map[string]any{"id": 1, "displayName": "Flintarr", "username": "flintarr", "permissions": 2, "userType": 2}

	for _, mv := range s.stateStore.MediaItemsByType(library.TypeMovie) {
		mid := s.movieNumID(mv.ID)
		tmdb, _ := strconv.Atoi(externalID(mv, "tmdb"))
		if tmdb <= 0 {
			tmdb = 80000000 + mid
		}
		files := diskFilesFromScan(scan, spec, mv)
		reqStatus := 2   // approved
		mediaStatus := 3 // processing
		if len(files) > 0 {
			reqStatus = 5   // completed
			mediaStatus = 5 // available
		}
		s.seerrCache.put(seerrMediaEntry{
			ID: tmdb, MediaType: "movie", Kind: "movie", Title: mv.Title, Year: mv.Year,
			Overview: mv.Overview, PosterURL: mv.PosterURL, IMDbID: externalID(mv, "imdb"), Rating: mv.Rating, Status: "Released",
		})
		added := mv.AddedAt
		if added.IsZero() {
			added = s.startedAt
		}
		reqs = append(reqs, map[string]any{
			"id":          100000 + mid,
			"status":      reqStatus,
			"type":        "movie",
			"createdAt":   added.UTC().Format(time.RFC3339),
			"requestedBy": owner,
			"media": map[string]any{
				"id":        mid,
				"mediaType": "movie",
				"tmdbId":    tmdb,
				"status":    mediaStatus,
			},
		})
	}

	if wl, err := s.store.Load(); err == nil {
		metaMap, _, _ := s.meta.Snapshot()
		for _, sr := range wl.All() {
			sid := s.seriesNumID(sr.ID)
			sm := metaMap[sr.ID]
			tvID := 90000000 + sid
			if sr.TVMazeID > 0 {
				tvID = 70000000 + sr.TVMazeID
			} else if sr.AniListID > 0 {
				tvID = 60000000 + sr.AniListID
			}
			reqStatus := 2
			mediaStatus := 3
			var poster, overview, imdb, status string
			var year, eps int
			if sm != nil {
				poster = sm.PosterURL
				overview = sm.Overview
				imdb = sm.IMDbID
				status = sm.Status
				year = sm.Year
				eps = len(sm.Episodes)
				if len(sm.Disk.Files) > 0 {
					if eps > 0 && len(sm.Disk.Files) >= eps {
						reqStatus = 5
						mediaStatus = 5
					} else {
						mediaStatus = 4
					}
				}
			}
			s.seerrCache.put(seerrMediaEntry{
				ID: tvID, MediaType: "tv", Kind: string(sr.Kind), Title: sr.Title, Year: year,
				Overview: overview, PosterURL: poster, IMDbID: imdb, TVMazeID: sr.TVMazeID, AniListID: sr.AniListID,
				Status: status, Episodes: eps,
			})
			reqs = append(reqs, map[string]any{
				"id":          200000 + sid,
				"status":      reqStatus,
				"type":        "tv",
				"createdAt":   s.startedAt.UTC().Format(time.RFC3339),
				"requestedBy": owner,
				"media": map[string]any{
					"id":        sid,
					"mediaType": "tv",
					"tmdbId":    tvID,
					"status":    mediaStatus,
				},
			})
		}
	}
	return reqs
}

func (s *Server) handleSeerrListRequests(w http.ResponseWriter, r *http.Request) {
	all := s.seerrAllRequests()
	filter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("filter")))
	filtered := make([]map[string]any, 0, len(all))
	for _, req := range all {
		st := req["status"].(int)
		mSt := req["media"].(map[string]any)["status"].(int)
		switch filter {
		case "pending":
			if st != 1 {
				continue
			}
		case "approved", "processing":
			if st != 2 {
				continue
			}
		case "available", "completed":
			if mSt != 5 {
				continue
			}
		case "declined", "failed":
			continue
		}
		filtered = append(filtered, req)
	}
	take, _ := strconv.Atoi(r.URL.Query().Get("take"))
	if take <= 0 {
		take = 30
	}
	skip, _ := strconv.Atoi(r.URL.Query().Get("skip"))
	if skip < 0 {
		skip = 0
	}
	total := len(filtered)
	if skip > total {
		skip = total
	}
	end := skip + take
	if end > total {
		end = total
	}
	page := filtered[skip:end]
	if page == nil {
		page = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"pageInfo": map[string]any{
			"pages":    (total + take - 1) / take,
			"pageSize": take,
			"results":  total,
			"page":     (skip / take) + 1,
		},
		"results": page,
	})
}

func (s *Server) handleSeerrRequestCounts(w http.ResponseWriter, r *http.Request) {
	all := s.seerrAllRequests()
	var movieCnt, tvCnt, approved, processing, available, completed int
	for _, req := range all {
		if req["type"] == "movie" {
			movieCnt++
		} else {
			tvCnt++
		}
		if req["status"].(int) == 5 {
			completed++
		} else {
			approved++
			processing++
		}
		if req["media"].(map[string]any)["status"].(int) == 5 {
			available++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total":      len(all),
		"movie":      movieCnt,
		"tv":         tvCnt,
		"pending":    0,
		"approved":   approved,
		"declined":   0,
		"processing": processing,
		"available":  available,
		"completed":  completed,
	})
}

func (s *Server) handleSeerrCreateRequest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MediaType  string `json:"mediaType"`
		MediaID    int    `json:"mediaId"`
		ProfileID  int    `json:"profileId"`
		RootFolder string `json:"rootFolder"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	mt := strings.ToLower(strings.TrimSpace(req.MediaType))
	if mt != "movie" && mt != "tv" {
		writeErr(w, http.StatusBadRequest, "mediaType must be movie or tv")
		return
	}
	entry, ok := s.seerrCache.get(mt, req.MediaID)
	if !ok {
		writeErr(w, http.StatusNotFound, "media item not found in discover cache; search or open details first")
		return
	}
	owner := map[string]any{"id": 1, "displayName": "Flintarr", "username": "flintarr", "permissions": 2, "userType": 2}

	if mt == "movie" {
		spec, _ := library.GetSpec(library.TypeMovie)
		profID := spec.DefaultProfileID
		qual := spec.DefaultQuality
		if p := s.resolveProfileByNumID(req.ProfileID); p != nil {
			profID = p.ID
			if p.TargetQuality != "" {
				qual = p.TargetQuality
			}
		}
		extIDs := map[string]json.RawMessage{}
		if entry.IMDbID != "" {
			raw, _ := json.Marshal(entry.IMDbID)
			extIDs["imdb"] = raw
		}
		if entry.ID > 0 {
			raw, _ := json.Marshal(strconv.Itoa(entry.ID))
			extIDs["tmdb"] = raw
		}
		mon := true
		item, _, _, _, err := s.addLibraryItemFromRequest(r.Context(), spec, libraryAddRequest{
			Title:       entry.Title,
			Year:        entry.Year,
			ExternalIDs: extIDs,
			PosterURL:   entry.PosterURL,
			Overview:    entry.Overview,
			Rating:      entry.Rating,
			Quality:     qual,
			ProfileID:   profID,
			Monitored:   &mon,
			AutoGrabNow: true,
		})
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		mid := s.movieNumID(item.ID)
		writeJSON(w, http.StatusCreated, map[string]any{
			"id":          100000 + mid,
			"status":      2,
			"type":        "movie",
			"createdAt":   time.Now().UTC().Format(time.RFC3339),
			"requestedBy": owner,
			"media": map[string]any{
				"id":        mid,
				"mediaType": "movie",
				"tmdbId":    entry.ID,
				"status":    3,
			},
		})
		return
	}

	// TV / Anime request -> add to Watchlist
	kind := watchlist.KindShows
	if entry.Kind == string(watchlist.KindAnime) || strings.Contains(strings.ToLower(req.RootFolder), "/anime") {
		kind = watchlist.KindAnime
	}
	profID := ""
	if p := s.resolveProfileByNumID(req.ProfileID); p != nil {
		profID = p.ID
	}
	newSr := watchlist.Series{
		ID:                watchlist.Slug(kind, entry.Title),
		Title:             entry.Title,
		Kind:              kind,
		Monitored:         true,
		MonitorNewSeasons: true,
		ProfileID:         profID,
		Folder:            watchlist.SanitizeFolderName(entry.Title),
		ActiveSeason:      1,
		TVMazeID:          entry.TVMazeID,
		AniListID:         entry.AniListID,
		IMDbID:            entry.IMDbID,
	}
	_, err := s.store.Mutate(r.Context(), func(wl *watchlist.Watchlist) error {
		if _, exists := wl.FindByID(newSr.ID); exists {
			return fmt.Errorf("series %q already in library", newSr.Title)
		}
		if kind == watchlist.KindAnime {
			wl.Anime = append(wl.Anime, newSr)
		} else {
			wl.Shows = append(wl.Shows, newSr)
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = s.meta.RefreshOne(ctx, newSr)
	}()
	sid := s.seriesNumID(newSr.ID)
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":          200000 + sid,
		"status":      2,
		"type":        "tv",
		"createdAt":   time.Now().UTC().Format(time.RFC3339),
		"requestedBy": owner,
		"media": map[string]any{
			"id":        sid,
			"mediaType": "tv",
			"tmdbId":    entry.ID,
			"status":    3,
		},
	})
}

func (s *Server) handleSeerrDeleteRequest(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid request id")
		return
	}
	if id >= 100000 && id < 200000 {
		if item, ok := s.resolveMovieByNumID(id - 100000); ok {
			_ = s.stateStore.DeleteMediaItem(library.TypeMovie, item.ID)
		}
	} else if id >= 200000 {
		if _, sr, ok := s.resolveSeriesByNumID(id - 200000); ok {
			_, _ = s.store.Mutate(r.Context(), func(wl *watchlist.Watchlist) error {
				rm := func(list []watchlist.Series) []watchlist.Series {
					out := make([]watchlist.Series, 0, len(list))
					for _, x := range list {
						if x.ID != sr.ID {
							out = append(out, x)
						}
					}
					return out
				}
				wl.Anime = rm(wl.Anime)
				wl.Shows = rm(wl.Shows)
				return nil
			})
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSeerrServiceList(w http.ResponseWriter, r *http.Request) {
	isSonarr := strings.Contains(r.URL.Path, "/sonarr")
	root := s.arrMediaRoot()
	profs := s.arrQualityProfiles()
	defProfID := 1
	if len(profs) > 0 {
		defProfID = profs[0]["id"].(int)
	}
	if isSonarr {
		writeJSON(w, http.StatusOK, []map[string]any{{
			"id":              1,
			"name":            "Flintarr Sonarr",
			"is4k":            false,
			"isDefault":       true,
			"activeProfileId": defProfID,
			"activeDirectory": root + "/Shows",
		}})
		return
	}
	writeJSON(w, http.StatusOK, []map[string]any{{
		"id":              1,
		"name":            "Flintarr Radarr",
		"is4k":            false,
		"isDefault":       true,
		"activeProfileId": defProfID,
		"activeDirectory": root + "/Movies",
	}})
}

func (s *Server) handleSeerrServiceDetail(w http.ResponseWriter, r *http.Request) {
	isSonarr := strings.Contains(r.URL.Path, "/sonarr")
	app := "radarr"
	if isSonarr {
		app = "sonarr"
	}
	rawProfs := s.arrQualityProfiles()
	profs := make([]map[string]any, 0, len(rawProfs))
	for _, p := range rawProfs {
		profs = append(profs, map[string]any{"id": p["id"], "name": p["name"]})
	}
	rawRoots := s.arrRootFolders(app)
	roots := make([]map[string]any, 0, len(rawRoots))
	for _, rf := range rawRoots {
		roots = append(roots, map[string]any{"id": rf["id"], "path": rf["path"]})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"server":      map[string]any{"id": 1, "name": "Flintarr"},
		"profiles":    profs,
		"rootFolders": roots,
	})
}

func seerrPage(results []map[string]any) map[string]any {
	if results == nil {
		results = []map[string]any{}
	}
	return map[string]any{
		"page":         1,
		"totalPages":   1,
		"totalResults": len(results),
		"results":      results,
	}
}

func (s *Server) handleSeerrSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("query"))
	if q == "" {
		writeJSON(w, http.StatusOK, seerrPage(nil))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	var movies []metadata.MovieDiscoverResult
	var shows, anime []metadata.DiscoverItem
	wg.Add(3)
	go func() {
		defer wg.Done()
		movies, _ = s.searchLibraryMovieMeta(ctx, q)
	}()
	go func() {
		defer wg.Done()
		if s.meta != nil {
			shows, _ = s.meta.Discover(ctx, watchlist.KindShows, q)
		}
	}()
	go func() {
		defer wg.Done()
		if s.meta != nil {
			anime, _ = s.meta.Discover(ctx, watchlist.KindAnime, q)
		}
	}()
	wg.Wait()

	out := make([]map[string]any, 0, len(movies)+len(shows)+len(anime))
	for _, m := range movies {
		out = append(out, s.seerrFormatEntry(s.seerrEntryFromMovieMeta(m), false))
	}
	for _, sh := range shows {
		out = append(out, s.seerrFormatEntry(s.seerrEntryFromDiscoverItem(sh), false))
	}
	for _, an := range anime {
		out = append(out, s.seerrFormatEntry(s.seerrEntryFromDiscoverItem(an), false))
	}
	writeJSON(w, http.StatusOK, seerrPage(out))
}

func (s *Server) handleSeerrDiscoverTrending(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	var catalog []search.CatalogMovie
	var shows, anime []metadata.DiscoverItem
	wg.Add(3)
	go func() {
		defer wg.Done()
		catalog, _ = s.searcher.TrendingMovies(ctx, s.configuredIndexers())
	}()
	go func() {
		defer wg.Done()
		if s.meta != nil {
			shows, _ = s.meta.BrowseDiscover(ctx, "shows_popular")
		}
	}()
	go func() {
		defer wg.Done()
		if s.meta != nil {
			anime, _ = s.meta.BrowseDiscover(ctx, "anime_trending")
		}
	}()
	wg.Wait()

	out := make([]map[string]any, 0, 30)
	maxLen := len(catalog)
	if len(shows) > maxLen {
		maxLen = len(shows)
	}
	if len(anime) > maxLen {
		maxLen = len(anime)
	}
	for i := 0; i < maxLen && len(out) < 30; i++ {
		if i < len(catalog) {
			out = append(out, s.seerrFormatEntry(s.seerrEntryFromCatalog(catalog[i]), false))
		}
		if i < len(shows) {
			out = append(out, s.seerrFormatEntry(s.seerrEntryFromDiscoverItem(shows[i]), false))
		}
		if i < len(anime) {
			out = append(out, s.seerrFormatEntry(s.seerrEntryFromDiscoverItem(anime[i]), false))
		}
	}
	writeJSON(w, http.StatusOK, seerrPage(out))
}

func (s *Server) handleSeerrDiscoverMovies(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	catalog, _ := s.searcher.TrendingMovies(ctx, s.configuredIndexers())
	out := make([]map[string]any, 0, len(catalog))
	for _, m := range catalog {
		out = append(out, s.seerrFormatEntry(s.seerrEntryFromCatalog(m), false))
	}
	writeJSON(w, http.StatusOK, seerrPage(out))
}

func (s *Server) handleSeerrDiscoverTV(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	var shows, anime []metadata.DiscoverItem
	wg.Add(2)
	go func() {
		defer wg.Done()
		if s.meta != nil {
			shows, _ = s.meta.BrowseDiscover(ctx, "shows_popular")
		}
	}()
	go func() {
		defer wg.Done()
		if s.meta != nil {
			anime, _ = s.meta.BrowseDiscover(ctx, "anime_airing")
		}
	}()
	wg.Wait()
	out := make([]map[string]any, 0, len(shows)+len(anime))
	for _, it := range shows {
		out = append(out, s.seerrFormatEntry(s.seerrEntryFromDiscoverItem(it), false))
	}
	for _, it := range anime {
		out = append(out, s.seerrFormatEntry(s.seerrEntryFromDiscoverItem(it), false))
	}
	writeJSON(w, http.StatusOK, seerrPage(out))
}

func (s *Server) handleSeerrDiscoverTVUpcoming(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var items []metadata.DiscoverItem
	if s.meta != nil {
		items, _ = s.meta.BrowseDiscover(ctx, "anime_upcoming")
	}
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		out = append(out, s.seerrFormatEntry(s.seerrEntryFromDiscoverItem(it), false))
	}
	writeJSON(w, http.StatusOK, seerrPage(out))
}

func (s *Server) handleSeerrWatchlist(w http.ResponseWriter, r *http.Request) {
	// Populate cache via allRequests and return tracked library items as watchlist.
	_ = s.seerrAllRequests()
	out := make([]map[string]any, 0)
	for _, mv := range s.stateStore.MediaItemsByType(library.TypeMovie) {
		tmdb, _ := strconv.Atoi(externalID(mv, "tmdb"))
		if tmdb <= 0 {
			tmdb = 80000000 + s.movieNumID(mv.ID)
		}
		if e, ok := s.seerrCache.get("movie", tmdb); ok {
			out = append(out, s.seerrFormatEntry(e, false))
		}
	}
	writeJSON(w, http.StatusOK, seerrPage(out))
}

func (s *Server) handleSeerrGetMovie(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	if e, ok := s.seerrCache.get("movie", id); ok {
		writeJSON(w, http.StatusOK, s.seerrFormatEntry(e, true))
		return
	}
	// Try matching library movie directly by tmdbId or synthetic ID.
	_ = s.seerrAllRequests()
	if e, ok := s.seerrCache.get("movie", id); ok {
		writeJSON(w, http.StatusOK, s.seerrFormatEntry(e, true))
		return
	}
	writeErr(w, http.StatusNotFound, "movie not found")
}

func (s *Server) handleSeerrGetTV(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	if e, ok := s.seerrCache.get("tv", id); ok {
		writeJSON(w, http.StatusOK, s.seerrFormatEntry(e, true))
		return
	}
	_ = s.seerrAllRequests()
	if e, ok := s.seerrCache.get("tv", id); ok {
		writeJSON(w, http.StatusOK, s.seerrFormatEntry(e, true))
		return
	}
	writeErr(w, http.StatusNotFound, "tv show not found")
}

func (s *Server) handleSeerrRelated(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, seerrPage(nil))
}

func (s *Server) handleSeerrGenresMovie(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, []map[string]any{
		{"id": 28, "name": "Action"},
		{"id": 16, "name": "Animation"},
		{"id": 35, "name": "Comedy"},
		{"id": 18, "name": "Drama"},
		{"id": 878, "name": "Science Fiction"},
		{"id": 53, "name": "Thriller"},
	})
}

func (s *Server) handleSeerrGenresTV(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, []map[string]any{
		{"id": 16, "name": "Anime & Animation"},
		{"id": 10759, "name": "Action & Adventure"},
		{"id": 35, "name": "Comedy"},
		{"id": 18, "name": "Drama"},
		{"id": 10765, "name": "Sci-Fi & Fantasy"},
	})
}
