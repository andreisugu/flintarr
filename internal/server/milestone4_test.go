package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/andreisugu/flintarr/internal/library"
)

func TestScoringPresetsEndpoints(t *testing.T) {
	srv, _ := newMilestone3TestServer(t)
	h := srv.Handler()

	// 1. GET /api/scoring/presets returns all 5 built-in presets.
	listRec := httptest.NewRecorder()
	h.ServeHTTP(listRec, httptest.NewRequest(http.MethodGet, "/api/scoring/presets", nil))
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/scoring/presets failed: %d", listRec.Code)
	}
	var listResp struct {
		Presets []struct {
			ID string `json:"id"`
		} `json:"presets"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode presets: %v", err)
	}
	if len(listResp.Presets) != 5 {
		t.Fatalf("expected 5 built-in presets, got %d", len(listResp.Presets))
	}

	// 2. Apply compact-1080p-hevc preset and verify profile + custom formats added.
	applyRec := httptest.NewRecorder()
	h.ServeHTTP(applyRec, httptest.NewRequest(http.MethodPost, "/api/scoring/presets/compact-1080p-hevc/apply", nil))
	if applyRec.Code != http.StatusOK {
		t.Fatalf("POST apply preset failed: %d %s", applyRec.Code, applyRec.Body.String())
	}
	if !strings.Contains(applyRec.Body.String(), `"cf-remux-penalty"`) {
		t.Fatalf("expected cf-remux-penalty format to be merged: %s", applyRec.Body.String())
	}

	// 3. Unknown preset returns 404.
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, httptest.NewRequest(http.MethodPost, "/api/scoring/presets/nonexistent/apply", nil))
	if badRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown preset, got %d", badRec.Code)
	}
}

func TestImportListsSettingsAndSync(t *testing.T) {
	feedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		switch r.URL.Path {
		case "/movies.xml":
			_, _ = w.Write([]byte(`<?xml version="1.0"?>
<rss version="2.0"><channel>
  <item><title>Arrival (2016)</title><link>https://example.invalid/title/tt2543164/</link></item>
  <item><title>Ex Machina, 2014</title><link>https://example.invalid/title/tt0470752/</link></item>
</channel></rss>`))
		case "/shows.xml":
			_, _ = w.Write([]byte(`<?xml version="1.0"?>
<rss version="2.0"><channel>
  <item><title>Severance (2022)</title><link>https://example.invalid/show/severance</link></item>
</channel></rss>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer feedSrv.Close()

	srv, _ := newMilestone3TestServer(t)
	h := srv.Handler()

	// 1. Reject invalid list type.
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"import_lists":[{"type":"bad_type","url":"https://example.invalid"}]}`)))
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid import_list type, got %d", badRec.Code)
	}

	// 2. Save RSS movies + RSS shows lists AND a Newznab custom indexer.
	putBody, _ := json.Marshal(map[string]any{
		"custom_indexers": []map[string]any{
			{"name": "My Usenet", "type": "newznab", "url": "https://nzb.example.invalid/api", "enabled": true},
		},
		"import_lists": []map[string]any{
			{"name": "Movie RSS", "type": "rss_movies", "url": feedSrv.URL + "/movies.xml", "quality": "1080p", "auto_monitor": true, "enabled": true},
			{"name": "Shows RSS", "type": "rss_shows", "url": feedSrv.URL + "/shows.xml", "quality": "1080p", "auto_monitor": true, "enabled": true},
		},
	})
	putRec := httptest.NewRecorder()
	h.ServeHTTP(putRec, httptest.NewRequest(http.MethodPut, "/api/settings", bytes.NewReader(putBody)))
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings failed: %d %s", putRec.Code, putRec.Body.String())
	}
	if !strings.Contains(putRec.Body.String(), `"import_lists"`) {
		t.Fatalf("expected import_lists in response: %s", putRec.Body.String())
	}
	snap := srv.stateStore.Snapshot()
	if len(snap.CustomIndexers) != 1 || snap.CustomIndexers[0].Type != "newznab" {
		t.Fatalf("expected newznab custom indexer persisted, got %+v", snap.CustomIndexers)
	}

	// 3. First sync adds 2 movies + 1 show.
	syncRec := httptest.NewRecorder()
	h.ServeHTTP(syncRec, httptest.NewRequest(http.MethodPost, "/api/lists/sync", strings.NewReader(`{}`)))
	if syncRec.Code != http.StatusOK {
		t.Fatalf("POST /api/lists/sync failed: %d %s", syncRec.Code, syncRec.Body.String())
	}
	var syncResp struct {
		OK      bool     `json:"ok"`
		Added   int      `json:"added"`
		Skipped int      `json:"skipped"`
		Errors  []string `json:"errors"`
	}
	if err := json.Unmarshal(syncRec.Body.Bytes(), &syncResp); err != nil {
		t.Fatalf("decode sync resp: %v", err)
	}
	if !syncResp.OK || syncResp.Added != 3 || syncResp.Skipped != 0 {
		t.Fatalf("expected ok=true added=3 skipped=0, got %+v", syncResp)
	}
	movies := srv.stateStore.MediaItemsByType(library.TypeMovie)
	if len(movies) != 2 {
		t.Fatalf("expected 2 imported movies, got %d", len(movies))
	}
	wl, _ := srv.store.Load()
	if len(wl.Shows) != 1 || wl.Shows[0].Title != "Severance" {
		t.Fatalf("expected 1 imported show (Severance), got %+v", wl.Shows)
	}

	// 4. Second sync is idempotent (adds 0, skips 3).
	syncRec2 := httptest.NewRecorder()
	h.ServeHTTP(syncRec2, httptest.NewRequest(http.MethodPost, "/api/lists/sync", strings.NewReader(`{}`)))
	_ = json.Unmarshal(syncRec2.Body.Bytes(), &syncResp)
	if syncResp.Added != 0 || syncResp.Skipped != 3 {
		t.Fatalf("expected idempotent second sync (added=0 skipped=3), got %+v", syncResp)
	}
}

func TestFetchTorrentOrMagnetAcceptsNZB(t *testing.T) {
	nzbBody := `<?xml version="1.0" encoding="UTF-8"?><nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"><file subject="Sample"/></nzb>`
	nzbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-nzb")
		_, _ = w.Write([]byte(nzbBody))
	}))
	defer nzbSrv.Close()

	magnet, payload, filename, err := fetchTorrentOrMagnet(context.Background(), nzbSrv.URL+"/getnzb/Sample.Release.nzb?apikey=secret123")
	if err != nil {
		t.Fatalf("expected NZB fetch to succeed, got %v", err)
	}
	if magnet != "" {
		t.Fatalf("expected empty magnet for NZB, got %q", magnet)
	}
	if string(payload) != nzbBody {
		t.Fatalf("unexpected NZB payload: %q", string(payload))
	}
	if filename != "Sample.Release.nzb" {
		t.Fatalf("expected Sample.Release.nzb filename, got %q", filename)
	}
}
