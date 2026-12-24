package storage

import (
	"path"
	"sort"
	"strings"
)

// PathMapping maps a remote downloader mount prefix (e.g. /downloads inside a
// Transmission/qBittorrent container) to the corresponding local path visible
// to Flintarr (e.g. /data/downloads).
type PathMapping struct {
	RemotePrefix string
	LocalPrefix  string
}

// PathMapper translates paths between remote torrent clients and Flintarr's
// local filesystem using longest-prefix-first segment-boundary matching.
type PathMapper struct {
	mappings []PathMapping
}

// ParsePathMap parses a comma-separated list of "remote=local" path prefix
// mappings, such as "/downloads=/data/downloads,/media=/data/media".
// Invalid or empty entries are ignored.
func ParsePathMap(raw string) *PathMapper {
	var out []PathMapping
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		eq := strings.IndexByte(entry, '=')
		if eq <= 0 || eq >= len(entry)-1 {
			continue
		}
		rem := normalizePrefix(entry[:eq])
		loc := normalizePrefix(entry[eq+1:])
		if rem == "" || loc == "" {
			continue
		}
		out = append(out, PathMapping{RemotePrefix: rem, LocalPrefix: loc})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return len(out[i].RemotePrefix) > len(out[j].RemotePrefix)
	})
	return &PathMapper{mappings: out}
}

func normalizePrefix(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	if p == "" {
		return ""
	}
	p = path.Clean(p)
	if p == "." {
		return ""
	}
	if p != "/" {
		p = strings.TrimRight(p, "/")
	}
	return p
}

// Mappings returns a copy of the configured path mappings.
func (m *PathMapper) Mappings() []PathMapping {
	if m == nil || len(m.mappings) == 0 {
		return nil
	}
	cp := make([]PathMapping, len(m.mappings))
	copy(cp, m.mappings)
	return cp
}

// LocalRoots returns the deduplicated local prefixes configured on this mapper.
func (m *PathMapper) LocalRoots() []string {
	if m == nil || len(m.mappings) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(m.mappings))
	var roots []string
	for _, mp := range m.mappings {
		if mp.LocalPrefix != "" && !seen[mp.LocalPrefix] {
			seen[mp.LocalPrefix] = true
			roots = append(roots, mp.LocalPrefix)
		}
	}
	return roots
}

// ToLocal translates a remote downloader path to Flintarr's local path.
// If no mapping matches, the normalized input path is returned unchanged.
func (m *PathMapper) ToLocal(remotePath string) string {
	if m == nil || len(m.mappings) == 0 || strings.TrimSpace(remotePath) == "" {
		return remotePath
	}
	clean := normalizePrefix(remotePath)
	for _, mp := range m.mappings {
		if rest, ok := trimSegmentPrefix(clean, mp.RemotePrefix); ok {
			if rest == "" {
				return mp.LocalPrefix
			}
			return strings.TrimRight(mp.LocalPrefix, "/") + "/" + rest
		}
	}
	return remotePath
}

// ToRemote translates a local Flintarr path back to the remote downloader path.
// If no mapping matches, the input path is returned unchanged.
func (m *PathMapper) ToRemote(localPath string) string {
	if m == nil || len(m.mappings) == 0 || strings.TrimSpace(localPath) == "" {
		return localPath
	}
	clean := normalizePrefix(localPath)
	// Match longest local prefix first.
	byLocal := make([]PathMapping, len(m.mappings))
	copy(byLocal, m.mappings)
	sort.SliceStable(byLocal, func(i, j int) bool {
		return len(byLocal[i].LocalPrefix) > len(byLocal[j].LocalPrefix)
	})
	for _, mp := range byLocal {
		if rest, ok := trimSegmentPrefix(clean, mp.LocalPrefix); ok {
			if rest == "" {
				return mp.RemotePrefix
			}
			return strings.TrimRight(mp.RemotePrefix, "/") + "/" + rest
		}
	}
	return localPath
}

func trimSegmentPrefix(p, prefix string) (string, bool) {
	if p == prefix {
		return "", true
	}
	if prefix == "/" {
		return strings.TrimPrefix(p, "/"), strings.HasPrefix(p, "/")
	}
	if strings.HasPrefix(p, prefix+"/") {
		return strings.TrimPrefix(p, prefix+"/"), true
	}
	return "", false
}
