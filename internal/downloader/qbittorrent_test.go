package downloader

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/andreisugu/flintarr/internal/transmission"
)

type mockTorrent struct {
	Hash       string  `json:"hash"`
	Name       string  `json:"name"`
	State      string  `json:"state"`
	Progress   float64 `json:"progress"`
	Size       int64   `json:"size"`
	AmountLeft int64   `json:"amount_left"`
	Dlspeed    int64   `json:"dlspeed"`
	Upspeed    int64   `json:"upspeed"`
	Eta        int64   `json:"eta"`
	SavePath   string  `json:"save_path"`
	Ratio      float64 `json:"ratio"`
	AddedOn    int64   `json:"added_on"`
	NumSeeds   int     `json:"num_seeds"`
	NumLeechs  int     `json:"num_leechs"`
}

type mockQBit struct {
	mu sync.Mutex

	requireAuth bool
	user        string
	pass        string
	sid         string
	loginCount  int

	version       string
	webapiVersion string
	torrents      []mockTorrent

	speedMode   string
	altDL       float64
	altUp       float64
	toggleCount int

	legacy      bool
	addResponse string

	addForms    []url.Values
	addTypes    []string
	addFiles    [][]byte
	addNames    []string
	actionCalls map[string][]url.Values
	deleteCalls []url.Values
	infoQueries []url.Values
	apiVerCalls int
}

func newMockQBit(t *testing.T, configure func(*mockQBit)) (*mockQBit, *httptest.Server) {
	t.Helper()
	mock := &mockQBit{
		requireAuth: true,
		user:        "admin",
		pass:        "secret",
		sid:         "sid-1",
		version:     "v5.0.1",
		speedMode:   "0",
		addResponse: "Ok.",
		actionCalls: make(map[string][]url.Values),
	}
	if configure != nil {
		configure(mock)
	}
	srv := httptest.NewServer(mock)
	t.Cleanup(srv.Close)
	return mock, srv
}

func cloneValues(v url.Values) url.Values {
	out := make(url.Values, len(v))
	for key, vals := range v {
		out[key] = append([]string(nil), vals...)
	}
	return out
}

func (m *mockQBit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if r.URL.Path == "/api/v2/auth/login" {
		m.loginCount++
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		if r.PostForm.Get("username") != m.user || r.PostForm.Get("password") != m.pass {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, "Fails.")
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: m.sid, Path: "/"})
		_, _ = io.WriteString(w, "Ok.")
		return
	}

	if m.requireAuth {
		cookie, err := r.Cookie("SID")
		if err != nil || cookie.Value != m.sid {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
	}

	switch r.URL.Path {
	case "/api/v2/app/version":
		_, _ = io.WriteString(w, m.version)
	case "/api/v2/app/webapiVersion":
		m.apiVerCalls++
		if m.webapiVersion == "" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, m.webapiVersion)
	case "/api/v2/app/preferences":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]float64{
			"alt_dl_limit": m.altDL,
			"alt_up_limit": m.altUp,
		})
	case "/api/v2/transfer/speedLimitsMode":
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		_, _ = io.WriteString(w, m.speedMode)
	case "/api/v2/transfer/toggleSpeedLimitsMode":
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		m.toggleCount++
		if m.speedMode == "1" {
			m.speedMode = "0"
		} else {
			m.speedMode = "1"
		}
		_, _ = io.WriteString(w, "Ok.")
	case "/api/v2/torrents/info":
		query := r.URL.Query()
		m.infoQueries = append(m.infoQueries, query)
		list := m.torrents
		if hash := query.Get("hashes"); hash != "" {
			filtered := make([]mockTorrent, 0, 1)
			for _, torrent := range m.torrents {
				if strings.EqualFold(torrent.Hash, hash) {
					filtered = append(filtered, torrent)
				}
			}
			list = filtered
		}
		if list == nil {
			list = []mockTorrent{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(list)
	case "/api/v2/torrents/add":
		m.addTypes = append(m.addTypes, r.Header.Get("Content-Type"))
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, "bad multipart", http.StatusBadRequest)
			return
		}
		form := url.Values{}
		if r.MultipartForm != nil {
			for key, vals := range r.MultipartForm.Value {
				if len(vals) > 0 {
					form.Set(key, vals[0])
				}
			}
			for _, fhs := range r.MultipartForm.File["torrents"] {
				if f, ferr := fhs.Open(); ferr == nil {
					b, _ := io.ReadAll(f)
					_ = f.Close()
					m.addFiles = append(m.addFiles, b)
					m.addNames = append(m.addNames, fhs.Filename)
				}
			}
		}
		m.addForms = append(m.addForms, form)
		if m.addResponse != "Ok." {
			_, _ = io.WriteString(w, m.addResponse)
			return
		}
		_, _ = io.WriteString(w, "Ok.")
	case "/api/v2/torrents/start", "/api/v2/torrents/stop":
		if m.legacy {
			http.NotFound(w, r)
			return
		}
		m.recordAction(w, r)
	case "/api/v2/torrents/resume", "/api/v2/torrents/pause":
		m.recordAction(w, r)
	case "/api/v2/torrents/delete":
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		m.deleteCalls = append(m.deleteCalls, cloneValues(r.PostForm))
		_, _ = io.WriteString(w, "Ok.")
	default:
		http.NotFound(w, r)
	}
}

func (m *mockQBit) recordAction(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/api/v2/torrents/")
	m.actionCalls[name] = append(m.actionCalls[name], cloneValues(r.PostForm))
	_, _ = io.WriteString(w, "Ok.")
}

func fixtureTorrents() []mockTorrent {
	return []mockTorrent{
		{
			Hash: "1111111111111111111111111111111111111111", Name: "Paused", State: "pausedDL",
			Progress: 0.25, Size: 1000, AmountLeft: 750, Eta: -1, SavePath: "/downloads",
			AddedOn: 1700000001, NumSeeds: 2, NumLeechs: 1,
		},
		{
			Hash: "2222222222222222222222222222222222222222", Name: "Downloading", State: "downloading",
			Progress: 0.5, Size: 2000, AmountLeft: 1000, Dlspeed: 1234, Upspeed: 567, Eta: 120,
			SavePath: "/tv", Ratio: 0.3, AddedOn: 1700000002, NumSeeds: 5, NumLeechs: 4,
		},
		{
			Hash: "3333333333333333333333333333333333333333", Name: "Stalled", State: "stalledDL",
			Progress: 0.75, Size: 3000, AmountLeft: 750, Eta: 8640000, SavePath: "/movies",
			Ratio: 0.1, AddedOn: 1700000003, NumSeeds: 3, NumLeechs: 2,
		},
		{
			Hash: "4444444444444444444444444444444444444444", Name: "Checking", State: "checkingDL",
			Progress: 0.9, Size: 4000, AmountLeft: 400, SavePath: "/check",
			AddedOn: 1700000004, NumSeeds: 1, NumLeechs: 1,
		},
		{
			Hash: "5555555555555555555555555555555555555555", Name: "Seeding", State: "uploading",
			Progress: 1, Size: 5000, Upspeed: 888, Eta: -1, SavePath: "/seed",
			Ratio: 1.5, AddedOn: 1700000005, NumSeeds: 6, NumLeechs: 3,
		},
		{
			Hash: "6666666666666666666666666666666666666666", Name: "Stopped", State: "stoppedUP",
			Progress: 1, Size: 6000, SavePath: "/stopped", Ratio: 2.0, AddedOn: 1700000006,
		},
		{
			Hash: "7777777777777777777777777777777777777777", Name: "Error", State: "error",
			Progress: 0.1, Size: 7000, AmountLeft: 6300, Eta: -1, SavePath: "/err",
			AddedOn: 1700000007,
		},
		{
			Hash: "8888888888888888888888888888888888888888", Name: "Missing", State: "missingFiles",
			Progress: 0.2, Size: 8000, AmountLeft: 6400, Eta: -1, SavePath: "/missing",
			AddedOn: 1700000008,
		},
	}
}

func TestQBittorrentLoginAndRelogin(t *testing.T) {
	mock, srv := newMockQBit(t, func(m *mockQBit) {
		m.version = "  v5.0.1 \n"
	})
	client := NewQBittorrent(srv.URL+"/", "admin", "secret")
	ctx := context.Background()

	got, err := client.Ping(ctx)
	if err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if got != "qBittorrent v5.0.1" {
		t.Fatalf("Ping = %q, want %q", got, "qBittorrent v5.0.1")
	}

	mock.mu.Lock()
	loginCount := mock.loginCount
	mock.mu.Unlock()
	if loginCount != 1 {
		t.Fatalf("loginCount = %d, want 1", loginCount)
	}

	mock.mu.Lock()
	mock.sid = "sid-2"
	mock.mu.Unlock()

	got, err = client.Ping(ctx)
	if err != nil {
		t.Fatalf("Ping after session expiry: %v", err)
	}
	if got != "qBittorrent v5.0.1" {
		t.Fatalf("Ping after relogin = %q", got)
	}
	mock.mu.Lock()
	loginCount = mock.loginCount
	mock.mu.Unlock()
	if loginCount != 2 {
		t.Fatalf("loginCount after 403 relogin = %d, want 2", loginCount)
	}
}

func TestQBittorrentAuthDisabledLAN(t *testing.T) {
	mock, srv := newMockQBit(t, func(m *mockQBit) {
		m.requireAuth = false
	})
	client := NewQBittorrent(srv.URL, "", "")
	got, err := client.Ping(context.Background())
	if err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if got != "qBittorrent v5.0.1" {
		t.Fatalf("Ping = %q", got)
	}
	mock.mu.Lock()
	loginCount := mock.loginCount
	mock.mu.Unlock()
	if loginCount != 0 {
		t.Fatalf("loginCount = %d, want 0 when auth is disabled", loginCount)
	}
}

func TestQBittorrentListMappingAndStableIDs(t *testing.T) {
	mock, srv := newMockQBit(t, func(m *mockQBit) {
		m.torrents = fixtureTorrents()
	})
	client := NewQBittorrent(srv.URL, "admin", "secret")
	ctx := context.Background()

	list, err := client.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != len(fixtureTorrents()) {
		t.Fatalf("List returned %d torrents, want %d", len(list), len(fixtureTorrents()))
	}

	byHash := make(map[string]transmission.Torrent, len(list))
	seenIDs := make(map[int]bool, len(list))
	for _, torrent := range list {
		if torrent.ID <= 0 {
			t.Fatalf("torrent %s has non-positive ID %d", torrent.Hash, torrent.ID)
		}
		if seenIDs[torrent.ID] {
			t.Fatalf("duplicate ID %d", torrent.ID)
		}
		seenIDs[torrent.ID] = true
		byHash[torrent.Hash] = torrent
	}

	paused := byHash["1111111111111111111111111111111111111111"]
	if paused.Status != 0 || paused.StatusLabel != "stopped" {
		t.Fatalf("paused state = (%d, %q), want (0, stopped)", paused.Status, paused.StatusLabel)
	}
	if paused.ETA != -1 {
		t.Fatalf("paused ETA = %d, want -1", paused.ETA)
	}

	downloading := byHash["2222222222222222222222222222222222222222"]
	if downloading.Name != "Downloading" || downloading.Status != 4 || downloading.StatusLabel != "downloading" {
		t.Fatalf("downloading mapping = %+v", downloading)
	}
	if downloading.PercentDone != 0.5 || downloading.TotalSize != 2000 || downloading.LeftUntilDone != 1000 {
		t.Fatalf("downloading sizes = %+v", downloading)
	}
	if downloading.RateDownload != 1234 || downloading.RateUpload != 567 || downloading.ETA != 120 {
		t.Fatalf("downloading rates = %+v", downloading)
	}
	if downloading.DownloadDir != "/tv" || downloading.UploadRatio != 0.3 || downloading.AddedDate != 1700000002 {
		t.Fatalf("downloading metadata = %+v", downloading)
	}
	if downloading.PeersSending != 5 || downloading.PeersGetting != 4 {
		t.Fatalf("downloading peers = (%d, %d), want (5, 4)", downloading.PeersSending, downloading.PeersGetting)
	}

	stalled := byHash["3333333333333333333333333333333333333333"]
	if stalled.Status != 4 || stalled.StatusLabel != "downloading" {
		t.Fatalf("stalled state = (%d, %q)", stalled.Status, stalled.StatusLabel)
	}
	if stalled.ETA != -1 {
		t.Fatalf("stalled ETA = %d, want -1 for 8640000 sentinel", stalled.ETA)
	}

	checking := byHash["4444444444444444444444444444444444444444"]
	if checking.Status != 2 || checking.StatusLabel != "verifying" {
		t.Fatalf("checking state = (%d, %q), want (2, verifying)", checking.Status, checking.StatusLabel)
	}

	seeding := byHash["5555555555555555555555555555555555555555"]
	if seeding.Status != 6 || seeding.StatusLabel != "seeding" || seeding.UploadRatio != 1.5 {
		t.Fatalf("seeding mapping = %+v", seeding)
	}

	stopped := byHash["6666666666666666666666666666666666666666"]
	if stopped.Status != 0 || stopped.StatusLabel != "stopped" {
		t.Fatalf("stopped state = (%d, %q)", stopped.Status, stopped.StatusLabel)
	}

	errTorrent := byHash["7777777777777777777777777777777777777777"]
	if errTorrent.Status != 0 || errTorrent.ErrorString != "error" {
		t.Fatalf("error mapping = %+v", errTorrent)
	}
	missing := byHash["8888888888888888888888888888888888888888"]
	if missing.Status != 0 || missing.ErrorString != "missingFiles" {
		t.Fatalf("missingFiles mapping = %+v", missing)
	}

	// Reverse server order and verify hash-based IDs stay stable.
	mock.mu.Lock()
	for i, j := 0, len(mock.torrents)-1; i < j; i, j = i+1, j-1 {
		mock.torrents[i], mock.torrents[j] = mock.torrents[j], mock.torrents[i]
	}
	mock.mu.Unlock()

	listAgain, err := client.List(ctx)
	if err != nil {
		t.Fatalf("second List: %v", err)
	}
	for _, torrent := range listAgain {
		if byHash[torrent.Hash].ID != torrent.ID {
			t.Fatalf("ID for %s changed: %d -> %d", torrent.Hash, byHash[torrent.Hash].ID, torrent.ID)
		}
	}
}

func TestQBittorrentGet(t *testing.T) {
	mock, srv := newMockQBit(t, func(m *mockQBit) {
		m.torrents = fixtureTorrents()[:2]
	})
	client := NewQBittorrent(srv.URL, "admin", "secret")
	ctx := context.Background()

	list, err := client.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	want := list[1]
	got, err := client.Get(ctx, want.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ID != want.ID || got.Hash != want.Hash || got.Name != want.Name || got.Status != want.Status {
		t.Fatalf("Get = %+v, want %+v", *got, want)
	}

	mock.mu.Lock()
	if len(mock.infoQueries) == 0 {
		mock.mu.Unlock()
		t.Fatal("Get did not call torrents/info")
	}
	lastQuery := mock.infoQueries[len(mock.infoQueries)-1]
	mock.mu.Unlock()
	if lastQuery.Get("hashes") != want.Hash {
		t.Fatalf("Get hashes query = %q, want %q", lastQuery.Get("hashes"), want.Hash)
	}

	// Fresh client resolves the same ID by calling List first.
	fresh := NewQBittorrent(srv.URL, "admin", "secret")
	gotFresh, err := fresh.Get(ctx, want.ID)
	if err != nil {
		t.Fatalf("fresh Get: %v", err)
	}
	if gotFresh.Hash != want.Hash || gotFresh.ID != want.ID {
		t.Fatalf("fresh Get = %+v", *gotFresh)
	}

	if _, err := fresh.Get(ctx, 999); err == nil {
		t.Fatal("Get(999) succeeded, want not found error")
	}
}

func TestQBittorrentAdd(t *testing.T) {
	mock, srv := newMockQBit(t, nil)
	client := NewQBittorrent(srv.URL, "admin", "secret")
	ctx := context.Background()

	magnet := "magnet:?xt=urn:btih:ABCDEF0123456789ABCDEF0123456789ABCDEF01&dn=Example"
	result, err := client.Add(ctx, magnet, "/downloads/tv", true)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	wantHash := "abcdef0123456789abcdef0123456789abcdef01"
	if result.Hash != wantHash {
		t.Fatalf("Add hash = %q, want %q", result.Hash, wantHash)
	}
	if result.ID <= 0 {
		t.Fatalf("Add ID = %d, want positive", result.ID)
	}

	mock.mu.Lock()
	if len(mock.addForms) != 1 {
		mock.mu.Unlock()
		t.Fatalf("addForms = %d, want 1", len(mock.addForms))
	}
	form := cloneValues(mock.addForms[0])
	contentType := mock.addTypes[0]
	mock.mu.Unlock()

	if !strings.HasPrefix(contentType, "multipart/form-data;") {
		t.Fatalf("Add Content-Type = %q", contentType)
	}
	if form.Get("urls") != magnet {
		t.Fatalf("urls = %q, want %q", form.Get("urls"), magnet)
	}
	if form.Get("savepath") != "/downloads/tv" {
		t.Fatalf("savepath = %q", form.Get("savepath"))
	}
	if form.Get("paused") != "true" || form.Get("stopped") != "true" {
		t.Fatalf("paused/stopped = (%q, %q), want true/true", form.Get("paused"), form.Get("stopped"))
	}
	if form.Get("autoTMM") != "false" {
		t.Fatalf("autoTMM = %q, want false", form.Get("autoTMM"))
	}

	result, err = client.Add(ctx, "/tmp/file.torrent", "", false)
	if err != nil {
		t.Fatalf("Add without download dir: %v", err)
	}
	if result.Hash != "" || result.ID != 0 {
		t.Fatalf("non-magnet Add result = %+v", result)
	}

	mock.mu.Lock()
	if len(mock.addForms) != 2 {
		mock.mu.Unlock()
		t.Fatalf("addForms = %d, want 2", len(mock.addForms))
	}
	form = cloneValues(mock.addForms[1])
	mock.mu.Unlock()
	if form.Get("urls") != "/tmp/file.torrent" {
		t.Fatalf("urls = %q", form.Get("urls"))
	}
	if form.Get("paused") != "false" || form.Get("stopped") != "false" {
		t.Fatalf("paused/stopped = (%q, %q), want false/false", form.Get("paused"), form.Get("stopped"))
	}
	if _, ok := form["savepath"]; ok {
		t.Fatalf("savepath present for empty download dir: %q", form.Get("savepath"))
	}
	if _, ok := form["autoTMM"]; ok {
		t.Fatalf("autoTMM present for empty download dir: %q", form.Get("autoTMM"))
	}

	mock.mu.Lock()
	mock.addResponse = "Fails."
	mock.mu.Unlock()
	if _, err := client.Add(ctx, magnet, "", false); err == nil {
		t.Fatal("Add with Fails. response succeeded, want error")
	}
}

func TestQBittorrentGetSpeedStateAndSetAltSpeed(t *testing.T) {
	mock, srv := newMockQBit(t, func(m *mockQBit) {
		m.speedMode = "0"
		m.altDL = 204800
		m.altUp = 102400
	})
	client := NewQBittorrent(srv.URL, "admin", "secret")
	ctx := context.Background()

	state, err := client.GetSpeedState(ctx)
	if err != nil {
		t.Fatalf("GetSpeedState: %v", err)
	}
	if state.AltSpeedEnabled {
		t.Fatal("AltSpeedEnabled = true, want false")
	}
	if state.AltSpeedDownKB != 200 || state.AltSpeedUpKB != 100 {
		t.Fatalf("alt speed KB = (%d, %d), want (200, 100)", state.AltSpeedDownKB, state.AltSpeedUpKB)
	}

	if err := client.SetAltSpeed(ctx, false); err != nil {
		t.Fatalf("SetAltSpeed(false): %v", err)
	}
	mock.mu.Lock()
	toggleCount := mock.toggleCount
	mock.mu.Unlock()
	if toggleCount != 0 {
		t.Fatalf("toggleCount = %d, want 0 when already disabled", toggleCount)
	}

	if err := client.SetAltSpeed(ctx, true); err != nil {
		t.Fatalf("SetAltSpeed(true): %v", err)
	}
	mock.mu.Lock()
	toggleCount = mock.toggleCount
	mock.mu.Unlock()
	if toggleCount != 1 {
		t.Fatalf("toggleCount = %d, want 1", toggleCount)
	}

	if err := client.SetAltSpeed(ctx, true); err != nil {
		t.Fatalf("second SetAltSpeed(true): %v", err)
	}
	mock.mu.Lock()
	toggleCount = mock.toggleCount
	mock.mu.Unlock()
	if toggleCount != 1 {
		t.Fatalf("toggleCount = %d, want 1 when already enabled", toggleCount)
	}

	state, err = client.GetSpeedState(ctx)
	if err != nil {
		t.Fatalf("GetSpeedState after toggle: %v", err)
	}
	if !state.AltSpeedEnabled {
		t.Fatal("AltSpeedEnabled = false, want true")
	}
	if state.AltSpeedDownKB != 200 || state.AltSpeedUpKB != 100 {
		t.Fatalf("alt speed KB after toggle = (%d, %d)", state.AltSpeedDownKB, state.AltSpeedUpKB)
	}
}

func TestQBittorrentActionsV5(t *testing.T) {
	mock, srv := newMockQBit(t, func(m *mockQBit) {
		m.torrents = fixtureTorrents()[:1]
	})
	client := NewQBittorrent(srv.URL, "admin", "secret")
	ctx := context.Background()

	list, err := client.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	id := list[0].ID
	hash := list[0].Hash

	if err := client.Action(ctx, id, "start"); err != nil {
		t.Fatalf("Action start: %v", err)
	}
	if err := client.Action(ctx, id, "stop"); err != nil {
		t.Fatalf("Action stop: %v", err)
	}
	if err := client.Action(ctx, id, "remove"); err != nil {
		t.Fatalf("Action remove: %v", err)
	}
	if err := client.Action(ctx, id, "delete"); err != nil {
		t.Fatalf("Action delete: %v", err)
	}
	if err := client.Action(ctx, id, "bogus"); err == nil {
		t.Fatal("bogus action succeeded, want error")
	}

	mock.mu.Lock()
	defer mock.mu.Unlock()
	starts := mock.actionCalls["start"]
	if len(starts) != 1 || starts[0].Get("hashes") != hash {
		t.Fatalf("start calls = %v", starts)
	}
	if len(mock.actionCalls["resume"]) != 0 {
		t.Fatalf("unexpected resume calls = %v", mock.actionCalls["resume"])
	}
	stops := mock.actionCalls["stop"]
	if len(stops) != 1 || stops[0].Get("hashes") != hash {
		t.Fatalf("stop calls = %v", stops)
	}
	if len(mock.actionCalls["pause"]) != 0 {
		t.Fatalf("unexpected pause calls = %v", mock.actionCalls["pause"])
	}
	if len(mock.deleteCalls) != 2 {
		t.Fatalf("delete calls = %d, want 2", len(mock.deleteCalls))
	}
	if mock.deleteCalls[0].Get("hashes") != hash || mock.deleteCalls[0].Get("deleteFiles") != "false" {
		t.Fatalf("remove form = %v", mock.deleteCalls[0])
	}
	if mock.deleteCalls[1].Get("hashes") != hash || mock.deleteCalls[1].Get("deleteFiles") != "true" {
		t.Fatalf("delete form = %v", mock.deleteCalls[1])
	}
}

func TestQBittorrentActionsLegacyFallback(t *testing.T) {
	mock, srv := newMockQBit(t, func(m *mockQBit) {
		m.legacy = true
		m.torrents = fixtureTorrents()[:1]
	})
	client := NewQBittorrent(srv.URL, "admin", "secret")
	ctx := context.Background()

	list, err := client.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	id := list[0].ID
	hash := list[0].Hash

	if err := client.Action(ctx, id, "start"); err != nil {
		t.Fatalf("Action start legacy: %v", err)
	}
	if err := client.Action(ctx, id, "stop"); err != nil {
		t.Fatalf("Action stop legacy: %v", err)
	}

	mock.mu.Lock()
	defer mock.mu.Unlock()
	if len(mock.actionCalls["start"]) != 0 || len(mock.actionCalls["stop"]) != 0 {
		t.Fatalf("v5 actions recorded on legacy server: %v", mock.actionCalls)
	}
	resumes := mock.actionCalls["resume"]
	if len(resumes) != 1 || resumes[0].Get("hashes") != hash {
		t.Fatalf("resume calls = %v", resumes)
	}
	pauses := mock.actionCalls["pause"]
	if len(pauses) != 1 || pauses[0].Get("hashes") != hash {
		t.Fatalf("pause calls = %v", pauses)
	}
}

func TestQBittorrentActionUncachedID(t *testing.T) {
	_, srv := newMockQBit(t, func(m *mockQBit) {
		m.torrents = fixtureTorrents()[:1]
	})
	client := NewQBittorrent(srv.URL, "admin", "secret")
	if err := client.Action(context.Background(), 1, "start"); err != nil {
		t.Fatalf("Action uncached ID: %v", err)
	}
	if err := client.Action(context.Background(), 999, "start"); err == nil {
		t.Fatal("Action(999) succeeded, want error")
	}
}

func TestTransmissionAdapter(t *testing.T) {
	var _ Client = (*TransmissionAdapter)(nil)
	var _ Client = (*QBittorrent)(nil)

	base := transmission.New("127.0.0.1", 9091, "user", "pass")
	adapter := NewTransmission(base)
	var client Client = adapter
	if client.Name() != "transmission" {
		t.Fatalf("Name = %q, want transmission", client.Name())
	}

	nilAdapter := NewTransmission(nil)
	if nilAdapter.Name() != "transmission" {
		t.Fatalf("nil adapter Name = %q", nilAdapter.Name())
	}
}

func TestMagnetHash(t *testing.T) {
	cases := map[string]string{
		"magnet:?xt=urn:btih:ABCDEF0123456789&dn=Test":  "abcdef0123456789",
		"magnet:?xt=urn:btih:aabbccdd&tr=udp://tracker": "aabbccdd",
		"/tmp/not-a-magnet.torrent":                     "",
		"":                                              "",
	}
	for input, want := range cases {
		if got := magnetHash(input); got != want {
			t.Errorf("magnetHash(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestQBittorrentWebAPIVersionDetection(t *testing.T) {
	// qBittorrent 4.x (webapiVersion 2.9.3): goes straight to resume/pause
	// without ever hitting v5 start/stop, and caches webapiVersion.
	mock4, srv4 := newMockQBit(t, func(m *mockQBit) {
		m.webapiVersion = "2.9.3"
		m.torrents = fixtureTorrents()[:1]
	})
	c4 := NewQBittorrent(srv4.URL, "admin", "secret")
	ctx := context.Background()
	list, err := c4.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if err := c4.Action(ctx, list[0].ID, "start"); err != nil {
		t.Fatalf("start v4: %v", err)
	}
	if err := c4.Action(ctx, list[0].ID, "stop"); err != nil {
		t.Fatalf("stop v4: %v", err)
	}
	mock4.mu.Lock()
	if mock4.apiVerCalls != 1 {
		t.Fatalf("webapiVersion calls = %d, want 1 (cached)", mock4.apiVerCalls)
	}
	if len(mock4.actionCalls["start"]) != 0 || len(mock4.actionCalls["stop"]) != 0 {
		t.Fatalf("v4 client unexpectedly called v5 endpoints: %v", mock4.actionCalls)
	}
	if len(mock4.actionCalls["resume"]) != 1 || len(mock4.actionCalls["pause"]) != 1 {
		t.Fatalf("v4 client expected resume+pause, got %v", mock4.actionCalls)
	}
	mock4.mu.Unlock()

	// qBittorrent 5.x (webapiVersion 2.11.0): uses start/stop directly.
	mock5, srv5 := newMockQBit(t, func(m *mockQBit) {
		m.webapiVersion = "2.11.0"
		m.torrents = fixtureTorrents()[:1]
	})
	c5 := NewQBittorrent(srv5.URL, "admin", "secret")
	list, _ = c5.List(ctx)
	if err := c5.Action(ctx, list[0].ID, "start"); err != nil {
		t.Fatalf("start v5: %v", err)
	}
	if err := c5.Action(ctx, list[0].ID, "stop"); err != nil {
		t.Fatalf("stop v5: %v", err)
	}
	mock5.mu.Lock()
	if len(mock5.actionCalls["start"]) != 1 || len(mock5.actionCalls["stop"]) != 1 {
		t.Fatalf("v5 client expected start+stop, got %v", mock5.actionCalls)
	}
	mock5.mu.Unlock()
}

func TestQBittorrentAddTorrentBytes(t *testing.T) {
	mock, srv := newMockQBit(t, nil)
	client := NewQBittorrent(srv.URL, "admin", "secret")
	payload := []byte("d8:announce20:http://tracker/annce4:infod4:name4:testee")

	res, err := client.AddTorrentBytes(context.Background(), "private-release", payload, "/data/downloads/Movies", false)
	if err != nil {
		t.Fatalf("AddTorrentBytes: %v", err)
	}
	if res.Name != "private-release.torrent" {
		t.Fatalf("Name = %q, want private-release.torrent", res.Name)
	}

	mock.mu.Lock()
	defer mock.mu.Unlock()
	if len(mock.addFiles) != 1 || string(mock.addFiles[0]) != string(payload) {
		t.Fatalf("uploaded torrent bytes mismatch: %q", mock.addFiles)
	}
	if len(mock.addNames) != 1 || mock.addNames[0] != "private-release.torrent" {
		t.Fatalf("uploaded filename = %v", mock.addNames)
	}
	if mock.addForms[0].Get("savepath") != "/data/downloads/Movies" {
		t.Fatalf("savepath = %q", mock.addForms[0].Get("savepath"))
	}
}

func TestTransmissionAdapterAddTorrentBytes(t *testing.T) {
	var gotMethod string
	var gotMeta string
	var gotDir string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method    string         `json:"method"`
			Arguments map[string]any `json:"arguments"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotMethod = req.Method
		gotMeta, _ = req.Arguments["metainfo"].(string)
		gotDir, _ = req.Arguments["download-dir"].(string)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"result": "success",
			"arguments": map[string]any{
				"torrent-added": map[string]any{"id": 7, "name": "Private.Movie", "hashString": "deadbeef"},
			},
		})
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	host := u.Hostname()
	port := 0
	for _, c := range u.Port() {
		port = port*10 + int(c-'0')
	}
	adapter := NewTransmission(transmission.New(host, port, "", ""))
	res, err := adapter.AddTorrentBytes(context.Background(), "test.torrent", []byte("d8:announce4:testee"), "/mnt/media/Movies", false)
	if err != nil {
		t.Fatalf("AddTorrentBytes: %v", err)
	}
	if gotMethod != "torrent-add" || gotMeta == "" || gotDir != "/mnt/media/Movies" {
		t.Fatalf("rpc call mismatch: method=%q metainfo=%q dir=%q", gotMethod, gotMeta, gotDir)
	}
	if res.ID != 7 || res.Hash != "deadbeef" {
		t.Fatalf("unexpected AddResult: %+v", res)
	}
}
