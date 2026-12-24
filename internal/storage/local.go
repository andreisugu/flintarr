package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

// LocalFS stores media directly on a local filesystem rooted at rootDir.
type LocalFS struct {
	rootDir       string
	hardlink      bool
	extraSrcRoots []string

	// linkFn defaults to os.Link; overridable in tests to simulate EXDEV.
	linkFn func(oldname, newname string) error
	// warnf defaults to log.Printf; overridable in tests.
	warnf         func(format string, args ...any)
	exdevWarnOnce sync.Once
}

// NewLocalFS creates a local filesystem backend rooted at rootDir. When
// hardlink is true, LinkOrMove prefers hardlinks to preserve source files.
func NewLocalFS(rootDir string, hardlink bool) *LocalFS {
	return NewLocalFSWithSources(rootDir, hardlink)
}

// NewLocalFSWithSources creates a LocalFS backend that confines all writes,
// moves, and deletes to rootDir while also allowing LinkOrMove to read source
// files from additional mapped download roots (e.g. Docker volume mappings).
func NewLocalFSWithSources(rootDir string, hardlink bool, extraSrcRoots ...string) *LocalFS {
	var cleaned []string
	for _, r := range extraSrcRoots {
		r = strings.TrimSpace(r)
		if r != "" {
			cleaned = append(cleaned, r)
		}
	}
	return &LocalFS{
		rootDir:       rootDir,
		hardlink:      hardlink,
		extraSrcRoots: cleaned,
		linkFn:        os.Link,
		warnf:         log.Printf,
	}
}

func (l *LocalFS) Name() string {
	return "local"
}

func (l *LocalFS) Enabled() bool {
	return l != nil && strings.TrimSpace(l.rootDir) != ""
}

func (l *LocalFS) Prefix() string {
	return "/"
}

func (l *LocalFS) SupportsHardlinks() bool {
	return l != nil && l.hardlink
}

func (l *LocalFS) rootAbs() (string, error) {
	if !l.Enabled() {
		return "", fmt.Errorf("local storage not configured")
	}
	abs, err := filepath.Abs(l.rootDir)
	if err != nil {
		return "", fmt.Errorf("resolve storage root %q: %w", l.rootDir, err)
	}
	return filepath.Clean(abs), nil
}

// evalRealPath resolves symlinks in the longest existing prefix of p and
// re-attaches any not-yet-existing suffix. Dangling symlinks are errors.
func evalRealPath(p string) (string, error) {
	cur := filepath.Clean(p)
	var suffix []string
	for {
		if _, err := os.Lstat(cur); err == nil {
			real, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", err
			}
			for i := len(suffix) - 1; i >= 0; i-- {
				real = filepath.Join(real, suffix[i])
			}
			return filepath.Clean(real), nil
		} else if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(p), nil
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
	}
}

// resolve maps a logical path (prefixed with "/", relative to rootDir, or an
// absolute path already inside rootDir) to a confined absolute path, its clean
// relative path, and its depth beneath rootDir. Traversal segments and symlinks
// escaping rootDir are rejected.
func (l *LocalFS) resolve(p string, allowRoot bool) (absPath, relPath string, depth int, err error) {
	root, err := l.rootAbs()
	if err != nil {
		return "", "", 0, err
	}
	if p == "" || strings.ContainsRune(p, 0) {
		return "", "", 0, fmt.Errorf("invalid storage path %q", p)
	}
	raw := strings.ReplaceAll(p, "\\", "/")
	rootSlash := filepath.ToSlash(root)

	var relRaw string
	switch {
	case raw == rootSlash:
		relRaw = ""
	case strings.HasPrefix(raw, strings.TrimSuffix(rootSlash, "/")+"/"):
		relRaw = strings.TrimPrefix(raw, strings.TrimSuffix(rootSlash, "/"))
	case strings.HasPrefix(raw, "/"):
		relRaw = raw
	default:
		relRaw = raw
	}

	var segments []string
	for _, seg := range strings.Split(relRaw, "/") {
		switch seg {
		case "", ".":
			continue
		case "..":
			return "", "", 0, fmt.Errorf("storage path %q escapes root", p)
		}
		if strings.ContainsRune(seg, 0) {
			return "", "", 0, fmt.Errorf("invalid storage path %q", p)
		}
		segments = append(segments, seg)
	}

	relPath = strings.Join(segments, "/")
	depth = len(segments)
	if depth == 0 && !allowRoot {
		return "", "", 0, fmt.Errorf("storage path %q refers to the storage root", p)
	}

	absPath = root
	if relPath != "" {
		absPath = filepath.Join(root, filepath.FromSlash(relPath))
	}

	// Lexical confinement check.
	relCheck, err := filepath.Rel(root, absPath)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(os.PathSeparator)) || filepath.IsAbs(relCheck) {
		return "", "", 0, fmt.Errorf("storage path %q escapes root", p)
	}

	// Symlink confinement check on both root and candidate.
	realRoot, err := evalRealPath(root)
	if err != nil {
		return "", "", 0, fmt.Errorf("resolve storage root: %w", err)
	}
	realCand, err := evalRealPath(absPath)
	if err != nil {
		return "", "", 0, fmt.Errorf("resolve storage path %q: %w", p, err)
	}
	relReal, err := filepath.Rel(realRoot, realCand)
	if err != nil || relReal == ".." || strings.HasPrefix(relReal, ".."+string(os.PathSeparator)) || filepath.IsAbs(relReal) {
		return "", "", 0, fmt.Errorf("storage path %q escapes root via symlink", p)
	}

	return absPath, relPath, depth, nil
}

func checkContext(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}

func copyWithContext(ctx context.Context, dst, src *os.File) error {
	buf := make([]byte, 32*1024)
	for {
		if err := checkContext(ctx); err != nil {
			return err
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return werr
			}
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}

// Move renames srcPath to dstPath, creating parent directories and refusing to
// overwrite an existing destination. Cross-device moves fall back to a
// fsync'd copy followed by removing the source.
func (l *LocalFS) Move(ctx context.Context, srcPath, dstPath string) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	srcAbs, _, _, err := l.resolve(srcPath, false)
	if err != nil {
		return err
	}
	dstAbs, _, _, err := l.resolve(dstPath, false)
	if err != nil {
		return err
	}
	if srcAbs == dstAbs {
		return nil
	}
	srcInfo, err := os.Lstat(srcAbs)
	if err != nil {
		return fmt.Errorf("move source %q: %w", srcPath, err)
	}
	if dstInfo, err := os.Lstat(dstAbs); err == nil {
		if srcInfo.Mode().IsRegular() && dstInfo.Mode().IsRegular() && os.SameFile(srcInfo, dstInfo) {
			// Destination is already a hardlink to this exact source inode (e.g.
			// organized while seeding, now finalizing after seeding stopped).
			if rerr := os.Remove(srcAbs); rerr != nil {
				return fmt.Errorf("remove hardlinked source %q: %w", srcPath, rerr)
			}
			return nil
		}
		return fmt.Errorf("destination %q already exists: %w", dstPath, os.ErrExist)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat destination %q: %w", dstPath, err)
	}
	if err := os.MkdirAll(filepath.Dir(dstAbs), 0o755); err != nil {
		return fmt.Errorf("create destination directory: %w", err)
	}
	if err := os.Rename(srcAbs, dstAbs); err != nil {
		if !errors.Is(err, syscall.EXDEV) {
			return fmt.Errorf("move %q to %q: %w", srcPath, dstPath, err)
		}
		if !srcInfo.Mode().IsRegular() {
			return fmt.Errorf("move %q to %q across devices: unsupported file type: %w", srcPath, dstPath, err)
		}
		if cerr := copyFileExclusive(ctx, srcAbs, dstAbs, srcInfo.Mode().Perm()); cerr != nil {
			return fmt.Errorf("move copy %q to %q: %w", srcPath, dstPath, cerr)
		}
		if rerr := os.Remove(srcAbs); rerr != nil {
			return fmt.Errorf("remove moved source %q: %w", srcPath, rerr)
		}
	}
	return nil
}

func copyFileExclusive(ctx context.Context, srcAbs, dstAbs string, perm os.FileMode) error {
	src, err := os.Open(srcAbs)
	if err != nil {
		return err
	}
	defer src.Close()

	dst, err := os.OpenFile(dstAbs, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = dst.Close()
			_ = os.Remove(dstAbs)
		}
	}()
	if err := copyWithContext(ctx, dst, src); err != nil {
		return err
	}
	if err := dst.Sync(); err != nil {
		return err
	}
	if err := dst.Close(); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// resolveSource resolves srcPath inside rootDir or, if it is an absolute path
// inside one of extraSrcRoots (mapped Docker download volumes), inside that root.
// Traversal segments and symlinks escaping the matched root are rejected.
func (l *LocalFS) resolveSource(p string) (string, error) {
	if len(l.extraSrcRoots) > 0 && filepath.IsAbs(p) && !strings.ContainsRune(p, 0) {
		raw := filepath.Clean(p)
		for _, srcRoot := range l.extraSrcRoots {
			sub := &LocalFS{rootDir: srcRoot}
			rootAbs, err := sub.rootAbs()
			if err != nil {
				continue
			}
			rel, err := filepath.Rel(rootAbs, raw)
			if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
				continue
			}
			if abs, _, _, err := sub.resolve(raw, false); err == nil {
				return abs, nil
			}
		}
	}
	abs, _, _, err := l.resolve(p, false)
	return abs, err
}

// LinkOrMove hardlinks srcPath to dstPath when hardlinks are enabled and
// supported, preserving srcPath for active torrents. If os.Link fails (such as
// EXDEV across separate Docker mounts), it never moves or removes srcPath: it
// logs an actionable hint once and falls back to an atomic copy.
func (l *LocalFS) LinkOrMove(ctx context.Context, srcPath, dstPath string) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if !l.SupportsHardlinks() {
		return l.Move(ctx, srcPath, dstPath)
	}
	srcAbs, err := l.resolveSource(srcPath)
	if err != nil {
		return err
	}
	dstAbs, _, _, err := l.resolve(dstPath, false)
	if err != nil {
		return err
	}
	if srcAbs == dstAbs {
		return nil
	}
	srcInfo, err := os.Lstat(srcAbs)
	if err != nil {
		return fmt.Errorf("link source %q: %w", srcPath, err)
	}
	if !srcInfo.Mode().IsRegular() {
		return fmt.Errorf("link source %q is not a regular file", srcPath)
	}
	if _, err := os.Lstat(dstAbs); err == nil {
		return fmt.Errorf("destination %q already exists: %w", dstPath, os.ErrExist)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat destination %q: %w", dstPath, err)
	}
	if err := os.MkdirAll(filepath.Dir(dstAbs), 0o755); err != nil {
		return fmt.Errorf("create destination directory: %w", err)
	}
	linkFn := l.linkFn
	if linkFn == nil {
		linkFn = os.Link
	}
	if err := linkFn(srcAbs, dstAbs); err == nil {
		return nil
	} else {
		warn := l.warnf
		if warn == nil {
			warn = log.Printf
		}
		if errors.Is(err, syscall.EXDEV) {
			l.exdevWarnOnce.Do(func() {
				warn("storage: hardlink failed with EXDEV (cross-device link) for %s -> %s; falling back to atomic copy so active seeds stay intact. Hint: mount downloads and media under a single shared root (e.g. /data) for instant zero-copy hardlinks.", srcAbs, dstAbs)
			})
		} else {
			l.exdevWarnOnce.Do(func() {
				warn("storage: hardlink unavailable (%v) for %s -> %s; falling back to atomic copy to keep source file intact.", err, srcAbs, dstAbs)
			})
		}
	}
	// Fallback: streaming copy + fsync + atomic rename, preserving src.
	return copyFileAtomic(ctx, srcAbs, dstAbs, srcInfo.Mode().Perm())
}

func copyFileAtomic(ctx context.Context, srcAbs, dstAbs string, perm os.FileMode) error {
	src, err := os.Open(srcAbs)
	if err != nil {
		return err
	}
	defer src.Close()

	tmp, err := os.CreateTemp(filepath.Dir(dstAbs), ".flintarr-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		return err
	}
	if err := copyWithContext(ctx, tmp, src); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if _, err := os.Lstat(dstAbs); err == nil {
		return fmt.Errorf("destination %q already exists: %w", dstAbs, os.ErrExist)
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(tmpName, dstAbs); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// Put atomically writes data to dstPath using a temp file in the destination
// directory, fsync, and rename.
func (l *LocalFS) Put(ctx context.Context, dstPath string, data []byte) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	dstAbs, _, _, err := l.resolve(dstPath, false)
	if err != nil {
		return err
	}
	parent := filepath.Dir(dstAbs)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("create destination directory: %w", err)
	}
	tmp, err := os.CreateTemp(parent, ".flintarr-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o644); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dstAbs); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// Delete removes a file or nested release directory. It requires depth >= 3
// beneath rootDir so top-level media roots and item folders are never removed.
func (l *LocalFS) Delete(ctx context.Context, targetPath string) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	targetAbs, _, depth, err := l.resolve(targetPath, false)
	if err != nil {
		return err
	}
	if depth < 3 {
		return fmt.Errorf("refusing to delete high-level path %q", targetPath)
	}
	info, err := os.Lstat(targetAbs)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("stat delete target %q: %w", targetPath, err)
	}
	if info.IsDir() {
		if err := os.RemoveAll(targetAbs); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove directory %q: %w", targetPath, err)
		}
		return nil
	}
	if err := os.Remove(targetAbs); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove file %q: %w", targetPath, err)
	}
	return nil
}

// DeleteFolder removes a specific item folder. It requires depth >= 2 beneath
// rootDir so the media root and top-level Anime/Shows/Movies folders are safe.
func (l *LocalFS) DeleteFolder(ctx context.Context, targetPath string) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	targetAbs, _, depth, err := l.resolve(targetPath, false)
	if err != nil {
		return err
	}
	if depth < 2 {
		return fmt.Errorf("refusing to delete top-level directory %q", targetPath)
	}
	if err := os.RemoveAll(targetAbs); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove folder %q: %w", targetPath, err)
	}
	return nil
}
