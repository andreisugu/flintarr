// Package storage defines a backend-agnostic media storage abstraction so
// Flintarr can organize files over WebDAV or on a local filesystem.
package storage

import (
	"context"
	"fmt"

	"github.com/andreisugu/flintarr/internal/webdav"
)

// Backend is the storage contract used by Flintarr's media organizer.
type Backend interface {
	// Name identifies the backend ("webdav" or "local").
	Name() string
	// Enabled reports whether the backend is configured and usable.
	Enabled() bool
	// Prefix is the logical media root for this backend ("/media/" or "/").
	Prefix() string
	// SupportsHardlinks reports whether LinkOrMove can create hardlinks.
	SupportsHardlinks() bool
	// Move relocates srcPath to dstPath, refusing to overwrite dstPath.
	Move(ctx context.Context, srcPath, dstPath string) error
	// LinkOrMove hardlinks srcPath to dstPath when supported, preserving the
	// source so active torrents keep seeding. Otherwise it moves or copies.
	LinkOrMove(ctx context.Context, srcPath, dstPath string) error
	// Put writes data atomically to dstPath.
	Put(ctx context.Context, dstPath string, data []byte) error
	// Delete removes a file or nested release directory at depth >= 3 beneath
	// the configured root, never top-level media roots or item folders.
	Delete(ctx context.Context, targetPath string) error
	// DeleteFolder removes a specific item folder at depth >= 2 beneath the
	// configured root, never the root or top-level Anime/Shows/Movies folders.
	DeleteFolder(ctx context.Context, targetPath string) error
}

// WebDAVAdapter adapts *webdav.Client to the Backend interface.
type WebDAVAdapter struct {
	client *webdav.Client
}

// NewWebDAV wraps a WebDAV client as a storage Backend. A nil client yields a
// disabled adapter whose operations fail safely.
func NewWebDAV(c *webdav.Client) *WebDAVAdapter {
	return &WebDAVAdapter{client: c}
}

func (a *WebDAVAdapter) Name() string {
	return "webdav"
}

func (a *WebDAVAdapter) Enabled() bool {
	return a != nil && a.client != nil && a.client.Enabled()
}

func (a *WebDAVAdapter) Prefix() string {
	if a == nil {
		return webdav.DefaultPrefix
	}
	return a.client.Prefix()
}

func (a *WebDAVAdapter) SupportsHardlinks() bool {
	return false
}

func (a *WebDAVAdapter) Move(ctx context.Context, srcPath, dstPath string) error {
	if a == nil || a.client == nil {
		return fmt.Errorf("webdav not configured")
	}
	return a.client.Move(ctx, srcPath, dstPath)
}

// LinkOrMove delegates to Move because WebDAV has no hardlink primitive.
func (a *WebDAVAdapter) LinkOrMove(ctx context.Context, srcPath, dstPath string) error {
	return a.Move(ctx, srcPath, dstPath)
}

func (a *WebDAVAdapter) Put(ctx context.Context, dstPath string, data []byte) error {
	if a == nil || a.client == nil {
		return fmt.Errorf("webdav not configured")
	}
	return a.client.Put(ctx, dstPath, data)
}

func (a *WebDAVAdapter) Delete(ctx context.Context, targetPath string) error {
	if a == nil || a.client == nil {
		return fmt.Errorf("webdav not configured")
	}
	return a.client.Delete(ctx, targetPath)
}

func (a *WebDAVAdapter) DeleteFolder(ctx context.Context, targetPath string) error {
	if a == nil || a.client == nil {
		return fmt.Errorf("webdav not configured")
	}
	return a.client.DeleteFolder(ctx, targetPath)
}
