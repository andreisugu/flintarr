package downloader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andreisugu/flintarr/internal/transmission"
)

const sabnzbdRequestTimeout = 10 * time.Second

// SABnzbd is a pure-stdlib SABnzbd HTTP API client.
type SABnzbd struct {
	baseURL string
	apiKey  string
	http    *http.Client

	mu      sync.RWMutex
	idToNZO map[int]string
	nzoToID map[string]int
}

// NewSABnzbd constructs a client for a SABnzbd base URL such as
// http://127.0.0.1:8080.
func NewSABnzbd(baseURL, apiKey string) *SABnzbd {
	return &SABnzbd{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		apiKey:  strings.TrimSpace(apiKey),
		http:    &http.Client{Timeout: sabnzbdRequestTimeout},
		idToNZO: make(map[int]string),
		nzoToID: make(map[string]int),
	}
}

func (s *SABnzbd) Name() string {
	return "sabnzbd"
}

type sabFlexString string

func (f *sabFlexString) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = ""
		return nil
	}
	if trimmed[0] == '"' {
		var value string
		if err := json.Unmarshal(trimmed, &value); err != nil {
			return err
		}
		*f = sabFlexString(value)
		return nil
	}
	*f = sabFlexString(string(trimmed))
	return nil
}

func parseSABFloat(value sabFlexString) float64 {
	text := strings.TrimSpace(string(value))
	text = strings.TrimSuffix(text, "%")
	if text == "" {
		return 0
	}
	parsed, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
		return 0
	}
	return parsed
}

func parseSABInt64(value sabFlexString) int64 {
	text := strings.TrimSpace(string(value))
	if text == "" {
		return 0
	}
	if parsed, err := strconv.ParseInt(text, 10, 64); err == nil {
		return parsed
	}
	return int64(parseSABFloat(value))
}

func clampSABPercent(value float64) float64 {
	if math.IsNaN(value) || value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}

func parseSABTimeLeft(raw string) int64 {
	text := strings.TrimSpace(raw)
	if text == "" {
		return -1
	}
	parts := strings.Split(text, ":")
	if len(parts) != 3 {
		return -1
	}
	hours, errH := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
	minutes, errM := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
	seconds, errS := strconv.ParseInt(strings.TrimSpace(parts[2]), 10, 64)
	if errH != nil || errM != nil || errS != nil || hours < 0 || minutes < 0 || seconds < 0 {
		return -1
	}
	return hours*3600 + minutes*60 + seconds
}

func sabCategory(downloadDir string) string {
	dir := strings.TrimSpace(downloadDir)
	if dir == "" || strings.ContainsAny(dir, `/\`) {
		return ""
	}
	return dir
}

func (s *SABnzbd) redact(message string) string {
	if s.apiKey == "" {
		return message
	}
	message = strings.ReplaceAll(message, s.apiKey, "[redacted]")
	if escaped := url.QueryEscape(s.apiKey); escaped != "" && escaped != s.apiKey {
		message = strings.ReplaceAll(message, escaped, "[redacted]")
	}
	if escaped := url.PathEscape(s.apiKey); escaped != "" && escaped != s.apiKey {
		message = strings.ReplaceAll(message, escaped, "[redacted]")
	}
	return message
}

func sabTransportErrorMessage(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		return urlErr.Err.Error()
	}
	return err.Error()
}

func (s *SABnzbd) apiRequest(ctx context.Context, params url.Values, contentType string, body []byte) ([]byte, error) {
	query := make(url.Values, len(params)+1)
	for key, values := range params {
		for _, value := range values {
			query.Add(key, value)
		}
	}
	query.Set("apikey", s.apiKey)
	endpoint := s.baseURL + "/api?" + query.Encode()

	method := http.MethodGet
	var reader io.Reader
	if body != nil {
		method = http.MethodPost
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return nil, fmt.Errorf("sabnzbd request: %s", s.redact(err.Error()))
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	resp, err := s.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sabnzbd request failed: %s", s.redact(sabTransportErrorMessage(err)))
	}
	raw, readErr := io.ReadAll(resp.Body)
	resp.Body.Close()
	if readErr != nil {
		return nil, fmt.Errorf("sabnzbd read response: %s", s.redact(readErr.Error()))
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("sabnzbd returned HTTP %d: %s", resp.StatusCode, s.redact(strings.TrimSpace(string(raw))))
	}
	return raw, nil
}

func (s *SABnzbd) apiGet(ctx context.Context, params url.Values) ([]byte, error) {
	return s.apiRequest(ctx, params, "", nil)
}

func (s *SABnzbd) checkStatus(raw []byte) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	var probe struct {
		Status json.RawMessage `json:"status"`
		Error  string          `json:"error"`
	}
	if err := json.Unmarshal(trimmed, &probe); err != nil {
		return nil
	}
	status := strings.Trim(strings.TrimSpace(string(probe.Status)), `"`)
	if strings.EqualFold(status, "false") {
		message := strings.TrimSpace(probe.Error)
		if message == "" {
			message = "request rejected"
		}
		return fmt.Errorf("sabnzbd: %s", s.redact(message))
	}
	return nil
}

func sabStatusTrue(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return false
	}
	var probe struct {
		Status json.RawMessage `json:"status"`
	}
	if err := json.Unmarshal(trimmed, &probe); err != nil {
		return false
	}
	status := strings.Trim(strings.TrimSpace(string(probe.Status)), `"`)
	return strings.EqualFold(status, "true") || status == "1"
}

func (s *SABnzbd) ensureNZOID(nzoID string) int {
	nzoID = strings.TrimSpace(nzoID)
	if nzoID == "" {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if id, ok := s.nzoToID[nzoID]; ok {
		return id
	}
	hasher := fnv.New32a()
	_, _ = hasher.Write([]byte(nzoID))
	id := int(hasher.Sum32() & 0x7fffffff)
	if id == 0 {
		id = 1
	}
	for {
		existing, used := s.idToNZO[id]
		if !used || existing == nzoID {
			break
		}
		id++
		if id <= 0 || id > 0x7fffffff {
			id = 1
		}
	}
	s.nzoToID[nzoID] = id
	s.idToNZO[id] = nzoID
	return id
}

func (s *SABnzbd) nzoForID(id int) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	nzoID, ok := s.idToNZO[id]
	return nzoID, ok
}

func (s *SABnzbd) Ping(ctx context.Context) (string, error) {
	params := url.Values{}
	params.Set("mode", "version")
	params.Set("output", "json")
	raw, err := s.apiGet(ctx, params)
	if err != nil {
		return "", err
	}
	if err := s.checkStatus(raw); err != nil {
		return "", err
	}
	var out struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("sabnzbd parse version: %s", s.redact(err.Error()))
	}
	version := strings.TrimSpace(out.Version)
	if version == "" {
		return "", errors.New("sabnzbd version response missing version")
	}
	return "SABnzbd " + version, nil
}

func (s *SABnzbd) GetSpeedState(ctx context.Context) (transmission.SpeedState, error) {
	params := url.Values{}
	params.Set("mode", "queue")
	params.Set("limit", "1")
	params.Set("output", "json")
	raw, err := s.apiGet(ctx, params)
	if err != nil {
		return transmission.SpeedState{}, err
	}
	if err := s.checkStatus(raw); err != nil {
		return transmission.SpeedState{}, err
	}
	var out struct {
		Queue struct {
			SpeedLimit    sabFlexString `json:"speedlimit"`
			SpeedLimitAbs sabFlexString `json:"speedlimit_abs"`
			KBPersec      sabFlexString `json:"kbpersec"`
		} `json:"queue"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return transmission.SpeedState{}, fmt.Errorf("sabnzbd parse queue: %s", s.redact(err.Error()))
	}
	limit := parseSABFloat(out.Queue.SpeedLimit)
	enabled := limit > 0 && limit < 100
	altDown := int(parseSABFloat(out.Queue.SpeedLimitAbs))
	if strings.TrimSpace(string(out.Queue.SpeedLimitAbs)) == "" {
		altDown = int(parseSABFloat(out.Queue.KBPersec))
	}
	return transmission.SpeedState{
		AltSpeedEnabled: enabled,
		AltSpeedDownKB:  altDown,
	}, nil
}

func (s *SABnzbd) SetAltSpeed(ctx context.Context, enabled bool) error {
	params := url.Values{}
	params.Set("mode", "config")
	params.Set("name", "speedlimit")
	if enabled {
		params.Set("value", "50")
	} else {
		params.Set("value", "100")
	}
	params.Set("output", "json")
	raw, err := s.apiGet(ctx, params)
	if err != nil {
		return err
	}
	return s.checkStatus(raw)
}

type sabQueueSlot struct {
	NZOID      string        `json:"nzo_id"`
	Filename   string        `json:"filename"`
	Status     string        `json:"status"`
	Percentage sabFlexString `json:"percentage"`
	MB         sabFlexString `json:"mb"`
	MBLeft     sabFlexString `json:"mbleft"`
	TimeLeft   string        `json:"timeleft"`
}

type sabHistorySlot struct {
	NZOID       string        `json:"nzo_id"`
	Name        string        `json:"name"`
	Status      string        `json:"status"`
	Bytes       sabFlexString `json:"bytes"`
	Storage     string        `json:"storage"`
	FailMessage string        `json:"fail_message"`
}

func (s *SABnzbd) List(ctx context.Context) ([]transmission.Torrent, error) {
	queueParams := url.Values{}
	queueParams.Set("mode", "queue")
	queueParams.Set("output", "json")
	queueRaw, err := s.apiGet(ctx, queueParams)
	if err != nil {
		return nil, err
	}
	if err := s.checkStatus(queueRaw); err != nil {
		return nil, err
	}
	var queueResp struct {
		Queue struct {
			Slots    []sabQueueSlot `json:"slots"`
			KBPersec sabFlexString  `json:"kbpersec"`
		} `json:"queue"`
	}
	if err := json.Unmarshal(queueRaw, &queueResp); err != nil {
		return nil, fmt.Errorf("sabnzbd parse queue: %s", s.redact(err.Error()))
	}

	historyParams := url.Values{}
	historyParams.Set("mode", "history")
	historyParams.Set("limit", "30")
	historyParams.Set("output", "json")
	historyRaw, err := s.apiGet(ctx, historyParams)
	if err != nil {
		return nil, err
	}
	if err := s.checkStatus(historyRaw); err != nil {
		return nil, err
	}
	var historyResp struct {
		History struct {
			Slots []sabHistorySlot `json:"slots"`
		} `json:"history"`
	}
	if err := json.Unmarshal(historyRaw, &historyResp); err != nil {
		return nil, fmt.Errorf("sabnzbd parse history: %s", s.redact(err.Error()))
	}

	list := make([]transmission.Torrent, 0, len(queueResp.Queue.Slots)+len(historyResp.History.Slots))
	kbPerSec := parseSABFloat(queueResp.Queue.KBPersec)
	for i := range queueResp.Queue.Slots {
		slot := &queueResp.Queue.Slots[i]
		nzoID := strings.TrimSpace(slot.NZOID)
		if nzoID == "" {
			continue
		}
		paused := strings.EqualFold(strings.TrimSpace(slot.Status), "paused")
		status := 4
		label := "downloading"
		if paused {
			status = 0
			label = "paused"
		}
		size := int64(math.Round(parseSABFloat(slot.MB) * 1024 * 1024))
		left := int64(math.Round(parseSABFloat(slot.MBLeft) * 1024 * 1024))
		percent := clampSABPercent(parseSABFloat(slot.Percentage) / 100)
		rate := int64(0)
		if !paused {
			rate = int64(math.Round(kbPerSec * 1024))
		}
		list = append(list, transmission.Torrent{
			ID:            s.ensureNZOID(nzoID),
			Hash:          nzoID,
			Name:          slot.Filename,
			Status:        status,
			StatusLabel:   label,
			PercentDone:   percent,
			TotalSize:     size,
			LeftUntilDone: left,
			RateDownload:  rate,
			ETA:           parseSABTimeLeft(slot.TimeLeft),
		})
	}

	historySlots := historyResp.History.Slots
	if len(historySlots) > 30 {
		historySlots = historySlots[:30]
	}
	for i := range historySlots {
		slot := &historySlots[i]
		nzoID := strings.TrimSpace(slot.NZOID)
		if nzoID == "" {
			continue
		}
		label := "seeding"
		if strings.EqualFold(strings.TrimSpace(slot.Status), "failed") {
			label = "error"
		}
		list = append(list, transmission.Torrent{
			ID:          s.ensureNZOID(nzoID),
			Hash:        nzoID,
			Name:        slot.Name,
			Status:      6,
			StatusLabel: label,
			PercentDone: 1.0,
			TotalSize:   parseSABInt64(slot.Bytes),
			DownloadDir: slot.Storage,
			ErrorString: slot.FailMessage,
		})
	}
	return list, nil
}

func (s *SABnzbd) Get(ctx context.Context, id int) (*transmission.Torrent, error) {
	list, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			torrent := list[i]
			return &torrent, nil
		}
	}
	return nil, fmt.Errorf("sabnzbd torrent id %d not found", id)
}

func (s *SABnzbd) parseNZOID(raw []byte) (string, error) {
	var out struct {
		NZOIDs []string `json:"nzo_ids"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("sabnzbd parse add response: %s", s.redact(err.Error()))
	}
	if len(out.NZOIDs) == 0 || strings.TrimSpace(out.NZOIDs[0]) == "" {
		return "", errors.New("sabnzbd add response contained no nzo_ids")
	}
	return strings.TrimSpace(out.NZOIDs[0]), nil
}

func (s *SABnzbd) Add(ctx context.Context, urlStr, downloadDir string, paused bool) (transmission.AddResult, error) {
	params := url.Values{}
	params.Set("mode", "addurl")
	params.Set("name", urlStr)
	params.Set("output", "json")
	if paused {
		params.Set("priority", "-2")
	}
	if category := sabCategory(downloadDir); category != "" {
		params.Set("cat", category)
	}
	raw, err := s.apiGet(ctx, params)
	if err != nil {
		return transmission.AddResult{}, err
	}
	if err := s.checkStatus(raw); err != nil {
		return transmission.AddResult{}, err
	}
	nzoID, err := s.parseNZOID(raw)
	if err != nil {
		return transmission.AddResult{}, err
	}
	return transmission.AddResult{
		ID:   s.ensureNZOID(nzoID),
		Name: urlStr,
		Hash: nzoID,
	}, nil
}

func (s *SABnzbd) AddTorrentBytes(ctx context.Context, filename string, nzbBytes []byte, downloadDir string, paused bool) (transmission.AddResult, error) {
	if len(nzbBytes) == 0 {
		return transmission.AddResult{}, errors.New("empty nzb payload")
	}
	filename = strings.TrimSpace(filename)
	if filename == "" {
		filename = "release.nzb"
	}

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("name", filename)
	if err != nil {
		return transmission.AddResult{}, fmt.Errorf("build sabnzbd multipart file: %w", err)
	}
	if _, err := part.Write(nzbBytes); err != nil {
		return transmission.AddResult{}, fmt.Errorf("write sabnzbd nzb bytes: %w", err)
	}
	if paused {
		if err := writer.WriteField("priority", "-2"); err != nil {
			return transmission.AddResult{}, fmt.Errorf("build sabnzbd multipart form: %w", err)
		}
	}
	if category := sabCategory(downloadDir); category != "" {
		if err := writer.WriteField("cat", category); err != nil {
			return transmission.AddResult{}, fmt.Errorf("build sabnzbd multipart form: %w", err)
		}
	}
	if err := writer.Close(); err != nil {
		return transmission.AddResult{}, fmt.Errorf("build sabnzbd multipart form: %w", err)
	}

	params := url.Values{}
	params.Set("mode", "addfile")
	params.Set("output", "json")
	raw, err := s.apiRequest(ctx, params, writer.FormDataContentType(), buf.Bytes())
	if err != nil {
		return transmission.AddResult{}, err
	}
	if err := s.checkStatus(raw); err != nil {
		return transmission.AddResult{}, err
	}
	nzoID, err := s.parseNZOID(raw)
	if err != nil {
		return transmission.AddResult{}, err
	}
	return transmission.AddResult{
		ID:   s.ensureNZOID(nzoID),
		Name: filename,
		Hash: nzoID,
	}, nil
}

func (s *SABnzbd) queueAction(ctx context.Context, name, nzoID string) error {
	params := url.Values{}
	params.Set("mode", "queue")
	params.Set("name", name)
	params.Set("value", nzoID)
	params.Set("output", "json")
	raw, err := s.apiGet(ctx, params)
	if err != nil {
		return err
	}
	return s.checkStatus(raw)
}

func (s *SABnzbd) deleteFromQueue(ctx context.Context, nzoID string) (bool, error) {
	params := url.Values{}
	params.Set("mode", "queue")
	params.Set("name", "delete")
	params.Set("value", nzoID)
	params.Set("output", "json")
	raw, err := s.apiGet(ctx, params)
	if err != nil {
		return false, err
	}
	return sabStatusTrue(raw), nil
}

func (s *SABnzbd) deleteFromHistory(ctx context.Context, nzoID string) error {
	params := url.Values{}
	params.Set("mode", "history")
	params.Set("name", "delete")
	params.Set("value", nzoID)
	params.Set("output", "json")
	raw, err := s.apiGet(ctx, params)
	if err != nil {
		return err
	}
	return s.checkStatus(raw)
}

func (s *SABnzbd) Action(ctx context.Context, id int, action string) error {
	nzoID, ok := s.nzoForID(id)
	if !ok {
		if _, err := s.List(ctx); err != nil {
			return err
		}
		nzoID, ok = s.nzoForID(id)
		if !ok {
			return fmt.Errorf("sabnzbd torrent id %d not found", id)
		}
	}

	switch action {
	case "pause", "stop":
		return s.queueAction(ctx, "pause", nzoID)
	case "resume", "start":
		return s.queueAction(ctx, "resume", nzoID)
	case "remove", "delete", "remove-data":
		deleted, err := s.deleteFromQueue(ctx, nzoID)
		if err != nil {
			return err
		}
		if deleted {
			return nil
		}
		return s.deleteFromHistory(ctx, nzoID)
	case "verify":
		return nil
	default:
		return fmt.Errorf("unsupported action %q", action)
	}
}
