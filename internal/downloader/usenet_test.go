package downloader

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/andreisugu/flintarr/internal/transmission"
)

func cloneUSQuery(values url.Values) url.Values {
	out := make(url.Values, len(values))
	for key, vals := range values {
		out[key] = append([]string(nil), vals...)
	}
	return out
}

type mockSAB struct {
	mu sync.Mutex

	apiKey         string
	version        string
	speedLimit     string
	speedLimitAbs  string
	kbpersec       string
	slots          []map[string]any
	historySlots   []map[string]any
	addURLID       string
	addFileID      string
	queueDeleteVal string
	forcedStatus   int
	forcedBody     string

	apiRequests           []url.Values
	configRequests        []url.Values
	queueActionRequests   []url.Values
	queueDeleteRequests   []url.Values
	historyDeleteRequests []url.Values
	addURLRequests        []url.Values
	addFileRequests       []url.Values
	addFileName           string
	addFileContent        []byte
	addFileFields         map[string]string
}

func (m *mockSAB) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api" {
		http.NotFound(w, r)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	query := r.URL.Query()
	m.apiRequests = append(m.apiRequests, cloneUSQuery(query))
	if m.forcedStatus != 0 {
		w.WriteHeader(m.forcedStatus)
		_, _ = io.WriteString(w, m.forcedBody)
		return
	}

	switch query.Get("mode") {
	case "version":
		_ = json.NewEncoder(w).Encode(map[string]any{"version": m.version})
	case "queue":
		if name := query.Get("name"); name != "" {
			if name == "delete" {
				m.queueDeleteRequests = append(m.queueDeleteRequests, cloneUSQuery(query))
				switch m.queueDeleteVal {
				case "":
					// Empty 200 response: caller must fall back to history delete.
				case "false":
					_, _ = io.WriteString(w, `{"status":false}`)
				default:
					_, _ = io.WriteString(w, `{"status":true}`)
				}
				return
			}
			m.queueActionRequests = append(m.queueActionRequests, cloneUSQuery(query))
			_, _ = io.WriteString(w, `{"status":true}`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"queue": map[string]any{
				"speedlimit":     m.speedLimit,
				"speedlimit_abs": m.speedLimitAbs,
				"kbpersec":       m.kbpersec,
				"slots":          m.slots,
			},
		})
	case "history":
		if name := query.Get("name"); name != "" {
			m.historyDeleteRequests = append(m.historyDeleteRequests, cloneUSQuery(query))
			_, _ = io.WriteString(w, `{"status":true}`)
			return
		}
		slots := m.historySlots
		if limitText := query.Get("limit"); limitText != "" {
			if limit, err := strconv.Atoi(limitText); err == nil && limit >= 0 && len(slots) > limit {
				slots = slots[:limit]
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"history": map[string]any{"slots": slots},
		})
	case "config":
		m.configRequests = append(m.configRequests, cloneUSQuery(query))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"config": map[string]any{"name": query.Get("name"), "value": query.Get("value")},
		})
	case "addurl":
		m.addURLRequests = append(m.addURLRequests, cloneUSQuery(query))
		id := m.addURLID
		if id == "" {
			id = "SABnzbd_nzo_url"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": true, "nzo_ids": []string{id}})
	case "addfile":
		m.addFileRequests = append(m.addFileRequests, cloneUSQuery(query))
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, "bad multipart", http.StatusBadRequest)
			return
		}
		fields := make(map[string]string)
		if r.MultipartForm != nil {
			for key, vals := range r.MultipartForm.Value {
				if len(vals) > 0 {
					fields[key] = vals[0]
				}
			}
			for _, fhs := range r.MultipartForm.File["name"] {
				if file, err := fhs.Open(); err == nil {
					content, _ := io.ReadAll(file)
					_ = file.Close()
					m.addFileName = fhs.Filename
					m.addFileContent = content
				}
			}
		}
		m.addFileFields = fields
		id := m.addFileID
		if id == "" {
			id = "SABnzbd_nzo_file"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": true, "nzo_ids": []string{id}})
	default:
		http.NotFound(w, r)
	}
}

func newMockSAB(t *testing.T, configure func(*mockSAB)) (*mockSAB, *httptest.Server) {
	t.Helper()
	mock := &mockSAB{
		apiKey:  "sab-secret-key-123",
		version: "4.3.2",
	}
	if configure != nil {
		configure(mock)
	}
	srv := httptest.NewServer(mock)
	t.Cleanup(srv.Close)
	return mock, srv
}

func TestSABnzbdPingAndAPIKeyRedaction(t *testing.T) {
	mock, srv := newMockSAB(t, nil)
	ctx := context.Background()
	client := NewSABnzbd(srv.URL+"/", mock.apiKey)
	if client.Name() != "sabnzbd" {
		t.Fatalf("Name = %q, want sabnzbd", client.Name())
	}

	got, err := client.Ping(ctx)
	if err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if got != "SABnzbd 4.3.2" {
		t.Fatalf("Ping = %q, want SABnzbd 4.3.2", got)
	}

	mock.mu.Lock()
	if len(mock.apiRequests) == 0 {
		mock.mu.Unlock()
		t.Fatal("Ping made no API request")
	}
	reqQuery := cloneUSQuery(mock.apiRequests[0])
	mock.mu.Unlock()
	if reqQuery.Get("mode") != "version" || reqQuery.Get("output") != "json" {
		t.Fatalf("Ping query = %v", reqQuery)
	}
	if reqQuery.Get("apikey") != mock.apiKey {
		t.Fatalf("Ping apikey = %q, want %q", reqQuery.Get("apikey"), mock.apiKey)
	}

	for _, status := range []int{http.StatusUnauthorized, http.StatusInternalServerError} {
		mock.mu.Lock()
		mock.forcedStatus = status
		mock.forcedBody = "failure apikey=" + mock.apiKey + " key=" + url.QueryEscape(mock.apiKey)
		mock.mu.Unlock()

		_, err := client.Ping(ctx)
		if err == nil {
			t.Fatalf("Ping with HTTP %d succeeded, want error", status)
		}
		if strings.Contains(err.Error(), mock.apiKey) || strings.Contains(err.Error(), url.QueryEscape(mock.apiKey)) {
			t.Fatalf("Ping HTTP %d error leaked API key: %v", status, err)
		}
	}
}

func TestSABnzbdSpeedStateAndSetAltSpeed(t *testing.T) {
	mock, srv := newMockSAB(t, func(m *mockSAB) {
		m.speedLimit = "50"
		m.speedLimitAbs = "256"
		m.kbpersec = "123.50"
	})
	ctx := context.Background()
	client := NewSABnzbd(srv.URL, mock.apiKey)

	state, err := client.GetSpeedState(ctx)
	if err != nil {
		t.Fatalf("GetSpeedState: %v", err)
	}
	if !state.AltSpeedEnabled || state.AltSpeedDownKB != 256 {
		t.Fatalf("state = %+v, want enabled with 256 KB down", state)
	}

	for _, tc := range []struct {
		limit   string
		enabled bool
	}{
		{"100", false},
		{"0", false},
		{"", false},
		{"1", true},
		{"99", true},
	} {
		mock.mu.Lock()
		mock.speedLimit = tc.limit
		mock.mu.Unlock()
		state, err = client.GetSpeedState(ctx)
		if err != nil {
			t.Fatalf("GetSpeedState(%q): %v", tc.limit, err)
		}
		if state.AltSpeedEnabled != tc.enabled {
			t.Fatalf("speedlimit %q enabled = %v, want %v", tc.limit, state.AltSpeedEnabled, tc.enabled)
		}
	}

	if err := client.SetAltSpeed(ctx, true); err != nil {
		t.Fatalf("SetAltSpeed(true): %v", err)
	}
	if err := client.SetAltSpeed(ctx, false); err != nil {
		t.Fatalf("SetAltSpeed(false): %v", err)
	}

	mock.mu.Lock()
	defer mock.mu.Unlock()
	if len(mock.configRequests) != 2 {
		t.Fatalf("config requests = %d, want 2", len(mock.configRequests))
	}
	first := mock.configRequests[0]
	if first.Get("mode") != "config" || first.Get("name") != "speedlimit" || first.Get("value") != "50" {
		t.Fatalf("SetAltSpeed(true) query = %v", first)
	}
	if first.Get("apikey") != mock.apiKey {
		t.Fatalf("SetAltSpeed apikey = %q", first.Get("apikey"))
	}
	second := mock.configRequests[1]
	if second.Get("value") != "100" {
		t.Fatalf("SetAltSpeed(false) query = %v", second)
	}
}

func TestSABnzbdListGetAndStableIDs(t *testing.T) {
	mock, srv := newMockSAB(t, func(m *mockSAB) {
		m.kbpersec = "100.00"
		m.slots = []map[string]any{
			{
				"nzo_id": "nzo-downloading", "filename": "Release.One", "status": "Downloading",
				"percentage": "42.5", "mb": "100.00", "mbleft": "57.50", "timeleft": "01:02:03",
			},
			{
				"nzo_id": "nzo-paused", "filename": "Release.Two", "status": "Paused",
				"percentage": "10", "mb": "10", "mbleft": "9", "timeleft": "",
			},
		}
		m.historySlots = []map[string]any{
			{
				"nzo_id": "nzo-complete", "name": "Completed Release", "status": "Completed",
				"bytes": 2048, "storage": "/downloads/complete", "fail_message": "",
			},
			{
				"nzo_id": "nzo-failed", "name": "Failed Release", "status": "Failed",
				"bytes": "4096", "storage": "/downloads/failed", "fail_message": "CRC mismatch",
			},
		}
	})
	ctx := context.Background()
	client := NewSABnzbd(srv.URL, mock.apiKey)

	list, err := client.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 4 {
		t.Fatalf("List returned %d torrents, want 4", len(list))
	}
	byHash := make(map[string]transmission.Torrent, len(list))
	seenIDs := make(map[int]bool, len(list))
	for _, item := range list {
		if item.ID <= 0 {
			t.Fatalf("torrent %s has non-positive ID %d", item.Hash, item.ID)
		}
		if seenIDs[item.ID] {
			t.Fatalf("duplicate ID %d", item.ID)
		}
		seenIDs[item.ID] = true
		byHash[item.Hash] = item
	}

	downloading := byHash["nzo-downloading"]
	if downloading.Name != "Release.One" || downloading.Status != 4 || downloading.StatusLabel != "downloading" {
		t.Fatalf("downloading mapping = %+v", downloading)
	}
	if downloading.PercentDone != 0.425 {
		t.Fatalf("downloading percent = %v, want 0.425", downloading.PercentDone)
	}
	if downloading.TotalSize != 100*1024*1024 || downloading.LeftUntilDone != int64(57.5*1024*1024) {
		t.Fatalf("downloading sizes = %+v", downloading)
	}
	if downloading.RateDownload != 100*1024 || downloading.ETA != 3723 {
		t.Fatalf("downloading rate/eta = %+v", downloading)
	}

	paused := byHash["nzo-paused"]
	if paused.Status != 0 || paused.StatusLabel != "paused" || paused.RateDownload != 0 || paused.ETA != -1 {
		t.Fatalf("paused mapping = %+v", paused)
	}
	if paused.PercentDone != 0.1 || paused.TotalSize != 10*1024*1024 || paused.LeftUntilDone != 9*1024*1024 {
		t.Fatalf("paused progress = %+v", paused)
	}

	completed := byHash["nzo-complete"]
	if completed.Status != 6 || completed.StatusLabel != "seeding" || completed.PercentDone != 1.0 {
		t.Fatalf("completed mapping = %+v", completed)
	}
	if completed.TotalSize != 2048 || completed.DownloadDir != "/downloads/complete" || completed.ErrorString != "" {
		t.Fatalf("completed metadata = %+v", completed)
	}

	failed := byHash["nzo-failed"]
	if failed.Status != 6 || failed.StatusLabel != "error" || failed.TotalSize != 4096 {
		t.Fatalf("failed mapping = %+v", failed)
	}
	if failed.DownloadDir != "/downloads/failed" || failed.ErrorString != "CRC mismatch" {
		t.Fatalf("failed metadata = %+v", failed)
	}

	mock.mu.Lock()
	if len(mock.apiRequests) < 2 {
		mock.mu.Unlock()
		t.Fatal("List did not issue queue and history requests")
	}
	foundQueue, foundHistory := false, false
	for _, req := range mock.apiRequests {
		switch req.Get("mode") {
		case "queue":
			foundQueue = true
		case "history":
			foundHistory = true
			if req.Get("limit") != "30" {
				mock.mu.Unlock()
				t.Fatalf("history limit = %q, want 30", req.Get("limit"))
			}
		}
	}
	mock.slots[0], mock.slots[1] = mock.slots[1], mock.slots[0]
	mock.historySlots[0], mock.historySlots[1] = mock.historySlots[1], mock.historySlots[0]
	mock.mu.Unlock()
	if !foundQueue || !foundHistory {
		t.Fatalf("List requests missing: queue=%v history=%v", foundQueue, foundHistory)
	}

	listAgain, err := client.List(ctx)
	if err != nil {
		t.Fatalf("second List: %v", err)
	}
	for _, item := range listAgain {
		if byHash[item.Hash].ID != item.ID {
			t.Fatalf("ID for %s changed: %d -> %d", item.Hash, byHash[item.Hash].ID, item.ID)
		}
	}

	want := downloading
	got, err := client.Get(ctx, want.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ID != want.ID || got.Name != want.Name || got.Hash != want.Hash {
		t.Fatalf("Get = %+v, want %+v", *got, want)
	}
	if _, err := client.Get(ctx, 999999999); err == nil {
		t.Fatal("Get(unknown) succeeded, want error")
	}

	fresh := NewSABnzbd(srv.URL, mock.apiKey)
	freshGot, err := fresh.Get(ctx, want.ID)
	if err != nil {
		t.Fatalf("fresh Get: %v", err)
	}
	if freshGot.ID != want.ID || freshGot.Name != want.Name {
		t.Fatalf("fresh Get = %+v, want %+v", *freshGot, want)
	}
}

func TestSABnzbdAddAndAddTorrentBytes(t *testing.T) {
	mock, srv := newMockSAB(t, func(m *mockSAB) {
		m.addURLID = "SABnzbd_nzo_url"
		m.addFileID = "SABnzbd_nzo_file"
	})
	ctx := context.Background()
	client := NewSABnzbd(srv.URL, mock.apiKey)

	urlStr := "https://indexer.example/release.nzb"
	result, err := client.Add(ctx, urlStr, "tv", true)
	if err != nil {
		t.Fatalf("Add paused: %v", err)
	}
	if result.Name != urlStr || result.Hash != "SABnzbd_nzo_url" || result.ID <= 0 {
		t.Fatalf("Add result = %+v", result)
	}

	mock.mu.Lock()
	if len(mock.addURLRequests) != 1 {
		mock.mu.Unlock()
		t.Fatalf("addURL requests = %d, want 1", len(mock.addURLRequests))
	}
	addQuery := cloneUSQuery(mock.addURLRequests[0])
	mock.mu.Unlock()
	if addQuery.Get("mode") != "addurl" || addQuery.Get("name") != urlStr || addQuery.Get("output") != "json" {
		t.Fatalf("Add query = %v", addQuery)
	}
	if addQuery.Get("priority") != "-2" || addQuery.Get("cat") != "tv" {
		t.Fatalf("Add paused/category query = %v", addQuery)
	}
	if addQuery.Get("apikey") != mock.apiKey {
		t.Fatalf("Add apikey = %q", addQuery.Get("apikey"))
	}

	_, err = client.Add(ctx, urlStr, "/downloads/tv", false)
	if err != nil {
		t.Fatalf("Add unpaused: %v", err)
	}
	mock.mu.Lock()
	if len(mock.addURLRequests) != 2 {
		mock.mu.Unlock()
		t.Fatal("second Add request missing")
	}
	addQuery = cloneUSQuery(mock.addURLRequests[1])
	mock.mu.Unlock()
	if addQuery.Get("priority") != "" {
		t.Fatalf("unpaused Add priority = %q, want empty", addQuery.Get("priority"))
	}
	if addQuery.Get("cat") != "" {
		t.Fatalf("path downloadDir should not set cat, got %q", addQuery.Get("cat"))
	}

	payload := []byte("d8:announce0:e")
	result, err = client.AddTorrentBytes(ctx, "", payload, "movies", true)
	if err != nil {
		t.Fatalf("AddTorrentBytes: %v", err)
	}
	if result.Name != "release.nzb" || result.Hash != "SABnzbd_nzo_file" || result.ID <= 0 {
		t.Fatalf("AddTorrentBytes result = %+v", result)
	}

	mock.mu.Lock()
	if len(mock.addFileRequests) != 1 {
		mock.mu.Unlock()
		t.Fatal("addfile request missing")
	}
	fileQuery := cloneUSQuery(mock.addFileRequests[0])
	gotName := mock.addFileName
	gotContent := append([]byte(nil), mock.addFileContent...)
	gotFields := make(map[string]string, len(mock.addFileFields))
	for key, value := range mock.addFileFields {
		gotFields[key] = value
	}
	mock.mu.Unlock()
	if fileQuery.Get("mode") != "addfile" || fileQuery.Get("output") != "json" || fileQuery.Get("apikey") != mock.apiKey {
		t.Fatalf("addfile query = %v", fileQuery)
	}
	if gotName != "release.nzb" || string(gotContent) != string(payload) {
		t.Fatalf("uploaded file = (%q, %q), want (release.nzb, %q)", gotName, gotContent, payload)
	}
	if gotFields["priority"] != "-2" || gotFields["cat"] != "movies" {
		t.Fatalf("addfile fields = %v", gotFields)
	}

	result, err = client.AddTorrentBytes(ctx, "custom.nzb", payload, "/abs/path", false)
	if err != nil {
		t.Fatalf("AddTorrentBytes custom: %v", err)
	}
	if result.Name != "custom.nzb" {
		t.Fatalf("custom result Name = %q", result.Name)
	}
	mock.mu.Lock()
	customName := mock.addFileName
	customFields := make(map[string]string, len(mock.addFileFields))
	for key, value := range mock.addFileFields {
		customFields[key] = value
	}
	mock.mu.Unlock()
	if customName != "custom.nzb" {
		t.Fatalf("custom filename = %q", customName)
	}
	if customFields["priority"] != "" || customFields["cat"] != "" {
		t.Fatalf("custom fields = %v, want no priority/cat", customFields)
	}

	if _, err := client.AddTorrentBytes(ctx, "empty.nzb", nil, "", false); err == nil {
		t.Fatal("AddTorrentBytes(empty) succeeded, want error")
	}

	mock.mu.Lock()
	mock.forcedStatus = http.StatusInternalServerError
	mock.forcedBody = "broken key=" + mock.apiKey
	mock.mu.Unlock()
	if _, err := client.Add(ctx, urlStr, "", false); err == nil {
		t.Fatal("Add HTTP 500 succeeded, want error")
	} else if strings.Contains(err.Error(), mock.apiKey) {
		t.Fatalf("Add error leaked API key: %v", err)
	}
	if _, err := client.AddTorrentBytes(ctx, "x.nzb", payload, "", false); err == nil {
		t.Fatal("AddTorrentBytes HTTP 500 succeeded, want error")
	} else if strings.Contains(err.Error(), mock.apiKey) {
		t.Fatalf("AddTorrentBytes error leaked API key: %v", err)
	}
}

func TestSABnzbdAction(t *testing.T) {
	mock, srv := newMockSAB(t, func(m *mockSAB) {
		m.slots = []map[string]any{
			{
				"nzo_id": "nzo-action", "filename": "Action Release", "status": "Downloading",
				"percentage": "1", "mb": "1", "mbleft": "1", "timeleft": "00:00:01",
			},
		}
		m.queueDeleteVal = "true"
	})
	ctx := context.Background()
	client := NewSABnzbd(srv.URL, mock.apiKey)
	list, err := client.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	id := list[0].ID

	for _, action := range []string{"pause", "stop"} {
		if err := client.Action(ctx, id, action); err != nil {
			t.Fatalf("Action(%s): %v", action, err)
		}
	}
	for _, action := range []string{"resume", "start"} {
		if err := client.Action(ctx, id, action); err != nil {
			t.Fatalf("Action(%s): %v", action, err)
		}
	}

	mock.mu.Lock()
	actions := append([]url.Values(nil), mock.queueActionRequests...)
	mock.mu.Unlock()
	if len(actions) != 4 {
		t.Fatalf("queue action requests = %d, want 4", len(actions))
	}
	wantNames := []string{"pause", "pause", "resume", "resume"}
	for i, wantName := range wantNames {
		if actions[i].Get("mode") != "queue" || actions[i].Get("name") != wantName || actions[i].Get("value") != "nzo-action" {
			t.Fatalf("action request %d = %v, want name %q", i, actions[i], wantName)
		}
	}

	if err := client.Action(ctx, id, "remove"); err != nil {
		t.Fatalf("Action(remove): %v", err)
	}
	mock.mu.Lock()
	queueDeletes := len(mock.queueDeleteRequests)
	historyDeletes := len(mock.historyDeleteRequests)
	mock.queueDeleteVal = "false"
	mock.mu.Unlock()
	if queueDeletes != 1 || historyDeletes != 0 {
		t.Fatalf("remove deletes = queue %d history %d, want 1/0", queueDeletes, historyDeletes)
	}

	if err := client.Action(ctx, id, "delete"); err != nil {
		t.Fatalf("Action(delete): %v", err)
	}
	mock.mu.Lock()
	queueDeletes = len(mock.queueDeleteRequests)
	historyDeletes = len(mock.historyDeleteRequests)
	mock.queueDeleteVal = ""
	mock.mu.Unlock()
	if queueDeletes != 2 || historyDeletes != 1 {
		t.Fatalf("delete fallback deletes = queue %d history %d, want 2/1", queueDeletes, historyDeletes)
	}

	if err := client.Action(ctx, id, "remove-data"); err != nil {
		t.Fatalf("Action(remove-data): %v", err)
	}
	mock.mu.Lock()
	queueDeletes = len(mock.queueDeleteRequests)
	historyDeletes = len(mock.historyDeleteRequests)
	historyReq := cloneUSQuery(mock.historyDeleteRequests[len(mock.historyDeleteRequests)-1])
	actionCount := len(mock.queueActionRequests)
	mock.mu.Unlock()
	if queueDeletes != 3 || historyDeletes != 2 {
		t.Fatalf("remove-data empty fallback deletes = queue %d history %d, want 3/2", queueDeletes, historyDeletes)
	}
	if historyReq.Get("mode") != "history" || historyReq.Get("name") != "delete" || historyReq.Get("value") != "nzo-action" {
		t.Fatalf("history delete query = %v", historyReq)
	}

	if err := client.Action(ctx, id, "verify"); err != nil {
		t.Fatalf("Action(verify): %v", err)
	}
	mock.mu.Lock()
	if len(mock.queueActionRequests) != actionCount {
		mock.mu.Unlock()
		t.Fatal("verify issued a queue action request")
	}
	mock.mu.Unlock()

	if err := client.Action(ctx, id, "bogus"); err == nil {
		t.Fatal("Action(bogus) succeeded, want error")
	}

	fresh := NewSABnzbd(srv.URL, mock.apiKey)
	if err := fresh.Action(ctx, id, "verify"); err != nil {
		t.Fatalf("fresh Action(verify): %v", err)
	}
	if err := fresh.Action(ctx, -42, "pause"); err == nil {
		t.Fatal("Action(unknown id) succeeded, want error")
	}
}

type mockNZBCall struct {
	method string
	params json.RawMessage
}

type mockNZBEdit struct {
	command string
	param   string
	ids     []int
}

type mockNZB struct {
	mu sync.Mutex

	requireAuth bool
	user        string
	pass        string
	version     string

	downloadLimit int64
	groups        []map[string]any
	history       []map[string]any
	appendResult  any

	groupDeleteOK   bool
	historyDeleteOK bool

	forcedStatus int
	forcedBody   string

	calls        []mockNZBCall
	editCalls    []mockNZBEdit
	sawAuth      bool
	lastAuthUser string
	lastAuthPass string
}

func (m *mockNZB) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/jsonrpc" {
		http.NotFound(w, r)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	user, pass, ok := r.BasicAuth()
	m.sawAuth = ok
	m.lastAuthUser = user
	m.lastAuthPass = pass

	if m.requireAuth && (!ok || user != m.user || pass != m.pass) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "Unauthorized")
		return
	}
	if m.forcedStatus != 0 {
		w.WriteHeader(m.forcedStatus)
		_, _ = io.WriteString(w, m.forcedBody)
		return
	}

	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
		ID      json.RawMessage `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	m.calls = append(m.calls, mockNZBCall{method: req.Method, params: append(json.RawMessage(nil), req.Params...)})

	var result any
	switch req.Method {
	case "version":
		result = m.version
	case "status":
		result = map[string]any{"DownloadLimit": m.downloadLimit}
	case "rate":
		result = true
	case "listgroups":
		result = m.groups
	case "history":
		result = m.history
	case "append":
		result = m.appendResult
	case "editqueue":
		var params []json.RawMessage
		if len(req.Params) > 0 {
			_ = json.Unmarshal(req.Params, &params)
		}
		var command, param string
		var ids []int
		if len(params) > 0 {
			_ = json.Unmarshal(params[0], &command)
		}
		if len(params) > 1 {
			_ = json.Unmarshal(params[1], &param)
		}
		if len(params) > 2 {
			_ = json.Unmarshal(params[2], &ids)
		}
		m.editCalls = append(m.editCalls, mockNZBEdit{command: command, param: param, ids: ids})
		switch command {
		case "GroupFinalDelete":
			result = m.groupDeleteOK
		case "HistoryDelete":
			result = m.historyDeleteOK
		default:
			result = true
		}
	default:
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"error":   map[string]any{"code": -32601, "message": "method not found"},
			"id":      req.ID,
		})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"result":  result,
		"id":      req.ID,
	})
}

func newMockNZB(t *testing.T, configure func(*mockNZB)) (*mockNZB, *httptest.Server) {
	t.Helper()
	mock := &mockNZB{
		requireAuth:   true,
		user:          "nzb-user-xyz",
		pass:          "nzb-pass-xyz",
		version:       "21.1",
		appendResult:  4242,
		groupDeleteOK: true,
	}
	if configure != nil {
		configure(mock)
	}
	srv := httptest.NewServer(mock)
	t.Cleanup(srv.Close)
	return mock, srv
}

func decodeNZBParams(t *testing.T, raw json.RawMessage) []any {
	t.Helper()
	var params []any
	if err := json.Unmarshal(raw, &params); err != nil {
		t.Fatalf("decode params: %v (raw=%s)", err, raw)
	}
	return params
}

func TestNZBGetPingAndCredentialRedaction(t *testing.T) {
	mock, srv := newMockNZB(t, nil)
	ctx := context.Background()
	client := NewNZBGet(srv.URL, mock.user, mock.pass)
	if client.Name() != "nzbget" {
		t.Fatalf("Name = %q, want nzbget", client.Name())
	}

	got, err := client.Ping(ctx)
	if err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if got != "NZBGet 21.1" {
		t.Fatalf("Ping = %q, want NZBGet 21.1", got)
	}

	mock.mu.Lock()
	if !mock.sawAuth || mock.lastAuthUser != mock.user || mock.lastAuthPass != mock.pass {
		mock.mu.Unlock()
		t.Fatalf("BasicAuth = (saw=%v, user=%q, pass=%q)", mock.sawAuth, mock.lastAuthUser, mock.lastAuthPass)
	}
	if len(mock.calls) != 1 || mock.calls[0].method != "version" {
		mock.mu.Unlock()
		t.Fatalf("Ping calls = %+v", mock.calls)
	}
	mock.mu.Unlock()

	// Base URL that already ends in /jsonrpc must be used as-is.
	direct := NewNZBGet(srv.URL+"/jsonrpc", mock.user, mock.pass)
	if _, err := direct.Ping(ctx); err != nil {
		t.Fatalf("Ping with /jsonrpc base: %v", err)
	}

	for _, status := range []int{http.StatusUnauthorized, http.StatusInternalServerError} {
		mock.mu.Lock()
		mock.forcedStatus = status
		mock.forcedBody = "failure for " + mock.user + ":" + mock.pass
		mock.mu.Unlock()

		_, err := client.Ping(ctx)
		if err == nil {
			t.Fatalf("Ping with HTTP %d succeeded, want error", status)
		}
		if strings.Contains(err.Error(), mock.user) || strings.Contains(err.Error(), mock.pass) {
			t.Fatalf("Ping HTTP %d error leaked credentials: %v", status, err)
		}
	}
}

func TestNZBGetSpeedStateAndSetAltSpeed(t *testing.T) {
	mock, srv := newMockNZB(t, nil)
	ctx := context.Background()
	client := NewNZBGet(srv.URL, mock.user, mock.pass)

	state, err := client.GetSpeedState(ctx)
	if err != nil {
		t.Fatalf("GetSpeedState(0): %v", err)
	}
	if state.AltSpeedEnabled || state.AltSpeedDownKB != 0 {
		t.Fatalf("state(0) = %+v, want disabled", state)
	}

	mock.mu.Lock()
	mock.downloadLimit = 51200
	mock.mu.Unlock()
	state, err = client.GetSpeedState(ctx)
	if err != nil {
		t.Fatalf("GetSpeedState(51200): %v", err)
	}
	if !state.AltSpeedEnabled || state.AltSpeedDownKB != 50 {
		t.Fatalf("state(51200) = %+v, want enabled 50 KB", state)
	}

	if err := client.SetAltSpeed(ctx, true); err != nil {
		t.Fatalf("SetAltSpeed(true): %v", err)
	}
	if err := client.SetAltSpeed(ctx, false); err != nil {
		t.Fatalf("SetAltSpeed(false): %v", err)
	}

	mock.mu.Lock()
	defer mock.mu.Unlock()
	rateCalls := make([]json.RawMessage, 0, 2)
	for _, call := range mock.calls {
		if call.method == "rate" {
			rateCalls = append(rateCalls, call.params)
		}
	}
	if len(rateCalls) != 2 {
		t.Fatalf("rate calls = %d, want 2", len(rateCalls))
	}
	first := decodeNZBParams(t, rateCalls[0])
	second := decodeNZBParams(t, rateCalls[1])
	if len(first) != 1 || first[0] != float64(1024) {
		t.Fatalf("SetAltSpeed(true) params = %#v, want [1024]", first)
	}
	if len(second) != 1 || second[0] != float64(0) {
		t.Fatalf("SetAltSpeed(false) params = %#v, want [0]", second)
	}
}

func TestNZBGetListGetAndHistoryLimit(t *testing.T) {
	historyFixtures := []map[string]any{
		{
			"NZBID": 201, "Name": "Completed Release", "Status": "SUCCESS/ALL",
			"FileSizeMB": 2, "DestDir": "/downloads/complete",
		},
		{
			"NZBID": 202, "Name": "Failed Release", "Status": "FAILURE/CRC",
			"FileSizeMB": 3, "DestDir": "/downloads/failed",
		},
	}
	for id := 203; id <= 234; id++ {
		historyFixtures = append(historyFixtures, map[string]any{
			"NZBID": id, "Name": "History " + strconv.Itoa(id), "Status": "SUCCESS/ALL",
			"FileSizeMB": 1, "DestDir": "/downloads/history",
		})
	}

	mock, srv := newMockNZB(t, func(m *mockNZB) {
		m.groups = []map[string]any{
			{
				"NZBID": 101, "NZBName": "Active Release", "Status": "DOWNLOADING",
				"FileSizeMB": 100, "RemainingSizeMB": 25, "DestDir": "/downloads/active",
			},
			{
				"NZBID": 102, "NZBName": "Paused Release", "Status": "PAUSED",
				"FileSizeMB": 10, "RemainingSizeMB": 4, "DestDir": "/downloads/paused",
			},
			{
				"NZBID": 103, "NZBName": "LoHi Release", "Status": "QUEUED",
				"FileSizeMB": 0, "FileSizeLo": 2097152, "FileSizeHi": 0,
				"RemainingSizeMB": 0, "RemainingSizeLo": 1048576, "RemainingSizeHi": 0,
				"DestDir": "/downloads/lohi",
			},
		}
		m.history = historyFixtures
	})
	ctx := context.Background()
	client := NewNZBGet(srv.URL, mock.user, mock.pass)

	list, err := client.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 33 {
		t.Fatalf("List returned %d torrents, want 33 (3 groups + 30 history)", len(list))
	}
	byID := make(map[int]transmission.Torrent, len(list))
	for _, item := range list {
		byID[item.ID] = item
	}

	active := byID[101]
	if active.Name != "Active Release" || active.Status != 4 || active.StatusLabel != "downloading" {
		t.Fatalf("active mapping = %+v", active)
	}
	if active.TotalSize != 100*1024*1024 || active.LeftUntilDone != 25*1024*1024 || active.PercentDone != 0.75 {
		t.Fatalf("active sizes = %+v", active)
	}
	if active.DownloadDir != "/downloads/active" {
		t.Fatalf("active dir = %q", active.DownloadDir)
	}

	paused := byID[102]
	if paused.Status != 0 || paused.StatusLabel != "paused" || paused.PercentDone != 0.6 {
		t.Fatalf("paused mapping = %+v", paused)
	}

	lohi := byID[103]
	if lohi.Status != 4 || lohi.StatusLabel != "downloading" {
		t.Fatalf("lohi status = %+v", lohi)
	}
	if lohi.TotalSize != 2097152 || lohi.LeftUntilDone != 1048576 || lohi.PercentDone != 0.5 {
		t.Fatalf("lohi sizes = %+v", lohi)
	}

	completed := byID[201]
	if completed.Name != "Completed Release" || completed.Status != 6 || completed.StatusLabel != "seeding" {
		t.Fatalf("completed mapping = %+v", completed)
	}
	if completed.PercentDone != 1.0 || completed.TotalSize != 2*1024*1024 || completed.DownloadDir != "/downloads/complete" {
		t.Fatalf("completed metadata = %+v", completed)
	}

	failed := byID[202]
	if failed.Status != 6 || failed.StatusLabel != "error" {
		t.Fatalf("failed mapping = %+v", failed)
	}
	if _, ok := byID[230]; !ok {
		t.Fatal("history limit dropped ID 230 within first 30 entries")
	}
	if _, ok := byID[231]; ok {
		t.Fatal("history was not limited to first 30 entries (found ID 231)")
	}

	mock.mu.Lock()
	methods := make([]string, 0, len(mock.calls))
	for _, call := range mock.calls {
		methods = append(methods, call.method)
	}
	mock.mu.Unlock()
	if len(methods) < 2 || methods[0] != "listgroups" || methods[1] != "history" {
		t.Fatalf("List RPC methods = %v", methods)
	}

	got, err := client.Get(ctx, 101)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ID != active.ID || got.Name != active.Name || got.TotalSize != active.TotalSize {
		t.Fatalf("Get = %+v, want %+v", *got, active)
	}
	if _, err := client.Get(ctx, 999); err == nil {
		t.Fatal("Get(unknown) succeeded, want error")
	}
}

func TestNZBGetAddAndAddTorrentBytes(t *testing.T) {
	mock, srv := newMockNZB(t, func(m *mockNZB) {
		m.appendResult = 4242
	})
	ctx := context.Background()
	client := NewNZBGet(srv.URL, mock.user, mock.pass)

	urlStr := "https://indexer.example/release.nzb"
	result, err := client.Add(ctx, urlStr, "/downloads/ignored", true)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if result.ID != 4242 || result.Name != urlStr {
		t.Fatalf("Add result = %+v", result)
	}

	mock.mu.Lock()
	if len(mock.calls) == 0 || mock.calls[len(mock.calls)-1].method != "append" {
		mock.mu.Unlock()
		t.Fatalf("append call missing: %+v", mock.calls)
	}
	params := decodeNZBParams(t, mock.calls[len(mock.calls)-1].params)
	mock.mu.Unlock()
	if len(params) != 9 {
		t.Fatalf("append params len = %d, want 9: %#v", len(params), params)
	}
	if params[0] != urlStr || params[1] != urlStr || params[2] != "" || params[3] != float64(0) ||
		params[4] != false || params[5] != true || params[6] != "" || params[7] != float64(0) || params[8] != "SCORE" {
		t.Fatalf("Add append params = %#v", params)
	}

	mock.mu.Lock()
	mock.appendResult = 4243
	mock.mu.Unlock()
	result, err = client.Add(ctx, urlStr, "", false)
	if err != nil {
		t.Fatalf("Add unpaused: %v", err)
	}
	if result.ID != 4243 {
		t.Fatalf("Add unpaused ID = %d, want 4243", result.ID)
	}
	mock.mu.Lock()
	params = decodeNZBParams(t, mock.calls[len(mock.calls)-1].params)
	mock.mu.Unlock()
	if params[5] != false {
		t.Fatalf("unpaused append param[5] = %#v, want false", params[5])
	}

	payload := []byte("d8:announce0:e")
	mock.mu.Lock()
	mock.appendResult = 5151
	mock.mu.Unlock()
	result, err = client.AddTorrentBytes(ctx, "", payload, "/downloads/movies", false)
	if err != nil {
		t.Fatalf("AddTorrentBytes: %v", err)
	}
	if result.ID != 5151 || result.Name != "release.nzb" {
		t.Fatalf("AddTorrentBytes result = %+v", result)
	}
	mock.mu.Lock()
	params = decodeNZBParams(t, mock.calls[len(mock.calls)-1].params)
	mock.mu.Unlock()
	if len(params) != 9 {
		t.Fatalf("AddTorrentBytes params len = %d, want 9: %#v", len(params), params)
	}
	wantBase64 := base64.StdEncoding.EncodeToString(payload)
	if params[0] != "release.nzb" || params[1] != wantBase64 || params[2] != "" ||
		params[3] != float64(0) || params[4] != false || params[5] != false ||
		params[6] != "" || params[7] != float64(0) || params[8] != "SCORE" {
		t.Fatalf("AddTorrentBytes params = %#v", params)
	}

	result, err = client.AddTorrentBytes(ctx, "custom.nzb", payload, "", true)
	if err != nil {
		t.Fatalf("AddTorrentBytes custom: %v", err)
	}
	if result.Name != "custom.nzb" {
		t.Fatalf("custom result Name = %q", result.Name)
	}
	mock.mu.Lock()
	params = decodeNZBParams(t, mock.calls[len(mock.calls)-1].params)
	mock.mu.Unlock()
	if params[0] != "custom.nzb" || params[1] != wantBase64 || params[5] != true {
		t.Fatalf("custom AddTorrentBytes params = %#v", params)
	}

	if _, err := client.AddTorrentBytes(ctx, "empty.nzb", nil, "", false); err == nil {
		t.Fatal("AddTorrentBytes(empty) succeeded, want error")
	}

	mock.mu.Lock()
	mock.forcedStatus = http.StatusUnauthorized
	mock.forcedBody = "denied " + mock.user + ":" + mock.pass
	mock.mu.Unlock()
	if _, err := client.Add(ctx, urlStr, "", false); err == nil {
		t.Fatal("Add HTTP 401 succeeded, want error")
	} else if strings.Contains(err.Error(), mock.user) || strings.Contains(err.Error(), mock.pass) {
		t.Fatalf("Add error leaked credentials: %v", err)
	}
	if _, err := client.AddTorrentBytes(ctx, "x.nzb", payload, "", false); err == nil {
		t.Fatal("AddTorrentBytes HTTP 401 succeeded, want error")
	} else if strings.Contains(err.Error(), mock.user) || strings.Contains(err.Error(), mock.pass) {
		t.Fatalf("AddTorrentBytes error leaked credentials: %v", err)
	}
}

func TestNZBGetAction(t *testing.T) {
	mock, srv := newMockNZB(t, nil)
	ctx := context.Background()
	client := NewNZBGet(srv.URL, mock.user, mock.pass)

	if err := client.Action(ctx, 101, "pause"); err != nil {
		t.Fatalf("Action(pause): %v", err)
	}
	if err := client.Action(ctx, 101, "resume"); err != nil {
		t.Fatalf("Action(resume): %v", err)
	}

	mock.mu.Lock()
	edits := append([]mockNZBEdit(nil), mock.editCalls...)
	mock.mu.Unlock()
	if len(edits) != 2 {
		t.Fatalf("edit calls = %d, want 2", len(edits))
	}
	if edits[0].command != "GroupPause" || edits[0].param != "" || len(edits[0].ids) != 1 || edits[0].ids[0] != 101 {
		t.Fatalf("pause edit = %+v", edits[0])
	}
	if edits[1].command != "GroupResume" || edits[1].param != "" || len(edits[1].ids) != 1 || edits[1].ids[0] != 101 {
		t.Fatalf("resume edit = %+v", edits[1])
	}

	if err := client.Action(ctx, 101, "remove"); err != nil {
		t.Fatalf("Action(remove): %v", err)
	}
	mock.mu.Lock()
	if len(mock.editCalls) != 3 || mock.editCalls[2].command != "GroupFinalDelete" {
		mock.mu.Unlock()
		t.Fatalf("remove edits = %+v", mock.editCalls)
	}
	mock.groupDeleteOK = false
	mock.historyDeleteOK = true
	mock.editCalls = nil
	mock.mu.Unlock()

	if err := client.Action(ctx, 101, "delete"); err != nil {
		t.Fatalf("Action(delete) fallback: %v", err)
	}
	mock.mu.Lock()
	edits = append([]mockNZBEdit(nil), mock.editCalls...)
	editCount := len(mock.calls)
	mock.mu.Unlock()
	if len(edits) != 2 {
		t.Fatalf("delete fallback edits = %+v, want 2", edits)
	}
	if edits[0].command != "GroupFinalDelete" || edits[1].command != "HistoryDelete" {
		t.Fatalf("delete fallback commands = %+v", edits)
	}
	if len(edits[1].ids) != 1 || edits[1].ids[0] != 101 {
		t.Fatalf("HistoryDelete ids = %v", edits[1].ids)
	}

	if err := client.Action(ctx, 101, "verify"); err != nil {
		t.Fatalf("Action(verify): %v", err)
	}
	mock.mu.Lock()
	if len(mock.calls) != editCount {
		mock.mu.Unlock()
		t.Fatal("verify issued an RPC call")
	}
	mock.mu.Unlock()

	if err := client.Action(ctx, 101, "bogus"); err == nil {
		t.Fatal("Action(bogus) succeeded, want error")
	}
}
