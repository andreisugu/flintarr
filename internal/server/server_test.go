package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/andreisugu/flintarr/internal/flexget"
	"github.com/andreisugu/flintarr/internal/library"
	"github.com/andreisugu/flintarr/internal/metadata"
	"github.com/andreisugu/flintarr/internal/scanner"
	"github.com/andreisugu/flintarr/internal/state"
	"github.com/andreisugu/flintarr/internal/watchlist"
)

func TestSeriesCRUDWantedBlocklistAndSandbox(t *testing.T) {
	dir := t.TempDir()
	wlPath := filepath.Join(dir, "watchlist.yml")
	cachePath := filepath.Join(dir, "cache.json")
	statePath := filepath.Join(dir, "state.json")
	mediaRoot := filepath.Join(dir, "Media")
	_ = os.MkdirAll(filepath.Join(mediaRoot, "Anime", "Black Clover", "Season 02"), 0o755)
	_ = os.WriteFile(filepath.Join(mediaRoot, "Anime", "Black Clover", "Season 02", "Black Clover - S02E10 WEBDL-720p.mkv"), []byte("x"), 0o644)

	initYAML := `anime_feeds:
  - https://feeds.example.com/anime.rss
show_feeds:
  - https://feeds.example.com/shows.rss
anime:
  - Black Clover:
      begin: S02E11
      path: "/mnt/media/Anime/Black Clover/{% if series_id_type == 'ep' %}Season {{ series_season|pad(2) }}{% else %}Season 02{% endif %}"
shows: []
`
	if err := os.WriteFile(wlPath, []byte(initYAML), 0o640); err != nil {
		t.Fatal(err)
	}

	store := watchlist.NewStore(wlPath, "/mnt/media", func(ctx context.Context, p string) error { return nil }, nil)
	stStore := state.NewStore(statePath)
	meta := metadata.NewManager(cachePath, mediaRoot)
	wl, _ := store.Load()
	meta.RescanDisk(wl)

	srv := New(Dependencies{
		Store:          store,
		StateStore:     stStore,
		Meta:           meta,
		Flexget:        flexget.New("/bin/true"),
		MediaMountRoot: mediaRoot,
	})

	// 1. Wanted should flag the 720p Black Clover S02E10 as Cutoff Unmet
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/wanted", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/wanted status=%d", rec.Code)
	}
	var wantedResp struct {
		CutoffUnmet []WantedItem `json:"cutoff_unmet"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &wantedResp); err != nil {
		t.Fatal(err)
	}
	if len(wantedResp.CutoffUnmet) != 1 || wantedResp.CutoffUnmet[0].CurrentQuality != "720p" {
		t.Fatalf("expected 1 cutoff unmet 720p item, got %+v", wantedResp.CutoffUnmet)
	}

	// 2. Bulk Season Pass update
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/series/bulk", bytes.NewBufferString(`{"ids":["anime-black-clover"],"monitored":false,"active_season":3}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("bulk status=%d body=%s", rec.Code, rec.Body.String())
	}
	wl2, _ := store.Load()
	if wl2.Anime[0].Monitored || wl2.Anime[0].ActiveSeason != 3 {
		t.Fatalf("bulk update failed: %+v", wl2.Anime[0])
	}

	// 3. Blocklist add & delete
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/blocklist", bytes.NewBufferString(`{"hash":"deadbeef","title":"Fake Release","reason":"corrupt"}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("blocklist post status=%d", rec.Code)
	}
	if !stStore.BlockedHashes()["deadbeef"] {
		t.Fatal("expected deadbeef in blocklist")
	}

	// 4. Sonarr-style season monitor toggle & monitor preset endpoints
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/series/anime-black-clover/monitor", bytes.NewBufferString(`{"season":1,"episode":0,"monitored":false}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("monitor toggle status=%d body=%s", rec.Code, rec.Body.String())
	}
	wl3, _ := store.Load()
	if wl3.Anime[0].IsSeasonMonitored(1) || !wl3.Anime[0].IsSeasonMonitored(2) {
		t.Fatalf("expected season 1 unmonitored and season 2 monitored, got %+v", wl3.Anime[0])
	}

	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/series/anime-black-clover/monitor-preset", bytes.NewBufferString(`{"preset":"all"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("monitor preset status=%d body=%s", rec.Code, rec.Body.String())
	}
	wl4, _ := store.Load()
	if !wl4.Anime[0].IsSeasonMonitored(1) || !wl4.Anime[0].Monitored {
		t.Fatalf("expected all preset to monitor season 1 and series, got %+v", wl4.Anime[0])
	}

	// 5. Sandbox release title tester
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/sandbox", bytes.NewBufferString(`{"title":"[SubGroup] Sample Show S2 - 11 (1080p).mkv","trusted":true,"seeders":50}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("sandbox status=%d", rec.Code)
	}
	var sb map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &sb)
	if sb["season"].(float64) != 2 || sb["episode"].(float64) != 11 || sb["rejected"].(bool) {
		t.Fatalf("unexpected sandbox result: %+v", sb)
	}

	// 5. Settings rejects invalid regex cleanly
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/settings", bytes.NewBufferString(`{"scoring":{"min_seeders":1,"min_score":0,"formats":[{"id":"bad","name":"bad","pattern":"[unclosed","score":10,"enabled":true}]}}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid regex, got %d", rec.Code)
	}
}

func TestHealthReportsVersionAndMediaRoot(t *testing.T) {
	dir := t.TempDir()
	wlPath := filepath.Join(dir, "watchlist.yml")
	if err := os.WriteFile(wlPath, []byte("anime_feeds: []\nshow_feeds: []\nanime: []\nshows: []\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	srv := New(Dependencies{
		Store:          watchlist.NewStore(wlPath, "/srv/media", func(ctx context.Context, p string) error { return nil }, nil),
		StateStore:     state.NewStore(filepath.Join(dir, "state.json")),
		Meta:           metadata.NewManager(filepath.Join(dir, "cache.json"), dir),
		Version:        "1.2.3",
		MediaMountRoot: dir,
	})

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/health status=%d body=%s", rec.Code, rec.Body.String())
	}
	var health map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatal(err)
	}
	if health["version"] != "1.2.3" {
		t.Fatalf("health version = %v, want 1.2.3", health["version"])
	}
	if health["media_root"] != "/srv/media" {
		t.Fatalf("health media_root = %v, want /srv/media", health["media_root"])
	}
}

func TestSanitizeSubtitleLang(t *testing.T) {
	cases := map[string]string{
		"":      "en",
		"eng":   "en",
		"en":    "en",
		"rum":   "ro",
		"ron":   "ro",
		"ro":    "ro",
		"spa":   "es",
		"fre":   "fr",
		"ger":   "de",
		"jpn":   "ja",
		"gre":   "gre",
		"en-GB": "en",
	}
	for raw, want := range cases {
		if got := sanitizeSubtitleLang(raw); got != want {
			t.Fatalf("sanitizeSubtitleLang(%q) = %q, want %q", raw, got, want)
		}
	}
	for _, unsafe := range []string{"../../etc/passwd", "en/us", "..", `a\b`, "???"} {
		got := sanitizeSubtitleLang(unsafe)
		if strings.ContainsAny(got, `/\\.`) {
			t.Fatalf("sanitizeSubtitleLang(%q) = %q, must not contain path separators", unsafe, got)
		}
	}
}

// --- Test helpers ---

func newTestServer(t *testing.T, deps Dependencies) *Server {
	t.Helper()
	dir := t.TempDir()
	if deps.Store == nil {
		wlPath := filepath.Join(dir, "watchlist.yml")
		if err := os.WriteFile(wlPath, []byte("anime_feeds: []\nshow_feeds: []\nanime: []\nshows: []\n"), 0o640); err != nil {
			t.Fatal(err)
		}
		deps.Store = watchlist.NewStore(wlPath, "/mnt/media", func(ctx context.Context, p string) error { return nil }, nil)
	}
	if deps.StateStore == nil {
		deps.StateStore = state.NewStore(filepath.Join(dir, "state.json"))
	}
	if deps.Meta == nil {
		deps.Meta = metadata.NewManager(filepath.Join(dir, "cache.json"), dir)
	}
	if deps.MediaMountRoot == "" {
		deps.MediaMountRoot = dir
	}
	return New(deps)
}

func testWebFS() fs.FS {
	return fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte(`<!doctype html>
<html>
<head>
<title>Flintarr</title>
<link rel="stylesheet" href="/css/app.css" />
</head>
<body><div id="app"></div></body>
</html>`)},
		"css/app.css":   &fstest.MapFile{Data: []byte("body{}")},
		"icon.svg":      &fstest.MapFile{Data: []byte("<svg></svg>")},
		"manifest.json": &fstest.MapFile{Data: []byte("{}")},
	}
}

// --- Base path tests ---

func TestBasePathRedirectAndStripping(t *testing.T) {
	srv := newTestServer(t, Dependencies{
		BasePath: "/flintarr",
		WebFS:    testWebFS(),
	})
	h := srv.Handler()

	// Exact base path should redirect to basePath + "/"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/flintarr", nil))
	if rec.Code != http.StatusPermanentRedirect {
		t.Fatalf("GET /flintarr status=%d, want 308", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/flintarr/" {
		t.Fatalf("redirect location=%q, want /flintarr/", loc)
	}

	// Path outside base path should 404
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/other/path", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /other/path status=%d, want 404", rec.Code)
	}

	// Path under base path should be stripped and served
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/flintarr/api/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /flintarr/api/health status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestBasePathHTMLInjection(t *testing.T) {
	srv := newTestServer(t, Dependencies{
		BasePath: "/flintarr",
		WebFS:    testWebFS(),
	})
	h := srv.Handler()

	// SPA fallback should inject base href and script
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/flintarr/some/spa/route", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /flintarr/some/spa/route status=%d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `<base href="/flintarr/">`) {
		t.Fatalf("expected base href injection, got:\n%s", body)
	}
	if !strings.Contains(body, `window.__flintarrBasePath="/flintarr"`) {
		t.Fatalf("expected __flintarrBasePath script injection, got:\n%s", body)
	}
	// Injection must be before </head>
	headIdx := strings.Index(body, "</head>")
	baseIdx := strings.Index(body, `<base href=`)
	if baseIdx > headIdx {
		t.Fatal("base href injected after </head>")
	}
}

func TestBasePathHTMLInjectionEmpty(t *testing.T) {
	srv := newTestServer(t, Dependencies{
		WebFS: testWebFS(),
	})
	h := srv.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status=%d", rec.Code)
	}
	body := rec.Body.String()
	// No base href when basePath is empty
	if strings.Contains(body, `<base href=`) {
		t.Fatal("unexpected base href injection with empty basePath")
	}
	// But script should still be present with empty string
	if !strings.Contains(body, `window.__flintarrBasePath=""`) {
		t.Fatalf("expected __flintarrBasePath=\"\" injection, got:\n%s", body)
	}
}

func TestNormalizeBasePath(t *testing.T) {
	cases := map[string]string{
		"":             "",
		"/":            "",
		"  ":           "",
		"/flintarr":    "/flintarr",
		"flintarr":     "/flintarr",
		"/flintarr/":   "/flintarr",
		"//flintarr//": "/flintarr",
	}
	for input, want := range cases {
		if got := normalizeBasePath(input); got != want {
			t.Errorf("normalizeBasePath(%q) = %q, want %q", input, got, want)
		}
	}
}

// --- Header auth tests ---

func TestHeaderAuthMode(t *testing.T) {
	srv := newTestServer(t, Dependencies{
		AuthMode:       "header",
		AuthHeader:     "Remote-User",
		TrustedProxies: "127.0.0.1/32,::1/128",
	})
	h := srv.Handler()

	// Trusted IP + header -> allowed
	req := httptest.NewRequest(http.MethodGet, "/api/series", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Remote-User", "alice")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusUnauthorized {
		t.Fatal("trusted IP with header should be allowed")
	}

	// Trusted IP + missing header -> 401
	req = httptest.NewRequest(http.MethodGet, "/api/series", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing header status=%d, want 401", rec.Code)
	}

	// Untrusted IP + header -> 401
	req = httptest.NewRequest(http.MethodGet, "/api/series", nil)
	req.RemoteAddr = "10.0.0.5:12345"
	req.Header.Set("Remote-User", "alice")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("untrusted IP status=%d, want 401", rec.Code)
	}

	// /api/health is always bypassed
	req = httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.RemoteAddr = "10.0.0.5:12345"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/health bypass status=%d, want 200", rec.Code)
	}
}

// --- Token auth tests ---

func TestTokenAuthBearer(t *testing.T) {
	srv := newTestServer(t, Dependencies{
		AuthMode:  "token",
		AuthToken: "secret-token-123",
	})
	h := srv.Handler()

	// No token -> 401 on API
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/series", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token status=%d, want 401", rec.Code)
	}

	// Valid Bearer token -> allowed
	req := httptest.NewRequest(http.MethodGet, "/api/series", nil)
	req.Header.Set("Authorization", "Bearer secret-token-123")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusUnauthorized {
		t.Fatal("valid Bearer token should be allowed")
	}

	// Invalid Bearer token -> 401
	req = httptest.NewRequest(http.MethodGet, "/api/series", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token status=%d, want 401", rec.Code)
	}
}

func TestTokenAuthLoginLogoutFlow(t *testing.T) {
	srv := newTestServer(t, Dependencies{
		AuthMode:  "token",
		AuthToken: "secret-token-123",
	})
	h := srv.Handler()

	// Login with wrong token -> 401
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"token":"wrong"}`))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("login wrong token status=%d, want 401", rec.Code)
	}

	// Login with correct token -> 200 + cookie
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"token":"secret-token-123"}`))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login status=%d, want 200", rec.Code)
	}
	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName {
			cookie = c
			break
		}
	}
	if cookie == nil {
		t.Fatal("login did not set session cookie")
	}
	if !cookie.HttpOnly {
		t.Fatal("session cookie should be HttpOnly")
	}

	// Use cookie to access API -> allowed
	req = httptest.NewRequest(http.MethodGet, "/api/series", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusUnauthorized {
		t.Fatal("valid session cookie should be allowed")
	}

	// Logout -> cookie cleared
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("logout status=%d, want 200", rec.Code)
	}
	var cleared *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName {
			cleared = c
			break
		}
	}
	if cleared == nil || cleared.MaxAge >= 0 {
		t.Fatal("logout should clear the session cookie")
	}
}

func TestTokenAuthRateLimit(t *testing.T) {
	srv := newTestServer(t, Dependencies{
		AuthMode:  "token",
		AuthToken: "secret-token-123",
	})
	h := srv.Handler()

	// Exhaust the rate limit (10 failed attempts per minute)
	for i := 0; i < 10; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"token":"wrong"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "192.168.1.50:12345"
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status=%d, want 401", i, rec.Code)
		}
	}

	// 11th attempt should be rate-limited
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"token":"wrong"}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "192.168.1.50:12345"
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("rate-limited status=%d, want 429", rec.Code)
	}
}

func TestTokenAuthLoginPage(t *testing.T) {
	srv := newTestServer(t, Dependencies{
		AuthMode:  "token",
		AuthToken: "secret-token-123",
		WebFS:     testWebFS(),
	})
	h := srv.Handler()

	// Browser GET / without auth and Accept: text/html -> login page
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("login page status=%d, want 401", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Sign In") || !strings.Contains(body, "<form") {
		t.Fatalf("expected login form, got:\n%s", body)
	}

	// API request without auth -> JSON 401
	req = httptest.NewRequest(http.MethodGet, "/api/series", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("API no auth status=%d, want 401", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("API 401 should be JSON, got Content-Type=%q", ct)
	}
}

func TestCalendarICSAuth(t *testing.T) {
	// AllowPublicICS=true -> exempt
	srv := newTestServer(t, Dependencies{
		AuthMode:       "token",
		AuthToken:      "secret-token-123",
		AllowPublicICS: true,
	})
	h := srv.Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/calendar.ics", nil))
	if rec.Code == http.StatusUnauthorized {
		t.Fatal("AllowPublicICS should exempt /calendar.ics")
	}

	// AllowPublicICS=false + ?token= -> allowed
	srv2 := newTestServer(t, Dependencies{
		AuthMode:  "token",
		AuthToken: "secret-token-123",
	})
	h2 := srv2.Handler()
	rec = httptest.NewRecorder()
	h2.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/calendar.ics?token=secret-token-123", nil))
	if rec.Code == http.StatusUnauthorized {
		t.Fatal("valid ?token= should allow /calendar.ics")
	}

	// AllowPublicICS=false + no token -> 401
	rec = httptest.NewRecorder()
	h2.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/calendar.ics", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("/calendar.ics no auth status=%d, want 401", rec.Code)
	}
}

// --- Torrent-done hook signature tests ---

func TestTorrentDoneHookSignature(t *testing.T) {
	secret := "webhook-secret-456"
	srv := newTestServer(t, Dependencies{
		WebhookSecret: secret,
	})
	h := srv.Handler()

	body := []byte(`{"name":"test.mkv","dir":"/downloads/Test"}`)

	// No signature, no bearer -> 401
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/hooks/torrent-done", bytes.NewReader(body)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no signature status=%d, want 401", rec.Code)
	}

	// Invalid signature -> 401
	req := httptest.NewRequest(http.MethodPost, "/api/hooks/torrent-done", bytes.NewReader(body))
	req.Header.Set("X-Flintarr-Signature-256", "sha256=invalid")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("invalid signature status=%d, want 401", rec.Code)
	}

	// Valid HMAC signature -> 200
	sig := computeTestSignature(secret, body)
	req = httptest.NewRequest(http.MethodPost, "/api/hooks/torrent-done", bytes.NewReader(body))
	req.Header.Set("X-Flintarr-Signature-256", sig)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid signature status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Bearer token fallback -> 200
	req = httptest.NewRequest(http.MethodPost, "/api/hooks/torrent-done", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+secret)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("bearer fallback status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Wrong bearer token -> 401
	req = httptest.NewRequest(http.MethodPost, "/api/hooks/torrent-done", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer wrong")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong bearer status=%d, want 401", rec.Code)
	}
}

func TestTorrentDoneHookNoSecret(t *testing.T) {
	// When no webhook secret is configured, the hook is open.
	srv := newTestServer(t, Dependencies{})
	h := srv.Handler()

	body := []byte(`{"name":"test.mkv","dir":"/downloads/Test"}`)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/hooks/torrent-done", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("no secret status=%d, want 200", rec.Code)
	}
}

// computeTestSignature computes the expected HMAC-SHA256 signature header value.
func computeTestSignature(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// --- Backup & restore tests ---

func TestBackupRedactsSecrets(t *testing.T) {
	dir := t.TempDir()
	stStore := state.NewStore(filepath.Join(dir, "state.json"))
	// Set a notify URL and secret in state.
	_, err := stStore.Mutate(func(d *state.Data) error {
		d.Notify.Type = "webhook"
		d.Notify.URL = "https://hooks.example.com/secret-url"
		d.Notify.Secret = "super-secret-value"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := newTestServer(t, Dependencies{
		StateStore: stStore,
	})
	h := srv.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/backup", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("backup status=%d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "super-secret-value") {
		t.Fatal("backup leaked notify secret")
	}
	if strings.Contains(body, "https://hooks.example.com/secret-url") {
		t.Fatal("backup leaked notify URL")
	}
	if !strings.Contains(body, "[REDACTED]") {
		t.Fatal("backup should contain [REDACTED] placeholders")
	}
}

func TestBackupRestore(t *testing.T) {
	dir := t.TempDir()
	stStore := state.NewStore(filepath.Join(dir, "state.json"))
	// Set existing notify credentials.
	_, err := stStore.Mutate(func(d *state.Data) error {
		d.Notify.Type = "webhook"
		d.Notify.URL = "https://existing-url.example.com"
		d.Notify.Secret = "existing-secret"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := newTestServer(t, Dependencies{
		StateStore: stStore,
	})
	h := srv.Handler()

	// Restore with redacted URL and secret -> should preserve existing values.
	restoreBody := `{
		"state": {
			"notify": {
				"type": "webhook",
				"url": "[REDACTED]",
				"secret": "[REDACTED]",
				"on_grab": true,
				"on_complete": true
			},
			"indexers": {"example-torznab": true},
			"blocklist": [],
			"wanted_movies": []
		}
	}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/backup/restore", bytes.NewBufferString(restoreBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("restore status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["restored_state"] != true {
		t.Fatal("expected restored_state=true")
	}

	// Verify existing URL and secret were preserved.
	snap := stStore.Snapshot()
	if snap.Notify.URL != "https://existing-url.example.com" {
		t.Fatalf("URL not preserved: %q", snap.Notify.URL)
	}
	if snap.Notify.Secret != "existing-secret" {
		t.Fatalf("secret not preserved: %q", snap.Notify.Secret)
	}
}

func TestBackupRestoreRequiresContent(t *testing.T) {
	srv := newTestServer(t, Dependencies{})
	h := srv.Handler()

	// Empty body -> 400
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/backup/restore", bytes.NewBufferString(`{}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty restore status=%d, want 400", rec.Code)
	}
}

// --- Metrics tests ---

func TestMetricsDisabledByDefault(t *testing.T) {
	srv := newTestServer(t, Dependencies{})
	h := srv.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /metrics (disabled) status=%d, want 404", rec.Code)
	}
}

func TestMetricsEnabled(t *testing.T) {
	srv := newTestServer(t, Dependencies{
		EnableMetrics: true,
	})
	h := srv.Handler()

	// Make a couple of requests to generate metrics.
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/health", nil))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/health", nil))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics status=%d", rec.Code)
	}
	ct := rec.Header().Get("Content-Type")
	if !strings.Contains(ct, "text/plain") {
		t.Fatalf("metrics Content-Type=%q, want text/plain", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"# HELP flintarr_up",
		"# TYPE flintarr_up gauge",
		"flintarr_up 1",
		"flintarr_series_total",
		"flintarr_series_monitored",
		"flintarr_series_paused",
		"flintarr_wanted_missing",
		"flintarr_cutoff_unmet",
		"flintarr_blocklist_total",
		"flintarr_transmission_up",
		"flintarr_media_mounted",
		"flintarr_disk_total_bytes",
		"flintarr_disk_free_bytes",
		"flintarr_cache_last_refresh_timestamp_seconds",
		"flintarr_http_requests_total",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics output missing %q", want)
		}
	}
	// Verify http_requests_total has the right labels.
	if !strings.Contains(body, `method="GET"`) {
		t.Error("metrics should include method label")
	}
	if !strings.Contains(body, `status_class="2xx"`) {
		t.Error("metrics should include status_class label")
	}
}

// --- Health & queue field tests ---

func TestHealthIncludesTransmissionWebURLAndAuthMode(t *testing.T) {
	srv := newTestServer(t, Dependencies{
		TransmissionWebURL: "http://transmission.example.com:9091",
		AuthMode:           "token",
		AuthToken:          "test-token",
	})
	h := srv.Handler()

	// /api/health is always unauthenticated.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("health status=%d", rec.Code)
	}
	var health map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatal(err)
	}
	if health["transmission_web_url"] != "http://transmission.example.com:9091" {
		t.Fatalf("transmission_web_url=%v", health["transmission_web_url"])
	}
	if health["auth_mode"] != "token" {
		t.Fatalf("auth_mode=%v", health["auth_mode"])
	}
}

// --- Parse trusted proxies tests ---

func TestParseTrustedProxies(t *testing.T) {
	proxies := parseTrustedProxies("127.0.0.1/32, ::1/128, 10.0.0.0/8, 192.168.1.1, , invalid")
	if len(proxies) != 4 {
		t.Fatalf("expected 4 valid proxies, got %d: %v", len(proxies), proxies)
	}
}

func TestIsTrustedProxy(t *testing.T) {
	proxies := parseTrustedProxies("127.0.0.1/32,::1/128,10.0.0.0/8")

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "127.0.0.1:8080"
	if !isTrustedProxy(req, proxies) {
		t.Error("127.0.0.1 should be trusted")
	}

	req.RemoteAddr = "10.1.2.3:8080"
	if !isTrustedProxy(req, proxies) {
		t.Error("10.1.2.3 should be trusted (10.0.0.0/8)")
	}

	req.RemoteAddr = "192.168.1.1:8080"
	if isTrustedProxy(req, proxies) {
		t.Error("192.168.1.1 should not be trusted")
	}

	req.RemoteAddr = "[::1]:8080"
	if !isTrustedProxy(req, proxies) {
		t.Error("::1 should be trusted")
	}
}

func TestBuildRenamePlanSonarrNaming(t *testing.T) {
	cases := []struct {
		name     string
		relFile  string
		series   watchlist.Series
		sm       *metadata.SeriesMeta
		wantRels []string
	}{
		{
			name:    "webdl with episode title",
			relFile: "Anime/Black Clover/Season 02/[SubGroup] Black Clover S2 - 11 (1080p) [12345678].mkv",
			series:  watchlist.Series{ID: "anime-black-clover", Title: "Black Clover", Kind: watchlist.KindAnime, Folder: "Black Clover"},
			sm: &metadata.SeriesMeta{Episodes: []metadata.Episode{
				{Season: 2, Number: 11, Title: "Episode Title"},
			}},
			wantRels: []string{"Season 02/Black Clover - S02E11 - Episode Title WEBDL-1080p.mkv"},
		},
		{
			name:    "webdl without episode title",
			relFile: "Anime/Black Clover/Season 02/[SubGroup] Black Clover S2 - 12 (1080p) [ABCDEF01].mkv",
			series:  watchlist.Series{ID: "anime-black-clover", Title: "Black Clover", Kind: watchlist.KindAnime, Folder: "Black Clover"},
			sm:      &metadata.SeriesMeta{},
			wantRels: []string{
				"Season 02/Black Clover - S02E12 WEBDL-1080p.mkv",
			},
		},
		{
			name:    "bluray with episode title",
			relFile: "Anime/Fairy Tail/Season 01/Fairy Tail - 01 (Blu-ray 1080p).mkv",
			series:  watchlist.Series{ID: "anime-fairy-tail", Title: "Fairy Tail", Kind: watchlist.KindAnime, Folder: "Fairy Tail"},
			sm: &metadata.SeriesMeta{Episodes: []metadata.Episode{
				{Season: 1, Number: 1, Title: "The Fairy Tail"},
			}},
			wantRels: []string{"Season 01/Fairy Tail - S01E01 - The Fairy Tail Bluray-1080p.mkv"},
		},
		{
			name:    "title over folder hdtv proper",
			relFile: "Anime/Sousou no Frieren/Season 01/Frieren S01E01 HDTV 1080p PROPER.mkv",
			series:  watchlist.Series{ID: "anime-frieren", Title: "Frieren: Beyond Journey's End", Kind: watchlist.KindAnime, Folder: "Sousou no Frieren"},
			sm: &metadata.SeriesMeta{Episodes: []metadata.Episode{
				{Season: 1, Number: 1, Title: "The Journey's End"},
			}},
			wantRels: []string{"Season 01/Frieren - Beyond Journey's End - S01E01 - The Journey's End HDTV-1080p Proper.mkv"},
		},
		{
			name:     "already matching file skipped",
			relFile:  "Anime/Black Clover/Season 02/Black Clover - S02E11 WEBDL-1080p.mkv",
			series:   watchlist.Series{ID: "anime-black-clover", Title: "Black Clover", Kind: watchlist.KindAnime, Folder: "Black Clover"},
			sm:       &metadata.SeriesMeta{},
			wantRels: []string{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mediaRoot := filepath.Join(t.TempDir(), "media")
			full := filepath.Join(mediaRoot, filepath.FromSlash(tc.relFile))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			srv := newTestServer(t, Dependencies{MediaMountRoot: mediaRoot})
			plan := srv.buildRenamePlan(context.Background(), tc.series, tc.sm)
			if len(plan) != len(tc.wantRels) {
				t.Fatalf("plan len = %d, want %d: %+v", len(plan), len(tc.wantRels), plan)
			}
			for i, want := range tc.wantRels {
				if plan[i].NewRelPath != want {
					t.Errorf("NewRelPath[%d] = %q, want %q", i, plan[i].NewRelPath, want)
				}
				if strings.Contains(plan[i].NewRelPath, "[1080p]") || strings.Contains(plan[i].NewRelPath, "[") {
					t.Errorf("NewRelPath[%d] = %q must not contain square brackets", i, plan[i].NewRelPath)
				}
			}
		})
	}
}

func TestWantedMoviesAPIAndOnDiskStatus(t *testing.T) {
	mediaRoot := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(filepath.Join(mediaRoot, "Movies", "Inception (2010)"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mediaRoot, "Movies", "Inception (2010)", "Inception.2010.1080p.mkv"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := newTestServer(t, Dependencies{MediaMountRoot: mediaRoot})
	h := srv.Handler()

	postWanted := func(body string) (int, state.WantedMovie, map[string]any) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/movies/wanted", strings.NewReader(body)))
		var resp struct {
			Movie state.WantedMovie `json:"movie"`
		}
		if rec.Code == http.StatusCreated {
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode add response: %v body=%s", err, rec.Body.String())
			}
		}
		var raw map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &raw)
		return rec.Code, resp.Movie, raw
	}

	code, inc, addRaw := postWanted(`{"title":"Inception","year":2010,"imdb_id":"tt1375666","poster_url":"https://img.example/inception.jpg","rating":8.8,"overview":"Dreams","quality":"2160p","profile_id":"uhd-4k","notes":"favorite"}`)
	if code != http.StatusCreated {
		t.Fatalf("POST wanted Inception status=%d raw=%v", code, addRaw)
	}
	if inc.ID == "" || !inc.Monitored || inc.Quality != "2160p" || inc.ProfileID != "uhd-4k" || inc.IMDbID != "tt1375666" || inc.Year != 2010 {
		t.Fatalf("unexpected added movie: %+v", inc)
	}
	if addRaw["grabbed"] != nil {
		t.Errorf("expected grabbed to be null without transmission, got %v", addRaw["grabbed"])
	}

	code, star, _ := postWanted(`{"title":"Interstellar","year":2014}`)
	if code != http.StatusCreated {
		t.Fatalf("POST wanted Interstellar status=%d", code)
	}
	if !star.Monitored || star.Quality != "1080p" {
		t.Fatalf("defaults not applied: monitored=%v quality=%q", star.Monitored, star.Quality)
	}

	code, paused, _ := postWanted(`{"title":"Paused Movie","year":2020,"monitored":false}`)
	if code != http.StatusCreated {
		t.Fatalf("POST wanted paused movie status=%d", code)
	}
	if paused.Monitored {
		t.Fatalf("explicit monitored:false should be respected")
	}

	// GET /api/movies should annotate wanted movies with on_disk status.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/movies", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET movies status=%d", rec.Code)
	}
	var listResp struct {
		Movies []scanner.MovieFile `json:"movies"`
		Wanted []struct {
			ID        string `json:"id"`
			Title     string `json:"title"`
			Monitored bool   `json:"monitored"`
			Quality   string `json:"quality"`
			OnDisk    bool   `json:"on_disk"`
		} `json:"wanted"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Movies) != 1 || listResp.Movies[0].Title != "Inception (2010)" {
		t.Fatalf("unexpected movies on disk: %+v", listResp.Movies)
	}
	byID := map[string]struct {
		OnDisk bool
		Title  string
	}{}
	for _, w := range listResp.Wanted {
		byID[w.ID] = struct {
			OnDisk bool
			Title  string
		}{OnDisk: w.OnDisk, Title: w.Title}
	}
	if !byID[inc.ID].OnDisk {
		t.Errorf("Inception should be on_disk=true, got %+v", byID[inc.ID])
	}
	if byID[star.ID].OnDisk {
		t.Errorf("Interstellar should be on_disk=false")
	}
	if len(listResp.Wanted) != 3 {
		t.Errorf("wanted count = %d, want 3", len(listResp.Wanted))
	}

	// PUT /api/movies/wanted/{id} updates monitored, quality and notes.
	rec = httptest.NewRecorder()
	putBody := `{"monitored":false,"quality":"720p","notes":"later"}`
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/movies/wanted/"+inc.ID, strings.NewReader(putBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT wanted status=%d body=%s", rec.Code, rec.Body.String())
	}
	var putResp struct {
		Movie state.WantedMovie `json:"movie"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &putResp); err != nil {
		t.Fatal(err)
	}
	if putResp.Movie.Monitored || putResp.Movie.Quality != "720p" || putResp.Movie.Notes != "later" || putResp.Movie.Title != "Inception" {
		t.Fatalf("PUT did not apply fields correctly: %+v", putResp.Movie)
	}

	// PUT unknown id returns 404.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/movies/wanted/movie-does-not-exist", strings.NewReader(`{"monitored":true}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("PUT unknown wanted status=%d, want 404", rec.Code)
	}

	// Verify update persisted and on_disk annotation still works.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/movies", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET movies after update status=%d", rec.Code)
	}
	var after struct {
		Wanted []struct {
			ID        string `json:"id"`
			Monitored bool   `json:"monitored"`
			Quality   string `json:"quality"`
			Notes     string `json:"notes"`
			OnDisk    bool   `json:"on_disk"`
		} `json:"wanted"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &after); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, w := range after.Wanted {
		if w.ID == inc.ID {
			found = true
			if w.Monitored || w.Quality != "720p" || w.Notes != "later" || !w.OnDisk {
				t.Fatalf("persisted wanted movie mismatch: %+v", w)
			}
		}
	}
	if !found {
		t.Fatal("updated wanted movie missing from GET /api/movies")
	}

	// POST /api/movies/wanted/grab-all is safe with no transmission client.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/movies/wanted/grab-all", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST grab-all status=%d body=%s", rec.Code, rec.Body.String())
	}
	var grabResp struct {
		OK      bool     `json:"ok"`
		Checked int      `json:"checked"`
		Grabbed []string `json:"grabbed"`
		Errors  []string `json:"errors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &grabResp); err != nil {
		t.Fatal(err)
	}
	if !grabResp.OK || grabResp.Checked != 0 || grabResp.Grabbed == nil || len(grabResp.Grabbed) != 0 || grabResp.Errors == nil {
		t.Fatalf("unexpected grab-all response: %+v raw=%s", grabResp, rec.Body.String())
	}
}

func TestLibraryTypesCRUDBulkAndValidations(t *testing.T) {
	mediaRoot := filepath.Join(t.TempDir(), "media")
	incDir := filepath.Join(mediaRoot, "Movies", "Inception (2010)")
	if err := os.MkdirAll(incDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(incDir, "Inception.2010.1080p.mkv"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := newTestServer(t, Dependencies{MediaMountRoot: mediaRoot})
	h := srv.Handler()

	// 1. GET /api/library/types exposes the registry with the movie spec.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/library/types", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET library types status=%d body=%s", rec.Code, rec.Body.String())
	}
	var typesResp struct {
		Types []library.TypeSpec `json:"types"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &typesResp); err != nil {
		t.Fatal(err)
	}
	var foundMovie bool
	for _, spec := range typesResp.Types {
		if spec.Type == library.TypeMovie && spec.SubDir == "Movies" && spec.SupportsUpgrades {
			foundMovie = true
		}
	}
	if !foundMovie {
		t.Fatalf("movie TypeSpec missing from /api/library/types: %+v", typesResp.Types)
	}

	// Unknown type is a clean 404.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/library/unknown", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET unknown library type status=%d, want 404", rec.Code)
	}

	// 2. POST /api/library/movie creates a managed item.
	addBody := `{
		"title":"Blade Runner 2049",
		"year":2017,
		"imdb_id":"tt1856101",
		"poster_url":"https://img.example/br2049.jpg",
		"overview":"A blade runner uncovers a secret.",
		"rating":8.0,
		"quality":"1080p",
		"min_availability":"released",
		"release_date":"2017-10-06",
		"tags":["scifi","favorite"],
		"must_contain":["Bluray"],
		"must_not_contain":["CAM"],
		"notes":"classic",
		"auto_grab_now":false
	}`
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/library/movie", strings.NewReader(addBody)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST library movie status=%d body=%s", rec.Code, rec.Body.String())
	}
	var addResp struct {
		Item    LibraryItemView `json:"item"`
		Grabbed any             `json:"grabbed"`
		GrabErr string          `json:"grab_error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &addResp); err != nil {
		t.Fatal(err)
	}
	br := addResp.Item
	if br.ID != "movie-blade-runner-2049-2017" {
		t.Fatalf("unexpected movie id %q", br.ID)
	}
	if br.Title != "Blade Runner 2049" || br.Year != 2017 || !br.Monitored || br.Folder != "Blade Runner 2049 (2017)" {
		t.Fatalf("unexpected item metadata: %+v", br.MediaItem)
	}
	if br.Quality != "1080p" || br.ProfileID != "movie-1080p" || br.MinAvailability != "released" {
		t.Fatalf("defaults/fields not applied: %+v", br.MediaItem)
	}
	if br.ExternalIDs["imdb"] != "tt1856101" || br.IMDbID != "tt1856101" {
		t.Fatalf("imdb id not stored/flattened: %+v", br.MediaItem)
	}
	if br.Status != "missing" || br.OnDisk || br.CutoffUnmet {
		t.Fatalf("unexpected fresh status: %+v", br)
	}
	if len(br.Tags) != 2 || len(br.MustContain) != 1 || len(br.MustNotContain) != 1 || br.Notes != "classic" {
		t.Fatalf("unexpected tags/rules: %+v", br.MediaItem)
	}
	if len(br.Files) != 0 {
		t.Fatalf("expected no files for blade runner, got %+v", br.Files)
	}

	// Duplicate add returns 409.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/library/movie", strings.NewReader(addBody)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate POST status=%d, want 409 body=%s", rec.Code, rec.Body.String())
	}

	// Add a second movie for bulk operations.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/library/movie", strings.NewReader(`{"title":"Dune","year":2021,"quality":"720p"}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST Dune status=%d body=%s", rec.Code, rec.Body.String())
	}
	duneID := "movie-dune-2021"

	// 3. GET /api/library/movie lists items + untracked disk from a single scan.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/library/movie", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET library movie status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Type          library.TypeSpec    `json:"type"`
		MediaMounted  bool                `json:"media_mounted"`
		Items         []LibraryItemView   `json:"items"`
		UntrackedDisk []untrackedDiskItem `json:"untracked_disk"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if !listResp.MediaMounted || len(listResp.Items) != 2 {
		t.Fatalf("unexpected list response: %+v", listResp)
	}
	if len(listResp.UntrackedDisk) != 1 || listResp.UntrackedDisk[0].Folder != "Inception (2010)" || listResp.UntrackedDisk[0].Year != 2010 {
		t.Fatalf("expected untracked Inception disk entry, got %+v", listResp.UntrackedDisk)
	}

	// 4. GET /api/library/movie/{id}.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/library/movie/"+br.ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET library item status=%d body=%s", rec.Code, rec.Body.String())
	}
	var detailResp struct {
		Type          library.TypeSpec       `json:"type"`
		Item          LibraryItemView        `json:"item"`
		Profiles      []state.QualityProfile `json:"profiles"`
		WebDAVEnabled bool                   `json:"webdav_enabled"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detailResp); err != nil {
		t.Fatal(err)
	}
	if detailResp.Item.ID != br.ID || detailResp.WebDAVEnabled || detailResp.Profiles == nil {
		t.Fatalf("unexpected detail response: %+v", detailResp)
	}

	// 5. PUT /api/library/movie/{id} atomically updates provided fields.
	rec = httptest.NewRecorder()
	putBody := `{"monitored":false,"quality":"2160p","profile_id":"uhd-4k","min_availability":"in_cinemas","release_date":"2017-10-06","tags":["scifi"],"must_contain":["Bluray","Remux"],"must_not_contain":["TS"],"notes":"rewatch","folder":"Blade Runner 2049 (2017)"}`
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/library/movie/"+br.ID, strings.NewReader(putBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT library item status=%d body=%s", rec.Code, rec.Body.String())
	}
	var putResp struct {
		OK   bool            `json:"ok"`
		Item LibraryItemView `json:"item"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &putResp); err != nil {
		t.Fatal(err)
	}
	if !putResp.OK || putResp.Item.Monitored || putResp.Item.Quality != "2160p" || putResp.Item.ProfileID != "uhd-4k" ||
		putResp.Item.MinAvailability != "in_cinemas" || putResp.Item.Notes != "rewatch" || len(putResp.Item.MustContain) != 2 {
		t.Fatalf("PUT did not apply fields: %+v", putResp.Item.MediaItem)
	}

	// Unknown id returns 404.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/library/movie/movie-nope", strings.NewReader(`{"monitored":true}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("PUT unknown library item status=%d, want 404", rec.Code)
	}

	// 6. POST /api/library/movie/bulk updates both items in one mutation.
	rec = httptest.NewRecorder()
	bulkBody := `{"ids":["` + br.ID + `","` + duneID + `"],"monitored":true,"quality":"1080p","profile_id":"movie-1080p","min_availability":"released","add_tags":["bulk","scifi"],"remove_tags":["scifi"]}`
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/library/movie/bulk", strings.NewReader(bulkBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST bulk status=%d body=%s", rec.Code, rec.Body.String())
	}
	var bulkResp struct {
		OK      bool `json:"ok"`
		Updated int  `json:"updated"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &bulkResp); err != nil {
		t.Fatal(err)
	}
	if !bulkResp.OK || bulkResp.Updated != 2 {
		t.Fatalf("unexpected bulk response: %+v", bulkResp)
	}
	// scifi removed (remove wins), bulk added; fields updated.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/library/movie/"+br.ID, nil))
	if err := json.Unmarshal(rec.Body.Bytes(), &detailResp); err != nil {
		t.Fatal(err)
	}
	if !detailResp.Item.Monitored || detailResp.Item.Quality != "1080p" || detailResp.Item.MinAvailability != "released" {
		t.Fatalf("bulk fields not persisted: %+v", detailResp.Item.MediaItem)
	}
	var hasBulk, hasScifi bool
	for _, tag := range detailResp.Item.Tags {
		if tag == "bulk" {
			hasBulk = true
		}
		if tag == "scifi" {
			hasScifi = true
		}
	}
	if !hasBulk || hasScifi {
		t.Fatalf("bulk tags mismatch: %+v", detailResp.Item.Tags)
	}

	// 7. DELETE /api/library/movie/{id} removes it; second delete 404s.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/library/movie/"+br.ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE library item status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/library/movie/"+br.ID, nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET deleted library item status=%d, want 404", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/library/movie/"+br.ID, nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("DELETE missing library item status=%d, want 404", rec.Code)
	}
}

func TestLibraryImportAndRenamePreview(t *testing.T) {
	mediaRoot := filepath.Join(t.TempDir(), "media")
	folder := filepath.Join(mediaRoot, "Movies", "Blade Runner 2049 (2017)")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	const oldVideo = "blade.runner.2049.2017.bluray.1080p.mkv"
	const oldSidecar = "blade.runner.2049.2017.bluray.1080p.en.srt"
	if err := os.WriteFile(filepath.Join(folder, oldVideo), []byte("video-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, oldSidecar), []byte("sub"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := newTestServer(t, Dependencies{MediaMountRoot: mediaRoot})
	var metaQuery string
	srv.movieMetaSearch = func(ctx context.Context, query string) ([]metadata.MovieDiscoverResult, error) {
		metaQuery = query
		return []metadata.MovieDiscoverResult{{
			Title:     "Blade Runner 2049",
			Year:      2017,
			IMDbID:    "tt1856101",
			PosterURL: "https://img.example/br2049.jpg",
			Overview:  "A blade runner uncovers a secret.",
			Rating:    8.0,
			Status:    "Released",
		}}, nil
	}
	h := srv.Handler()

	// 1. POST /api/library/movie/import imports the untracked disk folder.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/library/movie/import", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST import status=%d body=%s", rec.Code, rec.Body.String())
	}
	var importResp struct {
		OK       bool                `json:"ok"`
		Imported int                 `json:"imported"`
		Items    []library.MediaItem `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &importResp); err != nil {
		t.Fatal(err)
	}
	if !importResp.OK || importResp.Imported != 1 || len(importResp.Items) != 1 {
		t.Fatalf("unexpected import response: %s", rec.Body.String())
	}
	imported := importResp.Items[0]
	if imported.ID != "movie-blade-runner-2049-2017" || imported.Title != "Blade Runner 2049" || imported.Year != 2017 {
		t.Fatalf("unexpected imported item: %+v", imported)
	}
	if imported.Folder != "Blade Runner 2049 (2017)" || !imported.Monitored || imported.ExternalIDs["imdb"] != "tt1856101" {
		t.Fatalf("import metadata/enrichment mismatch: %+v", imported)
	}
	if metaQuery != "Blade Runner 2049" {
		t.Fatalf("metadata query = %q, want title", metaQuery)
	}

	// A second import should be idempotent and report 0 new items.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/library/movie/import", nil))
	var importAgain struct {
		Imported int `json:"imported"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &importAgain); err != nil || importAgain.Imported != 0 {
		t.Fatalf("second import should import 0, status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 2. GET /api/library/movie reports the imported item on disk with files.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/library/movie", nil))
	var listResp struct {
		Items []LibraryItemView `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Items) != 1 {
		t.Fatalf("expected 1 tracked item, got %+v", listResp.Items)
	}
	it := listResp.Items[0]
	if it.Status != "on_disk" || !it.OnDisk || len(it.Files) != 1 || it.TotalBytes != int64(len("video-bytes")) {
		t.Fatalf("unexpected on-disk view: %+v", it)
	}

	// 3. GET rename-preview proposes folder/filename normalization and sidecar rename.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/library/movie/"+imported.ID+"/rename-preview", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET rename-preview status=%d body=%s", rec.Code, rec.Body.String())
	}
	var preview struct {
		WebDAVEnabled bool                     `json:"webdav_enabled"`
		Items         []LibraryRenameCandidate `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.WebDAVEnabled || len(preview.Items) != 2 {
		t.Fatalf("unexpected rename preview: %+v", preview)
	}
	wantVideoRel := "Blade Runner 2049 (2017)/Blade Runner 2049 (2017) Bluray-1080p.mkv"
	wantSubRel := "Blade Runner 2049 (2017)/Blade Runner 2049 (2017) Bluray-1080p.en.srt"
	var sawVideo, sawSub bool
	for _, cand := range preview.Items {
		if cand.Seeding {
			t.Fatalf("unexpected seeding flag without transmission: %+v", cand)
		}
		if cand.NewRelPath == wantVideoRel && cand.OldRelPath == "Blade Runner 2049 (2017)/"+oldVideo {
			sawVideo = true
			if !strings.HasPrefix(cand.NewWebDAV, "/media/Movies/") {
				t.Errorf("video new webdav not confined under /media/Movies/: %q", cand.NewWebDAV)
			}
		}
		if cand.NewRelPath == wantSubRel && cand.OldRelPath == "Blade Runner 2049 (2017)/"+oldSidecar {
			sawSub = true
			if !strings.HasPrefix(cand.NewWebDAV, "/media/Movies/") {
				t.Errorf("subtitle new webdav not confined under /media/Movies/: %q", cand.NewWebDAV)
			}
		}
	}
	if !sawVideo || !sawSub {
		t.Fatalf("rename preview missing expected entries: %+v", preview.Items)
	}
}

func TestLibraryCutoffAvailabilityAndWantedIntegration(t *testing.T) {
	mediaRoot := filepath.Join(t.TempDir(), "media")
	duneDir := filepath.Join(mediaRoot, "Movies", "Dune (2021)")
	if err := os.MkdirAll(duneDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(duneDir, "Dune (2021) 720p.mkv"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := newTestServer(t, Dependencies{MediaMountRoot: mediaRoot})
	h := srv.Handler()

	post := func(body string) (int, LibraryItemView) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/library/movie", strings.NewReader(body)))
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST movie status=%d body=%s", rec.Code, rec.Body.String())
		}
		var resp struct {
			Item LibraryItemView `json:"item"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return rec.Code, resp.Item
	}

	// On-disk 720p Dune with target 2160p -> cutoff unmet.
	_, dune := post(`{"title":"Dune","year":2021,"quality":"2160p","min_availability":"released","release_date":"2021-10-22"}`)
	if !dune.OnDisk || dune.Status != "on_disk" || !dune.CutoffUnmet {
		t.Fatalf("expected cutoff-unmet on-disk Dune, got %+v", dune)
	}

	// Released missing movie -> wanted missing.
	_, missing := post(`{"title":"Missing Movie","year":2020,"quality":"1080p","min_availability":"released","release_date":"2020-01-01"}`)
	if missing.Status != "missing" {
		t.Fatalf("expected missing status, got %+v", missing)
	}

	// Future release gated by min_availability=released -> upcoming, not wanted.
	_, future := post(`{"title":"Future Movie","year":2030,"quality":"1080p","min_availability":"released","release_date":"2030-01-01"}`)
	if future.Status != "upcoming" {
		t.Fatalf("expected upcoming status for unreleased future movie, got %+v", future)
	}

	// Changing Future Movie to announced makes it available/wanted.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/library/movie/"+future.ID, strings.NewReader(`{"min_availability":"announced"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT min_availability status=%d body=%s", rec.Code, rec.Body.String())
	}

	// GET /api/wanted includes missing_items and cutoff_items.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/wanted", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET wanted status=%d body=%s", rec.Code, rec.Body.String())
	}
	var wantedResp struct {
		Missing      []WantedItem        `json:"missing"`
		CutoffUnmet  []WantedItem        `json:"cutoff_unmet"`
		MissingItems []LibraryWantedItem `json:"missing_items"`
		CutoffItems  []LibraryWantedItem `json:"cutoff_items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &wantedResp); err != nil {
		t.Fatal(err)
	}
	if wantedResp.Missing == nil || wantedResp.CutoffUnmet == nil {
		t.Fatalf("legacy wanted arrays must remain present: %s", rec.Body.String())
	}
	var sawMissing, sawCutoff, sawFuture bool
	for _, item := range wantedResp.MissingItems {
		switch item.ID {
		case missing.ID:
			sawMissing = true
		case future.ID:
			sawFuture = true
		}
	}
	if !sawMissing || !sawFuture {
		t.Fatalf("missing_items should include released missing and announced future items, got %+v", wantedResp.MissingItems)
	}
	for _, item := range wantedResp.CutoffItems {
		if item.ID == dune.ID {
			sawCutoff = true
			if item.CurrentQuality != "720p" || item.TargetQuality != "2160p" {
				t.Fatalf("unexpected cutoff qualities: current=%q target=%q", item.CurrentQuality, item.TargetQuality)
			}
		}
	}
	if !sawCutoff {
		t.Fatalf("cutoff_items missing Dune: %+v", wantedResp.CutoffItems)
	}

	// Releasing gating check with gating restored to released: Future excluded.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/library/movie/"+future.ID, strings.NewReader(`{"min_availability":"released"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT restore min_availability status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/wanted", nil))
	if err := json.Unmarshal(rec.Body.Bytes(), &wantedResp); err != nil {
		t.Fatal(err)
	}
	for _, item := range wantedResp.MissingItems {
		if item.ID == future.ID {
			t.Fatalf("future released-gated item must not appear in missing_items")
		}
	}

	// Backwards-compatible grab-all endpoint stays safe without Transmission.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/movies/wanted/grab-all", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST grab-all status=%d body=%s", rec.Code, rec.Body.String())
	}
	var grabResp struct {
		OK      bool     `json:"ok"`
		Checked int      `json:"checked"`
		Grabbed []string `json:"grabbed"`
		Errors  []string `json:"errors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &grabResp); err != nil {
		t.Fatal(err)
	}
	if !grabResp.OK || grabResp.Checked != 0 || grabResp.Grabbed == nil || len(grabResp.Grabbed) != 0 || grabResp.Errors == nil {
		t.Fatalf("unexpected grab-all response: %+v", grabResp)
	}
}

func TestLibraryCalendarAndICSIntegration(t *testing.T) {
	mediaRoot := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(filepath.Join(mediaRoot, "Movies"), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := newTestServer(t, Dependencies{MediaMountRoot: mediaRoot})
	h := srv.Handler()

	release := timeNowUTC().AddDate(0, 0, 10).Format("2006-01-02")
	body := `{"title":"Calendar Movie","year":2030,"quality":"1080p","release_date":"` + release + `"}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/library/movie", strings.NewReader(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST calendar movie status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/calendar", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET calendar status=%d body=%s", rec.Code, rec.Body.String())
	}
	var calResp struct {
		Events []CalendarEvent `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &calResp); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, ev := range calResp.Events {
		if ev.SeriesID == "movie-calendar-movie-2030" {
			found = true
			if ev.Kind != watchlist.Kind("movie") || ev.SeriesTitle != "Calendar Movie" || ev.Title != "Movie Release" ||
				ev.Year != 2030 || ev.Status != "unaired" || ev.AirTime != release+"T00:00:00Z" {
				t.Fatalf("unexpected movie calendar event: %+v", ev)
			}
		}
	}
	if !found {
		t.Fatalf("movie release event missing from calendar: %+v", calResp.Events)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/calendar.ics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET calendar.ics status=%d", rec.Code)
	}
	ics := rec.Body.String()
	if !strings.Contains(ics, "SUMMARY:Movie Release - Calendar Movie (2030)") || !strings.Contains(ics, "BEGIN:VEVENT") || !strings.Contains(ics, "END:VCALENDAR") {
		t.Fatalf("library release missing from ICS:\n%s", ics)
	}
}

// timeNowUTC is a tiny indirection so tests read clearly.
func timeNowUTC() time.Time { return time.Now().UTC() }
