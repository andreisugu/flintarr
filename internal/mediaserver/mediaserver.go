// Package mediaserver implements native real-time library refresh clients for
// Jellyfin, Emby and Plex.
package mediaserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const defaultTimeout = 8 * time.Second

// Target describes a media server that should be notified of library changes.
type Target struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Type       string   `json:"type"` // "jellyfin" | "emby" | "plex"
	URL        string   `json:"url"`
	APIKey     string   `json:"api_key,omitempty"`
	SectionIDs []string `json:"section_ids,omitempty"` // optional Plex library section IDs (defaults to "all")
	Enabled    bool     `json:"enabled"`
}

// Client triggers and tests media server library refreshes.
type Client struct {
	http *http.Client
}

// New returns a Client with an 8 second request timeout.
func New() *Client {
	return &Client{http: &http.Client{Timeout: defaultTimeout}}
}

type libraryUpdate struct {
	Path       string `json:"Path"`
	UpdateType string `json:"UpdateType"`
}

type mediaUpdatedPayload struct {
	Updates []libraryUpdate `json:"Updates"`
}

// NotifyRefresh triggers a library refresh on a single target.
// When itemPath is non-empty, Jellyfin and Emby receive an item-scoped update
// (falling back to a full library refresh when unsupported). Plex refreshes
// each configured section, scoped to itemPath when provided.
func (c *Client) NotifyRefresh(ctx context.Context, t Target, itemPath string) error {
	kind := normalizeType(t.Type)
	base, err := validateTarget(kind, t.URL)
	if err != nil {
		return err
	}

	itemPath = strings.TrimSpace(itemPath)

	switch kind {
	case "jellyfin", "emby":
		return c.notifyEmbyFamily(ctx, base, t.APIKey, itemPath)
	case "plex":
		return c.notifyPlex(ctx, base, t.APIKey, t.SectionIDs, itemPath)
	default:
		return fmt.Errorf("mediaserver: unsupported type %q", t.Type)
	}
}

// NotifyAll fans out NotifyRefresh in parallel across all enabled targets and
// returns a map of target ID to error for any targets that failed. The map is
// empty on full success.
func (c *Client) NotifyAll(ctx context.Context, targets []Target, itemPath string) map[string]error {
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		errs = make(map[string]error)
	)

	for i, t := range targets {
		if !t.Enabled {
			continue
		}
		wg.Add(1)
		go func(idx int, target Target) {
			defer wg.Done()
			if err := c.NotifyRefresh(ctx, target, itemPath); err != nil {
				id := target.ID
				if id == "" {
					id = fmt.Sprintf("target-%d", idx)
				}
				mu.Lock()
				errs[id] = err
				mu.Unlock()
			}
		}(i, t)
	}
	wg.Wait()
	return errs
}

// Test verifies connectivity and API token validity for a target.
func (c *Client) Test(ctx context.Context, t Target) error {
	kind := normalizeType(t.Type)
	base, err := validateTarget(kind, t.URL)
	if err != nil {
		return err
	}

	switch kind {
	case "jellyfin", "emby":
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/System/Info", nil)
		if err != nil {
			return fmt.Errorf("mediaserver: build request: %w", err)
		}
		req.Header.Set("X-Emby-Token", t.APIKey)
		return c.doExpectOK(req, "System/Info")
	case "plex":
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/library/sections", nil)
		if err != nil {
			return fmt.Errorf("mediaserver: build request: %w", err)
		}
		req.Header.Set("X-Plex-Token", t.APIKey)
		return c.doExpectOK(req, "library/sections")
	default:
		return fmt.Errorf("mediaserver: unsupported type %q", t.Type)
	}
}

func (c *Client) notifyEmbyFamily(ctx context.Context, base, apiKey, itemPath string) error {
	if itemPath != "" {
		payload, err := json.Marshal(mediaUpdatedPayload{
			Updates: []libraryUpdate{{Path: itemPath, UpdateType: "Created"}},
		})
		if err != nil {
			return fmt.Errorf("mediaserver: encode update payload: %w", err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/Library/Media/Updated", bytes.NewReader(payload))
		if err != nil {
			return fmt.Errorf("mediaserver: build request: %w", err)
		}
		req.Header.Set("X-Emby-Token", apiKey)
		req.Header.Set("Content-Type", "application/json")

		status, err := c.do(req)
		if err != nil {
			return err
		}
		if status >= 200 && status < 300 {
			return nil
		}
		if status != http.StatusNotFound && status != http.StatusMethodNotAllowed {
			return fmt.Errorf("mediaserver: Library/Media/Updated returned status %d", status)
		}
		// Unsupported endpoint: fall through to a full library refresh.
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/Library/Refresh", nil)
	if err != nil {
		return fmt.Errorf("mediaserver: build request: %w", err)
	}
	req.Header.Set("X-Emby-Token", apiKey)
	status, err := c.do(req)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("mediaserver: Library/Refresh returned status %d", status)
	}
	return nil
}

func (c *Client) notifyPlex(ctx context.Context, base, apiKey string, sectionIDs []string, itemPath string) error {
	sections := sectionIDs
	if len(sections) == 0 {
		sections = []string{"all"}
	}

	for _, sec := range sections {
		sec = strings.TrimSpace(sec)
		if sec == "" {
			continue
		}
		targetPath := base + "/library/sections/" + url.PathEscape(sec) + "/refresh"
		if itemPath != "" {
			u, err := url.Parse(targetPath)
			if err != nil {
				return fmt.Errorf("mediaserver: parse url: %w", err)
			}
			q := u.Query()
			q.Set("path", itemPath)
			u.RawQuery = q.Encode()
			targetPath = u.String()
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetPath, nil)
		if err != nil {
			return fmt.Errorf("mediaserver: build request: %w", err)
		}
		req.Header.Set("X-Plex-Token", apiKey)
		status, err := c.do(req)
		if err != nil {
			return err
		}
		if status < 200 || status >= 300 {
			return fmt.Errorf("mediaserver: plex section %q refresh returned status %d", sec, status)
		}
	}
	return nil
}

func (c *Client) doExpectOK(req *http.Request, label string) error {
	status, err := c.do(req)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("mediaserver: %s returned status %d", label, status)
	}
	return nil
}

// do executes req, drains and closes its response body, and returns the status code.
func (c *Client) do(req *http.Request) (int, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return 0, fmt.Errorf("mediaserver: request failed: %w", err)
		}
		// Redact the underlying error to avoid leaking request details; the API
		// key travels only in headers and must never surface in errors.
		return 0, fmt.Errorf("mediaserver: request to %s failed", req.URL.Redacted())
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	return resp.StatusCode, nil
}

func normalizeType(t string) string {
	return strings.ToLower(strings.TrimSpace(t))
}

func validateTarget(kind, rawURL string) (string, error) {
	switch kind {
	case "jellyfin", "emby", "plex":
	default:
		return "", fmt.Errorf("mediaserver: unsupported type %q", kind)
	}
	base := strings.TrimRight(strings.TrimSpace(rawURL), "/")
	if base == "" {
		return "", errors.New("mediaserver: target url is empty")
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", errors.New("mediaserver: target url is invalid")
	}
	return base, nil
}
