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

	"github.com/andreisugu/flintarr/internal/metadata"
	"github.com/andreisugu/flintarr/internal/search"
	"github.com/andreisugu/flintarr/internal/state"
	"github.com/andreisugu/flintarr/internal/transmission"
	"github.com/andreisugu/flintarr/internal/watchlist"
)

type spyDownloader struct {
	name          string
	lastAddURL    string
	lastAddDir    string
	lastBytesName string
	lastBytes     []byte
}

func (d *spyDownloader) Name() string                         { return d.name }
func (d *spyDownloader) Ping(context.Context) (string, error) { return "spy 1.0", nil }
func (d *spyDownloader) GetSpeedState(context.Context) (transmission.SpeedState, error) {
	return transmission.SpeedState{}, nil
}
func (d *spyDownloader) SetAltSpeed(context.Context, bool) error              { return nil }
func (d *spyDownloader) List(context.Context) ([]transmission.Torrent, error) { return nil, nil }
func (d *spyDownloader) Get(context.Context, int) (*transmission.Torrent, error) {
	return nil, nil
}
func (d *spyDownloader) Action(context.Context, int, string) error { return nil }
func (d *spyDownloader) Add(_ context.Context, u, dir string, _ bool) (transmission.AddResult, error) {
	d.lastAddURL = u
	d.lastAddDir = dir
	return transmission.AddResult{ID: 1, Name: "from-url", Hash: "aaaa"}, nil
}
func (d *spyDownloader) AddTorrentBytes(_ context.Context, filename string, b []byte, dir string, _ bool) (transmission.AddResult, error) {
	d.lastBytesName = filename
	d.lastBytes = append([]byte(nil), b...)
	d.lastAddDir = dir
	return transmission.AddResult{ID: 2, Name: filename, Hash: "bbbb"}, nil
}

func TestDoGrabPrivateTorrentBytesAndMagnetRedirect(t *testing.T) {
	tmp := t.TempDir()
	mediaRoot := filepath.Join(tmp, "media")
	if err := os.MkdirAll(filepath.Join(mediaRoot, "Movies"), 0o755); err != nil {
		t.Fatal(err)
	}
	wlPath := filepath.Join(tmp, "watchlist.yml")
	_ = os.WriteFile(wlPath, []byte("anime: []\nshows: []\n"), 0o644)

	rawTorrent := []byte("d8:announce25:https://priv.tracker/ann4:infod4:name10:Dune.2021.ee")
	wantMagnet := "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=Redirected"

	trackerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download/dune.torrent":
			w.Header().Set("Content-Type", "application/x-bittorrent")
			_, _ = w.Write(rawTorrent)
		case "/download/redirect":
			http.Redirect(w, r, wantMagnet, http.StatusFound)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer trackerSrv.Close()

	spy := &spyDownloader{name: "qbittorrent"}
	srv := New(Dependencies{
		Store:          watchlist.NewStore(wlPath, mediaRoot, nil, nil),
		StateStore:     state.NewStore(filepath.Join(tmp, "state.json")),
		Meta:           metadata.NewManager(filepath.Join(tmp, "cache.json"), mediaRoot),
		Downloader:     spy,
		MediaMountRoot: mediaRoot,
	})

	// 1. Private .torrent HTTP download URL -> fetched server-side & uploaded via AddTorrentBytes.
	res, _, status, err := srv.doGrab(context.Background(), grabReq{
		URL:        trackerSrv.URL + "/download/dune.torrent?apikey=supersecret123",
		MovieTitle: "Dune (2021)",
		Label:      "Dune 2021",
	})
	if err != nil || status != http.StatusOK {
		t.Fatalf("doGrab .torrent failed: status=%d err=%v", status, err)
	}
	if res.ID != 2 || string(spy.lastBytes) != string(rawTorrent) || spy.lastBytesName != "dune.torrent" {
		t.Fatalf("expected AddTorrentBytes upload, got res=%+v name=%q bytes=%q", res, spy.lastBytesName, spy.lastBytes)
	}

	// 2. HTTP -> magnet: 302 redirect -> intercepted & forwarded to Add(magnet).
	res2, _, status2, err := srv.doGrab(context.Background(), grabReq{
		URL:        trackerSrv.URL + "/download/redirect?apikey=supersecret123",
		MovieTitle: "Dune (2021)",
	})
	if err != nil || status2 != http.StatusOK {
		t.Fatalf("doGrab magnet redirect failed: status=%d err=%v", status2, err)
	}
	if res2.ID != 1 || spy.lastAddURL != wantMagnet {
		t.Fatalf("expected magnet redirect to Add(), got res=%+v url=%q", res2, spy.lastAddURL)
	}

	// 3. Error on failed private .torrent fetch MUST redact apikey!
	_, _, _, err = srv.doGrab(context.Background(), grabReq{
		URL:        trackerSrv.URL + "/download/missing?apikey=supersecret123",
		MovieTitle: "Dune (2021)",
	})
	if err == nil {
		t.Fatal("expected error for 404 .torrent URL")
	}
	if strings.Contains(err.Error(), "supersecret123") {
		t.Fatalf("tracker API key leaked in grab error: %v", err)
	}
}

func TestCustomTorznabSettingsBackupRedactionAndCapsEndpoint(t *testing.T) {
	tmp := t.TempDir()
	wlPath := filepath.Join(tmp, "watchlist.yml")
	_ = os.WriteFile(wlPath, []byte("anime: []\nshows: []\n"), 0o644)

	capsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") != "caps" || r.URL.Query().Get("apikey") != "tracker-key-abc" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`<caps><searching><search available="yes"/><movie-search available="yes"/></searching><categories><category id="2000" name="Movies"/></categories></caps>`))
	}))
	defer capsSrv.Close()

	stStore := state.NewStore(filepath.Join(tmp, "state.json"))
	srv := New(Dependencies{
		Store:          watchlist.NewStore(wlPath, tmp, nil, nil),
		StateStore:     stStore,
		Meta:           metadata.NewManager(filepath.Join(tmp, "cache.json"), tmp),
		Searcher:       search.New(),
		MediaMountRoot: tmp,
	})

	// 1. Save a custom Torznab indexer via PUT /api/settings.
	putBody := `{"custom_indexers":[{"id":"priv-1","name":"My Tracker","url":"` + capsSrv.URL + `/api","api_key":"tracker-key-abc","categories":["movie","2000"],"enabled":true}]}`
	req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(putBody))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings = %d: %s", rec.Code, rec.Body.String())
	}

	// 2. GET /api/settings must NEVER expose the raw API key.
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/settings = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "tracker-key-abc") {
		t.Fatalf("GET /api/settings leaked custom Torznab API key: %s", rec.Body.String())
	}

	// 3. POST /api/indexers/torznab/test by ID reuses stored API key and returns parsed caps.
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/indexers/torznab/test", strings.NewReader(`{"id":"priv-1"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/indexers/torznab/test = %d: %s", rec.Code, rec.Body.String())
	}
	var testResp struct {
		OK   bool               `json:"ok"`
		Caps search.TorznabCaps `json:"caps"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &testResp); err != nil || !testResp.OK || !testResp.Caps.MovieAvailable {
		t.Fatalf("unexpected torznab test response: %s", rec.Body.String())
	}

	// 4. GET /api/backup must scrub CustomIndexers.APIKey to "[REDACTED]".
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/backup", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/backup = %d", rec.Code)
	}
	backupRaw := rec.Body.Bytes()
	if strings.Contains(string(backupRaw), "tracker-key-abc") {
		t.Fatalf("GET /api/backup leaked Torznab API key!")
	}
	if !strings.Contains(string(backupRaw), "[REDACTED]") {
		t.Fatalf("GET /api/backup missing [REDACTED] marker: %s", backupRaw)
	}

	// 5. POST /api/backup/restore with that redacted backup MUST preserve stored tracker API key!
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/backup/restore", bytes.NewReader(backupRaw)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/backup/restore = %d: %s", rec.Code, rec.Body.String())
	}
	got := stStore.Snapshot().CustomIndexers
	if len(got) != 1 || got[0].APIKey != "tracker-key-abc" {
		t.Fatalf("restore clobbered stored Torznab API key: %+v", got)
	}

	// 6. POST /api/indexers/breaker/reset clears breaker cleanly.
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/indexers/breaker/reset", strings.NewReader(`{"id":"priv-1"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/indexers/breaker/reset = %d: %s", rec.Code, rec.Body.String())
	}
}
