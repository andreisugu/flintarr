package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andreisugu/flintarr/internal/library"
	"github.com/andreisugu/flintarr/internal/metadata"
	"github.com/andreisugu/flintarr/internal/state"
	"github.com/andreisugu/flintarr/internal/subtitles"
	"github.com/andreisugu/flintarr/internal/watchlist"
	"github.com/andreisugu/flintarr/internal/webdav"
)

func newArrTestEnv(t *testing.T, extraDeps func(*Dependencies)) (*Server, string, *[]string, *sync.Mutex) {
	t.Helper()
	dir := t.TempDir()
	mediaRoot := filepath.Join(dir, "media")
	if err := os.MkdirAll(filepath.Join(mediaRoot, "Anime", "Frieren", "Season 01"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(mediaRoot, "Shows"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(mediaRoot, "Movies", "Inception (2010)"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Seed an episode + English subtitle sidecar (missing Romanian subtitle -> Bazarr wanted!)
	epPath := filepath.Join(mediaRoot, "Anime", "Frieren", "Season 01", "Frieren - S01E01 - Journey WEBDL-1080p.mkv")
	if err := os.WriteFile(epPath, []byte("fake-ep-video"), 0o644); err != nil {
		t.Fatal(err)
	}
	subPath := filepath.Join(mediaRoot, "Anime", "Frieren", "Season 01", "Frieren - S01E01 - Journey WEBDL-1080p.en.srt")
	if err := os.WriteFile(subPath, []byte("1\n00:00:01,000 --> 00:00:02,000\nHello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Seed a movie file with no subtitles
	mvPath := filepath.Join(mediaRoot, "Movies", "Inception (2010)", "Inception (2010) Bluray-1080p.mkv")
	if err := os.WriteFile(mvPath, []byte("fake-movie-video"), 0o644); err != nil {
		t.Fatal(err)
	}

	wlPath := filepath.Join(dir, "watchlist.yml")
	wlYAML := `anime_feeds:
  - https://feeds.example.com/anime.rss
show_feeds:
  - https://feeds.example.com/shows.rss
anime:
  - Frieren:
      path: /mnt/media/Anime/Frieren/Season 01
      quality: 1080p
shows: []
`
	if err := os.WriteFile(wlPath, []byte(wlYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	var davMu sync.Mutex
	var davCalls []string
	davSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		davMu.Lock()
		davCalls = append(davCalls, r.Method+" "+r.URL.Path)
		davMu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(davSrv.Close)

	store := watchlist.NewStore(wlPath, "/mnt/media", nil, nil)
	st := state.NewStore(filepath.Join(dir, "state.json"))
	meta := metadata.NewManager(filepath.Join(dir, "cache.json"), mediaRoot)
	if wl, err := store.Load(); err == nil {
		meta.RescanDisk(wl)
	}
	_, _ = st.AddMediaItem(library.MediaItem{
		ID:          "movie-inception-2010",
		Type:        library.TypeMovie,
		Title:       "Inception",
		Year:        2010,
		Folder:      "Inception (2010)",
		Monitored:   true,
		Quality:     "1080p",
		ExternalIDs: map[string]string{"imdb": "tt1375666", "tmdb": "27205"},
		ReleaseDate: "2010-07-16",
	})

	deps := Dependencies{
		Store:          store,
		StateStore:     st,
		Meta:           meta,
		Subtitles:      subtitles.New("eng,ron"),
		WebDAV:         webdav.New(davSrv.URL, "u", "p", "/media/"),
		MediaMountRoot: mediaRoot,
		Version:        "test",
	}
	if extraDeps != nil {
		extraDeps(&deps)
	}
	srv := New(deps)
	return srv, srv.activeAPIKey(), &davCalls, &davMu
}

func doArrReq(t *testing.T, h http.Handler, method, target, apiKey string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, target, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if apiKey != "" {
		req.Header.Set("X-Api-Key", apiKey)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestArrAuthAndBypassWithTokenMode(t *testing.T) {
	srv, apiKey, _, _ := newArrTestEnv(t, func(d *Dependencies) {
		d.AuthMode = "token"
		d.AuthToken = "ui-secret-token"
	})
	h := srv.Handler()

	// Missing key -> 401
	if rec := doArrReq(t, h, "GET", "/sonarr/api/v3/system/status", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing key status = %d, want 401", rec.Code)
	}
	// Wrong key -> 401
	if rec := doArrReq(t, h, "GET", "/radarr/api/v3/system/status", "wrong-key", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key status = %d, want 401", rec.Code)
	}
	// Valid header key bypasses UI token auth -> 200
	rec := doArrReq(t, h, "GET", "/sonarr/api/v3/system/status", apiKey, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid header key status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	// Valid query param apikey -> 200
	if rec := doArrReq(t, h, "GET", "/prowlarr/api/v1/system/status?apikey="+apiKey, "", nil); rec.Code != http.StatusOK {
		t.Fatalf("valid query key status = %d, want 200", rec.Code)
	}
	// Bazarr ping is unauthenticated -> 200
	if rec := doArrReq(t, h, "GET", "/bazarr/api/system/ping", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("bazarr ping status = %d, want 200", rec.Code)
	}
	// Backup redacts api_key
	bReq := httptest.NewRequest("GET", "/api/backup", nil)
	bReq.Header.Set("Authorization", "Bearer ui-secret-token")
	bRec := httptest.NewRecorder()
	h.ServeHTTP(bRec, bReq)
	if bRec.Code != http.StatusOK {
		t.Fatalf("backup status = %d", bRec.Code)
	}
	if strings.Contains(bRec.Body.String(), apiKey) {
		t.Fatalf("backup leaked raw api_key")
	}
}

func TestArrSonarrEndToEndAndDeleteParity(t *testing.T) {
	srv, apiKey, davCalls, davMu := newArrTestEnv(t, nil)
	h := srv.Handler()

	// Handshake + status + rootfolder + qualityprofile
	for _, ep := range []string{
		"/sonarr/api",
		"/sonarr/api/v3/system/status",
		"/sonarr/api/v3/diskspace",
		"/sonarr/api/v3/health",
		"/sonarr/api/v3/rootfolder",
		"/sonarr/api/v3/qualityprofile",
		"/sonarr/api/v3/languageprofile",
		"/sonarr/api/v3/customformat",
		"/sonarr/api/v3/indexer",
		"/sonarr/api/v3/config/host",
		"/sonarr/api/v3/config/naming",
	} {
		if rec := doArrReq(t, h, "GET", ep, apiKey, nil); rec.Code != http.StatusOK {
			t.Fatalf("GET %s => %d: %s", ep, rec.Code, rec.Body.String())
		}
	}

	// List series -> includes Frieren
	rec := doArrReq(t, h, "GET", "/sonarr/api/v3/series", apiKey, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list series => %d", rec.Code)
	}
	var series []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &series); err != nil || len(series) != 1 {
		t.Fatalf("expected 1 series, got %d (err=%v)", len(series), err)
	}
	seriesID := int(series[0]["id"].(float64))

	// List episode files & delete one via WebDAV
	efRec := doArrReq(t, h, "GET", "/sonarr/api/v3/episodefile?seriesId="+strconv.Itoa(seriesID), apiKey, nil)
	if efRec.Code != http.StatusOK {
		t.Fatalf("list episodefile => %d", efRec.Code)
	}
	var efs []map[string]any
	_ = json.Unmarshal(efRec.Body.Bytes(), &efs)
	if len(efs) != 1 {
		t.Fatalf("expected 1 episodefile, got %d", len(efs))
	}
	efID := int(efs[0]["id"].(float64))
	if delRec := doArrReq(t, h, "DELETE", "/sonarr/api/v3/episodefile/"+strconv.Itoa(efID), apiKey, nil); delRec.Code != http.StatusOK {
		t.Fatalf("delete episodefile => %d: %s", delRec.Code, delRec.Body.String())
	}

	// Tags CRUD
	tRec := doArrReq(t, h, "POST", "/sonarr/api/v3/tag", apiKey, map[string]any{"label": "4k-hdr"})
	if tRec.Code != http.StatusCreated {
		t.Fatalf("create tag => %d", tRec.Code)
	}

	// Command execution & polling
	cRec := doArrReq(t, h, "POST", "/sonarr/api/v3/command", apiKey, map[string]any{"name": "RescanSeries"})
	if cRec.Code != http.StatusCreated {
		t.Fatalf("post command => %d", cRec.Code)
	}
	var cmd map[string]any
	_ = json.Unmarshal(cRec.Body.Bytes(), &cmd)
	cmdID := int(cmd["id"].(float64))
	time.Sleep(50 * time.Millisecond)
	if gRec := doArrReq(t, h, "GET", "/sonarr/api/v3/command/"+strconv.Itoa(cmdID), apiKey, nil); gRec.Code != http.StatusOK {
		t.Fatalf("get command => %d", gRec.Code)
	}

	// Delete series with deleteFiles=true triggers WebDAV folder DELETE
	if dRec := doArrReq(t, h, "DELETE", "/sonarr/api/v3/series/"+strconv.Itoa(seriesID)+"?deleteFiles=true", apiKey, nil); dRec.Code != http.StatusOK {
		t.Fatalf("delete series => %d: %s", dRec.Code, dRec.Body.String())
	}
	davMu.Lock()
	joined := strings.Join(*davCalls, "\n")
	davMu.Unlock()
	if !strings.Contains(joined, "DELETE /media/Anime/Frieren") {
		t.Fatalf("expected WebDAV DELETE for series folder, got:\n%s", joined)
	}
}

func TestArrRadarrEndToEndAndDeleteParity(t *testing.T) {
	srv, apiKey, davCalls, davMu := newArrTestEnv(t, nil)
	h := srv.Handler()

	// Filter by tmdbId
	rec := doArrReq(t, h, "GET", "/radarr/api/v3/movie?tmdbId=27205", apiKey, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list movies => %d", rec.Code)
	}
	var movies []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &movies); err != nil || len(movies) != 1 {
		t.Fatalf("expected 1 movie for tmdbId=27205, got %d (%s)", len(movies), rec.Body.String())
	}
	if movies[0]["hasFile"] != true {
		t.Fatalf("expected Inception hasFile=true")
	}

	// Add a new movie via Radarr POST /movie
	addRec := doArrReq(t, h, "POST", "/radarr/api/v3/movie", apiKey, map[string]any{
		"title":               "Dune",
		"year":                2021,
		"imdbId":              "tt1160419",
		"tmdbId":              438631,
		"monitored":           true,
		"minimumAvailability": "released",
	})
	if addRec.Code != http.StatusCreated {
		t.Fatalf("add movie => %d: %s", addRec.Code, addRec.Body.String())
	}
	var added map[string]any
	_ = json.Unmarshal(addRec.Body.Bytes(), &added)
	if int(added["tmdbId"].(float64)) != 438631 {
		t.Fatalf("expected tmdbId 438631 preserved, got %v", added["tmdbId"])
	}

	// Delete Inception with deleteFiles=true triggers WebDAV folder DELETE
	incID := int(movies[0]["id"].(float64))
	if dRec := doArrReq(t, h, "DELETE", "/radarr/api/v3/movie/"+strconv.Itoa(incID)+"?deleteFiles=true", apiKey, nil); dRec.Code != http.StatusOK {
		t.Fatalf("delete movie => %d: %s", dRec.Code, dRec.Body.String())
	}
	davMu.Lock()
	joined := strings.Join(*davCalls, "\n")
	davMu.Unlock()
	if !strings.Contains(joined, "DELETE /media/Movies/Inception (2010)") {
		t.Fatalf("expected WebDAV DELETE for movie folder, got:\n%s", joined)
	}
}

func TestArrProwlarrAndBazarrEndToEnd(t *testing.T) {
	srv, apiKey, davCalls, davMu := newArrTestEnv(t, nil)
	h := srv.Handler()

	// Seed two configured indexers so Prowlarr lists & toggles them cleanly.
	_, _ = srv.stateStore.Mutate(func(d *state.Data) error {
		d.CustomIndexers = []state.CustomIndexer{
			{ID: "idx-anime", Name: "Example Anime", Type: "torznab", URL: "https://torznab.example.com/api", Categories: []string{"anime"}, Enabled: true},
			{ID: "idx-movies", Name: "Example Movies", Type: "torznab", URL: "https://movies.example.com/api", Categories: []string{"movie"}, Enabled: true},
		}
		return nil
	})

	// Prowlarr list indexers & toggle one off
	idxRec := doArrReq(t, h, "GET", "/prowlarr/api/v1/indexer", apiKey, nil)
	if idxRec.Code != http.StatusOK {
		t.Fatalf("prowlarr indexers => %d", idxRec.Code)
	}
	var idxs []map[string]any
	if err := json.Unmarshal(idxRec.Body.Bytes(), &idxs); err != nil || len(idxs) != 2 {
		t.Fatalf("expected 2 configured indexers, got %d", len(idxs))
	}
	firstID := int(idxs[0]["id"].(float64))
	updRec := doArrReq(t, h, "PUT", "/prowlarr/api/v1/indexer/"+strconv.Itoa(firstID), apiKey, map[string]any{"enable": false})
	if updRec.Code != http.StatusOK {
		t.Fatalf("toggle indexer => %d: %s", updRec.Code, updRec.Body.String())
	}
	var toggled map[string]any
	_ = json.Unmarshal(updRec.Body.Bytes(), &toggled)
	if toggled["enable"] != false {
		t.Fatalf("expected enable=false after PUT, got %v", toggled["enable"])
	}
	if sRec := doArrReq(t, h, "GET", "/prowlarr/api/v1/indexerstats", apiKey, nil); sRec.Code != http.StatusOK {
		t.Fatalf("indexerstats => %d", sRec.Code)
	}
	if aRec := doArrReq(t, h, "GET", "/prowlarr/api/v1/applications", apiKey, nil); aRec.Code != http.StatusOK {
		t.Fatalf("applications => %d", aRec.Code)
	}

	// Bazarr badges, series, episodes wanted, movies wanted
	bRec := doArrReq(t, h, "GET", "/bazarr/api/badges", apiKey, nil)
	if bRec.Code != http.StatusOK {
		t.Fatalf("bazarr badges => %d", bRec.Code)
	}
	var badges map[string]any
	_ = json.Unmarshal(bRec.Body.Bytes(), &badges)
	// Frieren S01E01 has .en.srt but is missing Romanian -> 1 episode wanted; Inception has no subs -> 1 movie wanted
	if int(badges["episodes"].(float64)) != 1 || int(badges["movies"].(float64)) != 1 {
		t.Fatalf("expected badges episodes=1 movies=1, got %+v", badges)
	}
	if epRec := doArrReq(t, h, "GET", "/bazarr/api/episodes/wanted", apiKey, nil); epRec.Code != http.StatusOK {
		t.Fatalf("bazarr episodes wanted => %d", epRec.Code)
	}
	if mvRec := doArrReq(t, h, "GET", "/bazarr/api/movies/wanted", apiKey, nil); mvRec.Code != http.StatusOK {
		t.Fatalf("bazarr movies wanted => %d", mvRec.Code)
	}
	// Bazarr delete subtitle sidecar via WebDAV
	delSub := doArrReq(t, h, "DELETE", "/bazarr/api/episodes/subtitles?path=/mnt/media/Anime/Frieren/Season%2001/Frieren%20-%20S01E01%20-%20Journey%20WEBDL-1080p.en.srt", apiKey, nil)
	if delSub.Code != http.StatusNoContent {
		t.Fatalf("bazarr delete sub => %d: %s", delSub.Code, delSub.Body.String())
	}
	davMu.Lock()
	joined := strings.Join(*davCalls, "\n")
	davMu.Unlock()
	if !strings.Contains(joined, "DELETE /media/Anime/Frieren/Season 01/Frieren - S01E01 - Journey WEBDL-1080p.en.srt") {
		t.Fatalf("expected WebDAV DELETE for subtitle, got:\n%s", joined)
	}
}

// Keep context import used cleanly for future async command assertions if needed.
var _ = context.Background

func TestArrPhase2AtriumParity(t *testing.T) {
	srv, apiKey, _, _ := newArrTestEnv(t, nil)
	h := srv.Handler()

	// 1. Every read-only Atrium screen endpoint returns 200 (zero 404s)
	readPaths := []string{
		"/sonarr/api/v3/customfilter",
		"/sonarr/api/v3/system/task",
		"/sonarr/api/v3/update",
		"/sonarr/api/v3/log/file",
		"/sonarr/api/v3/qualitydefinition",
		"/sonarr/api/v3/qualityprofile/schema",
		"/sonarr/api/v3/customformat/schema",
		"/sonarr/api/v3/config/ui",
		"/sonarr/api/v3/config/indexer",
		"/sonarr/api/v3/config/downloadclient",
		"/sonarr/api/v3/config/importlist",
		"/sonarr/api/v3/delayprofile",
		"/sonarr/api/v3/releaseprofile",
		"/sonarr/api/v3/importlist",
		"/sonarr/api/v3/remotepathmapping",
		"/sonarr/api/v3/metadata",
		"/sonarr/api/v3/manualimport",
		"/sonarr/api/v3/filesystem?path=/mnt/media",
		"/sonarr/api/v3/parse?title=Frieren+S01E01+1080p+WEB-DL",
		"/sonarr/api/v3/queue/details",
		"/radarr/api/v3/customfilter",
		"/radarr/api/v3/collection",
		"/radarr/api/v3/system/task",
		"/radarr/api/v3/update",
		"/radarr/api/v3/log/file",
		"/radarr/api/v3/qualitydefinition",
		"/radarr/api/v3/config/ui",
		"/radarr/api/v3/filesystem?path=/mnt/media",
		"/radarr/api/v3/parse?title=Inception+(2010)+Bluray-1080p",
		"/radarr/api/v3/queue/details",
		"/prowlarr/api/v1/indexer/categories",
		"/prowlarr/api/v1/indexer/schema",
		"/prowlarr/api/v1/system/task",
		"/prowlarr/api/v1/system/backup",
		"/prowlarr/api/v1/applications/1",
		"/prowlarr/api/v1/notification",
		"/bazarr/api/system/tasks",
		"/bazarr/api/system/backups",
		"/bazarr/api/system/settings",
		"/bazarr/api/episodes/blacklist",
		"/bazarr/api/movies/blacklist",
	}
	for _, p := range readPaths {
		if rec := doArrReq(t, h, "GET", p, apiKey, nil); rec.Code != http.StatusOK {
			t.Fatalf("GET %s => %d: %s", p, rec.Code, rec.Body.String())
		}
	}

	// 2. Torznab XML caps endpoint
	capsRec := doArrReq(t, h, "GET", "/prowlarr/all/api?t=caps", apiKey, nil)
	if capsRec.Code != http.StatusOK || !strings.Contains(capsRec.Body.String(), "<caps>") {
		t.Fatalf("torznab caps => %d: %s", capsRec.Code, capsRec.Body.String())
	}

	// 3. Writable QualityProfile & CustomFormat CRUD
	qpCreate := doArrReq(t, h, "POST", "/sonarr/api/v3/qualityprofile", apiKey, map[string]any{
		"name": "Anime 4K Custom", "cutoff": 18, "minFormatScore": 5,
	})
	if qpCreate.Code != http.StatusCreated {
		t.Fatalf("create qualityprofile => %d: %s", qpCreate.Code, qpCreate.Body.String())
	}
	var qp map[string]any
	_ = json.Unmarshal(qpCreate.Body.Bytes(), &qp)
	qpID := int(qp["id"].(float64))
	if qpUpd := doArrReq(t, h, "PUT", "/sonarr/api/v3/qualityprofile/"+strconv.Itoa(qpID), apiKey, map[string]any{
		"id": qpID, "name": "Anime 4K Renamed", "cutoff": 19,
	}); qpUpd.Code != http.StatusOK {
		t.Fatalf("update qualityprofile => %d", qpUpd.Code)
	}
	if qpDel := doArrReq(t, h, "DELETE", "/sonarr/api/v3/qualityprofile/"+strconv.Itoa(qpID), apiKey, nil); qpDel.Code != http.StatusOK {
		t.Fatalf("delete qualityprofile => %d", qpDel.Code)
	}

	cfCreate := doArrReq(t, h, "POST", "/radarr/api/v3/customformat", apiKey, map[string]any{
		"name": "HDR10",
		"specifications": []map[string]any{{
			"fields": []map[string]any{{"name": "value", "value": `(?i)\bHDR10\b`}},
		}},
	})
	if cfCreate.Code != http.StatusCreated {
		t.Fatalf("create customformat => %d: %s", cfCreate.Code, cfCreate.Body.String())
	}
	var cf map[string]any
	_ = json.Unmarshal(cfCreate.Body.Bytes(), &cf)
	cfID := int(cf["id"].(float64))
	if cfDel := doArrReq(t, h, "DELETE", "/radarr/api/v3/customformat/"+strconv.Itoa(cfID), apiKey, nil); cfDel.Code != http.StatusOK {
		t.Fatalf("delete customformat => %d", cfDel.Code)
	}

	// 4. Writable config updates persist into stateStore
	if rec := doArrReq(t, h, "PUT", "/sonarr/api/v3/config/indexer/1", apiKey, map[string]any{"minimumSeeders": 5}); rec.Code != http.StatusOK {
		t.Fatalf("put config/indexer => %d", rec.Code)
	}
	if srv.stateStore.Snapshot().Scoring.MinSeeders != 5 {
		t.Fatalf("expected MinSeeders=5, got %d", srv.stateStore.Snapshot().Scoring.MinSeeders)
	}

	// 5. Sonarr & Radarr bulk editors
	sList := doArrReq(t, h, "GET", "/sonarr/api/v3/series", apiKey, nil)
	var series []map[string]any
	_ = json.Unmarshal(sList.Body.Bytes(), &series)
	sid := int(series[0]["id"].(float64))
	if ed := doArrReq(t, h, "PUT", "/sonarr/api/v3/series/editor", apiKey, map[string]any{
		"seriesIds": []int{sid}, "monitored": false,
	}); ed.Code != http.StatusOK {
		t.Fatalf("series/editor PUT => %d: %s", ed.Code, ed.Body.String())
	}
	if sp := doArrReq(t, h, "POST", "/sonarr/api/v3/seasonpass", apiKey, map[string]any{
		"series": []map[string]any{{"id": sid, "monitored": true}},
	}); sp.Code != http.StatusAccepted {
		t.Fatalf("seasonpass => %d: %s", sp.Code, sp.Body.String())
	}

	mList := doArrReq(t, h, "GET", "/radarr/api/v3/movie", apiKey, nil)
	var movies []map[string]any
	_ = json.Unmarshal(mList.Body.Bytes(), &movies)
	if _, hasStats := movies[0]["statistics"]; !hasStats {
		t.Fatalf("expected statistics field on RadarrMovie")
	}
	mid := int(movies[0]["id"].(float64))
	if ed := doArrReq(t, h, "PUT", "/radarr/api/v3/movie/editor", apiKey, map[string]any{
		"movieIds": []int{mid}, "monitored": false,
	}); ed.Code != http.StatusOK {
		t.Fatalf("movie/editor PUT => %d: %s", ed.Code, ed.Body.String())
	}

	// 6. Bazarr strict Dart model contract checks (originalFormat is int, episodeTitle present)
	profRec := doArrReq(t, h, "GET", "/bazarr/api/system/languages/profiles", apiKey, nil)
	var profs []map[string]any
	_ = json.Unmarshal(profRec.Body.Bytes(), &profs)
	if _, isNum := profs[0]["originalFormat"].(float64); !isNum {
		t.Fatalf("BazarrLanguageProfile.originalFormat must be numeric int for Atrium, got %T (%v)", profs[0]["originalFormat"], profs[0]["originalFormat"])
	}
	wantedRec := doArrReq(t, h, "GET", "/bazarr/api/episodes/wanted", apiKey, nil)
	var wanted struct {
		Data []map[string]any `json:"data"`
	}
	_ = json.Unmarshal(wantedRec.Body.Bytes(), &wanted)
	if len(wanted.Data) == 0 || wanted.Data[0]["episodeTitle"] == "" {
		t.Fatalf("expected non-empty episodeTitle in Bazarr wanted episodes, got %+v", wanted.Data)
	}
}

func TestArrSeerrEndToEndAndDateNormalization(t *testing.T) {
	// Verify RFC1123 (RSS) and empty dates normalize cleanly for strict Dart DateTime.parse
	if got := arrNormalizeDate("Sun, 06 Dec 2026 04:16:02 -0000"); got != "2026-12-06T04:16:02Z" {
		t.Fatalf("arrNormalizeDate RFC1123 => %v", got)
	}
	if got := arrNormalizeDate(""); got != nil {
		t.Fatalf("arrNormalizeDate empty => %v, want nil", got)
	}
	if got := arrNormalizeDate("not-a-date"); got != nil {
		t.Fatalf("arrNormalizeDate invalid => %v, want nil", got)
	}

	srv, apiKey, _, _ := newArrTestEnv(t, nil)
	h := srv.Handler()

	// Public settings is unauthenticated and advertises cacheImages=true
	pub := doArrReq(t, h, "GET", "/seerr/api/v1/settings/public", "", nil)
	if pub.Code != http.StatusOK || !strings.Contains(pub.Body.String(), `"cacheImages":true`) {
		t.Fatalf("seerr settings/public => %d: %s", pub.Code, pub.Body.String())
	}

	// Authenticated core Seerr endpoints
	for _, ep := range []string{
		"/seerr/api/v1/status",
		"/seerr/api/v1/auth/me",
		"/seerr/api/v1/request",
		"/seerr/api/v1/request/count",
		"/seerr/api/v1/service/radarr",
		"/seerr/api/v1/service/sonarr",
		"/seerr/api/v1/service/radarr/1",
		"/seerr/api/v1/service/sonarr/1",
		"/seerr/api/v1/genres/movie",
		"/seerr/api/v1/genres/tv",
		"/seerr/api/v1/issue",
		"/seerr/api/v1/discover/watchlist",
	} {
		if rec := doArrReq(t, h, "GET", ep, apiKey, nil); rec.Code != http.StatusOK {
			t.Fatalf("GET %s => %d: %s", ep, rec.Code, rec.Body.String())
		}
	}

	// Seed a discovered movie into seerrCache, verify detail + imageproxy + POST /request + DELETE /request
	posterFile := srv.seerrCache.put(seerrMediaEntry{
		ID:        555123,
		MediaType: "movie",
		Kind:      "movie",
		Title:     "Interstellar",
		Year:      2014,
		Overview:  "Space odyssey",
		PosterURL: "https://images.example/interstellar.jpg",
		IMDbID:    "tt0816692",
		Rating:    8.7,
		Status:    "Released",
	})
	det := doArrReq(t, h, "GET", "/seerr/api/v1/movie/555123", apiKey, nil)
	if det.Code != http.StatusOK || !strings.Contains(det.Body.String(), `"Interstellar"`) {
		t.Fatalf("seerr movie detail => %d: %s", det.Code, det.Body.String())
	}
	// Both /seerr/imageproxy and root /imageproxy redirect 302 to PosterURL without auth
	for _, imgURL := range []string{
		"/seerr/imageproxy/tmdb/t/p/w342/" + posterFile,
		"/imageproxy/tmdb/t/p/w342/" + posterFile,
	} {
		imgRec := doArrReq(t, h, "GET", imgURL, "", nil)
		if imgRec.Code != http.StatusFound || imgRec.Header().Get("Location") != "https://images.example/interstellar.jpg" {
			t.Fatalf("GET %s => %d loc=%q", imgURL, imgRec.Code, imgRec.Header().Get("Location"))
		}
	}

	reqCreate := doArrReq(t, h, "POST", "/seerr/api/v1/request", apiKey, map[string]any{
		"mediaType": "movie",
		"mediaId":   555123,
	})
	if reqCreate.Code != http.StatusCreated {
		t.Fatalf("seerr POST /request movie => %d: %s", reqCreate.Code, reqCreate.Body.String())
	}
	var created map[string]any
	_ = json.Unmarshal(reqCreate.Body.Bytes(), &created)
	reqID := int(created["id"].(float64))
	if delRec := doArrReq(t, h, "DELETE", "/seerr/api/v1/request/"+strconv.Itoa(reqID), apiKey, nil); delRec.Code != http.StatusNoContent {
		t.Fatalf("seerr DELETE /request => %d", delRec.Code)
	}

	// Seed a discovered TV show and verify POST /request adds it to watchlist
	srv.seerrCache.put(seerrMediaEntry{
		ID:        60099999,
		MediaType: "tv",
		Kind:      "anime",
		Title:     "Dandadan",
		Year:      2024,
		AniListID: 99999,
		Status:    "Returning Series",
	})
	tvReq := doArrReq(t, h, "POST", "/seerr/api/v1/request", apiKey, map[string]any{
		"mediaType": "tv",
		"mediaId":   60099999,
	})
	if tvReq.Code != http.StatusCreated {
		t.Fatalf("seerr POST /request tv => %d: %s", tvReq.Code, tvReq.Body.String())
	}
}
