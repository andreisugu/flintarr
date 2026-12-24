package server

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andreisugu/flintarr/internal/flexget"
	"github.com/andreisugu/flintarr/internal/library"
	"github.com/andreisugu/flintarr/internal/scanner"
	"github.com/andreisugu/flintarr/internal/scoring"
	"github.com/andreisugu/flintarr/internal/search"
	"github.com/andreisugu/flintarr/internal/state"
	"github.com/andreisugu/flintarr/internal/transmission"
	"github.com/andreisugu/flintarr/internal/watchlist"
)

// --- API Key Auth for *arr Compatibility Surfaces ---

func (s *Server) activeAPIKey() string {
	if s.apiKeyOverride != "" {
		return s.apiKeyOverride
	}
	return s.stateStore.APIKey()
}

func (s *Server) validAPIKey(r *http.Request) bool {
	expected := s.activeAPIKey()
	if expected == "" {
		return false
	}
	provided := strings.TrimSpace(r.Header.Get("X-Api-Key"))
	if provided == "" {
		provided = strings.TrimSpace(r.URL.Query().Get("apikey"))
	}
	if provided == "" {
		provided = strings.TrimSpace(r.URL.Query().Get("apiKey"))
	}
	if provided == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}

func (s *Server) requireAPIKey(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.validAPIKey(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Unauthorized"})
			return
		}
		next(w, r)
	}
}

func (s *Server) registerArrRoutes() {
	s.registerSonarrRoutes()
	s.registerRadarrRoutes()
	s.registerProwlarrRoutes()
	s.registerBazarrRoutes()
	s.registerSeerrRoutes()
}

// arrNormalizeDate parses RFC3339, RFC1123/RFC1123Z (standard RSS feeds), or
// common SQL timestamps into an RFC3339 UTC string, returning nil when blank
// or unparseable so strict ISO-8601 clients (e.g. Dart DateTime.parse) never throw.
func arrNormalizeDate(raw string) any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	layouts := []string{
		time.RFC3339,
		time.RFC3339Nano,
		time.RFC1123Z,
		time.RFC1123,
		time.RFC822Z,
		time.RFC822,
		"Mon, 2 Jan 2006 15:04:05 -0700",
		"Mon, 2 Jan 2006 15:04:05 MST",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC().Format(time.RFC3339)
		}
	}
	return nil
}

// --- Command Ring Buffer (Sonarr / Radarr / Prowlarr /command) ---

type arrCommand struct {
	ID                  int            `json:"id"`
	Name                string         `json:"name"`
	CommandName         string         `json:"commandName"`
	Message             string         `json:"message,omitempty"`
	Body                map[string]any `json:"body"`
	Priority            string         `json:"priority"`
	Status              string         `json:"status"` // queued | started | completed | failed
	Result              string         `json:"result"` // unknown | successful | unsuccessful
	Queued              time.Time      `json:"queued"`
	Started             *time.Time     `json:"started,omitempty"`
	Ended               *time.Time     `json:"ended,omitempty"`
	Duration            string         `json:"duration,omitempty"`
	Trigger             string         `json:"trigger"`
	StateChangeTime     time.Time      `json:"stateChangeTime"`
	SendUpdatesToClient bool           `json:"sendUpdatesToClient"`
	UpdateScheduledTask bool           `json:"updateScheduledTask"`
	LastExecutionTime   *time.Time     `json:"lastExecutionTime,omitempty"`
	app                 string
}

type arrCommandTracker struct {
	mu     sync.RWMutex
	nextID int
	items  []arrCommand // newest first, capped at 32
}

func newArrCommandTracker() *arrCommandTracker {
	return &arrCommandTracker{nextID: 1, items: make([]arrCommand, 0, 32)}
}

func (t *arrCommandTracker) launch(app, name string, body map[string]any, fn func(ctx context.Context) (string, error)) arrCommand {
	now := time.Now().UTC()
	if body == nil {
		body = map[string]any{}
	}
	t.mu.Lock()
	id := t.nextID
	t.nextID++
	started := now
	cmd := arrCommand{
		ID:              id,
		Name:            name,
		CommandName:     name,
		Body:            body,
		Priority:        "normal",
		Status:          "started",
		Result:          "unknown",
		Queued:          now,
		Started:         &started,
		Trigger:         "manual",
		StateChangeTime: now,
		app:             app,
	}
	t.items = append([]arrCommand{cmd}, t.items...)
	if len(t.items) > 32 {
		t.items = t.items[:32]
	}
	t.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		msg, err := fn(ctx)
		end := time.Now().UTC()
		t.mu.Lock()
		defer t.mu.Unlock()
		for i := range t.items {
			if t.items[i].ID == id {
				t.items[i].Ended = &end
				t.items[i].LastExecutionTime = &end
				t.items[i].StateChangeTime = end
				t.items[i].Duration = formatDotNetDuration(end.Sub(started))
				if err != nil {
					t.items[i].Status = "failed"
					t.items[i].Result = "unsuccessful"
					t.items[i].Message = err.Error()
				} else {
					t.items[i].Status = "completed"
					t.items[i].Result = "successful"
					t.items[i].Message = msg
				}
				break
			}
		}
	}()

	return cmd
}

func (t *arrCommandTracker) get(app string, id int) (arrCommand, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	for _, c := range t.items {
		if c.ID == id && (app == "" || c.app == app) {
			return c, true
		}
	}
	return arrCommand{}, false
}

func (t *arrCommandTracker) list(app string) []arrCommand {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]arrCommand, 0, len(t.items))
	for _, c := range t.items {
		if app == "" || c.app == app {
			out = append(out, c)
		}
	}
	return out
}

func formatDotNetDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	h := int(d / time.Hour)
	d -= time.Duration(h) * time.Hour
	m := int(d / time.Minute)
	d -= time.Duration(m) * time.Minute
	sec := float64(d) / float64(time.Second)
	return fmt.Sprintf("%02d:%02d:%010.7f", h, m, sec)
}

// --- In-Memory Indexer Stats (Prowlarr /indexerstats) ---

type indexerStatCounter struct {
	Queries     int
	Grabs       int
	Failed      int
	TotalMS     int64
	LastLatency int64
	LastFailure *time.Time
	LastSuccess *time.Time
}

type arrIndexerStats struct {
	mu   sync.RWMutex
	data map[string]*indexerStatCounter
}

func newArrIndexerStats() *arrIndexerStats {
	return &arrIndexerStats{data: map[string]*indexerStatCounter{}}
}

func (st *arrIndexerStats) recordQuery(id string, latencyMS int64, ok bool) {
	if st == nil || id == "" {
		return
	}
	id = strings.ToLower(strings.TrimSpace(id))
	now := time.Now().UTC()
	st.mu.Lock()
	defer st.mu.Unlock()
	c, exists := st.data[id]
	if !exists {
		c = &indexerStatCounter{}
		st.data[id] = c
	}
	c.Queries++
	c.TotalMS += latencyMS
	c.LastLatency = latencyMS
	if ok {
		c.LastSuccess = &now
	} else {
		c.Failed++
		c.LastFailure = &now
	}
}

func (st *arrIndexerStats) recordGrab(id string) {
	if st == nil || id == "" {
		return
	}
	id = strings.ToLower(strings.TrimSpace(id))
	st.mu.Lock()
	defer st.mu.Unlock()
	c, exists := st.data[id]
	if !exists {
		c = &indexerStatCounter{}
		st.data[id] = c
	}
	c.Grabs++
}

func (st *arrIndexerStats) snapshot(id string) indexerStatCounter {
	if st == nil {
		return indexerStatCounter{}
	}
	st.mu.RLock()
	defer st.mu.RUnlock()
	if c, ok := st.data[strings.ToLower(strings.TrimSpace(id))]; ok {
		return *c
	}
	return indexerStatCounter{}
}

// --- Stable Numeric IDs ---

func (s *Server) seriesNumID(slug string) int {
	return s.stateStore.CompatID("series:" + slug)
}

func (s *Server) movieNumID(slug string) int {
	return s.stateStore.CompatID("movie:" + slug)
}

func (s *Server) profileNumID(id string) int {
	return s.stateStore.CompatID("profile:" + id)
}

func (s *Server) indexerNumID(id string) int {
	return s.stateStore.CompatID("indexer:" + strings.ToLower(strings.TrimSpace(id)))
}

func (s *Server) tagNumID(label string) int {
	return s.stateStore.CompatID("tag:" + strings.ToLower(strings.TrimSpace(label)))
}

func (s *Server) customFormatNumID(id string) int {
	return s.stateStore.CompatID("cf:" + id)
}

// episodeNumID packs (seriesNumID, season, episode) deterministically so no extra
// state entries are required per episode.
func episodeNumID(seriesID, season, episode int) int {
	if season < 0 {
		season = 0
	}
	if episode < 0 {
		episode = 0
	}
	return seriesID*100000 + season*1000 + episode
}

func decodeEpisodeNumID(epID int) (seriesID, season, episode int) {
	if epID <= 0 {
		return 0, 0, 0
	}
	seriesID = epID / 100000
	rem := epID % 100000
	season = rem / 1000
	episode = rem % 1000
	return seriesID, season, episode
}

// episodeFileNumID / movieFileNumID assign deterministic positive IDs per file.
func (s *Server) episodeFileNumID(seriesSlug, relPath string) int {
	return s.stateStore.CompatID("epfile:" + seriesSlug + "/" + filepath.ToSlash(relPath))
}

func (s *Server) movieFileNumID(movieSlug, relPath string) int {
	return s.stateStore.CompatID("mvfile:" + movieSlug + "/" + filepath.ToSlash(relPath))
}

func (s *Server) resolveSeriesByNumID(numID int) (watchlist.Watchlist, watchlist.Series, bool) {
	wl, err := s.store.Load()
	if err != nil {
		return watchlist.Watchlist{}, watchlist.Series{}, false
	}
	if slug, ok := s.stateStore.CompatKeyByID("series:", numID); ok {
		if sr, found := wl.FindByID(slug); found {
			return wl, sr, true
		}
	}
	// Fallback: ensure all current series have IDs allocated and check directly.
	for _, sr := range wl.All() {
		if s.seriesNumID(sr.ID) == numID {
			return wl, sr, true
		}
	}
	return wl, watchlist.Series{}, false
}

func (s *Server) resolveMovieByNumID(numID int) (library.MediaItem, bool) {
	if slug, ok := s.stateStore.CompatKeyByID("movie:", numID); ok {
		if item, found := s.stateStore.FindMediaItem(library.TypeMovie, slug); found {
			return item, true
		}
	}
	for _, item := range s.stateStore.MediaItemsByType(library.TypeMovie) {
		if s.movieNumID(item.ID) == numID {
			return item, true
		}
	}
	return library.MediaItem{}, false
}

func (s *Server) resolveProfileByNumID(numID int) *state.QualityProfile {
	snap := s.stateStore.Snapshot()
	for i := range snap.Profiles {
		if s.profileNumID(snap.Profiles[i].ID) == numID {
			cp := snap.Profiles[i]
			return &cp
		}
	}
	return nil
}

// --- Shared *arr JSON Models & Projections ---

func arrQualityObject(source, quality string, proper bool) map[string]any {
	res := 1080
	switch strings.ToLower(strings.TrimSpace(quality)) {
	case "2160p", "4k", "uhd":
		res = 2160
	case "720p":
		res = 720
	case "480p":
		res = 480
	}
	src := strings.ToLower(strings.TrimSpace(source))
	name := scanner.FormatQualityTitle(source, quality, false)
	if name == "" {
		name = "WEBDL-1080p"
	}
	id := 3
	srcLabel := "web"
	switch {
	case strings.Contains(src, "bluray"):
		srcLabel = "bluray"
		switch res {
		case 2160:
			id = 19
		case 720:
			id = 6
		default:
			id = 7
		}
	case strings.Contains(src, "webrip"):
		srcLabel = "webrip"
		switch res {
		case 2160:
			id = 17
		case 720:
			id = 14
		default:
			id = 15
		}
	case strings.Contains(src, "hdtv"):
		srcLabel = "television"
		switch res {
		case 2160:
			id = 16
		case 720:
			id = 4
		default:
			id = 9
		}
	case strings.Contains(src, "dvd"):
		srcLabel = "dvd"
		id = 2
	default:
		srcLabel = "web"
		switch res {
		case 2160:
			id = 18
		case 720:
			id = 5
		default:
			id = 3
		}
	}
	rev := 1
	if proper {
		rev = 2
	}
	return map[string]any{
		"quality": map[string]any{
			"id":         id,
			"name":       name,
			"source":     srcLabel,
			"resolution": res,
		},
		"revision": map[string]any{
			"version":  rev,
			"real":     0,
			"isRepack": proper,
		},
	}
}

func (s *Server) arrQualityProfiles() []map[string]any {
	snap := s.stateStore.Snapshot()
	out := make([]map[string]any, 0, len(snap.Profiles))
	for _, p := range snap.Profiles {
		cutoffID := 3
		cutoffName := "WEBDL-1080p"
		switch strings.ToLower(p.TargetQuality) {
		case "2160p":
			cutoffID = 18
			cutoffName = "WEBDL-2160p"
		case "720p":
			cutoffID = 5
			cutoffName = "WEBDL-720p"
		}
		formatItems := make([]map[string]any, 0, len(snap.Scoring.Formats))
		for _, f := range snap.Scoring.Formats {
			sc := f.Score
			if p.ScoreOverrides != nil {
				if ov, ok := p.ScoreOverrides[f.ID]; ok {
					sc = ov
				}
			}
			formatItems = append(formatItems, map[string]any{
				"format": s.customFormatNumID(f.ID),
				"name":   f.Name,
				"score":  sc,
			})
		}
		out = append(out, map[string]any{
			"id":                    s.profileNumID(p.ID),
			"name":                  p.Name,
			"upgradeAllowed":        true,
			"cutoff":                cutoffID,
			"minFormatScore":        p.MinScore,
			"cutoffFormatScore":     0,
			"minUpgradeFormatScore": 1,
			"formatItems":           formatItems,
			"language":              map[string]any{"id": 1, "name": "English"},
			"items": []map[string]any{
				{"quality": map[string]any{"id": 4, "name": "HDTV-720p", "source": "television", "resolution": 720}, "items": []any{}, "allowed": p.TargetQuality == "720p"},
				{"quality": map[string]any{"id": 5, "name": "WEBDL-720p", "source": "web", "resolution": 720}, "items": []any{}, "allowed": p.TargetQuality == "720p" || p.TargetQuality == "1080p"},
				{"quality": map[string]any{"id": 3, "name": "WEBDL-1080p", "source": "web", "resolution": 1080}, "items": []any{}, "allowed": true},
				{"quality": map[string]any{"id": 7, "name": "Bluray-1080p", "source": "bluray", "resolution": 1080}, "items": []any{}, "allowed": true},
				{"quality": map[string]any{"id": 18, "name": "WEBDL-2160p", "source": "web", "resolution": 2160}, "items": []any{}, "allowed": p.TargetQuality == "2160p"},
				{"quality": map[string]any{"id": 19, "name": "Bluray-2160p", "source": "bluray", "resolution": 2160}, "items": []any{}, "allowed": p.TargetQuality == "2160p"},
				{"quality": map[string]any{"id": cutoffID, "name": cutoffName, "source": "web", "resolution": 1080}, "items": []any{}, "allowed": true},
			},
		})
	}
	return out
}

func (s *Server) arrCustomFormats() []map[string]any {
	snap := s.stateStore.Snapshot()
	out := make([]map[string]any, 0, len(snap.Scoring.Formats))
	for _, f := range snap.Scoring.Formats {
		out = append(out, map[string]any{
			"id":                              s.customFormatNumID(f.ID),
			"name":                            f.Name,
			"includeCustomFormatWhenRenaming": false,
			"specifications": []map[string]any{
				{
					"name":           f.Name,
					"implementation": "ReleaseTitleSpecification",
					"negate":         false,
					"required":       true,
					"fields":         []map[string]any{{"name": "value", "value": f.Pattern}},
				},
			},
		})
	}
	return out
}

func (s *Server) arrAllTags() []map[string]any {
	tagSet := map[string]string{} // lowercase -> display label
	for _, t := range s.stateStore.Snapshot().CompatTags {
		t = strings.TrimSpace(t)
		if t != "" {
			tagSet[strings.ToLower(t)] = strings.ToLower(t)
		}
	}
	if s.store != nil {
		if wl, err := s.store.Load(); err == nil {
			for _, sr := range wl.All() {
				for _, t := range sr.Tags {
					t = strings.TrimSpace(t)
					if t != "" {
						tagSet[strings.ToLower(t)] = strings.ToLower(t)
					}
				}
			}
		}
	}
	for _, item := range s.stateStore.MediaItemsByType(library.TypeMovie) {
		for _, t := range item.Tags {
			t = strings.TrimSpace(t)
			if t != "" {
				tagSet[strings.ToLower(t)] = strings.ToLower(t)
			}
		}
	}
	keys := make([]string, 0, len(tagSet))
	for k := range tagSet {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		out = append(out, map[string]any{
			"id":    s.tagNumID(k),
			"label": k,
		})
	}
	return out
}

func (s *Server) arrTagIDsFor(labels []string) []int {
	ids := make([]int, 0, len(labels))
	seen := map[int]bool{}
	for _, l := range labels {
		l = strings.ToLower(strings.TrimSpace(l))
		if l == "" {
			continue
		}
		id := s.tagNumID(l)
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

func (s *Server) arrTagLabelsForIDs(ids []int) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if label, ok := s.stateStore.CompatKeyByID("tag:", id); ok && label != "" {
			out = append(out, label)
		}
	}
	return out
}

func (s *Server) handleArrTags(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.arrAllTags())
}

func (s *Server) handleArrTagDetail(w http.ResponseWriter, r *http.Request) {
	tags := s.arrAllTags()
	wl, _ := s.store.Load()
	movies := s.stateStore.MediaItemsByType(library.TypeMovie)
	out := make([]map[string]any, 0, len(tags))
	for _, tg := range tags {
		label := tg["label"].(string)
		seriesIDs := []int{}
		for _, sr := range wl.All() {
			for _, t := range sr.Tags {
				if strings.EqualFold(t, label) {
					seriesIDs = append(seriesIDs, s.seriesNumID(sr.ID))
					break
				}
			}
		}
		movieIDs := []int{}
		for _, mv := range movies {
			for _, t := range mv.Tags {
				if strings.EqualFold(t, label) {
					movieIDs = append(movieIDs, s.movieNumID(mv.ID))
					break
				}
			}
		}
		out = append(out, map[string]any{
			"id":                tg["id"],
			"label":             label,
			"seriesIds":         seriesIDs,
			"movieIds":          movieIDs,
			"delayProfileIds":   []int{},
			"importListIds":     []int{},
			"notificationIds":   []int{},
			"restrictionIds":    []int{},
			"indexerIds":        []int{},
			"downloadClientIds": []int{},
			"autoTagIds":        []int{},
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleArrCreateTag(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Label string `json:"label"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	label := strings.ToLower(strings.TrimSpace(req.Label))
	if label == "" {
		writeErr(w, http.StatusBadRequest, "label is required")
		return
	}
	_, _ = s.stateStore.Mutate(func(d *state.Data) error {
		for _, cur := range d.CompatTags {
			if strings.EqualFold(cur, label) {
				return nil
			}
		}
		d.CompatTags = append(d.CompatTags, label)
		return nil
	})
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":    s.tagNumID(label),
		"label": label,
	})
}

func (s *Server) handleArrUpdateTag(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid tag id")
		return
	}
	var req struct {
		Label string `json:"label"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	label := strings.ToLower(strings.TrimSpace(req.Label))
	if label == "" {
		writeErr(w, http.StatusBadRequest, "label is required")
		return
	}
	oldLabel, ok := s.stateStore.CompatKeyByID("tag:", id)
	if !ok {
		writeErr(w, http.StatusNotFound, "tag not found")
		return
	}
	_, _ = s.stateStore.Mutate(func(d *state.Data) error {
		for i, cur := range d.CompatTags {
			if strings.EqualFold(cur, oldLabel) {
				d.CompatTags[i] = label
			}
		}
		delete(d.CompatIDs, "tag:"+oldLabel)
		d.CompatIDs["tag:"+label] = id
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "label": label})
}

func (s *Server) handleArrDeleteTag(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid tag id")
		return
	}
	oldLabel, ok := s.stateStore.CompatKeyByID("tag:", id)
	if ok {
		_, _ = s.stateStore.Mutate(func(d *state.Data) error {
			out := make([]string, 0, len(d.CompatTags))
			for _, cur := range d.CompatTags {
				if !strings.EqualFold(cur, oldLabel) {
					out = append(out, cur)
				}
			}
			d.CompatTags = out
			return nil
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) arrMediaRoot() string {
	if s.store != nil && s.store.RouterMediaRoot() != "" {
		return strings.TrimRight(s.store.RouterMediaRoot(), "/")
	}
	if s.mediaMountRoot != "" {
		return strings.TrimRight(s.mediaMountRoot, "/")
	}
	return "/media"
}

func (s *Server) arrRootFolders(app string) []map[string]any {
	disk := scanner.StatDisk(s.mediaMountRoot)
	root := s.arrMediaRoot()
	type rf struct {
		id  int
		sub string
	}
	var list []rf
	if app == "radarr" {
		list = []rf{{1, "Movies"}}
	} else {
		list = []rf{{1, "Shows"}, {2, "Anime"}}
	}
	out := make([]map[string]any, 0, len(list))
	seenPaths := make(map[string]bool, len(list)+4)
	nextID := 1
	for _, r := range list {
		p := root + "/" + r.sub
		seenPaths[filepath.Clean(p)] = true
		out = append(out, map[string]any{
			"id":              r.id,
			"path":            p,
			"accessible":      disk.Mounted,
			"freeSpace":       int64(disk.FreeBytes),
			"unmappedFolders": []any{},
		})
		if r.id >= nextID {
			nextID = r.id + 1
		}
	}
	if s.stateStore != nil {
		for _, rf := range s.stateStore.Snapshot().RootFolders {
			p := filepath.Clean(strings.TrimSpace(rf.Path))
			if p == "" || p == "." || seenPaths[p] {
				continue
			}
			mt := strings.ToLower(strings.TrimSpace(rf.MediaType))
			if app == "radarr" {
				if mt != "" && mt != "movie" {
					continue
				}
			} else {
				if mt != "" && mt != "shows" && mt != "anime" {
					continue
				}
			}
			seenPaths[p] = true
			accessible := false
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				accessible = true
			}
			rfDisk := scanner.StatDisk(p)
			freeSpace := int64(rfDisk.FreeBytes)
			if freeSpace == 0 && accessible {
				freeSpace = int64(disk.FreeBytes)
			}
			out = append(out, map[string]any{
				"id":              nextID,
				"path":            p,
				"accessible":      accessible,
				"freeSpace":       freeSpace,
				"unmappedFolders": []any{},
			})
			nextID++
		}
	}
	return out
}

func (s *Server) arrDiskSpace() []map[string]any {
	disk := scanner.StatDisk(s.mediaMountRoot)
	return []map[string]any{
		{
			"path":       s.arrMediaRoot(),
			"label":      "Media",
			"freeSpace":  int64(disk.FreeBytes),
			"totalSpace": int64(disk.TotalBytes),
		},
	}
}

func (s *Server) arrHealth(ctx context.Context) []map[string]any {
	issues := make([]map[string]any, 0)
	if !scanner.IsMounted(s.mediaMountRoot) {
		issues = append(issues, map[string]any{
			"source":  "MountCheck",
			"type":    "error",
			"message": "Media storage path is not mounted or missing Anime/Shows/Movies directories",
			"wikiUrl": "",
		})
	}
	if s.tx == nil {
		issues = append(issues, map[string]any{
			"source":  "DownloadClientCheck",
			"type":    "warning",
			"message": "Transmission download client is not configured",
			"wikiUrl": "",
		})
	} else {
		tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_, err := s.tx.Ping(tctx)
		cancel()
		if err != nil {
			issues = append(issues, map[string]any{
				"source":  "DownloadClientCheck",
				"type":    "error",
				"message": fmt.Sprintf("Unable to communicate with Transmission: %v", err),
				"wikiUrl": "",
			})
		}
	}
	return issues
}

func (s *Server) arrSystemStatus(appName, compatVersion, urlBase string) map[string]any {
	ver := compatVersion
	if ver == "" {
		ver = "4.0.0.0"
	}
	return map[string]any{
		"appName":                appName,
		"instanceName":           "Flintarr (" + appName + ")",
		"version":                ver,
		"buildTime":              s.startedAt.UTC().Format(time.RFC3339),
		"isDebug":                false,
		"isProduction":           true,
		"isAdmin":                true,
		"isUserInteractive":      false,
		"startupPath":            "/usr/local/bin",
		"appData":                filepath.Dir(s.mediaMountRoot),
		"osName":                 runtime.GOOS,
		"osVersion":              runtime.GOARCH,
		"isNetCore":              true,
		"isLinux":                runtime.GOOS == "linux",
		"isOsx":                  runtime.GOOS == "darwin",
		"isWindows":              runtime.GOOS == "windows",
		"isDocker":               fileExists("/.dockerenv"),
		"mode":                   "console",
		"branch":                 "main",
		"databaseType":           "json",
		"databaseVersion":        s.version,
		"authentication":         "apiKey",
		"migrationVersion":       1,
		"urlBase":                s.basePath + urlBase,
		"runtimeVersion":         runtime.Version(),
		"runtimeName":            "go",
		"startTime":              s.startedAt.UTC().Format(time.RFC3339),
		"packageVersion":         s.version,
		"packageAuthor":          "Flintarr",
		"packageUpdateMechanism": "external",
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func (s *Server) arrDownloadClients() []map[string]any {
	if s.tx == nil {
		return []map[string]any{}
	}
	name, impl, contract := "Transmission", "Transmission", "TransmissionSettings"
	if s.tx.Name() == "qbittorrent" {
		name, impl, contract = "qBittorrent", "QBittorrent", "QBittorrentSettings"
	}
	return []map[string]any{
		{
			"id":                       1,
			"enable":                   true,
			"protocol":                 "torrent",
			"priority":                 1,
			"removeCompletedDownloads": s.stateStore.Snapshot().AutoCleanCompleted,
			"removeFailedDownloads":    true,
			"name":                     name,
			"implementationName":       name,
			"implementation":           impl,
			"configContract":           contract,
			"tags":                     []int{},
			"fields":                   []any{},
		},
	}
}

func (s *Server) arrNotifications() []map[string]any {
	ns := s.stateStore.Snapshot().Notify
	if ns.Type == "" || ns.URL == "" {
		return []map[string]any{}
	}
	return []map[string]any{
		{
			"id":                 1,
			"name":               strings.ToUpper(ns.Type),
			"implementationName": ns.Type,
			"implementation":     ns.Type,
			"onGrab":             ns.OnGrab,
			"onDownload":         ns.OnComplete,
			"onUpgrade":          ns.OnComplete,
			"onHealthIssue":      false,
			"tags":               []int{},
			"fields":             []any{},
		},
	}
}

func (s *Server) arrIndexersFor(categories ...string) []map[string]any {
	enabled := s.stateStore.Snapshot().Indexers
	catSet := map[string]bool{}
	for _, c := range categories {
		catSet[c] = true
	}
	out := make([]map[string]any, 0)
	for _, meta := range s.indexerCatalog() {
		if len(catSet) > 0 {
			matched := false
			for _, mc := range meta.Categories {
				if catSet[mc] {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		on := true
		if v, ok := enabled[meta.ID]; ok {
			on = v
		}
		out = append(out, map[string]any{
			"id":                      s.indexerNumID(meta.ID),
			"name":                    meta.Name,
			"sortName":                strings.ToLower(meta.Name),
			"enable":                  on,
			"enableRss":               on,
			"enableAutomaticSearch":   on,
			"enableInteractiveSearch": on,
			"supportsRss":             true,
			"supportsSearch":          true,
			"protocol":                "torrent",
			"priority":                25,
			"implementationName":      meta.Name,
			"implementation":          "Torznab",
			"configContract":          "TorznabSettings",
			"privacy":                 "public",
			"appProfileId":            1,
			"tags":                    []int{},
			"fields":                  []any{},
			"capabilities": map[string]any{
				"supportsRawSearch": true,
				"categories":        arrIndexerCategories(meta.Categories),
			},
		})
	}
	return out
}

func arrIndexerCategories(cats []string) []map[string]any {
	out := make([]map[string]any, 0, len(cats))
	for _, c := range cats {
		switch c {
		case "anime":
			out = append(out, map[string]any{"id": 5070, "name": "TV/Anime"})
		case "shows":
			out = append(out, map[string]any{"id": 5000, "name": "TV"})
		case "movie":
			out = append(out, map[string]any{"id": 2000, "name": "Movies"})
		}
	}
	return out
}

func arrPaginationParams(r *http.Request) (page, pageSize int, sortKey, sortDir string) {
	page, _ = strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	pageSize, _ = strconv.Atoi(r.URL.Query().Get("pageSize"))
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 250 {
		pageSize = 250
	}
	sortKey = strings.TrimSpace(r.URL.Query().Get("sortKey"))
	sortDir = strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sortDirection")))
	if sortDir != "ascending" && sortDir != "descending" {
		sortDir = "descending"
	}
	return page, pageSize, sortKey, sortDir
}

func arrPageResult[T any](all []T, page, pageSize int, sortKey, sortDir string) map[string]any {
	total := len(all)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	slice := all[start:end]
	if slice == nil {
		slice = []T{}
	}
	return map[string]any{
		"page":          page,
		"pageSize":      pageSize,
		"sortKey":       sortKey,
		"sortDirection": sortDir,
		"totalRecords":  total,
		"records":       slice,
	}
}

func (s *Server) arrConfigHost(urlBase string) map[string]any {
	return map[string]any{
		"id":                   1,
		"bindAddress":          "*",
		"port":                 8989,
		"sslPort":              9898,
		"enableSsl":            false,
		"launchBrowser":        false,
		"authenticationMethod": "external",
		"analyticsEnabled":     false,
		"apiKey":               s.activeAPIKey(),
		"urlBase":              s.basePath + urlBase,
		"instanceName":         "Flintarr",
		"logLevel":             "info",
		"branch":               "main",
	}
}

func (s *Server) arrConfigNaming(app string) map[string]any {
	if app == "radarr" {
		return map[string]any{
			"id":                       1,
			"renameMovies":             true,
			"replaceIllegalCharacters": true,
			"colonReplacementFormat":   "delete",
			"standardMovieFormat":      "{Movie Title} ({Release Year}) {Quality Title}",
			"movieFolderFormat":        "{Movie Title} ({Release Year})",
		}
	}
	return map[string]any{
		"id":                       1,
		"renameEpisodes":           true,
		"replaceIllegalCharacters": true,
		"standardEpisodeFormat":    "{Series Title} - S{season:00}E{episode:00} - {Episode Title} {Quality Title}",
		"animeEpisodeFormat":       "{Series Title} - S{season:00}E{episode:00} - {Episode Title} {Quality Title}",
		"seriesFolderFormat":       "{Series Title}",
		"seasonFolderFormat":       "Season {season:00}",
		"specialsFolderFormat":     "Specials",
	}
}

func (s *Server) arrConfigMediaManagement() map[string]any {
	return map[string]any{
		"id": 1,
		"autoUnmonitorPreviouslyDownloadedEpisodes": false,
		"recycleBin":                      "",
		"recycleBinCleanupDays":           7,
		"downloadPropersAndRepacks":       "preferAndUpgrade",
		"createEmptySeriesFolders":        false,
		"deleteEmptyFolders":              false,
		"fileDate":                        "none",
		"rescanAfterRefresh":              "always",
		"setPermissionsLinux":             false,
		"copyUsingHardlinks":              false,
		"skipFreeSpaceCheckWhenImporting": false,
		"minimumFreeSpaceWhenImporting":   100,
	}
}

func (s *Server) arrLogPage(r *http.Request) map[string]any {
	page, pageSize, sortKey, sortDir := arrPaginationParams(r)
	if sortKey == "" {
		sortKey = "time"
	}
	records := make([]map[string]any, 0)
	if raw, err := flexget.RecentLogs(r.Context(), "flexget", 80); err == nil && strings.TrimSpace(raw) != "" {
		for i, line := range strings.Split(strings.TrimSpace(raw), "\n") {
			records = append(records, map[string]any{
				"id":      i + 1,
				"time":    time.Now().UTC().Format(time.RFC3339),
				"level":   "info",
				"logger":  "Flintarr",
				"message": line,
			})
		}
	}
	return arrPageResult(records, page, pageSize, sortKey, sortDir)
}

func (s *Server) arrBackups() []map[string]any {
	return []map[string]any{
		{
			"id":   1,
			"name": fmt.Sprintf("flintarr-backup-%s.json", time.Now().UTC().Format("20060102")),
			"path": s.basePath + "/api/backup",
			"type": "manual",
			"size": 0,
			"time": time.Now().UTC().Format(time.RFC3339),
		},
	}
}

// --- Release GUID Encoding (allows stateless POST /release grab) ---

type arrReleaseRef struct {
	URL     string `json:"u"`
	Title   string `json:"t"`
	Indexer string `json:"i"`
	Series  int    `json:"s,omitempty"`
	Season  int    `json:"sn,omitempty"`
	Episode int    `json:"ep,omitempty"`
	Movie   int    `json:"m,omitempty"`
}

func encodeArrReleaseGUID(ref arrReleaseRef) string {
	raw, _ := json.Marshal(ref)
	return "flintarr:" + base64.RawURLEncoding.EncodeToString(raw)
}

func decodeArrReleaseGUID(guid string) (arrReleaseRef, bool) {
	if !strings.HasPrefix(guid, "flintarr:") {
		return arrReleaseRef{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(guid, "flintarr:"))
	if err != nil {
		return arrReleaseRef{}, false
	}
	var ref arrReleaseRef
	if err := json.Unmarshal(raw, &ref); err != nil || ref.URL == "" {
		return arrReleaseRef{}, false
	}
	return ref, true
}

// --- Shared Queue Helpers ---

func arrTorrentStatus(t transmission.Torrent) (status, trackedState, trackedStatus string) {
	switch t.Status {
	case 0:
		if t.PercentDone >= 1.0 {
			return "completed", "imported", "ok"
		}
		return "paused", "downloading", "ok"
	case 1, 2:
		return "queued", "downloading", "ok"
	case 3, 4:
		return "downloading", "downloading", "ok"
	case 5, 6:
		return "completed", "importPending", "ok"
	default:
		return "downloading", "downloading", "ok"
	}
}

func arrTimeLeft(eta int64) string {
	if eta <= 0 {
		return "00:00:00"
	}
	h := eta / 3600
	m := (eta % 3600) / 60
	sec := eta % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, sec)
}

func (s *Server) arrDeleteQueue(ctx context.Context, id int, removeFromClient, blocklist bool) error {
	if s.tx == nil {
		return fmt.Errorf("transmission not configured")
	}
	if blocklist {
		if tor, err := s.tx.Get(ctx, id); err == nil {
			_ = s.stateStore.AddBlocklist(state.BlocklistEntry{
				Hash:   tor.Hash,
				Title:  tor.Name,
				Reason: "blocklisted via companion API",
			})
		}
	}
	action := "remove"
	if removeFromClient {
		action = "delete"
	}
	return s.tx.Action(ctx, id, action)
}

func queryBoolDefault(r *http.Request, key string, def bool) bool {
	v := strings.TrimSpace(r.URL.Query().Get(key))
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

// deleteMediaFileViaDAV removes a single file beneath the media prefix using
// the configured storage backend.
func (s *Server) deleteMediaFileViaDAV(ctx context.Context, subDir, folder, relPath string) error {
	if !s.storageEnabled() {
		return fmt.Errorf("storage backend not configured")
	}
	full := path.Join(s.davPrefix(), subDir, folder, filepath.ToSlash(relPath))
	if err := s.storage.Delete(ctx, full); err != nil {
		return err
	}
	return nil
}

// deleteMediaFolderViaDAV removes a specific series/movie folder (depth >= 2)
// beneath the media prefix using the configured storage backend. On LocalFS
// hardlink setups this unlinks only the media-library folder, leaving any
// hardlinked torrent files in the download directory intact.
func (s *Server) deleteMediaFolderViaDAV(ctx context.Context, subDir, folder string) error {
	if !s.storageEnabled() {
		return fmt.Errorf("storage backend not configured")
	}
	if strings.TrimSpace(folder) == "" {
		return fmt.Errorf("empty folder name")
	}
	full := path.Join(s.davPrefix(), subDir, folder)
	return s.storage.DeleteFolder(ctx, full)
}

// --- Phase 2 Shared *arr Parity Endpoints (Tasks, Updates, CRUD, Config, Filesystem) ---

func (s *Server) arrSystemTasks(app string) []map[string]any {
	now := time.Now().UTC()
	next := now.Add(15 * time.Minute)
	switch app {
	case "prowlarr":
		return []map[string]any{
			{
				"id":            1,
				"name":          "Application Indexer Sync",
				"taskName":      "ApplicationIndexerSync",
				"interval":      60,
				"lastExecution": s.startedAt.UTC().Format(time.RFC3339),
				"nextExecution": next.Format(time.RFC3339),
			},
			{
				"id":            2,
				"name":          "Test All Indexers",
				"taskName":      "TestAllIndexers",
				"interval":      360,
				"lastExecution": s.startedAt.UTC().Format(time.RFC3339),
				"nextExecution": now.Add(6 * time.Hour).Format(time.RFC3339),
			},
		}
	case "radarr":
		return []map[string]any{
			{
				"id":            1,
				"name":          "RSS Sync",
				"taskName":      "RssSync",
				"interval":      360,
				"lastExecution": s.startedAt.UTC().Format(time.RFC3339),
				"nextExecution": now.Add(6 * time.Hour).Format(time.RFC3339),
			},
			{
				"id":            2,
				"name":          "Refresh Monitored Downloads",
				"taskName":      "RefreshMonitoredDownloads",
				"interval":      15,
				"lastExecution": now.Format(time.RFC3339),
				"nextExecution": next.Format(time.RFC3339),
			},
			{
				"id":            3,
				"name":          "Refresh Movie",
				"taskName":      "RefreshMovie",
				"interval":      360,
				"lastExecution": s.startedAt.UTC().Format(time.RFC3339),
				"nextExecution": now.Add(6 * time.Hour).Format(time.RFC3339),
			},
		}
	default: // sonarr
		return []map[string]any{
			{
				"id":            1,
				"name":          "RSS Sync",
				"taskName":      "RssSync",
				"interval":      30,
				"lastExecution": now.Format(time.RFC3339),
				"nextExecution": now.Add(30 * time.Minute).Format(time.RFC3339),
			},
			{
				"id":            2,
				"name":          "Refresh Monitored Downloads",
				"taskName":      "RefreshMonitoredDownloads",
				"interval":      15,
				"lastExecution": now.Format(time.RFC3339),
				"nextExecution": next.Format(time.RFC3339),
			},
			{
				"id":            3,
				"name":          "Refresh Series",
				"taskName":      "RefreshSeries",
				"interval":      360,
				"lastExecution": s.startedAt.UTC().Format(time.RFC3339),
				"nextExecution": now.Add(6 * time.Hour).Format(time.RFC3339),
			},
		}
	}
}

func (s *Server) arrUpdates(ver string) []map[string]any {
	return []map[string]any{
		{
			"version":     ver,
			"branch":      "main",
			"releaseDate": s.startedAt.UTC().Format(time.RFC3339),
			"installed":   true,
			"latest":      true,
			"installable": false,
			"changes": map[string]any{
				"new":   []string{"Flintarr " + s.version},
				"fixed": []string{},
			},
		},
	}
}

func (s *Server) arrQualityDefinitions() []map[string]any {
	return []map[string]any{
		{"id": 1, "title": "HDTV-720p", "weight": 1, "minSize": 0, "maxSize": 100, "preferredSize": 50, "quality": map[string]any{"id": 4, "name": "HDTV-720p", "source": "television", "resolution": 720}},
		{"id": 2, "title": "WEBDL-720p", "weight": 2, "minSize": 0, "maxSize": 100, "preferredSize": 50, "quality": map[string]any{"id": 5, "name": "WEBDL-720p", "source": "web", "resolution": 720}},
		{"id": 3, "title": "WEBDL-1080p", "weight": 3, "minSize": 0, "maxSize": 100, "preferredSize": 75, "quality": map[string]any{"id": 3, "name": "WEBDL-1080p", "source": "web", "resolution": 1080}},
		{"id": 4, "title": "Bluray-1080p", "weight": 4, "minSize": 0, "maxSize": 200, "preferredSize": 100, "quality": map[string]any{"id": 7, "name": "Bluray-1080p", "source": "bluray", "resolution": 1080}},
		{"id": 5, "title": "WEBDL-2160p", "weight": 5, "minSize": 0, "maxSize": 400, "preferredSize": 200, "quality": map[string]any{"id": 18, "name": "WEBDL-2160p", "source": "web", "resolution": 2160}},
		{"id": 6, "title": "Bluray-2160p", "weight": 6, "minSize": 0, "maxSize": 400, "preferredSize": 200, "quality": map[string]any{"id": 19, "name": "Bluray-2160p", "source": "bluray", "resolution": 2160}},
	}
}

func (s *Server) arrConfigUI() map[string]any {
	return map[string]any{
		"id":                       1,
		"firstDayOfWeek":           1,
		"calendarWeekColumnHeader": "ddd M/D",
		"shortDateFormat":          "MMM D YYYY",
		"longDateFormat":           "dddd, MMMM D YYYY",
		"timeFormat":               "HH:mm",
		"showRelativeDates":        true,
		"enableColorImpairedMode":  false,
		"theme":                    "dark",
		"uiLanguage":               1,
	}
}

func (s *Server) arrConfigIndexer() map[string]any {
	sc := s.stateStore.Snapshot().Scoring
	return map[string]any{
		"id":              1,
		"minimumAge":      0,
		"retention":       0,
		"maximumSize":     0,
		"rssSyncInterval": 30,
		"minimumSeeders":  sc.MinSeeders,
	}
}

func (s *Server) handleArrUpdateConfigIndexer(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if v, ok := body["minimumSeeders"].(float64); ok && v >= 0 {
		_, _ = s.stateStore.Mutate(func(d *state.Data) error {
			d.Scoring.MinSeeders = int(v)
			return nil
		})
	}
	writeJSON(w, http.StatusOK, s.arrConfigIndexer())
}

func (s *Server) arrConfigDownloadClient() map[string]any {
	snap := s.stateStore.Snapshot()
	return map[string]any{
		"id":                              1,
		"enableCompletedDownloadHandling": snap.AutoOrganizeCompleted,
		"autoRedownloadFailed":            true,
		"autoRedownloadFailedFromInteractiveSearch": false,
		"removeCompletedDownloads":                  snap.AutoCleanCompleted,
	}
}

func (s *Server) handleArrUpdateConfigDownloadClient(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	_, _ = s.stateStore.Mutate(func(d *state.Data) error {
		if v, ok := body["removeCompletedDownloads"].(bool); ok {
			d.AutoCleanCompleted = v
		}
		if v, ok := body["enableCompletedDownloadHandling"].(bool); ok {
			d.AutoOrganizeCompleted = v
		}
		return nil
	})
	writeJSON(w, http.StatusOK, s.arrConfigDownloadClient())
}

func (s *Server) arrConfigImportList() map[string]any {
	return map[string]any{
		"id":            1,
		"listSyncLevel": "disabled",
	}
}

func (s *Server) arrDelayProfiles() []map[string]any {
	return []map[string]any{
		{
			"id":                             1,
			"enableUsenet":                   false,
			"enableTorrent":                  true,
			"preferredProtocol":              "torrent",
			"usenetDelay":                    0,
			"torrentDelay":                   0,
			"bypassIfHighestQuality":         true,
			"bypassIfAboveCustomFormatScore": false,
			"minimumCustomFormatScore":       0,
			"order":                          1,
			"tags":                           []int{},
		},
	}
}

func (s *Server) handleArrFilesystem(w http.ResponseWriter, r *http.Request) {
	reqPath := strings.TrimSpace(r.URL.Query().Get("path"))
	includeFiles := queryBoolDefault(r, "includeFiles", false)
	mediaRoot := s.arrMediaRoot()
	if reqPath == "" || reqPath == "/" {
		reqPath = mediaRoot
	}
	// Map router path prefix back to local mediaMountRoot safely.
	rel := strings.TrimPrefix(filepath.ToSlash(reqPath), mediaRoot)
	rel = strings.TrimPrefix(rel, "/")
	if strings.Contains(rel, "..") {
		writeErr(w, http.StatusBadRequest, "path escapes media root")
		return
	}
	localDir := filepath.Join(s.mediaMountRoot, filepath.FromSlash(rel))
	entries, err := os.ReadDir(localDir)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"parent":      mediaRoot,
			"directories": []any{},
			"files":       []any{},
		})
		return
	}
	dirs := make([]map[string]any, 0)
	files := make([]map[string]any, 0)
	for _, de := range entries {
		fi, err := de.Info()
		if err != nil {
			continue
		}
		full := path.Join(mediaRoot, rel, de.Name())
		if de.IsDir() {
			dirs = append(dirs, map[string]any{
				"type":         "folder",
				"name":         de.Name(),
				"path":         full,
				"lastModified": fi.ModTime().UTC().Format(time.RFC3339),
			})
		} else if includeFiles {
			files = append(files, map[string]any{
				"type":         "file",
				"name":         de.Name(),
				"path":         full,
				"extension":    filepath.Ext(de.Name()),
				"size":         fi.Size(),
				"lastModified": fi.ModTime().UTC().Format(time.RFC3339),
			})
		}
	}
	parent := mediaRoot
	if rel != "" {
		parent = path.Dir(path.Join(mediaRoot, rel))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"parent":      parent,
		"directories": dirs,
		"files":       files,
	})
}

// --- Writable Quality Profiles ---

func (s *Server) handleArrQualityProfileSchema(w http.ResponseWriter, r *http.Request) {
	profs := s.arrQualityProfiles()
	if len(profs) > 0 {
		cp := map[string]any{}
		for k, v := range profs[0] {
			cp[k] = v
		}
		cp["id"] = 0
		cp["name"] = ""
		writeJSON(w, http.StatusOK, cp)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": 0, "name": "", "upgradeAllowed": true, "cutoff": 3, "items": []any{}, "formatItems": []any{}})
}

func targetQualityFromCutoff(cutoff int) string {
	switch cutoff {
	case 18, 19, 17, 16:
		return "2160p"
	case 4, 5, 6, 14:
		return "720p"
	default:
		return "1080p"
	}
}

func (s *Server) handleArrCreateQualityProfile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name           string `json:"name"`
		Cutoff         int    `json:"cutoff"`
		MinFormatScore int    `json:"minFormatScore"`
		FormatItems    []struct {
			Format int `json:"format"`
			Score  int `json:"score"`
		} `json:"formatItems"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeErr(w, http.StatusBadRequest, "name is required")
		return
	}
	id := "profile-" + library.Slug(library.TypeMovie, name, 0)
	overrides := map[string]int{}
	for _, fi := range req.FormatItems {
		if cfID, ok := s.stateStore.CompatKeyByID("cf:", fi.Format); ok && cfID != "" {
			overrides[cfID] = fi.Score
		}
	}
	_, err := s.stateStore.Mutate(func(d *state.Data) error {
		d.Profiles = append(d.Profiles, state.QualityProfile{
			ID:             id,
			Name:           name,
			TargetQuality:  targetQualityFromCutoff(req.Cutoff),
			MinSeeders:     1,
			MinScore:       req.MinFormatScore,
			ScoreOverrides: overrides,
		})
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	numID := s.profileNumID(id)
	for _, p := range s.arrQualityProfiles() {
		if p["id"].(int) == numID {
			writeJSON(w, http.StatusCreated, p)
			return
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": numID, "name": name})
}

func (s *Server) handleArrUpdateQualityProfile(w http.ResponseWriter, r *http.Request) {
	numID, _ := strconv.Atoi(r.PathValue("id"))
	var req struct {
		ID             int    `json:"id"`
		Name           string `json:"name"`
		Cutoff         int    `json:"cutoff"`
		MinFormatScore int    `json:"minFormatScore"`
		FormatItems    []struct {
			Format int `json:"format"`
			Score  int `json:"score"`
		} `json:"formatItems"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if numID <= 0 {
		numID = req.ID
	}
	existing := s.resolveProfileByNumID(numID)
	if existing == nil {
		writeErr(w, http.StatusNotFound, "quality profile not found")
		return
	}
	overrides := map[string]int{}
	for _, fi := range req.FormatItems {
		if cfID, ok := s.stateStore.CompatKeyByID("cf:", fi.Format); ok && cfID != "" {
			overrides[cfID] = fi.Score
		}
	}
	_, err := s.stateStore.Mutate(func(d *state.Data) error {
		for i := range d.Profiles {
			if d.Profiles[i].ID == existing.ID {
				if strings.TrimSpace(req.Name) != "" {
					d.Profiles[i].Name = strings.TrimSpace(req.Name)
				}
				if req.Cutoff > 0 {
					d.Profiles[i].TargetQuality = targetQualityFromCutoff(req.Cutoff)
				}
				d.Profiles[i].MinScore = req.MinFormatScore
				if len(overrides) > 0 {
					d.Profiles[i].ScoreOverrides = overrides
				}
				break
			}
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, p := range s.arrQualityProfiles() {
		if p["id"].(int) == numID {
			writeJSON(w, http.StatusOK, p)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": numID})
}

func (s *Server) handleArrDeleteQualityProfile(w http.ResponseWriter, r *http.Request) {
	numID, _ := strconv.Atoi(r.PathValue("id"))
	existing := s.resolveProfileByNumID(numID)
	if existing == nil {
		writeErr(w, http.StatusNotFound, "quality profile not found")
		return
	}
	_, _ = s.stateStore.Mutate(func(d *state.Data) error {
		out := make([]state.QualityProfile, 0, len(d.Profiles))
		for _, p := range d.Profiles {
			if p.ID != existing.ID {
				out = append(out, p)
			}
		}
		if len(out) > 0 {
			d.Profiles = out
		}
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{})
}

// --- Writable Custom Formats ---

func (s *Server) handleArrCustomFormatSchema(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, []map[string]any{{
		"name":           "Release Title",
		"implementation": "ReleaseTitleSpecification",
		"negate":         false,
		"required":       true,
		"fields": []map[string]any{{
			"name":  "value",
			"label": "Regular Expression",
			"type":  "textbox",
			"value": "",
		}},
	}})
}

func extractCFPattern(specs []struct {
	Fields []struct {
		Name  string `json:"name"`
		Value any    `json:"value"`
	} `json:"fields"`
}) string {
	for _, sp := range specs {
		for _, f := range sp.Fields {
			if strings.EqualFold(f.Name, "value") {
				if str, ok := f.Value.(string); ok && strings.TrimSpace(str) != "" {
					return strings.TrimSpace(str)
				}
			}
		}
	}
	return ""
}

func (s *Server) handleArrCreateCustomFormat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name           string `json:"name"`
		Specifications []struct {
			Fields []struct {
				Name  string `json:"name"`
				Value any    `json:"value"`
			} `json:"fields"`
		} `json:"specifications"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	name := strings.TrimSpace(req.Name)
	pattern := extractCFPattern(req.Specifications)
	if name == "" || pattern == "" {
		writeErr(w, http.StatusBadRequest, "name and release title regex value are required")
		return
	}
	cf := state.CustomFormat{
		ID:      "cf-" + library.Slug(library.TypeMovie, name, 0),
		Name:    name,
		Pattern: pattern,
		Score:   10,
		Enabled: true,
	}
	if err := scoring.ValidateFormats([]state.CustomFormat{cf}); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	_, err := s.stateStore.Mutate(func(d *state.Data) error {
		d.Scoring.Formats = append(d.Scoring.Formats, cf)
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	numID := s.customFormatNumID(cf.ID)
	for _, f := range s.arrCustomFormats() {
		if f["id"].(int) == numID {
			writeJSON(w, http.StatusCreated, f)
			return
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": numID, "name": name})
}

func (s *Server) handleArrUpdateCustomFormat(w http.ResponseWriter, r *http.Request) {
	numID, _ := strconv.Atoi(r.PathValue("id"))
	var req struct {
		ID             int    `json:"id"`
		Name           string `json:"name"`
		Specifications []struct {
			Fields []struct {
				Name  string `json:"name"`
				Value any    `json:"value"`
			} `json:"fields"`
		} `json:"specifications"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if numID <= 0 {
		numID = req.ID
	}
	cfID, ok := s.stateStore.CompatKeyByID("cf:", numID)
	if !ok {
		writeErr(w, http.StatusNotFound, "custom format not found")
		return
	}
	pattern := extractCFPattern(req.Specifications)
	_, err := s.stateStore.Mutate(func(d *state.Data) error {
		for i := range d.Scoring.Formats {
			if d.Scoring.Formats[i].ID == cfID {
				cand := d.Scoring.Formats[i]
				if strings.TrimSpace(req.Name) != "" {
					cand.Name = strings.TrimSpace(req.Name)
				}
				if pattern != "" {
					cand.Pattern = pattern
				}
				if err := scoring.ValidateFormats([]state.CustomFormat{cand}); err != nil {
					return err
				}
				d.Scoring.Formats[i] = cand
				return nil
			}
		}
		return fmt.Errorf("custom format not found")
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	for _, f := range s.arrCustomFormats() {
		if f["id"].(int) == numID {
			writeJSON(w, http.StatusOK, f)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": numID})
}

func (s *Server) handleArrDeleteCustomFormat(w http.ResponseWriter, r *http.Request) {
	numID, _ := strconv.Atoi(r.PathValue("id"))
	cfID, ok := s.stateStore.CompatKeyByID("cf:", numID)
	if !ok {
		writeErr(w, http.StatusNotFound, "custom format not found")
		return
	}
	_, _ = s.stateStore.Mutate(func(d *state.Data) error {
		out := make([]state.CustomFormat, 0, len(d.Scoring.Formats))
		for _, f := range d.Scoring.Formats {
			if f.ID != cfID {
				out = append(out, f)
			}
		}
		d.Scoring.Formats = out
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{})
}

// --- Tests, Queue Grab & Command Cancel ---

func (s *Server) handleArrTestIndexer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	targetID := ""
	if meta, ok := s.resolveIndexerByNumID(req.ID); ok {
		targetID = meta.ID
	} else if req.Name != "" {
		for _, m := range s.indexerCatalog() {
			if strings.EqualFold(m.Name, req.Name) || strings.EqualFold(m.ID, req.Name) {
				targetID = m.ID
				break
			}
		}
	}
	if targetID == "" {
		writeJSON(w, http.StatusOK, map[string]any{})
		return
	}
	var targetCfg []search.IndexerConfig
	for _, cfg := range s.configuredIndexers() {
		if cfg.ID == targetID {
			targetCfg = append(targetCfg, cfg)
			break
		}
	}
	res := s.searcher.TestConfiguredIndexers(r.Context(), targetCfg)
	for _, h := range res {
		if h.ID == targetID {
			s.indexerStats.recordQuery(h.ID, h.LatencyMS, h.OK)
			if !h.OK {
				writeJSON(w, http.StatusBadRequest, []map[string]any{{
					"propertyName": "",
					"errorMessage": h.Error,
					"severity":     "error",
				}})
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) handleArrTestDownloadClient(w http.ResponseWriter, r *http.Request) {
	if s.tx == nil {
		writeJSON(w, http.StatusBadRequest, []map[string]any{{
			"propertyName": "",
			"errorMessage": "Transmission is not configured",
			"severity":     "error",
		}})
		return
	}
	if _, err := s.tx.Ping(r.Context()); err != nil {
		writeJSON(w, http.StatusBadRequest, []map[string]any{{
			"propertyName": "",
			"errorMessage": err.Error(),
			"severity":     "error",
		}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) handleArrTestNotification(w http.ResponseWriter, r *http.Request) {
	notifier, _ := s.activeNotifier()
	if notifier == nil || !notifier.Enabled() {
		writeJSON(w, http.StatusBadRequest, []map[string]any{{
			"propertyName": "",
			"errorMessage": "Notification backend is not configured",
			"severity":     "error",
		}})
		return
	}
	if err := notifier.SendEvent(r.Context(), "test", "Flintarr Test", "Test notification triggered via companion API"); err != nil {
		writeJSON(w, http.StatusBadRequest, []map[string]any{{
			"propertyName": "",
			"errorMessage": err.Error(),
			"severity":     "error",
		}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) handleArrQueueGrab(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid queue id")
		return
	}
	if s.tx != nil {
		_ = s.tx.Action(r.Context(), id, "start")
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) handleArrQueueGrabBulk(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []int `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err == nil && s.tx != nil {
		for _, id := range req.IDs {
			_ = s.tx.Action(r.Context(), id, "start")
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) handleArrDeleteCommand(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{})
}
