package webdav

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// Client performs confined RFC 4918 WebDAV operations (MOVE, PUT, DELETE, MKCOL)
// exclusively beneath the configured media prefix on the router NAS.
type Client struct {
	baseURL string
	user    string
	pass    string
	prefix  string
	http    *http.Client
}

// DefaultPrefix keeps the historical router layout when no prefix is configured.
const DefaultPrefix = "/media/"

func New(baseURL, user, pass, prefix string) *Client {
	return &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		user:    user,
		pass:    pass,
		prefix:  cleanPrefix(prefix),
		http:    &http.Client{Timeout: 20 * time.Second},
	}
}

// cleanPrefix normalizes a media prefix to a rooted form that always starts and
// ends with "/", falling back to DefaultPrefix when nothing usable is supplied.
func cleanPrefix(prefix string) string {
	p := strings.TrimSpace(strings.ReplaceAll(prefix, "\\", "/"))
	if p == "" {
		return DefaultPrefix
	}
	p = path.Clean("/" + p)
	if p == "/" {
		return DefaultPrefix
	}
	if !strings.HasSuffix(p, "/") {
		p += "/"
	}
	return p
}

// Prefix reports the media prefix this client is confined to, e.g. "/media/".
func (c *Client) Prefix() string {
	if c == nil || c.prefix == "" {
		return DefaultPrefix
	}
	return c.prefix
}

func (c *Client) Enabled() bool {
	return c != nil && c.baseURL != ""
}

func (c *Client) sanitizeRelPath(p string) (string, error) {
	prefix := c.Prefix()
	cleaned := path.Clean("/" + strings.TrimPrefix(strings.TrimSpace(p), "/mnt"))
	if !strings.HasPrefix(cleaned, prefix) || strings.Contains(cleaned, "..") {
		return "", fmt.Errorf("webdav path %q escapes %s", p, prefix)
	}
	return cleaned, nil
}

// relDepth counts path segments beneath the media prefix, so Delete can refuse
// to remove the Anime/Shows/Movies roots and the series folders above them.
func (c *Client) relDepth(cleanPath string) int {
	rel := strings.Trim(strings.TrimPrefix(cleanPath, strings.TrimSuffix(c.Prefix(), "/")), "/")
	if rel == "" {
		return 0
	}
	return len(strings.Split(rel, "/"))
}

func encodeWebDAVPath(cleanPath string) string {
	parts := strings.Split(cleanPath, "/")
	for i, seg := range parts {
		parts[i] = url.PathEscape(seg)
	}
	return strings.Join(parts, "/")
}

func (c *Client) Move(ctx context.Context, srcPath, dstPath string) error {
	if !c.Enabled() {
		return fmt.Errorf("webdav not configured")
	}
	src, err := c.sanitizeRelPath(srcPath)
	if err != nil {
		return err
	}
	dst, err := c.sanitizeRelPath(dstPath)
	if err != nil {
		return err
	}
	if src == dst {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, "MOVE", c.baseURL+encodeWebDAVPath(src), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Destination", c.baseURL+encodeWebDAVPath(dst))
	req.Header.Set("Overwrite", "F")
	if c.user != "" || c.pass != "" {
		req.SetBasicAuth(c.user, c.pass)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("webdav MOVE: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("webdav MOVE returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func (c *Client) Put(ctx context.Context, dstPath string, data []byte) error {
	if !c.Enabled() {
		return fmt.Errorf("webdav not configured")
	}
	dst, err := c.sanitizeRelPath(dstPath)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.baseURL+encodeWebDAVPath(dst), bytes.NewReader(data))
	if err != nil {
		return err
	}
	if c.user != "" || c.pass != "" {
		req.SetBasicAuth(c.user, c.pass)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("webdav PUT: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("webdav PUT returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (c *Client) Delete(ctx context.Context, targetPath string) error {
	if !c.Enabled() {
		return fmt.Errorf("webdav not configured")
	}
	target, err := c.sanitizeRelPath(targetPath)
	if err != nil {
		return err
	}
	// Never allow deleting the Anime/Shows/Movies roots or the series folders above them
	if c.relDepth(target) < 3 {
		return fmt.Errorf("refusing to delete high-level directory %q", target)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.baseURL+encodeWebDAVPath(target), nil)
	if err != nil {
		return err
	}
	if c.user != "" || c.pass != "" {
		req.SetBasicAuth(c.user, c.pass)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("webdav DELETE: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("webdav DELETE returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// DeleteFolder removes a specific item folder (depth >= 2 beneath the media
// prefix, e.g. /media/Movies/Inception (2010) or /media/Anime/Frieren), while
// refusing to ever delete the media root itself or top-level Anime/Shows/Movies
// directories (depth < 2).
func (c *Client) DeleteFolder(ctx context.Context, targetPath string) error {
	if !c.Enabled() {
		return fmt.Errorf("webdav not configured")
	}
	target, err := c.sanitizeRelPath(targetPath)
	if err != nil {
		return err
	}
	if c.relDepth(target) < 2 {
		return fmt.Errorf("refusing to delete top-level directory %q", target)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.baseURL+encodeWebDAVPath(target), nil)
	if err != nil {
		return err
	}
	if c.user != "" || c.pass != "" {
		req.SetBasicAuth(c.user, c.pass)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("webdav DELETE folder: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("webdav DELETE folder returned HTTP %d", resp.StatusCode)
	}
	return nil
}
