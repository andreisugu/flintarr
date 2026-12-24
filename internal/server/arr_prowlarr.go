package server

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/andreisugu/flintarr/internal/scanner"
	"github.com/andreisugu/flintarr/internal/search"
	"github.com/andreisugu/flintarr/internal/state"
)

func (s *Server) registerProwlarrRoutes() {
	reg := func(pattern string, h http.HandlerFunc) {
		s.mux.HandleFunc(pattern, s.requireAPIKey(h))
	}

	reg("GET /prowlarr/api", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"current": "v1", "deprecated": []string{}})
	})
	reg("GET /prowlarr/api/v1/system/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrSystemStatus("Prowlarr", "1.32.2.4987", "/prowlarr"))
	})
	reg("GET /prowlarr/api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrHealth(r.Context()))
	})
	reg("GET /prowlarr/api/v1/system/task", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrSystemTasks("prowlarr"))
	})
	reg("GET /prowlarr/api/v1/system/backup", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrBackups())
	})
	reg("DELETE /prowlarr/api/v1/system/backup/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{})
	})
	reg("GET /prowlarr/api/v1/log", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrLogPage(r))
	})
	reg("GET /prowlarr/api/v1/config/host", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigHost("/prowlarr"))
	})

	// Indexers, categories & stats
	reg("GET /prowlarr/api/v1/indexer", s.handleProwlarrListIndexers)
	reg("GET /prowlarr/api/v1/indexer/categories", s.handleProwlarrCategories)
	reg("GET /prowlarr/api/v1/indexer/schema", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("POST /prowlarr/api/v1/indexer/test", s.handleArrTestIndexer)
	reg("POST /prowlarr/api/v1/indexer/testall", s.handleProwlarrTestAllIndexers)
	reg("GET /prowlarr/api/v1/indexer/{id}", s.handleProwlarrGetIndexer)
	reg("PUT /prowlarr/api/v1/indexer/{id}", s.handleProwlarrUpdateIndexer)
	reg("GET /prowlarr/api/v1/indexerstatus", s.handleProwlarrIndexerStatus)
	reg("GET /prowlarr/api/v1/indexerstats", s.handleProwlarrIndexerStats)

	// Torznab XML feed
	reg("GET /prowlarr/{id}/api", s.handleProwlarrTorznab)

	// Search & Grab
	reg("GET /prowlarr/api/v1/search", s.handleProwlarrSearch)
	reg("POST /prowlarr/api/v1/search", s.handleProwlarrGrab)

	// Applications, download clients, notifications, tags, history, commands
	reg("GET /prowlarr/api/v1/applications", s.handleProwlarrApplications)
	reg("GET /prowlarr/api/v1/applications/schema", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /prowlarr/api/v1/applications/{id}", s.handleProwlarrGetApplication)
	reg("POST /prowlarr/api/v1/applications/test", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{})
	})
	reg("GET /prowlarr/api/v1/appprofile", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []map[string]any{{
			"id":                      1,
			"name":                    "Standard",
			"enableRss":               true,
			"enableAutomaticSearch":   true,
			"enableInteractiveSearch": true,
			"minimumSeeders":          s.stateStore.Snapshot().Scoring.MinSeeders,
		}})
	})
	reg("GET /prowlarr/api/v1/downloadclient", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrDownloadClients())
	})
	reg("GET /prowlarr/api/v1/downloadclient/schema", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /prowlarr/api/v1/downloadclient/{id}", func(w http.ResponseWriter, r *http.Request) {
		list := s.arrDownloadClients()
		if len(list) == 0 {
			writeErr(w, http.StatusNotFound, "download client not found")
			return
		}
		writeJSON(w, http.StatusOK, list[0])
	})
	reg("POST /prowlarr/api/v1/downloadclient/test", s.handleArrTestDownloadClient)
	reg("GET /prowlarr/api/v1/notification", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrNotifications())
	})
	reg("GET /prowlarr/api/v1/notification/schema", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("POST /prowlarr/api/v1/notification/test", s.handleArrTestNotification)
	reg("GET /prowlarr/api/v1/tag", s.handleArrTags)
	reg("GET /prowlarr/api/v1/tag/detail", s.handleArrTagDetail)
	reg("POST /prowlarr/api/v1/tag", s.handleArrCreateTag)
	reg("PUT /prowlarr/api/v1/tag/{id}", s.handleArrUpdateTag)
	reg("DELETE /prowlarr/api/v1/tag/{id}", s.handleArrDeleteTag)
	reg("GET /prowlarr/api/v1/history", s.handleProwlarrHistory)
	reg("GET /prowlarr/api/v1/command", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrCmds.list("prowlarr"))
	})
	reg("GET /prowlarr/api/v1/command/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		cmd, ok := s.arrCmds.get("prowlarr", id)
		if !ok {
			writeErr(w, http.StatusNotFound, "command not found")
			return
		}
		writeJSON(w, http.StatusOK, cmd)
	})
	reg("POST /prowlarr/api/v1/command", s.handleProwlarrCommand)
}

func (s *Server) resolveIndexerByNumID(numID int) (search.IndexerMeta, bool) {
	for _, meta := range s.indexerCatalog() {
		if s.indexerNumID(meta.ID) == numID {
			return meta, true
		}
	}
	return search.IndexerMeta{}, false
}

func (s *Server) handleProwlarrListIndexers(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.arrIndexersFor())
}

func (s *Server) handleProwlarrGetIndexer(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid indexer id")
		return
	}
	for _, idx := range s.arrIndexersFor() {
		if idx["id"].(int) == id {
			writeJSON(w, http.StatusOK, idx)
			return
		}
	}
	writeErr(w, http.StatusNotFound, "indexer not found")
}

func (s *Server) handleProwlarrUpdateIndexer(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid indexer id")
		return
	}
	meta, ok := s.resolveIndexerByNumID(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "indexer not found")
		return
	}
	var req struct {
		Enable *bool `json:"enable"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Enable != nil {
		_, err := s.stateStore.Mutate(func(d *state.Data) error {
			if d.Indexers == nil {
				d.Indexers = state.DefaultIndexers()
			}
			d.Indexers[meta.ID] = *req.Enable
			return nil
		})
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	s.handleProwlarrGetIndexer(w, r)
}

func (s *Server) handleProwlarrTestAllIndexers(w http.ResponseWriter, r *http.Request) {
	results := s.searcher.TestConfiguredIndexers(r.Context(), s.configuredIndexers())
	out := make([]map[string]any, 0, len(results))
	for _, res := range results {
		s.indexerStats.recordQuery(res.ID, res.LatencyMS, res.OK)
		failures := []map[string]any{}
		if !res.OK && res.Error != "" {
			failures = append(failures, map[string]any{
				"propertyName": "",
				"errorMessage": res.Error,
				"severity":     "error",
			})
		}
		out = append(out, map[string]any{
			"id":                 s.indexerNumID(res.ID),
			"isValid":            res.OK,
			"validationFailures": failures,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleProwlarrIndexerStatus(w http.ResponseWriter, r *http.Request) {
	out := make([]map[string]any, 0)
	breakers := s.searcher.BreakerSnapshot()
	for _, meta := range s.indexerCatalog() {
		st := s.indexerStats.snapshot(meta.ID)
		br := breakers[meta.ID]
		if br.Open {
			out = append(out, map[string]any{
				"indexerId":         s.indexerNumID(meta.ID),
				"initialFailure":    time.Now().UTC().Format(time.RFC3339),
				"mostRecentFailure": time.Now().UTC().Format(time.RFC3339),
				"disabledTill":      br.OpenUntil.UTC().Format(time.RFC3339),
				"escalationLevel":   br.ConsecutiveFailures,
			})
			continue
		}
		if st.LastFailure != nil && (st.LastSuccess == nil || st.LastFailure.After(*st.LastSuccess)) {
			out = append(out, map[string]any{
				"indexerId":         s.indexerNumID(meta.ID),
				"initialFailure":    st.LastFailure.UTC().Format(time.RFC3339),
				"mostRecentFailure": st.LastFailure.UTC().Format(time.RFC3339),
				"escalationLevel":   1,
			})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleProwlarrIndexerStats(w http.ResponseWriter, r *http.Request) {
	all := s.indexerCatalog()
	idxStats := make([]map[string]any, 0, len(all))
	for _, meta := range all {
		st := s.indexerStats.snapshot(meta.ID)
		avg := int64(0)
		if st.Queries > 0 {
			avg = st.TotalMS / int64(st.Queries)
		}
		idxStats = append(idxStats, map[string]any{
			"indexerId":                 s.indexerNumID(meta.ID),
			"indexerName":               meta.Name,
			"averageResponseTime":       avg,
			"averageGrabResponseTime":   avg,
			"numberOfQueries":           st.Queries,
			"numberOfGrabs":             st.Grabs,
			"numberOfRssQueries":        0,
			"numberOfAuthQueries":       0,
			"numberOfFailedQueries":     st.Failed,
			"numberOfFailedGrabs":       0,
			"numberOfFailedRssQueries":  0,
			"numberOfFailedAuthQueries": 0,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":         1,
		"indexers":   idxStats,
		"userAgents": []any{},
		"hosts":      []any{},
	})
}

func (s *Server) handleProwlarrSearch(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("query"))
	if query == "" {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	kind := "anime"
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("type"))) {
	case "movie":
		kind = "movie"
	case "tvsearch":
		kind = "shows"
	}
	for _, cat := range r.URL.Query()["categories"] {
		if strings.HasPrefix(cat, "2000") || cat == "2000" {
			kind = "movie"
		} else if strings.HasPrefix(cat, "5070") {
			kind = "anime"
		} else if strings.HasPrefix(cat, "5000") {
			kind = "shows"
		}
	}

	stSnap := s.stateStore.Snapshot()
	enabled := map[string]bool{}
	for k, v := range stSnap.Indexers {
		enabled[k] = v
	}
	var onlyIndexer string
	reqIDs := r.URL.Query()["indexerIds"]
	if len(reqIDs) > 0 {
		allowed := map[string]bool{}
		for _, raw := range reqIDs {
			for _, part := range strings.Split(raw, ",") {
				id, _ := strconv.Atoi(strings.TrimSpace(part))
				if id <= 0 {
					continue
				}
				if meta, ok := s.resolveIndexerByNumID(id); ok {
					allowed[meta.ID] = true
				}
			}
		}
		if len(allowed) == 1 {
			for k := range allowed {
				onlyIndexer = k
			}
		} else if len(allowed) > 1 {
			for k := range enabled {
				enabled[k] = allowed[k]
			}
		}
	}

	start := time.Now()
	res := s.multiSearch(r.Context(), search.MultiSearchRequest{
		Query:       query,
		Kind:        kind,
		OnlyIndexer: onlyIndexer,
		Enabled:     enabled,
		Scoring:     stSnap.Scoring,
		Blocked:     s.stateStore.BlockedHashes(),
	})
	elapsed := time.Since(start).Milliseconds()
	for _, src := range res.Sources {
		s.indexerStats.recordQuery(src.Indexer, elapsed, src.Error == "")
	}

	catID := 5070
	catName := "TV/Anime"
	if kind == "movie" {
		catID = 2000
		catName = "Movies"
	} else if kind == "shows" {
		catID = 5000
		catName = "TV"
	}

	out := make([]map[string]any, 0, len(res.Releases))
	for _, rel := range res.Releases {
		guid := encodeArrReleaseGUID(arrReleaseRef{
			URL:     rel.DownloadURL,
			Title:   rel.Title,
			Indexer: rel.Indexer,
		})
		magnet := ""
		if strings.HasPrefix(rel.DownloadURL, "magnet:") {
			magnet = rel.DownloadURL
		}
		out = append(out, map[string]any{
			"guid":         guid,
			"age":          0,
			"size":         rel.SizeBytes,
			"indexerId":    s.indexerNumID(rel.Indexer),
			"indexer":      rel.Indexer,
			"title":        rel.Title,
			"sortTitle":    strings.ToLower(rel.Title),
			"publishDate":  arrNormalizeDate(rel.PubDate),
			"downloadUrl":  rel.DownloadURL,
			"magnetUrl":    magnet,
			"infoUrl":      rel.InfoURL,
			"infoHash":     rel.InfoHash,
			"seeders":      rel.Seeders,
			"leechers":     rel.Leechers,
			"protocol":     "torrent",
			"categories":   []map[string]any{{"id": catID, "name": catName}},
			"indexerFlags": []string{},
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleProwlarrGrab(w http.ResponseWriter, r *http.Request) {
	if s.tx == nil {
		writeErr(w, http.StatusServiceUnavailable, "transmission not configured")
		return
	}
	var req struct {
		GUID        string `json:"guid"`
		IndexerID   int    `json:"indexerId"`
		DownloadURL string `json:"downloadUrl"`
		Title       string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	dlURL := strings.TrimSpace(req.DownloadURL)
	title := strings.TrimSpace(req.Title)
	indexer := "Prowlarr"
	if ref, ok := decodeArrReleaseGUID(req.GUID); ok {
		if dlURL == "" {
			dlURL = ref.URL
		}
		if title == "" {
			title = ref.Title
		}
		if ref.Indexer != "" {
			indexer = ref.Indexer
		}
	}
	if dlURL == "" {
		writeErr(w, http.StatusBadRequest, "guid or downloadUrl is required")
		return
	}
	// Route into Movies if it doesn't look like an episode; otherwise Shows root.
	targetDir := s.arrMediaRoot() + "/Movies"
	if _, ep, _, ok := scanner.ParseEpisodeFilename(title, 1); ok && ep > 0 {
		targetDir = s.arrMediaRoot() + "/Shows"
	}
	res, _, status, err := s.doGrab(r.Context(), grabReq{
		URL:         dlURL,
		DownloadDir: targetDir,
		Label:       title,
	})
	if err != nil {
		writeErr(w, status, err.Error())
		return
	}
	s.indexerStats.recordGrab(indexer)
	writeJSON(w, http.StatusOK, map[string]any{
		"guid":      req.GUID,
		"indexerId": req.IndexerID,
		"title":     title,
		"download":  res,
	})
}

func (s *Server) handleProwlarrApplications(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, []map[string]any{
		{
			"id":                 1,
			"name":               "Flintarr Sonarr",
			"syncLevel":          "fullSync",
			"implementationName": "Sonarr",
			"implementation":     "Sonarr",
			"configContract":     "SonarrSettings",
			"tags":               []int{},
		},
		{
			"id":                 2,
			"name":               "Flintarr Radarr",
			"syncLevel":          "fullSync",
			"implementationName": "Radarr",
			"implementation":     "Radarr",
			"configContract":     "RadarrSettings",
			"tags":               []int{},
		},
	})
}

func (s *Server) handleProwlarrHistory(w http.ResponseWriter, r *http.Request) {
	page, pageSize, sortKey, sortDir := arrPaginationParams(r)
	if sortKey == "" {
		sortKey = "date"
	}
	// Surface recent blocklist + completed history items cleanly.
	recs := make([]map[string]any, 0)
	id := 1
	for _, b := range s.stateStore.Snapshot().Blocklist {
		recs = append(recs, map[string]any{
			"id":         id,
			"indexerId":  1,
			"date":       b.AddedAt.UTC().Format(time.RFC3339),
			"eventType":  "releaseGrabbed",
			"successful": false,
			"data":       map[string]any{"title": b.Title, "reason": b.Reason},
		})
		id++
	}
	writeJSON(w, http.StatusOK, arrPageResult(recs, page, pageSize, sortKey, sortDir))
}

func (s *Server) handleProwlarrCommand(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	name, _ := body["name"].(string)
	if name == "" {
		writeErr(w, http.StatusBadRequest, "command name is required")
		return
	}
	cmd := s.arrCmds.launch("prowlarr", name, body, func(ctx context.Context) (string, error) {
		switch strings.ToLower(name) {
		case "applicationsync", "applicationindexersync":
			return "Indexers synced natively with Flintarr", nil
		case "testallindexers":
			res := s.searcher.TestConfiguredIndexers(ctx, s.configuredIndexers())
			for _, h := range res {
				s.indexerStats.recordQuery(h.ID, h.LatencyMS, h.OK)
			}
			return "Tested all indexers", nil
		default:
			return "Completed " + name, nil
		}
	})
	writeJSON(w, http.StatusCreated, cmd)
}

func (s *Server) handleProwlarrCategories(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, []map[string]any{
		{
			"id":   2000,
			"name": "Movies",
			"subCategories": []map[string]any{
				{"id": 2030, "name": "Movies/SD"},
				{"id": 2040, "name": "Movies/HD"},
				{"id": 2045, "name": "Movies/UHD"},
				{"id": 2050, "name": "Movies/BluRay"},
				{"id": 2060, "name": "Movies/WEB-DL"},
			},
		},
		{
			"id":   5000,
			"name": "TV",
			"subCategories": []map[string]any{
				{"id": 5030, "name": "TV/SD"},
				{"id": 5040, "name": "TV/HD"},
				{"id": 5045, "name": "TV/UHD"},
				{"id": 5070, "name": "TV/Anime"},
			},
		},
	})
}

func (s *Server) handleProwlarrGetApplication(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	apps := []map[string]any{
		{"id": 1, "name": "Flintarr Sonarr", "syncLevel": "fullSync", "implementationName": "Sonarr", "implementation": "Sonarr", "configContract": "SonarrSettings", "tags": []int{}, "fields": []any{}},
		{"id": 2, "name": "Flintarr Radarr", "syncLevel": "fullSync", "implementationName": "Radarr", "implementation": "Radarr", "configContract": "RadarrSettings", "tags": []int{}, "fields": []any{}},
	}
	for _, a := range apps {
		if a["id"].(int) == id {
			writeJSON(w, http.StatusOK, a)
			return
		}
	}
	writeErr(w, http.StatusNotFound, "application not found")
}

// --- Torznab XML Feed (/prowlarr/{id}/api?t=caps|search|tvsearch|movie) ---

type torznabAttr struct {
	XMLName xml.Name `xml:"torznab:attr"`
	Name    string   `xml:"name,attr"`
	Value   string   `xml:"value,attr"`
}

type torznabEnclosure struct {
	URL    string `xml:"url,attr"`
	Length int64  `xml:"length,attr"`
	Type   string `xml:"type,attr"`
}

type torznabItem struct {
	Title     string           `xml:"title"`
	GUID      string           `xml:"guid"`
	Link      string           `xml:"link"`
	Comments  string           `xml:"comments,omitempty"`
	PubDate   string           `xml:"pubDate,omitempty"`
	Size      int64            `xml:"size"`
	Enclosure torznabEnclosure `xml:"enclosure"`
	Attrs     []torznabAttr
}

type torznabRSS struct {
	XMLName xml.Name `xml:"rss"`
	Version string   `xml:"version,attr"`
	Torznab string   `xml:"xmlns:torznab,attr"`
	Channel struct {
		Title       string        `xml:"title"`
		Description string        `xml:"description"`
		Items       []torznabItem `xml:"item"`
	} `xml:"channel"`
}

func (s *Server) handleProwlarrTorznab(w http.ResponseWriter, r *http.Request) {
	idStr := strings.TrimSpace(r.PathValue("id"))
	var onlyIndexer string
	idxTitle := "Flintarr All Indexers"
	if numID, err := strconv.Atoi(idStr); err == nil && numID > 0 {
		if meta, ok := s.resolveIndexerByNumID(numID); ok {
			onlyIndexer = meta.ID
			idxTitle = meta.Name
		}
	} else if idStr != "" && idStr != "all" && idStr != "0" {
		for _, m := range s.indexerCatalog() {
			if strings.EqualFold(m.ID, idStr) {
				onlyIndexer = m.ID
				idxTitle = m.Name
				break
			}
		}
	}

	t := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("t")))
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	if t == "caps" || t == "" {
		_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<caps>
  <server title="%s" version="%s"/>
  <limits max="100" default="50"/>
  <searching>
    <search available="yes" supportedParams="q"/>
    <tv-search available="yes" supportedParams="q,season,ep,imdbid"/>
    <movie-search available="yes" supportedParams="q,imdbid"/>
  </searching>
  <categories>
    <category id="2000" name="Movies"><subcat id="2040" name="Movies/HD"/><subcat id="2045" name="Movies/UHD"/></category>
    <category id="5000" name="TV"><subcat id="5040" name="TV/HD"/><subcat id="5070" name="TV/Anime"/></category>
  </categories>
</caps>`, idxTitle, s.version)
		return
	}

	q := strings.TrimSpace(r.URL.Query().Get("q"))
	imdbID := strings.TrimSpace(r.URL.Query().Get("imdbid"))
	season, _ := strconv.Atoi(r.URL.Query().Get("season"))
	ep, _ := strconv.Atoi(r.URL.Query().Get("ep"))
	kind := "anime"
	switch t {
	case "movie":
		kind = "movie"
	case "tvsearch":
		kind = "shows"
	}
	if cats := r.URL.Query().Get("cat"); cats != "" {
		if strings.Contains(cats, "5070") {
			kind = "anime"
		} else if strings.Contains(cats, "2000") || strings.Contains(cats, "2040") {
			kind = "movie"
		} else if strings.Contains(cats, "5000") || strings.Contains(cats, "5040") {
			kind = "shows"
		}
	}

	var rss torznabRSS
	rss.Version = "2.0"
	rss.Torznab = "http://torznab.com/schemas/2015/feed"
	rss.Channel.Title = idxTitle
	rss.Channel.Description = "Flintarr Torznab Feed"

	if q != "" || imdbID != "" {
		stSnap := s.stateStore.Snapshot()
		res := s.multiSearch(r.Context(), search.MultiSearchRequest{
			Query:       q,
			Kind:        kind,
			IMDbID:      imdbID,
			Season:      season,
			Episode:     ep,
			OnlyIndexer: onlyIndexer,
			Enabled:     stSnap.Indexers,
			Scoring:     stSnap.Scoring,
			Blocked:     s.stateStore.BlockedHashes(),
		})
		catVal := "5070"
		if kind == "movie" {
			catVal = "2000"
		} else if kind == "shows" {
			catVal = "5000"
		}
		for _, rel := range res.Releases {
			if rel.DownloadURL == "" {
				continue
			}
			attrs := []torznabAttr{
				{Name: "category", Value: catVal},
				{Name: "seeders", Value: strconv.Itoa(rel.Seeders)},
				{Name: "peers", Value: strconv.Itoa(rel.Seeders + rel.Leechers)},
				{Name: "downloadvolumefactor", Value: "0"},
				{Name: "uploadvolumefactor", Value: "1"},
			}
			if rel.InfoHash != "" {
				attrs = append(attrs, torznabAttr{Name: "infohash", Value: rel.InfoHash})
			}
			rss.Channel.Items = append(rss.Channel.Items, torznabItem{
				Title:    rel.Title,
				GUID:     rel.DownloadURL,
				Link:     rel.DownloadURL,
				Comments: rel.InfoURL,
				PubDate:  rel.PubDate,
				Size:     rel.SizeBytes,
				Enclosure: torznabEnclosure{
					URL:    rel.DownloadURL,
					Length: rel.SizeBytes,
					Type:   "application/x-bittorrent",
				},
				Attrs: attrs,
			})
		}
	}
	_, _ = w.Write([]byte(xml.Header))
	_ = xml.NewEncoder(w).Encode(rss)
}
