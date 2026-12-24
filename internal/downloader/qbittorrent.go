package downloader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andreisugu/flintarr/internal/transmission"
)

const (
	qbitRequestTimeout = 12 * time.Second
	qbitETASentinel    = 8640000
)

// QBittorrent is a pure-stdlib qBittorrent WebUI API v2 client.
type QBittorrent struct {
	baseURL string
	user    string
	pass    string
	http    *http.Client

	loginMu sync.Mutex

	mu       sync.RWMutex
	hashToID map[string]int
	idToHash map[int]string
	nextID   int

	apiVerMu      sync.Mutex
	apiVerChecked bool
	useV5Actions  bool
}

// NewQBittorrent constructs a client for a qBittorrent WebUI base URL such as
// http://127.0.0.1:8080.
func NewQBittorrent(baseURL, user, pass string) *QBittorrent {
	jar, _ := cookiejar.New(nil)
	return &QBittorrent{
		baseURL:  strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		user:     user,
		pass:     pass,
		http:     &http.Client{Timeout: qbitRequestTimeout, Jar: jar},
		hashToID: make(map[string]int),
		idToHash: make(map[int]string),
		nextID:   1,
	}
}

type qbitTorrent struct {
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

func (q *QBittorrent) Name() string {
	return "qbittorrent"
}

func normalizeHash(hash string) string {
	return strings.ToLower(strings.TrimSpace(hash))
}

func (q *QBittorrent) ensureID(hash string) int {
	hash = normalizeHash(hash)
	if hash == "" {
		return 0
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if id, ok := q.hashToID[hash]; ok {
		return id
	}
	id := q.nextID
	q.nextID++
	q.hashToID[hash] = id
	q.idToHash[id] = hash
	return id
}

func (q *QBittorrent) hashForID(id int) (string, bool) {
	q.mu.RLock()
	defer q.mu.RUnlock()
	hash, ok := q.idToHash[id]
	return hash, ok
}

func (q *QBittorrent) login(ctx context.Context) error {
	q.loginMu.Lock()
	defer q.loginMu.Unlock()

	form := url.Values{}
	form.Set("username", q.user)
	form.Set("password", q.pass)
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		q.baseURL+"/api/v2/auth/login",
		strings.NewReader(form.Encode()),
	)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := q.http.Do(req)
	if err != nil {
		return fmt.Errorf("qbittorrent login: %w", err)
	}
	raw, readErr := io.ReadAll(resp.Body)
	resp.Body.Close()
	if readErr != nil {
		return fmt.Errorf("qbittorrent login read response: %w", readErr)
	}
	body := strings.TrimSpace(string(raw))
	if resp.StatusCode == http.StatusOK {
		if strings.EqualFold(body, "Fails.") {
			return fmt.Errorf("qbittorrent login failed: %s", body)
		}
		return nil
	}
	if resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return fmt.Errorf("qbittorrent login returned HTTP %d: %s", resp.StatusCode, body)
}

// doRaw executes one HTTP request and retries once after logging in if the
// server responds with 403. It returns the HTTP status and response body
// without treating non-2xx statuses as transport errors.
func (q *QBittorrent) doRaw(ctx context.Context, method, path, contentType string, body []byte) (int, []byte, error) {
	attempt := func() (int, []byte, error) {
		var reader io.Reader
		if body != nil {
			reader = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, q.baseURL+path, reader)
		if err != nil {
			return 0, nil, err
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := q.http.Do(req)
		if err != nil {
			return 0, nil, fmt.Errorf("qbittorrent %s %s: %w", method, path, err)
		}
		raw, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			return resp.StatusCode, nil, fmt.Errorf("qbittorrent %s %s read response: %w", method, path, readErr)
		}
		return resp.StatusCode, raw, nil
	}

	status, raw, err := attempt()
	if err != nil {
		return 0, nil, err
	}
	if status == http.StatusForbidden {
		if err := q.login(ctx); err != nil {
			return status, raw, err
		}
		return attempt()
	}
	return status, raw, nil
}

func qbitResponseError(raw []byte) error {
	body := strings.TrimSpace(string(raw))
	if strings.EqualFold(body, "Fails.") {
		return errors.New("qbittorrent returned Fails.")
	}
	return nil
}

func (q *QBittorrent) doOK(ctx context.Context, method, path, contentType string, body []byte) ([]byte, error) {
	status, raw, err := q.doRaw(ctx, method, path, contentType, body)
	if err != nil {
		return nil, err
	}
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("qbittorrent %s %s returned HTTP %d: %s", method, path, status, strings.TrimSpace(string(raw)))
	}
	if err := qbitResponseError(raw); err != nil {
		return nil, fmt.Errorf("qbittorrent %s %s: %w", method, path, err)
	}
	return raw, nil
}

func (q *QBittorrent) Ping(ctx context.Context) (string, error) {
	raw, err := q.doOK(ctx, http.MethodGet, "/api/v2/app/version", "", nil)
	if err != nil {
		return "", err
	}
	return "qBittorrent " + strings.TrimSpace(string(raw)), nil
}

func (q *QBittorrent) GetSpeedState(ctx context.Context) (transmission.SpeedState, error) {
	raw, err := q.doOK(ctx, http.MethodGet, "/api/v2/transfer/speedLimitsMode", "", nil)
	if err != nil {
		return transmission.SpeedState{}, err
	}
	state := transmission.SpeedState{
		AltSpeedEnabled: strings.TrimSpace(string(raw)) == "1",
	}

	if status, prefsRaw, err := q.doRaw(ctx, http.MethodGet, "/api/v2/app/preferences", "", nil); err == nil && status == http.StatusOK {
		var prefs struct {
			AltDLLimit float64 `json:"alt_dl_limit"`
			AltUPLimit float64 `json:"alt_up_limit"`
		}
		if err := json.Unmarshal(prefsRaw, &prefs); err == nil {
			state.AltSpeedDownKB = int(prefs.AltDLLimit / 1024)
			state.AltSpeedUpKB = int(prefs.AltUPLimit / 1024)
		}
	}
	return state, nil
}

func (q *QBittorrent) SetAltSpeed(ctx context.Context, enabled bool) error {
	raw, err := q.doOK(ctx, http.MethodGet, "/api/v2/transfer/speedLimitsMode", "", nil)
	if err != nil {
		return err
	}
	current := strings.TrimSpace(string(raw)) == "1"
	if current == enabled {
		return nil
	}
	_, err = q.doOK(ctx, http.MethodPost, "/api/v2/transfer/toggleSpeedLimitsMode", "", nil)
	return err
}

func mapQBitState(state string) (int, string, string) {
	switch state {
	case "pausedDL", "stoppedDL", "pausedUP", "stoppedUP":
		return 0, "stopped", ""
	case "error", "missingFiles":
		return 0, "stopped", state
	case "downloading", "forcedDL", "metaDL", "forcedMetaDL", "allocating", "stalledDL", "queuedDL":
		return 4, "downloading", ""
	case "uploading", "forcedUP", "stalledUP", "queuedUP":
		return 6, "seeding", ""
	}
	if strings.HasPrefix(state, "checking") || state == "moving" {
		return 2, "verifying", ""
	}
	return 0, "stopped", ""
}

func (q *QBittorrent) mapTorrent(t *qbitTorrent) transmission.Torrent {
	hash := normalizeHash(t.Hash)
	status, label, errStr := mapQBitState(t.State)
	eta := t.Eta
	if eta >= qbitETASentinel {
		eta = -1
	}
	return transmission.Torrent{
		ID:            q.ensureID(hash),
		Hash:          hash,
		Name:          t.Name,
		Status:        status,
		StatusLabel:   label,
		PercentDone:   t.Progress,
		TotalSize:     t.Size,
		LeftUntilDone: t.AmountLeft,
		RateDownload:  t.Dlspeed,
		RateUpload:    t.Upspeed,
		ETA:           eta,
		DownloadDir:   t.SavePath,
		ErrorString:   errStr,
		UploadRatio:   t.Ratio,
		AddedDate:     t.AddedOn,
		PeersSending:  t.NumSeeds,
		PeersGetting:  t.NumLeechs,
	}
}

func (q *QBittorrent) List(ctx context.Context) ([]transmission.Torrent, error) {
	raw, err := q.doOK(ctx, http.MethodGet, "/api/v2/torrents/info", "", nil)
	if err != nil {
		return nil, err
	}
	var items []qbitTorrent
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("parse qbittorrent torrents: %w", err)
	}
	list := make([]transmission.Torrent, 0, len(items))
	for i := range items {
		list = append(list, q.mapTorrent(&items[i]))
	}
	return list, nil
}

func (q *QBittorrent) resolveHash(ctx context.Context, id int) (string, error) {
	if hash, ok := q.hashForID(id); ok {
		return hash, nil
	}
	if _, err := q.List(ctx); err != nil {
		return "", err
	}
	if hash, ok := q.hashForID(id); ok {
		return hash, nil
	}
	return "", fmt.Errorf("torrent id %d not found", id)
}

func (q *QBittorrent) Get(ctx context.Context, id int) (*transmission.Torrent, error) {
	hash, err := q.resolveHash(ctx, id)
	if err != nil {
		return nil, err
	}
	params := url.Values{}
	params.Set("hashes", hash)
	raw, err := q.doOK(ctx, http.MethodGet, "/api/v2/torrents/info?"+params.Encode(), "", nil)
	if err != nil {
		return nil, err
	}
	var items []qbitTorrent
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("parse qbittorrent torrent: %w", err)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("torrent id %d not found", id)
	}
	torrent := q.mapTorrent(&items[0])
	return &torrent, nil
}

func magnetHash(filenameOrMagnet string) string {
	lower := strings.ToLower(filenameOrMagnet)
	idx := strings.Index(lower, "btih:")
	if idx < 0 {
		return ""
	}
	rest := lower[idx+len("btih:"):]
	if end := strings.IndexAny(rest, "&#? \t\r\n"); end >= 0 {
		rest = rest[:end]
	}
	return normalizeHash(rest)
}

func (q *QBittorrent) Add(ctx context.Context, filenameOrMagnet, downloadDir string, paused bool) (transmission.AddResult, error) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	pausedValue := "false"
	if paused {
		pausedValue = "true"
	}
	fields := [][2]string{
		{"urls", filenameOrMagnet},
		{"paused", pausedValue},
		{"stopped", pausedValue},
	}
	if downloadDir != "" {
		fields = append(fields,
			[2]string{"savepath", downloadDir},
			[2]string{"autoTMM", "false"},
		)
	}
	for _, field := range fields {
		if err := writer.WriteField(field[0], field[1]); err != nil {
			return transmission.AddResult{}, fmt.Errorf("build qbittorrent add request: %w", err)
		}
	}
	if err := writer.Close(); err != nil {
		return transmission.AddResult{}, fmt.Errorf("build qbittorrent add request: %w", err)
	}

	_, err := q.doOK(ctx, http.MethodPost, "/api/v2/torrents/add", writer.FormDataContentType(), buf.Bytes())
	if err != nil {
		return transmission.AddResult{}, err
	}

	result := transmission.AddResult{Hash: magnetHash(filenameOrMagnet)}
	if result.Hash != "" {
		result.ID = q.ensureID(result.Hash)
	}
	return result, nil
}

// AddTorrentBytes uploads raw .torrent bytes via multipart form-data ("torrents" file part).
func (q *QBittorrent) AddTorrentBytes(ctx context.Context, filename string, torrentBytes []byte, downloadDir string, paused bool) (transmission.AddResult, error) {
	if len(torrentBytes) == 0 {
		return transmission.AddResult{}, errors.New("empty torrent payload")
	}
	filename = strings.TrimSpace(filename)
	if filename == "" {
		filename = "release.torrent"
	}
	if !strings.HasSuffix(strings.ToLower(filename), ".torrent") {
		filename += ".torrent"
	}

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("torrents", filename)
	if err != nil {
		return transmission.AddResult{}, fmt.Errorf("build qbittorrent multipart file: %w", err)
	}
	if _, err := part.Write(torrentBytes); err != nil {
		return transmission.AddResult{}, fmt.Errorf("write qbittorrent torrent bytes: %w", err)
	}
	pausedValue := "false"
	if paused {
		pausedValue = "true"
	}
	fields := [][2]string{
		{"paused", pausedValue},
		{"stopped", pausedValue},
	}
	if downloadDir != "" {
		fields = append(fields,
			[2]string{"savepath", downloadDir},
			[2]string{"autoTMM", "false"},
		)
	}
	for _, field := range fields {
		if err := writer.WriteField(field[0], field[1]); err != nil {
			return transmission.AddResult{}, fmt.Errorf("build qbittorrent add request: %w", err)
		}
	}
	if err := writer.Close(); err != nil {
		return transmission.AddResult{}, fmt.Errorf("build qbittorrent add request: %w", err)
	}

	if _, err := q.doOK(ctx, http.MethodPost, "/api/v2/torrents/add", writer.FormDataContentType(), buf.Bytes()); err != nil {
		return transmission.AddResult{}, err
	}
	return transmission.AddResult{Name: filename}, nil
}

// parseWebAPIVersionAtLeast reports whether a qBittorrent webapiVersion string
// (e.g. "2.11.0" or "2.9.3") is >= wantMajor.wantMinor.
func parseWebAPIVersionAtLeast(raw string, wantMajor, wantMinor int) (bool, bool) {
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(raw), "v"), ".")
	if len(parts) < 2 {
		return false, false
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return false, false
	}
	if maj != wantMajor {
		return maj > wantMajor, true
	}
	return min >= wantMinor, true
}

// preferV5Actions queries and caches /api/v2/app/webapiVersion (>= 2.11 uses
// stop/start introduced in qBittorrent 5.0; < 2.11 uses legacy pause/resume).
// If the version endpoint is unavailable, it defaults to trying v5 first with
// 404 fallback to v4.
func (q *QBittorrent) preferV5Actions(ctx context.Context) bool {
	q.apiVerMu.Lock()
	if q.apiVerChecked {
		v5 := q.useV5Actions
		q.apiVerMu.Unlock()
		return v5
	}
	q.apiVerMu.Unlock()

	v5 := true
	if status, raw, err := q.doRaw(ctx, http.MethodGet, "/api/v2/app/webapiVersion", "", nil); err == nil && status == http.StatusOK {
		if atLeast, ok := parseWebAPIVersionAtLeast(string(raw), 2, 11); ok {
			v5 = atLeast
		}
	}

	q.apiVerMu.Lock()
	q.useV5Actions = v5
	q.apiVerChecked = true
	q.apiVerMu.Unlock()
	return v5
}

func (q *QBittorrent) postTorrentAction(ctx context.Context, path, hash string) (int, []byte, error) {
	form := url.Values{}
	form.Set("hashes", hash)
	return q.doRaw(ctx, http.MethodPost, path, "application/x-www-form-urlencoded", []byte(form.Encode()))
}

func checkQBitAction(action string, status int, raw []byte) error {
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		return fmt.Errorf("qbittorrent %s returned HTTP %d: %s", action, status, strings.TrimSpace(string(raw)))
	}
	if err := qbitResponseError(raw); err != nil {
		return fmt.Errorf("qbittorrent %s: %w", action, err)
	}
	return nil
}

func (q *QBittorrent) Action(ctx context.Context, id int, action string) error {
	hash, err := q.resolveHash(ctx, id)
	if err != nil {
		return err
	}

	switch action {
	case "start":
		if !q.preferV5Actions(ctx) {
			status, raw, err := q.postTorrentAction(ctx, "/api/v2/torrents/resume", hash)
			if err != nil {
				return err
			}
			return checkQBitAction(action, status, raw)
		}
		status, raw, err := q.postTorrentAction(ctx, "/api/v2/torrents/start", hash)
		if err != nil {
			return err
		}
		if status == http.StatusNotFound {
			status, raw, err = q.postTorrentAction(ctx, "/api/v2/torrents/resume", hash)
			if err != nil {
				return err
			}
		}
		return checkQBitAction(action, status, raw)
	case "stop":
		if !q.preferV5Actions(ctx) {
			status, raw, err := q.postTorrentAction(ctx, "/api/v2/torrents/pause", hash)
			if err != nil {
				return err
			}
			return checkQBitAction(action, status, raw)
		}
		status, raw, err := q.postTorrentAction(ctx, "/api/v2/torrents/stop", hash)
		if err != nil {
			return err
		}
		if status == http.StatusNotFound {
			status, raw, err = q.postTorrentAction(ctx, "/api/v2/torrents/pause", hash)
			if err != nil {
				return err
			}
		}
		return checkQBitAction(action, status, raw)
	case "remove", "delete":
		form := url.Values{}
		form.Set("hashes", hash)
		if action == "delete" {
			form.Set("deleteFiles", "true")
		} else {
			form.Set("deleteFiles", "false")
		}
		status, raw, err := q.doRaw(ctx, http.MethodPost, "/api/v2/torrents/delete", "application/x-www-form-urlencoded", []byte(form.Encode()))
		if err != nil {
			return err
		}
		return checkQBitAction(action, status, raw)
	default:
		return fmt.Errorf("unsupported action %q", action)
	}
}
