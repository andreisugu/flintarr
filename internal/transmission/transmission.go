package transmission

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

type Client struct {
	endpoint  string
	user      string
	pass      string
	http      *http.Client
	mu        sync.Mutex
	sessionID string
}

type Torrent struct {
	ID            int     `json:"id"`
	Hash          string  `json:"hash"`
	Name          string  `json:"name"`
	Status        int     `json:"status"`
	StatusLabel   string  `json:"status_label"`
	PercentDone   float64 `json:"percent_done"`
	TotalSize     int64   `json:"total_size"`
	LeftUntilDone int64   `json:"left_until_done"`
	RateDownload  int64   `json:"rate_download"`
	RateUpload    int64   `json:"rate_upload"`
	ETA           int64   `json:"eta"`
	DownloadDir   string  `json:"download_dir"`
	ErrorString   string  `json:"error_string"`
	UploadRatio   float64 `json:"upload_ratio"`
	AddedDate     int64   `json:"added_date"`
	PeersSending  int     `json:"peers_sending"`
	PeersGetting  int     `json:"peers_getting"`
}

type AddResult struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Hash      string `json:"hash"`
	Duplicate bool   `json:"duplicate"`
}

func New(host string, port int, user, pass string) *Client {
	return &Client{
		endpoint: fmt.Sprintf("http://%s:%d/transmission/rpc", host, port),
		user:     user,
		pass:     pass,
		http:     &http.Client{Timeout: 12 * time.Second},
	}
}

type rpcRequest struct {
	Method    string `json:"method"`
	Arguments any    `json:"arguments,omitempty"`
}

type rpcResponse struct {
	Result    string          `json:"result"`
	Arguments json.RawMessage `json:"arguments"`
}

func (c *Client) call(ctx context.Context, method string, args any) (json.RawMessage, error) {
	bodyBytes, err := json.Marshal(rpcRequest{Method: method, Arguments: args})
	if err != nil {
		return nil, err
	}

	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		if c.user != "" || c.pass != "" {
			req.SetBasicAuth(c.user, c.pass)
		}
		c.mu.Lock()
		sid := c.sessionID
		c.mu.Unlock()
		if sid != "" {
			req.Header.Set("X-Transmission-Session-Id", sid)
		}

		resp, err := c.http.Do(req)
		if err != nil {
			return nil, fmt.Errorf("transmission rpc %s: %w", method, err)
		}
		raw, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()

		if resp.StatusCode == http.StatusConflict {
			newSID := resp.Header.Get("X-Transmission-Session-Id")
			if newSID != "" {
				c.mu.Lock()
				c.sessionID = newSID
				c.mu.Unlock()
				continue
			}
		}
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("transmission rpc %s returned HTTP %d", method, resp.StatusCode)
		}
		var rr rpcResponse
		if err := json.Unmarshal(raw, &rr); err != nil {
			return nil, fmt.Errorf("parse transmission response: %w", err)
		}
		if rr.Result != "success" {
			return nil, fmt.Errorf("transmission rpc %s failed: %s", method, rr.Result)
		}
		return rr.Arguments, nil
	}
	return nil, fmt.Errorf("transmission rpc %s: session negotiation failed", method)
}

func (c *Client) Ping(ctx context.Context) (string, error) {
	raw, err := c.call(ctx, "session-get", map[string]any{"fields": []string{"version"}})
	if err != nil {
		return "", err
	}
	var out struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	return out.Version, nil
}

type SpeedState struct {
	AltSpeedEnabled bool `json:"alt_speed_enabled"`
	AltSpeedDownKB  int  `json:"alt_speed_down_kb"`
	AltSpeedUpKB    int  `json:"alt_speed_up_kb"`
}

func (c *Client) GetSpeedState(ctx context.Context) (SpeedState, error) {
	raw, err := c.call(ctx, "session-get", map[string]any{
		"fields": []string{"alt-speed-enabled", "alt-speed-down", "alt-speed-up"},
	})
	if err != nil {
		return SpeedState{}, err
	}
	var out struct {
		Enabled bool `json:"alt-speed-enabled"`
		Down    int  `json:"alt-speed-down"`
		Up      int  `json:"alt-speed-up"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return SpeedState{}, err
	}
	return SpeedState{AltSpeedEnabled: out.Enabled, AltSpeedDownKB: out.Down, AltSpeedUpKB: out.Up}, nil
}

func (c *Client) SetAltSpeed(ctx context.Context, enabled bool) error {
	_, err := c.call(ctx, "session-set", map[string]any{"alt-speed-enabled": enabled})
	return err
}

func statusLabel(code int) string {
	switch code {
	case 0:
		return "stopped"
	case 1:
		return "check_wait"
	case 2:
		return "checking"
	case 3:
		return "download_wait"
	case 4:
		return "downloading"
	case 5:
		return "seed_wait"
	case 6:
		return "seeding"
	default:
		return "unknown"
	}
}

func (c *Client) List(ctx context.Context) ([]Torrent, error) {
	fields := []string{
		"id", "hashString", "name", "status", "percentDone", "totalSize", "leftUntilDone",
		"rateDownload", "rateUpload", "eta", "downloadDir", "errorString",
		"uploadRatio", "addedDate", "peersSendingToUs", "peersGettingFromUs",
	}
	raw, err := c.call(ctx, "torrent-get", map[string]any{"fields": fields})
	if err != nil {
		return nil, err
	}
	var out struct {
		Torrents []struct {
			ID            int     `json:"id"`
			HashString    string  `json:"hashString"`
			Name          string  `json:"name"`
			Status        int     `json:"status"`
			PercentDone   float64 `json:"percentDone"`
			TotalSize     int64   `json:"totalSize"`
			LeftUntilDone int64   `json:"leftUntilDone"`
			RateDownload  int64   `json:"rateDownload"`
			RateUpload    int64   `json:"rateUpload"`
			ETA           int64   `json:"eta"`
			DownloadDir   string  `json:"downloadDir"`
			ErrorString   string  `json:"errorString"`
			UploadRatio   float64 `json:"uploadRatio"`
			AddedDate     int64   `json:"addedDate"`
			PeersSending  int     `json:"peersSendingToUs"`
			PeersGetting  int     `json:"peersGettingFromUs"`
		} `json:"torrents"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	list := make([]Torrent, 0, len(out.Torrents))
	for _, t := range out.Torrents {
		list = append(list, Torrent{
			ID:            t.ID,
			Hash:          t.HashString,
			Name:          t.Name,
			Status:        t.Status,
			StatusLabel:   statusLabel(t.Status),
			PercentDone:   t.PercentDone,
			TotalSize:     t.TotalSize,
			LeftUntilDone: t.LeftUntilDone,
			RateDownload:  t.RateDownload,
			RateUpload:    t.RateUpload,
			ETA:           t.ETA,
			DownloadDir:   t.DownloadDir,
			ErrorString:   t.ErrorString,
			UploadRatio:   t.UploadRatio,
			AddedDate:     t.AddedDate,
			PeersSending:  t.PeersSending,
			PeersGetting:  t.PeersGetting,
		})
	}
	return list, nil
}

func (c *Client) Get(ctx context.Context, id int) (*Torrent, error) {
	list, err := c.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, fmt.Errorf("torrent id %d not found", id)
}

func (c *Client) Add(ctx context.Context, filenameOrMagnet, downloadDir string, paused bool) (AddResult, error) {
	args := map[string]any{
		"filename": filenameOrMagnet,
		"paused":   paused,
	}
	if downloadDir != "" {
		args["download-dir"] = downloadDir
	}
	return c.addWithArgs(ctx, args)
}

// AddBytes uploads raw .torrent file bytes via Transmission's base64 metainfo field.
func (c *Client) AddBytes(ctx context.Context, torrentBytes []byte, downloadDir string, paused bool) (AddResult, error) {
	if len(torrentBytes) == 0 {
		return AddResult{}, fmt.Errorf("empty torrent payload")
	}
	args := map[string]any{
		"metainfo": base64.StdEncoding.EncodeToString(torrentBytes),
		"paused":   paused,
	}
	if downloadDir != "" {
		args["download-dir"] = downloadDir
	}
	return c.addWithArgs(ctx, args)
}

func (c *Client) addWithArgs(ctx context.Context, args map[string]any) (AddResult, error) {
	raw, err := c.call(ctx, "torrent-add", args)
	if err != nil {
		return AddResult{}, err
	}
	var out struct {
		Added *struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
			Hash string `json:"hashString"`
		} `json:"torrent-added"`
		Duplicate *struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
			Hash string `json:"hashString"`
		} `json:"torrent-duplicate"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return AddResult{}, err
	}
	if out.Added != nil {
		return AddResult{ID: out.Added.ID, Name: out.Added.Name, Hash: out.Added.Hash}, nil
	}
	if out.Duplicate != nil {
		return AddResult{ID: out.Duplicate.ID, Name: out.Duplicate.Name, Hash: out.Duplicate.Hash, Duplicate: true}, nil
	}
	return AddResult{}, fmt.Errorf("transmission returned neither torrent-added nor torrent-duplicate")
}

func (c *Client) Action(ctx context.Context, id int, action string) error {
	switch action {
	case "start":
		_, err := c.call(ctx, "torrent-start", map[string]any{"ids": []int{id}})
		return err
	case "stop":
		_, err := c.call(ctx, "torrent-stop", map[string]any{"ids": []int{id}})
		return err
	case "remove":
		_, err := c.call(ctx, "torrent-remove", map[string]any{"ids": []int{id}, "delete-local-data": false})
		return err
	case "delete":
		_, err := c.call(ctx, "torrent-remove", map[string]any{"ids": []int{id}, "delete-local-data": true})
		return err
	default:
		return fmt.Errorf("unsupported action %q", action)
	}
}
