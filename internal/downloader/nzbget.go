package downloader

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/andreisugu/flintarr/internal/transmission"
)

const nzbgetRequestTimeout = 10 * time.Second

// NZBGet is a pure-stdlib NZBGet JSON-RPC client.
type NZBGet struct {
	endpoint string
	user     string
	pass     string
	http     *http.Client
	nextID   atomic.Int64
}

// NewNZBGet constructs a client for an NZBGet base URL such as
// http://127.0.0.1:6789.
func NewNZBGet(baseURL, user, pass string) *NZBGet {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	endpoint := trimmed
	if !strings.HasSuffix(strings.ToLower(trimmed), "/jsonrpc") {
		endpoint = trimmed + "/jsonrpc"
	}
	return &NZBGet{
		endpoint: endpoint,
		user:     user,
		pass:     pass,
		http:     &http.Client{Timeout: nzbgetRequestTimeout},
	}
}

func (n *NZBGet) Name() string {
	return "nzbget"
}

type nzbNumber float64

func (n *nzbNumber) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*n = 0
		return nil
	}
	text := string(trimmed)
	if trimmed[0] == '"' {
		var raw string
		if err := json.Unmarshal(trimmed, &raw); err != nil {
			return err
		}
		text = strings.TrimSpace(raw)
	}
	if text == "" {
		*n = 0
		return nil
	}
	parsed, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return err
	}
	*n = nzbNumber(parsed)
	return nil
}

func (n nzbNumber) float64() float64 {
	return float64(n)
}

func (n nzbNumber) int64() int64 {
	return int64(n)
}

func (n *NZBGet) redact(message string) string {
	if n.user != "" {
		message = strings.ReplaceAll(message, n.user, "[redacted]")
	}
	if n.pass != "" {
		message = strings.ReplaceAll(message, n.pass, "[redacted]")
	}
	return message
}

func nzbgetTransportErrorMessage(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		return urlErr.Err.Error()
	}
	return err.Error()
}

func (n *NZBGet) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	payload := struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  any    `json:"params"`
		ID      int64  `json:"id"`
	}{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
		ID:      n.nextID.Add(1),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("nzbget encode %s request: %s", method, n.redact(err.Error()))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("nzbget %s request: %s", method, n.redact(err.Error()))
	}
	req.Header.Set("Content-Type", "application/json")
	if n.user != "" || n.pass != "" {
		req.SetBasicAuth(n.user, n.pass)
	}

	resp, err := n.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("nzbget rpc %s failed: %s", method, n.redact(nzbgetTransportErrorMessage(err)))
	}
	raw, readErr := io.ReadAll(resp.Body)
	resp.Body.Close()
	if readErr != nil {
		return nil, fmt.Errorf("nzbget rpc %s read response: %s", method, n.redact(readErr.Error()))
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("nzbget rpc %s returned HTTP %d: %s", method, resp.StatusCode, n.redact(strings.TrimSpace(string(raw))))
	}

	var rpcResp struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &rpcResp); err != nil {
		return nil, fmt.Errorf("nzbget rpc %s parse response: %s", method, n.redact(err.Error()))
	}
	if rpcResp.Error != nil {
		return nil, fmt.Errorf("nzbget rpc %s error %d: %s", method, rpcResp.Error.Code, n.redact(rpcResp.Error.Message))
	}
	return rpcResp.Result, nil
}

func (n *NZBGet) Ping(ctx context.Context) (string, error) {
	raw, err := n.call(ctx, "version", []any{})
	if err != nil {
		return "", err
	}
	var version string
	if err := json.Unmarshal(raw, &version); err != nil {
		return "", fmt.Errorf("nzbget parse version: %s", n.redact(err.Error()))
	}
	version = strings.TrimSpace(version)
	if version == "" {
		return "", errors.New("nzbget version response empty")
	}
	return "NZBGet " + version, nil
}

func (n *NZBGet) GetSpeedState(ctx context.Context) (transmission.SpeedState, error) {
	raw, err := n.call(ctx, "status", []any{})
	if err != nil {
		return transmission.SpeedState{}, err
	}
	var status struct {
		DownloadLimit nzbNumber `json:"DownloadLimit"`
	}
	if err := json.Unmarshal(raw, &status); err != nil {
		return transmission.SpeedState{}, fmt.Errorf("nzbget parse status: %s", n.redact(err.Error()))
	}
	limit := status.DownloadLimit.int64()
	if limit < 0 {
		limit = 0
	}
	return transmission.SpeedState{
		AltSpeedEnabled: limit > 0,
		AltSpeedDownKB:  int(limit / 1024),
	}, nil
}

func (n *NZBGet) SetAltSpeed(ctx context.Context, enabled bool) error {
	limit := 0
	if enabled {
		limit = 1024
	}
	_, err := n.call(ctx, "rate", []any{limit})
	return err
}

type nzbGroup struct {
	NZBID           nzbNumber `json:"NZBID"`
	NZBName         string    `json:"NZBName"`
	Status          string    `json:"Status"`
	FileSizeMB      nzbNumber `json:"FileSizeMB"`
	FileSizeLo      nzbNumber `json:"FileSizeLo"`
	FileSizeHi      nzbNumber `json:"FileSizeHi"`
	RemainingSizeMB nzbNumber `json:"RemainingSizeMB"`
	RemainingSizeLo nzbNumber `json:"RemainingSizeLo"`
	RemainingSizeHi nzbNumber `json:"RemainingSizeHi"`
	DestDir         string    `json:"DestDir"`
}

type nzbHistoryItem struct {
	NZBID      nzbNumber `json:"NZBID"`
	Name       string    `json:"Name"`
	Status     string    `json:"Status"`
	FileSizeMB nzbNumber `json:"FileSizeMB"`
	FileSizeLo nzbNumber `json:"FileSizeLo"`
	FileSizeHi nzbNumber `json:"FileSizeHi"`
	DestDir    string    `json:"DestDir"`
}

func nzbSizeBytes(mb, lo, hi nzbNumber) int64 {
	if size := int64(mb.float64() * 1024 * 1024); size != 0 {
		return size
	}
	loValue := lo.int64()
	hiValue := hi.int64()
	if loValue != 0 || hiValue != 0 {
		return (hiValue << 32) + loValue
	}
	return 0
}

func (n *NZBGet) List(ctx context.Context) ([]transmission.Torrent, error) {
	groupsRaw, err := n.call(ctx, "listgroups", []any{})
	if err != nil {
		return nil, err
	}
	var groups []nzbGroup
	if err := json.Unmarshal(groupsRaw, &groups); err != nil {
		return nil, fmt.Errorf("nzbget parse listgroups: %s", n.redact(err.Error()))
	}

	historyRaw, err := n.call(ctx, "history", []any{})
	if err != nil {
		return nil, err
	}
	var history []nzbHistoryItem
	if err := json.Unmarshal(historyRaw, &history); err != nil {
		return nil, fmt.Errorf("nzbget parse history: %s", n.redact(err.Error()))
	}
	if len(history) > 30 {
		history = history[:30]
	}

	list := make([]transmission.Torrent, 0, len(groups)+len(history))
	for i := range groups {
		group := &groups[i]
		paused := strings.EqualFold(strings.TrimSpace(group.Status), "PAUSED")
		status := 4
		label := "downloading"
		if paused {
			status = 0
			label = "paused"
		}
		size := nzbSizeBytes(group.FileSizeMB, group.FileSizeLo, group.FileSizeHi)
		left := nzbSizeBytes(group.RemainingSizeMB, group.RemainingSizeLo, group.RemainingSizeHi)
		if left < 0 {
			left = 0
		}
		percent := 0.0
		if size > 0 {
			percent = float64(size-left) / float64(size)
		}
		if percent < 0 {
			percent = 0
		}
		if percent > 1 {
			percent = 1
		}
		list = append(list, transmission.Torrent{
			ID:            int(group.NZBID),
			Name:          group.NZBName,
			Status:        status,
			StatusLabel:   label,
			PercentDone:   percent,
			TotalSize:     size,
			LeftUntilDone: left,
			DownloadDir:   group.DestDir,
		})
	}

	for i := range history {
		item := &history[i]
		label := "seeding"
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(item.Status)), "FAILURE") {
			label = "error"
		}
		list = append(list, transmission.Torrent{
			ID:          int(item.NZBID),
			Name:        item.Name,
			Status:      6,
			StatusLabel: label,
			PercentDone: 1.0,
			TotalSize:   nzbSizeBytes(item.FileSizeMB, item.FileSizeLo, item.FileSizeHi),
			DownloadDir: item.DestDir,
		})
	}
	return list, nil
}

func (n *NZBGet) Get(ctx context.Context, id int) (*transmission.Torrent, error) {
	list, err := n.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			torrent := list[i]
			return &torrent, nil
		}
	}
	return nil, fmt.Errorf("nzbget torrent id %d not found", id)
}

func (n *NZBGet) parseNZBID(raw json.RawMessage) (int, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0, errors.New("nzbget append returned empty NZBID")
	}
	var number nzbNumber
	if err := json.Unmarshal(trimmed, &number); err != nil {
		return 0, fmt.Errorf("nzbget parse NZBID: %s", n.redact(err.Error()))
	}
	return int(number), nil
}

func (n *NZBGet) Add(ctx context.Context, urlStr, downloadDir string, paused bool) (transmission.AddResult, error) {
	filename := strings.TrimSpace(urlStr)
	params := []any{filename, urlStr, "", 0, false, paused, "", 0, "SCORE"}
	raw, err := n.call(ctx, "append", params)
	if err != nil {
		return transmission.AddResult{}, err
	}
	id, err := n.parseNZBID(raw)
	if err != nil {
		return transmission.AddResult{}, err
	}
	return transmission.AddResult{ID: id, Name: filename}, nil
}

func (n *NZBGet) AddTorrentBytes(ctx context.Context, filename string, nzbBytes []byte, downloadDir string, paused bool) (transmission.AddResult, error) {
	if len(nzbBytes) == 0 {
		return transmission.AddResult{}, errors.New("empty nzb payload")
	}
	filename = strings.TrimSpace(filename)
	if filename == "" {
		filename = "release.nzb"
	}
	content := base64.StdEncoding.EncodeToString(nzbBytes)
	params := []any{filename, content, "", 0, false, paused, "", 0, "SCORE"}
	raw, err := n.call(ctx, "append", params)
	if err != nil {
		return transmission.AddResult{}, err
	}
	id, err := n.parseNZBID(raw)
	if err != nil {
		return transmission.AddResult{}, err
	}
	return transmission.AddResult{ID: id, Name: filename}, nil
}

func parseNZBBool(raw json.RawMessage) (bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false, errors.New("nzbget returned empty result")
	}
	var boolValue bool
	if err := json.Unmarshal(trimmed, &boolValue); err == nil {
		return boolValue, nil
	}
	var numValue nzbNumber
	if err := json.Unmarshal(trimmed, &numValue); err == nil {
		return numValue != 0, nil
	}
	var stringValue string
	if err := json.Unmarshal(trimmed, &stringValue); err == nil {
		normalized := strings.TrimSpace(strings.ToLower(stringValue))
		return normalized == "true" || normalized == "1", nil
	}
	return false, fmt.Errorf("parse nzbget boolean result: %s", string(trimmed))
}

func (n *NZBGet) editQueueResult(ctx context.Context, command string, id int) (bool, error) {
	raw, err := n.call(ctx, "editqueue", []any{command, "", []int{id}})
	if err != nil {
		return false, err
	}
	ok, err := parseNZBBool(raw)
	if err != nil {
		return false, fmt.Errorf("nzbget editqueue %s: %s", command, n.redact(err.Error()))
	}
	return ok, nil
}

func (n *NZBGet) Action(ctx context.Context, id int, action string) error {
	switch action {
	case "pause", "stop":
		ok, err := n.editQueueResult(ctx, "GroupPause", id)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("nzbget GroupPause returned false")
		}
		return nil
	case "resume", "start":
		ok, err := n.editQueueResult(ctx, "GroupResume", id)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("nzbget GroupResume returned false")
		}
		return nil
	case "remove", "delete", "remove-data":
		ok, err := n.editQueueResult(ctx, "GroupFinalDelete", id)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		_, err = n.editQueueResult(ctx, "HistoryDelete", id)
		return err
	case "verify":
		return nil
	default:
		return fmt.Errorf("unsupported action %q", action)
	}
}
