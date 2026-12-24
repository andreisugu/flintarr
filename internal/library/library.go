package library

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/andreisugu/flintarr/internal/scanner"
)

type MediaType string

const (
	TypeMovie MediaType = "movie"
	TypeBook  MediaType = "book"
	TypeComic MediaType = "comic"
	TypeMusic MediaType = "music"
)

type MediaItem struct {
	ID              string            `json:"id"`
	Type            MediaType         `json:"type"`
	Title           string            `json:"title"`
	Year            int               `json:"year,omitempty"`
	Folder          string            `json:"folder,omitempty"`
	Monitored       bool              `json:"monitored"`
	MinAvailability string            `json:"min_availability,omitempty"` // "announced" | "in_cinemas" | "released" (default "released")
	ReleaseDate     string            `json:"release_date,omitempty"`     // optional ISO YYYY-MM-DD
	Quality         string            `json:"quality,omitempty"`          // "1080p" | "2160p" | "720p" | ""
	ProfileID       string            `json:"profile_id,omitempty"`
	Tags            []string          `json:"tags,omitempty"`
	MustContain     []string          `json:"must_contain,omitempty"`
	MustNotContain  []string          `json:"must_not_contain,omitempty"`
	ExternalIDs     map[string]string `json:"external_ids,omitempty"` // e.g. "imdb", "anilist", "isbn", "mbid"
	RootPath        string            `json:"root_path,omitempty"`    // optional override root directory (empty uses default mediaMountRoot)
	PosterURL       string            `json:"poster_url,omitempty"`
	Overview        string            `json:"overview,omitempty"`
	Rating          float64           `json:"rating,omitempty"`
	Notes           string            `json:"notes,omitempty"`
	AddedAt         time.Time         `json:"added_at"`
	LastGrabbedAt   time.Time         `json:"last_grabbed_at,omitempty"`
}

type DiskFile struct {
	Filename     string    `json:"filename"`
	RelPath      string    `json:"rel_path"` // relative to <mediaMountRoot>/<TypeSpec.SubDir>/
	Size         int64     `json:"size"`
	Source       string    `json:"source,omitempty"`
	Quality      string    `json:"quality,omitempty"`
	Proper       bool      `json:"proper,omitempty"`
	QualityTitle string    `json:"quality_title,omitempty"`
	ModTime      time.Time `json:"mod_time"`
	Sidecars     []string  `json:"sidecars,omitempty"` // relative paths of matching .srt/.vtt/.ass/.nfo sidecars in same dir
}

type TypeSpec struct {
	Type              MediaType `json:"type"`
	Label             string    `json:"label"`
	Singular          string    `json:"singular"`
	SubDir            string    `json:"sub_dir"`
	Extensions        []string  `json:"extensions"`
	SidecarExtensions []string  `json:"sidecar_extensions"`
	SupportsSubtitles bool      `json:"supports_subtitles"`
	SupportsCalendar  bool      `json:"supports_calendar"`
	SupportsUpgrades  bool      `json:"supports_upgrades"`
	DefaultProfileID  string    `json:"default_profile_id"`
	DefaultQuality    string    `json:"default_quality"`

	FormatFolder      func(title string, year int) string     `json:"-"`
	FormatFilename    func(item MediaItem, f DiskFile) string `json:"-"`
	FormatSearchQuery func(item MediaItem) string             `json:"-"`
}

// Registry holds the registered media type specifications.
type Registry struct {
	mu    sync.RWMutex
	specs map[MediaType]TypeSpec
}

// NewRegistry returns an empty, concurrency-safe media type registry.
func NewRegistry() *Registry {
	return &Registry{specs: make(map[MediaType]TypeSpec)}
}

var defaultRegistry = NewRegistry()

// DefaultRegistry returns the process-wide media type registry.
func DefaultRegistry() *Registry {
	return defaultRegistry
}

// Register adds or replaces a media type spec in the registry.
func (r *Registry) Register(spec TypeSpec) {
	if spec.Type == "" {
		return
	}
	r.mu.Lock()
	r.specs[spec.Type] = spec
	r.mu.Unlock()
}

// Get returns the spec registered for a media type.
func (r *Registry) Get(t MediaType) (TypeSpec, bool) {
	r.mu.RLock()
	spec, ok := r.specs[t]
	r.mu.RUnlock()
	return spec, ok
}

// All returns the registered specs sorted by type for deterministic output.
func (r *Registry) All() []TypeSpec {
	r.mu.RLock()
	out := make([]TypeSpec, 0, len(r.specs))
	for _, spec := range r.specs {
		out = append(out, spec)
	}
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return string(out[i].Type) < string(out[j].Type) })
	return out
}

// Register adds or replaces a media type spec in the default registry.
func Register(spec TypeSpec) {
	defaultRegistry.Register(spec)
}

// GetSpec returns the spec registered for a media type in the default registry.
func GetSpec(t MediaType) (TypeSpec, bool) {
	return defaultRegistry.Get(t)
}

// AllSpecs returns all specs registered in the default registry.
func AllSpecs() []TypeSpec {
	return defaultRegistry.All()
}

var (
	reUnsafeFolder = regexp.MustCompile(`[\\/:*?"<>|]`)
	reTrailingYear = regexp.MustCompile(`\s*\(\d{4}\)\s*$`)
	reFolderYear   = regexp.MustCompile(`^(.*?)\s*\((\d{4})\)\s*$`)
)

// SanitizeName removes characters that are unsafe in file and folder names and
// collapses whitespace, falling back to "Unknown" for empty results.
func SanitizeName(s string) string {
	clean := strings.TrimSpace(s)
	clean = strings.ReplaceAll(clean, ":", " -")
	clean = reUnsafeFolder.ReplaceAllString(clean, "")
	clean = strings.ReplaceAll(clean, "..", "")
	clean = strings.Join(strings.Fields(clean), " ")
	if clean == "" {
		return "Unknown"
	}
	return clean
}

// NormalizeTitle returns a lowercase alphanumeric-only key suitable for fuzzy
// disk-to-managed matching, stripping a trailing "(YYYY)" if present.
func NormalizeTitle(s string) string {
	s = strings.TrimSpace(reTrailingYear.ReplaceAllString(strings.TrimSpace(s), ""))
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ParseFolderTitleYear splits a trailing "(YYYY)" year from a title or folder
// name. If no year suffix exists, year is 0 and the trimmed name is returned.
func ParseFolderTitleYear(name string) (title string, year int) {
	trimmed := strings.TrimSpace(name)
	if m := reFolderYear.FindStringSubmatch(trimmed); len(m) == 3 {
		y, err := strconv.Atoi(m[2])
		if err == nil {
			title = strings.TrimSpace(m[1])
			if title == "" {
				title = trimmed
			}
			return title, y
		}
	}
	return trimmed, 0
}

// Slug returns a deterministic URL-safe identifier such as
// "movie-blade-runner-2049-2017".
func Slug(t MediaType, title string, year int) string {
	var b strings.Builder
	lastDash := true
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	part := strings.Trim(b.String(), "-")
	if part == "" {
		part = "untitled"
	}
	slug := string(t) + "-" + part
	if year > 0 {
		slug += "-" + strconv.Itoa(year)
	}
	return slug
}

// parseReleaseDate parses an ISO date, returning false when empty or invalid.
func parseReleaseDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	return time.Time{}, false
}

// IsAvailable reports whether an item is far enough along to be grabbed given
// its minimum availability setting and the current time.
func IsAvailable(item MediaItem, now time.Time) bool {
	minAvailability := strings.ToLower(strings.TrimSpace(item.MinAvailability))
	if minAvailability == "" {
		minAvailability = "released"
	}
	if minAvailability == "announced" {
		return true
	}
	releaseDate, hasDate := parseReleaseDate(item.ReleaseDate)
	switch minAvailability {
	case "in_cinemas":
		if !hasDate {
			return true
		}
		return !now.Before(releaseDate.Add(-14 * 24 * time.Hour))
	default: // "released"
		if !hasDate {
			return true
		}
		if !now.Before(releaseDate) {
			return true
		}
		return item.Year > 0 && item.Year < now.Year()
	}
}

// QualityRank maps a quality label to a comparable numeric rank.
func QualityRank(q string) int {
	switch strings.ToLower(strings.TrimSpace(q)) {
	case "2160p", "4k":
		return 4
	case "1080p":
		return 3
	case "720p":
		return 2
	case "480p":
		return 1
	default:
		return 0
	}
}

// IsCutoffUnmet reports whether at least one file is present and all parsed
// file qualities are strictly below the target quality. Files with unknown
// quality never trigger an upgrade on their own.
func IsCutoffUnmet(targetQuality string, files []DiskFile) bool {
	if len(files) == 0 {
		return false
	}
	targetRank := QualityRank(targetQuality)
	if targetRank <= 0 {
		return false
	}
	highest := 0
	for _, f := range files {
		if r := QualityRank(f.Quality); r > highest {
			highest = r
		}
	}
	if highest == 0 {
		return false
	}
	return highest < targetRank
}

func extensionSet(exts []string) map[string]bool {
	set := make(map[string]bool, len(exts))
	for _, ext := range exts {
		ext = strings.ToLower(strings.TrimSpace(ext))
		if ext == "" {
			continue
		}
		if !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		set[ext] = true
	}
	return set
}

type scannedFile struct {
	key  string
	file DiskFile
}

// scanTree walks typeDir and collects matching media files. relDir is the
// directory relative to typeDir being processed and is derived per file so
// RelPath is always relative to typeDir.
func scanTree(dir, typeDir string, mediaExts, sidecarExts map[string]bool) []scannedFile {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var mediaEntries []os.DirEntry
	var subdirs []string
	type sidecarEntry struct {
		name    string
		relPath string
	}
	var sidecars []sidecarEntry

	relDir, _ := filepath.Rel(typeDir, dir)
	if relDir == "." {
		relDir = ""
	}
	relDirSlash := filepath.ToSlash(relDir)

	for _, de := range entries {
		name := de.Name()
		if de.IsDir() {
			low := strings.ToLower(strings.TrimSpace(name))
			if low == "sample" || low == "samples" || low == "extras" || low == "featurettes" {
				continue
			}
			subdirs = append(subdirs, name)
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		if sidecarExts[ext] {
			sidecars = append(sidecars, sidecarEntry{
				name:    name,
				relPath: joinSlash(relDirSlash, name),
			})
		}
		if mediaExts[ext] {
			mediaEntries = append(mediaEntries, de)
		}
	}

	var out []scannedFile
	for _, de := range mediaEntries {
		name := de.Name()
		fi, err := de.Info()
		if err != nil {
			continue
		}
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		lowerStem := strings.ToLower(stem)

		var matchedSidecars []string
		for _, sc := range sidecars {
			lowerName := strings.ToLower(sc.name)
			if !strings.HasPrefix(lowerName, lowerStem) {
				continue
			}
			rest := lowerName[len(lowerStem):]
			if rest != "" && !strings.HasPrefix(rest, ".") && !strings.HasPrefix(rest, "-") &&
				!strings.HasPrefix(rest, "_") && !strings.HasPrefix(rest, " ") {
				continue
			}
			matchedSidecars = append(matchedSidecars, sc.relPath)
		}
		sort.Strings(matchedSidecars)

		source, quality, proper := scanner.ParseReleaseMeta(name)
		qualityTitle := scanner.FormatQualityTitle(source, quality, proper)
		relPath := joinSlash(relDirSlash, name)

		keySource := stem
		if relDirSlash != "" {
			keySource = strings.SplitN(relDirSlash, "/", 2)[0]
		}

		out = append(out, scannedFile{
			key: NormalizeTitle(keySource),
			file: DiskFile{
				Filename:     name,
				RelPath:      relPath,
				Size:         fi.Size(),
				Source:       source,
				Quality:      quality,
				Proper:       proper,
				QualityTitle: qualityTitle,
				ModTime:      fi.ModTime(),
				Sidecars:     matchedSidecars,
			},
		})
	}

	for _, sub := range subdirs {
		out = append(out, scanTree(filepath.Join(dir, sub), typeDir, mediaExts, sidecarExts)...)
	}
	return out
}

func joinSlash(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

// ScanTypeDir scans <mediaMountRoot>/<spec.SubDir>, supporting both
// "Folder/file.ext" and top-level "file.ext" layouts. Results are keyed by
// NormalizeTitle of the media folder (or file stem for top-level files).
func ScanTypeDir(mediaMountRoot string, spec TypeSpec) map[string][]DiskFile {
	result := make(map[string][]DiskFile)
	base := filepath.Join(mediaMountRoot, spec.SubDir)
	mediaExts := extensionSet(spec.Extensions)
	sidecarExts := extensionSet(spec.SidecarExtensions)
	if len(mediaExts) == 0 {
		return result
	}

	for _, sf := range scanTree(base, base, mediaExts, sidecarExts) {
		result[sf.key] = append(result[sf.key], sf.file)
	}
	for key := range result {
		sort.Slice(result[key], func(i, j int) bool {
			return result[key][i].RelPath < result[key][j].RelPath
		})
	}
	return result
}

func safeJoin(base, folder string) (string, bool) {
	if folder == "" || filepath.IsAbs(folder) {
		return "", false
	}
	target := filepath.Join(base, folder)
	rel, err := filepath.Rel(base, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return target, true
}

// EffectiveRoot returns item.RootPath when set (trimmed), otherwise defaultRoot.
func EffectiveRoot(defaultRoot string, item MediaItem) string {
	if root := strings.TrimSpace(item.RootPath); root != "" {
		return root
	}
	return defaultRoot
}

// ScanItemFiles returns the disk files belonging to item. It checks the item's
// explicit folder first, then falls back to a normalized title lookup over the
// full type directory.
func ScanItemFiles(mediaMountRoot string, spec TypeSpec, item MediaItem) []DiskFile {
	root := EffectiveRoot(mediaMountRoot, item)
	base := filepath.Join(root, spec.SubDir)
	mediaExts := extensionSet(spec.Extensions)
	sidecarExts := extensionSet(spec.SidecarExtensions)
	if len(mediaExts) == 0 {
		return nil
	}

	if item.Folder != "" {
		if target, ok := safeJoin(base, item.Folder); ok {
			if st, err := os.Stat(target); err == nil && st.IsDir() {
				scanned := scanTree(target, base, mediaExts, sidecarExts)
				if len(scanned) > 0 {
					files := make([]DiskFile, 0, len(scanned))
					for _, sf := range scanned {
						files = append(files, sf.file)
					}
					sort.Slice(files, func(i, j int) bool {
						return files[i].RelPath < files[j].RelPath
					})
					return files
				}
			}
		}
	}

	index := ScanTypeDir(root, spec)
	var keys []string
	if item.Folder != "" {
		keys = append(keys, NormalizeTitle(item.Folder))
	}
	keys = append(keys, NormalizeTitle(item.Title))
	if item.Title != "" && item.Year > 0 {
		keys = append(keys, NormalizeTitle(fmt.Sprintf("%s %d", item.Title, item.Year)))
	}
	for _, key := range keys {
		if key == "" {
			continue
		}
		if files, ok := index[key]; ok && len(files) > 0 {
			return files
		}
	}
	return nil
}
