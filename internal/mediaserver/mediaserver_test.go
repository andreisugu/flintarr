package mediaserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestJellyfinItemScopedUpdate(t *testing.T) {
	t.Parallel()

	var (
		gotMethod string
		gotPath   string
		gotToken  string
		gotBody   mediaUpdatedPayload
		calls     int32
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotToken = r.Header.Get("X-Emby-Token")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c := New()
	err := c.NotifyRefresh(context.Background(), Target{
		ID:      "jf",
		Type:    "jellyfin",
		URL:     srv.URL + "/",
		APIKey:  "example-jellyfin-token",
		Enabled: true,
	}, "/media/Movies/Example (2020)/movie.mkv")
	if err != nil {
		t.Fatalf("NotifyRefresh: %v", err)
	}
	if gotMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", gotMethod)
	}
	if gotPath != "/Library/Media/Updated" {
		t.Errorf("path = %q, want /Library/Media/Updated", gotPath)
	}
	if gotToken != "example-jellyfin-token" {
		t.Errorf("token = %q, want example-jellyfin-token", gotToken)
	}
	if len(gotBody.Updates) != 1 {
		t.Fatalf("updates = %d, want 1", len(gotBody.Updates))
	}
	if got := gotBody.Updates[0]; got.Path != "/media/Movies/Example (2020)/movie.mkv" || got.UpdateType != "Created" {
		t.Errorf("update = %+v", got)
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Errorf("calls = %d, want 1", n)
	}
}

func TestEmbyFallbackWhenItemPathEmpty(t *testing.T) {
	t.Parallel()

	var (
		mu       sync.Mutex
		requests []string
		token    string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		token = r.Header.Get("X-Emby-Token")
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c := New()
	err := c.NotifyRefresh(context.Background(), Target{
		Type:    "emby",
		URL:     srv.URL,
		APIKey:  "example-emby-token",
		Enabled: true,
	}, "")
	if err != nil {
		t.Fatalf("NotifyRefresh: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 1 || requests[0] != "POST /Library/Refresh" {
		t.Errorf("requests = %v, want [POST /Library/Refresh]", requests)
	}
	if token != "example-emby-token" {
		t.Errorf("token = %q, want example-emby-token", token)
	}
}

func TestJellyfinFallbackOn404(t *testing.T) {
	t.Parallel()

	var (
		mu       sync.Mutex
		requests []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.Header.Get("X-Emby-Token") != "example-jellyfin-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/Library/Media/Updated" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c := New()
	err := c.NotifyRefresh(context.Background(), Target{
		Type:    "jellyfin",
		URL:     srv.URL,
		APIKey:  "example-jellyfin-token",
		Enabled: true,
	}, "/media/TV/Show/S01E01.mkv")
	if err != nil {
		t.Fatalf("NotifyRefresh: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	want := []string{"POST /Library/Media/Updated", "POST /Library/Refresh"}
	if len(requests) != len(want) {
		t.Fatalf("requests = %v, want %v", requests, want)
	}
	for i := range want {
		if requests[i] != want[i] {
			t.Errorf("requests[%d] = %q, want %q", i, requests[i], want[i])
		}
	}
}

func TestJellyfinFallbackOn405(t *testing.T) {
	t.Parallel()

	var refreshCalled int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Library/Media/Updated":
			w.WriteHeader(http.StatusMethodNotAllowed)
		case "/Library/Refresh":
			atomic.StoreInt32(&refreshCalled, 1)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := New()
	if err := c.NotifyRefresh(context.Background(), Target{
		Type:   "emby",
		URL:    srv.URL,
		APIKey: "example-emby-token",
	}, "/media/movie.mkv"); err != nil {
		t.Fatalf("NotifyRefresh: %v", err)
	}
	if atomic.LoadInt32(&refreshCalled) != 1 {
		t.Errorf("expected fallback to /Library/Refresh")
	}
}

func TestPlexSectionScopedRefresh(t *testing.T) {
	t.Parallel()

	type hit struct {
		path   string
		query  string
		token  string
		method string
	}
	var (
		mu   sync.Mutex
		hits []hit
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, hit{
			path:   r.URL.Path,
			query:  r.URL.Query().Get("path"),
			token:  r.Header.Get("X-Plex-Token"),
			method: r.Method,
		})
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	itemPath := "/media/Movies/Example (2020)/movie.mkv"
	c := New()
	err := c.NotifyRefresh(context.Background(), Target{
		ID:         "plex",
		Type:       "plex",
		URL:        srv.URL,
		APIKey:     "example-plex-token",
		SectionIDs: []string{"1", "2"},
		Enabled:    true,
	}, itemPath)
	if err != nil {
		t.Fatalf("NotifyRefresh: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(hits) != 2 {
		t.Fatalf("hits = %d, want 2: %+v", len(hits), hits)
	}
	wantPaths := []string{"/library/sections/1/refresh", "/library/sections/2/refresh"}
	for i, h := range hits {
		if h.method != http.MethodGet {
			t.Errorf("hits[%d].method = %q, want GET", i, h.method)
		}
		if h.path != wantPaths[i] {
			t.Errorf("hits[%d].path = %q, want %q", i, h.path, wantPaths[i])
		}
		if h.query != itemPath {
			t.Errorf("hits[%d].query = %q, want %q", i, h.query, itemPath)
		}
		if h.token != "example-plex-token" {
			t.Errorf("hits[%d].token = %q, want example-plex-token", i, h.token)
		}
	}
}

func TestPlexFallbackToAllSection(t *testing.T) {
	t.Parallel()

	var (
		gotPath string
		gotRaw  string
		gotTok  string
		mu      sync.Mutex
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotPath = r.URL.Path
		gotRaw = r.URL.RawQuery
		gotTok = r.Header.Get("X-Plex-Token")
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := New()
	err := c.NotifyRefresh(context.Background(), Target{
		Type:    "plex",
		URL:     srv.URL,
		APIKey:  "example-plex-token",
		Enabled: true,
	}, "")
	if err != nil {
		t.Fatalf("NotifyRefresh: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if gotPath != "/library/sections/all/refresh" {
		t.Errorf("path = %q, want /library/sections/all/refresh", gotPath)
	}
	if gotRaw != "" {
		t.Errorf("query = %q, want empty", gotRaw)
	}
	if gotTok != "example-plex-token" {
		t.Errorf("token = %q, want example-plex-token", gotTok)
	}
}

func TestNotifyAllSkipsDisabledAndCollectsErrors(t *testing.T) {
	t.Parallel()

	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer okSrv.Close()
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failSrv.Close()

	var disabledHits int32
	disabledSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&disabledHits, 1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer disabledSrv.Close()

	c := New()
	targets := []Target{
		{ID: "jf-ok", Type: "jellyfin", URL: okSrv.URL, APIKey: "example-ok-key", Enabled: true},
		{ID: "emby-bad", Type: "emby", URL: failSrv.URL, APIKey: "example-bad-key", Enabled: true},
		{ID: "plex-off", Type: "plex", URL: disabledSrv.URL, APIKey: "example-disabled-key", Enabled: false},
		{ID: "bad-type", Type: "unknown", URL: okSrv.URL, Enabled: true},
	}

	errs := c.NotifyAll(context.Background(), targets, "/media/item.mkv")
	if len(errs) != 2 {
		t.Fatalf("errs = %v, want 2 errors", errs)
	}
	if _, ok := errs["emby-bad"]; !ok {
		t.Errorf("missing error for emby-bad: %v", errs)
	}
	if _, ok := errs["bad-type"]; !ok {
		t.Errorf("missing error for bad-type: %v", errs)
	}
	if _, ok := errs["jf-ok"]; ok {
		t.Errorf("unexpected error for jf-ok: %v", errs["jf-ok"])
	}
	if _, ok := errs["plex-off"]; ok {
		t.Errorf("unexpected error for disabled target: %v", errs["plex-off"])
	}
	if n := atomic.LoadInt32(&disabledHits); n != 0 {
		t.Errorf("disabled target hit %d times", n)
	}
}

func TestTestConnectivity(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		kind       string
		wantPath   string
		wantHeader string
		token      string
	}{
		{name: "jellyfin", kind: "jellyfin", wantPath: "/System/Info", wantHeader: "X-Emby-Token", token: "example-jf-key"},
		{name: "emby", kind: "emby", wantPath: "/System/Info", wantHeader: "X-Emby-Token", token: "example-emby-key"},
		{name: "plex", kind: "plex", wantPath: "/library/sections", wantHeader: "X-Plex-Token", token: "example-plex-key"},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var (
				mu       sync.Mutex
				gotPath  string
				gotToken string
			)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				gotPath = r.URL.Path
				gotToken = r.Header.Get(tc.wantHeader)
				mu.Unlock()
				_, _ = io.WriteString(w, "{}")
			}))
			defer srv.Close()

			c := New()
			if err := c.Test(context.Background(), Target{Type: tc.kind, URL: srv.URL, APIKey: tc.token}); err != nil {
				t.Fatalf("Test: %v", err)
			}
			mu.Lock()
			defer mu.Unlock()
			if gotPath != tc.wantPath {
				t.Errorf("path = %q, want %q", gotPath, tc.wantPath)
			}
			if gotToken != tc.token {
				t.Errorf("token = %q, want %q", gotToken, tc.token)
			}
		})
	}
}

func TestUnauthorizedDoesNotLeakAPIKey(t *testing.T) {
	t.Parallel()

	const secret = "example-super-secret-token-value-123"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	c := New()
	for _, kind := range []string{"jellyfin", "emby", "plex"} {
		target := Target{ID: kind, Type: kind, URL: srv.URL, APIKey: secret, Enabled: true}

		if err := c.Test(context.Background(), target); err == nil {
			t.Errorf("%s Test: expected error on 401", kind)
		} else if strings.Contains(err.Error(), secret) {
			t.Errorf("%s Test error leaked API key: %v", kind, err)
		}

		if err := c.NotifyRefresh(context.Background(), target, "/media/item.mkv"); err == nil {
			t.Errorf("%s NotifyRefresh: expected error on 401", kind)
		} else if strings.Contains(err.Error(), secret) {
			t.Errorf("%s NotifyRefresh error leaked API key: %v", kind, err)
		}
	}
}

func TestValidation(t *testing.T) {
	t.Parallel()

	c := New()
	cases := []Target{
		{Type: "", URL: "http://example.invalid"},
		{Type: "unknown", URL: "http://example.invalid"},
		{Type: "jellyfin", URL: "   "},
		{Type: "plex", URL: "not a url"},
	}
	for _, target := range cases {
		if err := c.NotifyRefresh(context.Background(), target, ""); err == nil {
			t.Errorf("NotifyRefresh(%+v) = nil, want validation error", target)
		}
		if err := c.Test(context.Background(), target); err == nil {
			t.Errorf("Test(%+v) = nil, want validation error", target)
		}
	}
}
