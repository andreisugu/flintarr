package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/andreisugu/flintarr/internal/metadata"
	"github.com/andreisugu/flintarr/internal/state"
	"github.com/andreisugu/flintarr/internal/watchlist"
)

func newMilestone3TestServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	mediaRoot := filepath.Join(dir, "media")
	for _, sub := range []string{"Anime", "Shows", "Movies", "Books", "Comics", "Music"} {
		if err := os.MkdirAll(filepath.Join(mediaRoot, sub), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", sub, err)
		}
	}
	wlPath := filepath.Join(dir, "watchlist.yml")
	if err := os.WriteFile(wlPath, []byte("anime_feeds:\n  - https://example.invalid/anime.xml\nshow_feeds:\n  - https://example.invalid/shows.xml\nanime: []\nshows: []\n"), 0o600); err != nil {
		t.Fatalf("write watchlist: %v", err)
	}
	st := state.NewStore(filepath.Join(dir, "state.json"))
	srv := New(Dependencies{
		Store:          watchlist.NewStore(wlPath, mediaRoot, nil, nil),
		StateStore:     st,
		Meta:           metadata.NewManager(filepath.Join(dir, "cache.json"), mediaRoot),
		MediaMountRoot: mediaRoot,
		APIKey:         "test-m3-apikey",
	})
	return srv, mediaRoot
}

func TestMediaServersSettingsTestBackupAndRefresh(t *testing.T) {
	var (
		gotInfoToken    atomic.Value
		gotRefreshToken atomic.Value
		gotRefreshPath  atomic.Value
		disabledCalls   atomic.Int32
	)
	jf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/System/Info":
			gotInfoToken.Store(r.Header.Get("X-Emby-Token"))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ServerName":"TestJF"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/Library/Media/Updated":
			gotRefreshToken.Store(r.Header.Get("X-Emby-Token"))
			var body struct {
				Updates []struct {
					Path string `json:"Path"`
				} `json:"Updates"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if len(body.Updates) > 0 {
				gotRefreshPath.Store(body.Updates[0].Path)
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer jf.Close()

	disabledSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		disabledCalls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer disabledSrv.Close()

	srv, _ := newMilestone3TestServer(t)
	h := srv.Handler()

	// 1. Reject invalid media server type.
	badRec := httptest.NewRecorder()
	badReq := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"media_servers":[{"name":"Bad","type":"kodi","url":"http://127.0.0.1:8080","enabled":true}]}`))
	h.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported media server type, got %d: %s", badRec.Code, badRec.Body.String())
	}

	// 2. Save enabled Jellyfin + disabled Plex server.
	putBody, _ := json.Marshal(map[string]any{
		"media_servers": []map[string]any{
			{
				"name":    "Living Room Jellyfin",
				"type":    "jellyfin",
				"url":     jf.URL + "/",
				"api_key": "super-secret-jf-token",
				"enabled": true,
			},
			{
				"name":    "Disabled Plex",
				"type":    "plex",
				"url":     disabledSrv.URL,
				"api_key": "plex-secret",
				"enabled": false,
			},
		},
	})
	putRec := httptest.NewRecorder()
	h.ServeHTTP(putRec, httptest.NewRequest(http.MethodPut, "/api/settings", bytes.NewReader(putBody)))
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings failed: %d %s", putRec.Code, putRec.Body.String())
	}
	if strings.Contains(putRec.Body.String(), "super-secret-jf-token") {
		t.Fatalf("PUT /api/settings leaked raw media server api_key")
	}

	// 3. GET /api/settings never leaks raw api_key and sets api_key_configured.
	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /api/settings failed: %d", getRec.Code)
	}
	if strings.Contains(getRec.Body.String(), "super-secret-jf-token") || strings.Contains(getRec.Body.String(), "plex-secret") {
		t.Fatalf("GET /api/settings leaked media server API key")
	}
	var cfgResp struct {
		MediaServers []struct {
			ID               string `json:"id"`
			Name             string `json:"name"`
			Type             string `json:"type"`
			URL              string `json:"url"`
			APIKeyConfigured bool   `json:"api_key_configured"`
			Enabled          bool   `json:"enabled"`
		} `json:"media_servers"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &cfgResp); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if len(cfgResp.MediaServers) != 2 || !cfgResp.MediaServers[0].APIKeyConfigured {
		t.Fatalf("unexpected media_servers view: %+v", cfgResp.MediaServers)
	}
	jfID := cfgResp.MediaServers[0].ID

	// 4. POST /api/media-servers/test uses stored API key when omitted.
	testBody, _ := json.Marshal(map[string]any{
		"id":   jfID,
		"type": "jellyfin",
		"url":  jf.URL,
	})
	testRec := httptest.NewRecorder()
	h.ServeHTTP(testRec, httptest.NewRequest(http.MethodPost, "/api/media-servers/test", bytes.NewReader(testBody)))
	if testRec.Code != http.StatusOK {
		t.Fatalf("POST /api/media-servers/test failed: %d %s", testRec.Code, testRec.Body.String())
	}
	var testResp struct {
		OK bool `json:"ok"`
	}
	_ = json.Unmarshal(testRec.Body.Bytes(), &testResp)
	if !testResp.OK {
		t.Fatalf("expected media server test ok=true, got %s", testRec.Body.String())
	}
	if got, _ := gotInfoToken.Load().(string); got != "super-secret-jf-token" {
		t.Fatalf("expected stored token sent to Jellyfin /System/Info, got %q", got)
	}

	// 5. triggerRescanWithPath fires item-scoped refresh on enabled servers only.
	srv.triggerRescanWithPath("/media/Movies/Sample (2024)")
	if got, _ := gotRefreshToken.Load().(string); got != "super-secret-jf-token" {
		t.Fatalf("expected refresh token, got %q", got)
	}
	if got, _ := gotRefreshPath.Load().(string); got != "/media/Movies/Sample (2024)" {
		t.Fatalf("expected item-scoped path, got %q", got)
	}
	if disabledCalls.Load() != 0 {
		t.Fatalf("disabled media server should not be called, got %d calls", disabledCalls.Load())
	}

	// 6. Backup redacts API key and restore preserves existing secret.
	bkRec := httptest.NewRecorder()
	h.ServeHTTP(bkRec, httptest.NewRequest(http.MethodGet, "/api/backup", nil))
	if bkRec.Code != http.StatusOK {
		t.Fatalf("GET /api/backup failed: %d", bkRec.Code)
	}
	if strings.Contains(bkRec.Body.String(), "super-secret-jf-token") {
		t.Fatalf("GET /api/backup leaked media server API key")
	}
	if !strings.Contains(bkRec.Body.String(), "[REDACTED]") {
		t.Fatalf("GET /api/backup expected [REDACTED] marker")
	}
	restRec := httptest.NewRecorder()
	h.ServeHTTP(restRec, httptest.NewRequest(http.MethodPost, "/api/backup/restore", bytes.NewReader(bkRec.Body.Bytes())))
	if restRec.Code != http.StatusOK {
		t.Fatalf("POST /api/backup/restore failed: %d %s", restRec.Code, restRec.Body.String())
	}
	snap := srv.stateStore.Snapshot()
	if len(snap.MediaServers) != 2 || snap.MediaServers[0].APIKey != "super-secret-jf-token" {
		t.Fatalf("restore failed to preserve redacted media server API key: %+v", snap.MediaServers)
	}
}

func TestMultiTypeLibraryAndRootFolders(t *testing.T) {
	srv, _ := newMilestone3TestServer(t)
	h := srv.Handler()

	// Create a secondary root folder on disk with a Book file inside Books/<Folder>/.
	altRoot := filepath.Join(t.TempDir(), "nas-secondary")
	bookDir := filepath.Join(altRoot, "Books", "Dune (1965)")
	if err := os.MkdirAll(bookDir, 0o755); err != nil {
		t.Fatalf("mkdir alt book dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(bookDir, "Dune.epub"), []byte("epub-bytes"), 0o644); err != nil {
		t.Fatalf("write epub: %v", err)
	}
	altMoviesRoot := filepath.Join(t.TempDir(), "nas-movies-4k")
	if err := os.MkdirAll(altMoviesRoot, 0o755); err != nil {
		t.Fatalf("mkdir alt movies dir: %v", err)
	}

	// 1. GET /api/library/types includes book, comic, movie, music.
	typesRec := httptest.NewRecorder()
	h.ServeHTTP(typesRec, httptest.NewRequest(http.MethodGet, "/api/library/types", nil))
	if typesRec.Code != http.StatusOK {
		t.Fatalf("GET /api/library/types failed: %d", typesRec.Code)
	}
	for _, want := range []string{`"book"`, `"comic"`, `"movie"`, `"music"`} {
		if !strings.Contains(typesRec.Body.String(), want) {
			t.Fatalf("GET /api/library/types missing %s: %s", want, typesRec.Body.String())
		}
	}

	// 2. Reject invalid relative root folder in PUT /api/settings.
	badRfRec := httptest.NewRecorder()
	h.ServeHTTP(badRfRec, httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"root_folders":[{"path":"../escape","label":"Bad"}]}`)))
	if badRfRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for traversal root_folder, got %d", badRfRec.Code)
	}

	// 3. Save valid root folders for book and movie.
	rfBody, _ := json.Marshal(map[string]any{
		"root_folders": []map[string]any{
			{"path": altRoot, "label": "Books NAS", "media_type": "book"},
			{"path": altMoviesRoot, "label": "4K Movies", "media_type": "movie"},
		},
	})
	rfRec := httptest.NewRecorder()
	h.ServeHTTP(rfRec, httptest.NewRequest(http.MethodPut, "/api/settings", bytes.NewReader(rfBody)))
	if rfRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings root_folders failed: %d %s", rfRec.Code, rfRec.Body.String())
	}

	// 4. Add a book with root_path pointing at altRoot and verify disk scan & download_dir.
	addBody, _ := json.Marshal(map[string]any{
		"title":     "Dune",
		"year":      1965,
		"monitored": true,
		"root_path": altRoot,
	})
	addRec := httptest.NewRecorder()
	h.ServeHTTP(addRec, httptest.NewRequest(http.MethodPost, "/api/library/book", bytes.NewReader(addBody)))
	if addRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/library/book failed: %d %s", addRec.Code, addRec.Body.String())
	}

	listRec := httptest.NewRecorder()
	h.ServeHTTP(listRec, httptest.NewRequest(http.MethodGet, "/api/library/book", nil))
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/library/book failed: %d", listRec.Code)
	}
	var listResp struct {
		Items []LibraryItemView `json:"items"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode book list: %v", err)
	}
	if len(listResp.Items) != 1 {
		t.Fatalf("expected 1 book, got %d", len(listResp.Items))
	}
	got := listResp.Items[0]
	if !got.OnDisk || len(got.Files) != 1 || got.Files[0].Filename != "Dune.epub" {
		t.Fatalf("expected Dune.epub detected from altRoot, got on_disk=%v files=%+v", got.OnDisk, got.Files)
	}
	if got.RootPath != altRoot {
		t.Fatalf("expected root_path=%q, got %q", altRoot, got.RootPath)
	}
	if !strings.HasPrefix(got.DownloadDir, altRoot+"/Books/") {
		t.Fatalf("expected download_dir under altRoot/Books, got %q", got.DownloadDir)
	}

	// 5. Radarr /radarr/api/v3/rootfolder exposes movie root folder (and excludes book-only root).
	radReq := httptest.NewRequest(http.MethodGet, "/radarr/api/v3/rootfolder", nil)
	radReq.Header.Set("X-Api-Key", "test-m3-apikey")
	radRec := httptest.NewRecorder()
	h.ServeHTTP(radRec, radReq)
	if radRec.Code != http.StatusOK {
		t.Fatalf("GET /radarr/api/v3/rootfolder failed: %d %s", radRec.Code, radRec.Body.String())
	}
	if !strings.Contains(radRec.Body.String(), altMoviesRoot) {
		t.Fatalf("expected Radarr rootfolder to include %q, got %s", altMoviesRoot, radRec.Body.String())
	}
	if strings.Contains(radRec.Body.String(), altRoot) {
		t.Fatalf("expected Radarr rootfolder to exclude book-only root %q, got %s", altRoot, radRec.Body.String())
	}
}
