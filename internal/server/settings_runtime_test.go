package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andreisugu/flintarr/internal/watchlist"
)

func TestRuntimeSettingsProfilesNamingSearchAndUIPrefs(t *testing.T) {
	srv, mediaRoot := newMilestone3TestServer(t)
	h := srv.Handler()

	// 1. Live naming preview endpoint.
	prevBody := `{"use_season_folders":false,"episode_format":"{Series Title} S{Season:00}E{Episode:00}","include_episode_title":false,"include_quality_title":false,"movie_folder_format":"{Movie Title} ({Year})","movie_file_format":"{Movie Title} ({Year})"}`
	prevRec := httptest.NewRecorder()
	h.ServeHTTP(prevRec, httptest.NewRequest(http.MethodPost, "/api/naming/preview", strings.NewReader(prevBody)))
	if prevRec.Code != http.StatusOK {
		t.Fatalf("POST /api/naming/preview failed: %d %s", prevRec.Code, prevRec.Body.String())
	}
	if !strings.Contains(prevRec.Body.String(), `"Frieren Beyond Journey's End S01E01.mkv"`) {
		t.Fatalf("unexpected naming preview: %s", prevRec.Body.String())
	}

	// 2. Save custom profile CRUD, search_prefs, naming, ui_prefs, and general_config.
	putPayload := map[string]any{
		"profiles": []map[string]any{
			{
				"id":               "custom-compact",
				"name":             "Custom Compact 1080p",
				"target_quality":   "1080p",
				"upgrade_cutoff":   "1080p",
				"min_seeders":      2,
				"min_score":        20,
				"must_contain":     []string{"1080p"},
				"must_not_contain": []string{"CAM"},
				"score_overrides":  map[string]int{"cf-hevc": 95},
			},
		},
		"search_prefs": map[string]any{
			"episode_min_mb":     120,
			"episode_compact_mb": 900,
			"episode_large_mb":   1400,
			"episode_bloated_mb": 2200,
			"movie_max_gb":       8,
			"must_contain":       []string{},
			"must_not_contain":   []string{"HARDCODED"},
		},
		"naming": map[string]any{
			"use_season_folders":    false,
			"season_folder_format":  "Season {Season:00}",
			"episode_format":        "{Series Title} S{Season:00}E{Episode:00}",
			"include_episode_title": false,
			"include_quality_title": false,
			"movie_folder_format":   "{Movie Title} ({Year})",
			"movie_file_format":     "{Movie Title} ({Year})",
		},
		"ui_prefs": map[string]any{
			"default_route":       "movies",
			"calendar_week_start": "sunday",
			"time_format":         "12h",
			"enabled_libraries":   []string{"movies"},
		},
		"general_config": map[string]any{
			"subtitle_langs":        "eng,spa",
			"wanted_cooldown_hours": 6,
		},
	}
	rawPut, _ := json.Marshal(putPayload)
	putRec := httptest.NewRecorder()
	h.ServeHTTP(putRec, httptest.NewRequest(http.MethodPut, "/api/settings", bytes.NewReader(rawPut)))
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings failed: %d %s", putRec.Code, putRec.Body.String())
	}

	// 3. Verify GET /api/health exposes ui_prefs.
	hlRec := httptest.NewRecorder()
	h.ServeHTTP(hlRec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if hlRec.Code != http.StatusOK {
		t.Fatalf("GET /api/health failed: %d", hlRec.Code)
	}
	if !strings.Contains(hlRec.Body.String(), `"calendar_week_start":"sunday"`) || !strings.Contains(hlRec.Body.String(), `"default_route":"movies"`) {
		t.Fatalf("GET /api/health missing updated ui_prefs: %s", hlRec.Body.String())
	}

	// 4. Verify buildRenamePlan honors the saved custom naming config (flat, no Season 01 folder).
	showDir := filepath.Join(mediaRoot, "Shows", "Severance")
	if err := os.MkdirAll(showDir, 0o755); err != nil {
		t.Fatalf("mkdir show: %v", err)
	}
	if err := os.WriteFile(filepath.Join(showDir, "Severance.S01E01.1080p.WEB-DL.mkv"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write ep: %v", err)
	}
	plan := srv.buildRenamePlan(context.Background(), watchlist.Series{
		ID:     "shows-severance",
		Kind:   watchlist.KindShows,
		Title:  "Severance",
		Folder: "Severance",
	}, nil)
	if len(plan) != 1 || plan[0].NewRelPath != "Severance S01E01.mkv" {
		t.Fatalf("expected custom flat rename plan 'Severance S01E01.mkv', got %+v", plan)
	}
}

func TestHotReloadDownloaderStorageBackupAndYAMLImport(t *testing.T) {
	sabSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("apikey") != "sab-secret-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Query().Get("mode") {
		case "version":
			_, _ = w.Write([]byte(`{"version":"4.3.2"}`))
		case "queue":
			_, _ = w.Write([]byte(`{"queue":{"speedlimit":"100","kbpersec":"0","slots":[]}}`))
		default:
			_, _ = w.Write([]byte(`{"status":true}`))
		}
	}))
	defer sabSrv.Close()

	srv, _ := newMilestone3TestServer(t)
	h := srv.Handler()

	// 1. Test downloader before saving.
	testBody, _ := json.Marshal(map[string]any{
		"backend": "sabnzbd",
		"url":     sabSrv.URL,
		"api_key": "sab-secret-key",
	})
	testRec := httptest.NewRecorder()
	h.ServeHTTP(testRec, httptest.NewRequest(http.MethodPost, "/api/downloader/test", bytes.NewReader(testBody)))
	if testRec.Code != http.StatusOK || !strings.Contains(testRec.Body.String(), `"ok":true`) {
		t.Fatalf("POST /api/downloader/test failed: %d %s", testRec.Code, testRec.Body.String())
	}

	// 2. Save downloader_config + storage_config and verify instant hot-reload without restart.
	saveBody, _ := json.Marshal(map[string]any{
		"downloader_config": map[string]any{
			"enabled":    true,
			"backend":    "sabnzbd",
			"url":        sabSrv.URL,
			"api_key":    "sab-secret-key",
			"web_ui_url": "http://127.0.0.1:8080/",
		},
		"storage_config": map[string]any{
			"enabled":       true,
			"mode":          "local",
			"use_hardlinks": true,
		},
	})
	saveRec := httptest.NewRecorder()
	h.ServeHTTP(saveRec, httptest.NewRequest(http.MethodPut, "/api/settings", bytes.NewReader(saveBody)))
	if saveRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings hot-reload failed: %d %s", saveRec.Code, saveRec.Body.String())
	}
	if strings.Contains(saveRec.Body.String(), "sab-secret-key") {
		t.Fatalf("PUT /api/settings leaked downloader api_key")
	}
	if srv.downloaderName() != "sabnzbd" || srv.storageName() != "local" || !srv.storageHardlinks() {
		t.Fatalf("hot-reload did not swap live clients: dl=%q storage=%q hardlinks=%v", srv.downloaderName(), srv.storageName(), srv.storageHardlinks())
	}

	// 3. Test storage endpoint on local mode.
	stTestRec := httptest.NewRecorder()
	h.ServeHTTP(stTestRec, httptest.NewRequest(http.MethodPost, "/api/storage/test", strings.NewReader(`{"mode":"local","use_hardlinks":true}`)))
	if stTestRec.Code != http.StatusOK || !strings.Contains(stTestRec.Body.String(), `"ok":true`) {
		t.Fatalf("POST /api/storage/test failed: %d %s", stTestRec.Code, stTestRec.Body.String())
	}

	// 4. Backup redacts downloader API key and restore preserves it.
	bkRec := httptest.NewRecorder()
	h.ServeHTTP(bkRec, httptest.NewRequest(http.MethodGet, "/api/backup", nil))
	if strings.Contains(bkRec.Body.String(), "sab-secret-key") {
		t.Fatalf("GET /api/backup leaked downloader api_key")
	}
	restRec := httptest.NewRecorder()
	h.ServeHTTP(restRec, httptest.NewRequest(http.MethodPost, "/api/backup/restore", bytes.NewReader(bkRec.Body.Bytes())))
	if restRec.Code != http.StatusOK {
		t.Fatalf("POST /api/backup/restore failed: %d %s", restRec.Code, restRec.Body.String())
	}
	if srv.stateStore.Snapshot().Downloader.APIKey != "sab-secret-key" {
		t.Fatalf("restore failed to preserve downloader api_key")
	}

	// 5. Disable downloader override -> cleanly reverts to base (none).
	disRec := httptest.NewRecorder()
	h.ServeHTTP(disRec, httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"downloader_config":{"enabled":false}}`)))
	if disRec.Code != http.StatusOK || srv.downloaderName() != "none" {
		t.Fatalf("expected disabling override to revert downloader to none, got %d %q", disRec.Code, srv.downloaderName())
	}

	// 6. Import indexers YAML snippet via POST /api/indexers/import-yaml.
	yamlBody, _ := json.Marshal(map[string]any{
		"yaml": "indexers:\n  - id: sample-tz\n    name: Sample Torznab\n    type: torznab\n    url: https://indexer.example.invalid/api\n    api_key: idx-secret\n    categories: [movie, shows]\n",
	})
	impRec := httptest.NewRecorder()
	h.ServeHTTP(impRec, httptest.NewRequest(http.MethodPost, "/api/indexers/import-yaml", bytes.NewReader(yamlBody)))
	if impRec.Code != http.StatusOK || !strings.Contains(impRec.Body.String(), `"imported":1`) {
		t.Fatalf("POST /api/indexers/import-yaml failed: %d %s", impRec.Code, impRec.Body.String())
	}
	if len(srv.stateStore.Snapshot().CustomIndexers) != 1 || srv.stateStore.Snapshot().CustomIndexers[0].APIKey != "idx-secret" {
		t.Fatalf("expected imported custom indexer persisted, got %+v", srv.stateStore.Snapshot().CustomIndexers)
	}
}
