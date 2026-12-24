package downloader

import (
	"context"
	"fmt"

	"github.com/andreisugu/flintarr/internal/transmission"
)

// Client is the common abstraction over supported download clients.
type Client interface {
	Name() string
	Ping(ctx context.Context) (string, error)
	GetSpeedState(ctx context.Context) (transmission.SpeedState, error)
	SetAltSpeed(ctx context.Context, enabled bool) error
	List(ctx context.Context) ([]transmission.Torrent, error)
	Get(ctx context.Context, id int) (*transmission.Torrent, error)
	Add(ctx context.Context, filenameOrMagnet, downloadDir string, paused bool) (transmission.AddResult, error)
	AddTorrentBytes(ctx context.Context, filename string, torrentBytes []byte, downloadDir string, paused bool) (transmission.AddResult, error)
	Action(ctx context.Context, id int, action string) error
}

// TransmissionAdapter adapts the existing Transmission RPC client to Client.
type TransmissionAdapter struct {
	client *transmission.Client
}

// NewTransmission wraps a Transmission RPC client.
func NewTransmission(c *transmission.Client) *TransmissionAdapter {
	return &TransmissionAdapter{client: c}
}

func (a *TransmissionAdapter) Name() string {
	return "transmission"
}

func (a *TransmissionAdapter) Ping(ctx context.Context) (string, error) {
	if a == nil || a.client == nil {
		return "", fmt.Errorf("transmission not configured")
	}
	return a.client.Ping(ctx)
}

func (a *TransmissionAdapter) GetSpeedState(ctx context.Context) (transmission.SpeedState, error) {
	if a == nil || a.client == nil {
		return transmission.SpeedState{}, fmt.Errorf("transmission not configured")
	}
	return a.client.GetSpeedState(ctx)
}

func (a *TransmissionAdapter) SetAltSpeed(ctx context.Context, enabled bool) error {
	if a == nil || a.client == nil {
		return fmt.Errorf("transmission not configured")
	}
	return a.client.SetAltSpeed(ctx, enabled)
}

func (a *TransmissionAdapter) List(ctx context.Context) ([]transmission.Torrent, error) {
	if a == nil || a.client == nil {
		return nil, fmt.Errorf("transmission not configured")
	}
	return a.client.List(ctx)
}

func (a *TransmissionAdapter) Get(ctx context.Context, id int) (*transmission.Torrent, error) {
	if a == nil || a.client == nil {
		return nil, fmt.Errorf("transmission not configured")
	}
	return a.client.Get(ctx, id)
}

func (a *TransmissionAdapter) Add(ctx context.Context, filenameOrMagnet, downloadDir string, paused bool) (transmission.AddResult, error) {
	if a == nil || a.client == nil {
		return transmission.AddResult{}, fmt.Errorf("transmission not configured")
	}
	return a.client.Add(ctx, filenameOrMagnet, downloadDir, paused)
}

func (a *TransmissionAdapter) AddTorrentBytes(ctx context.Context, _ string, torrentBytes []byte, downloadDir string, paused bool) (transmission.AddResult, error) {
	if a == nil || a.client == nil {
		return transmission.AddResult{}, fmt.Errorf("transmission not configured")
	}
	return a.client.AddBytes(ctx, torrentBytes, downloadDir, paused)
}

func (a *TransmissionAdapter) Action(ctx context.Context, id int, action string) error {
	if a == nil || a.client == nil {
		return fmt.Errorf("transmission not configured")
	}
	return a.client.Action(ctx, id, action)
}

var (
	_ Client = (*TransmissionAdapter)(nil)
	_ Client = (*QBittorrent)(nil)
	_ Client = (*SABnzbd)(nil)
	_ Client = (*NZBGet)(nil)
)
