package search

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andreisugu/flintarr/internal/scoring"
	"github.com/andreisugu/flintarr/internal/state"
)

type Release struct {
	Title          string   `json:"title"`
	Indexer        string   `json:"indexer"`
	Indexers       []string `json:"indexers,omitempty"`
	DownloadURL    string   `json:"download_url"`
	InfoHash       string   `json:"info_hash,omitempty"`
	InfoURL        string   `json:"info_url,omitempty"`
	SizeBytes      int64    `json:"size_bytes"`
	SizeHuman      string   `json:"size_human"`
	Seeders        int      `json:"seeders"`
	Leechers       int      `json:"leechers"`
	Trusted        bool     `json:"trusted"`
	Quality        string   `json:"quality,omitempty"`
	Group          string   `json:"group,omitempty"`
	Season         int      `json:"season,omitempty"`
	Episode        int      `json:"episode,omitempty"`
	PubDate        string   `json:"pub_date,omitempty"`
	Score          int      `json:"score"`
	MatchedFormats []string `json:"matched_formats,omitempty"`
	Rejected       bool     `json:"rejected"`
	RejectReason   string   `json:"reject_reason,omitempty"`
}

type IndexerMeta struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Type       string   `json:"type,omitempty"`
	Categories []string `json:"categories"`
	Source     string   `json:"source,omitempty"`
}

type IndexerHealth struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Type       string   `json:"type,omitempty"`
	Categories []string `json:"categories"`
	Enabled    bool     `json:"enabled"`
	OK         bool     `json:"ok"`
	LatencyMS  int64    `json:"latency_ms"`
	Error      string   `json:"error,omitempty"`
}

type IndexerQuerySummary struct {
	Indexer string `json:"indexer"`
	Count   int    `json:"count"`
	Error   string `json:"error,omitempty"`
}

type MultiSearchRequest struct {
	Query          string
	Kind           string // "anime" | "shows" | "movie"
	IMDbID         string
	Season         int
	Episode        int
	Year           int    // optional target release year for movies
	OnlyIndexer    string // optional single indexer id
	Enabled        map[string]bool
	Indexers       []IndexerConfig
	CustomIndexers []TorznabIndexer // backwards-compatible shorthand for Torznab indexers
	Scoring        state.ScoringConfig
	SearchPrefs    *state.SearchPreferences
	Profile        *state.QualityProfile
	MustContain    []string
	MustNotContain []string
	Blocked        map[string]bool
}

type MultiSearchResponse struct {
	Query    string                `json:"query"`
	Kind     string                `json:"kind"`
	Releases []Release             `json:"releases"`
	Sources  []IndexerQuerySummary `json:"sources"`
}

type Client struct {
	http         *http.Client
	breaker      *CircuitBreaker
	mu           sync.RWMutex
	fileIndexers []IndexerConfig
}

func New() *Client {
	return &Client{
		http:    &http.Client{Timeout: 10 * time.Second},
		breaker: NewCircuitBreaker(),
	}
}

// SetFileIndexers stores indexers loaded from a user-supplied YAML file
// (--indexers / FLINTARR_INDEXERS).
func (c *Client) SetFileIndexers(list []IndexerConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fileIndexers = append([]IndexerConfig(nil), list...)
}

// FileIndexers returns a copy of indexers loaded from the external YAML file.
func (c *Client) FileIndexers() []IndexerConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]IndexerConfig, len(c.fileIndexers))
	copy(out, c.fileIndexers)
	return out
}

func (c *Client) getBreaker() *CircuitBreaker {
	if c.breaker == nil {
		c.breaker = NewCircuitBreaker()
	}
	return c.breaker
}

// BreakerSnapshot returns a point-in-time copy of all per-indexer circuit breaker states.
func (c *Client) BreakerSnapshot() map[string]BreakerState {
	return c.getBreaker().Snapshot()
}

// ResetBreaker clears the circuit breaker state for one indexer (or all when id is empty).
func (c *Client) ResetBreaker(id string) {
	c.getBreaker().Reset(id)
}

var (
	reQuality    = regexp.MustCompile(`(?i)\b(2160p|1080p|720p|480p)\b`)
	reGroup      = regexp.MustCompile(`^\[([^\[\]]{2,24})\]`)
	reSize       = regexp.MustCompile(`(?i)^\s*([\d.]+)\s*(B|KiB|MiB|GiB|TiB|KB|MB|GB|TB)\s*$`)
	reBTIH       = regexp.MustCompile(`(?i)btih:([0-9a-f]{40}|[a-z2-7]{32})`)
	reDescSize   = regexp.MustCompile(`(?i)Size:\s*([\d.]+\s*(?:B|KiB|MiB|GiB|TiB|KB|MB|GB|TB))`)
	reDescMagnet = regexp.MustCompile(`(magnet:\?[^"'\s<]+)`)
	reBatch      = regexp.MustCompile(`(?i)(\b0?\d{1,2}\s*~\s*0?\d{2,3}\b|[\(\[]\s*0?\d{1,2}\s*[-~]\s*0?\d{2,3}\s*[\)\]]|\b(?:e|ep)\s*0?\d{1,2}\s*[-~]\s*(?:e|ep)?\s*0?\d{2,3}\b|\b(batch|complete\s+(series|season)|(?:season\s+\d+|s\d{1,2})\s+complete)\b)`)
	reReRelease  = regexp.MustCompile(`(?i)\b(encore|remaster(?:ed)?|anniversary|re-?release|reissue|imax|extended|director'?s?\s*cut|final\s*cut|special\s*edition|ultimate\s*edition|theatrical|restor(?:ed|ation))\b`)
	reRelSxxEx   = regexp.MustCompile(`(?i)\bS0?(\d{1,2})E0?(\d{1,3})\b`)
	reRelDashE   = regexp.MustCompile(`\s-\s0?(\d{1,3})(?:v\d+)?(?:\s|\[|\(|$)`)
	reRelYear    = regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
)

// BuildMagnet constructs a DHT-compatible magnet URI from an info hash,
// optional display name, and optional user-supplied tracker announce URLs.
func BuildMagnet(hash, title string, trackers ...string) string {
	h := strings.ToLower(strings.TrimSpace(hash))
	if h == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("magnet:?xt=urn:btih:")
	b.WriteString(h)
	if title != "" {
		b.WriteString("&dn=")
		b.WriteString(url.QueryEscape(title))
	}
	for _, tr := range trackers {
		tr = strings.TrimSpace(tr)
		if tr == "" {
			continue
		}
		b.WriteString("&tr=")
		b.WriteString(url.QueryEscape(tr))
	}
	return b.String()
}

func ExtractHash(urlStr string) string {
	if m := reBTIH.FindStringSubmatch(urlStr); len(m) == 2 {
		return strings.ToLower(m[1])
	}
	return ""
}

func extractQuality(title string) string {
	if m := reQuality.FindStringSubmatch(title); len(m) == 2 {
		return strings.ToLower(m[1])
	}
	return ""
}

func extractGroup(title string) string {
	if m := reGroup.FindStringSubmatch(strings.TrimSpace(title)); len(m) == 2 {
		return m[1]
	}
	return ""
}

func ParseHumanSize(s string) int64 {
	m := reSize.FindStringSubmatch(s)
	if len(m) != 3 {
		return 0
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	switch strings.ToUpper(m[2]) {
	case "KIB", "KB":
		return int64(v * 1024)
	case "MIB", "MB":
		return int64(v * 1024 * 1024)
	case "GIB", "GB":
		return int64(v * 1024 * 1024 * 1024)
	case "TIB", "TB":
		return int64(v * 1024 * 1024 * 1024 * 1024)
	default:
		return int64(v)
	}
}

func FormatBytes(b int64) string {
	if b <= 0 {
		return ""
	}
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

// --- Parallel Multi-Indexer Fan-Out + Dedup + Scoring ---

func (c *Client) MultiSearch(ctx context.Context, req MultiSearchRequest) MultiSearchResponse {
	q := strings.TrimSpace(req.Query)

	// Merge configured indexers: explicit req.Indexers + client fileIndexers + req.CustomIndexers.
	seenIDs := map[string]bool{}
	var candidates []IndexerConfig
	addIdx := func(idx IndexerConfig) {
		if strings.TrimSpace(idx.URL) == "" {
			return
		}
		if idx.ID != "" && seenIDs[idx.ID] {
			return
		}
		if idx.ID != "" {
			seenIDs[idx.ID] = true
		}
		candidates = append(candidates, idx)
	}
	for _, idx := range req.Indexers {
		addIdx(idx)
	}
	if len(req.Indexers) == 0 {
		for _, idx := range c.FileIndexers() {
			addIdx(idx)
		}
	}
	for _, ci := range req.CustomIndexers {
		addIdx(IndexerConfig{
			ID:         ci.ID,
			Name:       ci.Name,
			Type:       "torznab",
			URL:        ci.URL,
			APIKey:     ci.APIKey,
			Categories: ci.Categories,
			Enabled:    ci.Enabled,
			Source:     "ui",
		})
	}

	isOn := func(idx IndexerConfig) bool {
		if req.OnlyIndexer != "" {
			return req.OnlyIndexer == idx.ID
		}
		if req.Enabled != nil {
			if v, ok := req.Enabled[idx.ID]; ok {
				return v
			}
		}
		return idx.Enabled
	}

	type job struct {
		id   string
		name string
		fn   func(context.Context) ([]Release, error)
	}
	var jobs []job
	for _, idx := range candidates {
		idx := idx
		if !isOn(idx) {
			continue
		}
		if req.OnlyIndexer == "" && !idx.MatchesKind(req.Kind) {
			continue
		}
		if idx.RequireIMDb && normalizeIMDBID(req.IMDbID) == "" {
			continue
		}
		if q == "" && req.IMDbID == "" {
			continue
		}
		name := strings.TrimSpace(idx.Name)
		if name == "" {
			name = idx.ID
		}
		jobs = append(jobs, job{
			id:   idx.ID,
			name: name,
			fn: func(ctx context.Context) ([]Release, error) {
				return c.SearchIndexer(ctx, idx, q, req.Kind, req.IMDbID, req.Season, req.Episode)
			},
		})
	}

	cb := c.getBreaker()
	var mu sync.Mutex
	var rawAll []Release
	sources := make([]IndexerQuerySummary, len(jobs))
	var wg sync.WaitGroup

	for i, j := range jobs {
		wg.Add(1)
		go func(idx int, jb job) {
			defer wg.Done()
			if allowed, until := cb.Allow(jb.id); !allowed {
				mu.Lock()
				sources[idx] = IndexerQuerySummary{
					Indexer: jb.name,
					Error:   fmt.Sprintf("circuit open until %s", until.UTC().Format(time.RFC3339)),
				}
				mu.Unlock()
				return
			}
			jctx, cancel := context.WithTimeout(ctx, 4500*time.Millisecond)
			defer cancel()
			rels, err := jb.fn(jctx)
			sum := IndexerQuerySummary{Indexer: jb.name, Count: len(rels)}
			if err != nil {
				cb.RecordFailure(jb.id, err)
				sum.Error = err.Error()
			} else {
				cb.RecordSuccess(jb.id)
			}
			mu.Lock()
			sources[idx] = sum
			rawAll = append(rawAll, rels...)
			mu.Unlock()
		}(i, j)
	}
	wg.Wait()

	// Deduplicate by InfoHash (falling back to normalized title)
	byKey := make(map[string]*Release, len(rawAll))
	order := make([]string, 0, len(rawAll))
	for _, r := range rawAll {
		if r.InfoHash == "" {
			r.InfoHash = ExtractHash(r.DownloadURL)
		}
		key := r.InfoHash
		if key == "" {
			key = "title:" + strings.ToLower(strings.TrimSpace(r.Title))
		}
		if cur, exists := byKey[key]; exists {
			if r.Seeders > cur.Seeders {
				cur.Seeders = r.Seeders
			}
			if r.Leechers > cur.Leechers {
				cur.Leechers = r.Leechers
			}
			if r.SizeBytes > cur.SizeBytes {
				cur.SizeBytes = r.SizeBytes
				if r.SizeHuman != "" {
					cur.SizeHuman = r.SizeHuman
				}
			}
			if r.Trusted {
				cur.Trusted = true
			}
			if !containsStr(cur.Indexers, r.Indexer) {
				cur.Indexers = append(cur.Indexers, r.Indexer)
			}
		} else {
			cp := r
			cp.Indexers = []string{r.Indexer}
			byKey[key] = &cp
			order = append(order, key)
		}
	}

	mustContain := req.MustContain
	mustNotContain := req.MustNotContain
	if req.SearchPrefs != nil {
		if len(req.SearchPrefs.MustContain) > 0 {
			mustContain = append(append([]string(nil), req.SearchPrefs.MustContain...), mustContain...)
		}
		if len(req.SearchPrefs.MustNotContain) > 0 {
			mustNotContain = append(append([]string(nil), req.SearchPrefs.MustNotContain...), mustNotContain...)
		}
	}

	out := make([]Release, 0, len(order))
	for _, k := range order {
		r := *byKey[k]
		blocked := req.Blocked != nil && r.InfoHash != "" && req.Blocked[r.InfoHash]
		ev := scoring.EvaluateWithRules(r.Title, r.Trusted, r.Seeders, blocked, req.Scoring, req.Profile, mustContain, mustNotContain)
		r.Score = ev.Score
		r.MatchedFormats = ev.Matched
		r.Rejected = ev.Rejected
		r.RejectReason = ev.RejectReason
		if !r.Rejected {
			reason, delta := checkReleaseRelevance(r.Title, req)
			if reason != "" {
				r.Rejected = true
				r.RejectReason = reason
			} else if delta != 0 {
				r.Score += delta
			}
			if !r.Rejected && req.Kind == "movie" && req.SearchPrefs != nil && req.SearchPrefs.MovieMaxGB > 0 && r.SizeBytes > int64(req.SearchPrefs.MovieMaxGB)*(1<<30) {
				r.Rejected = true
				r.RejectReason = fmt.Sprintf("exceeds max movie size (%d GB)", req.SearchPrefs.MovieMaxGB)
			}
			if !r.Rejected {
				if szDelta, szLabel := episodeSizeScoreDeltaWithPrefs(r.SizeBytes, req.Kind, req.SearchPrefs); szDelta != 0 {
					r.Score += szDelta
					r.MatchedFormats = append(r.MatchedFormats, szLabel)
				}
			}
		}
		out = append(out, r)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Rejected != out[j].Rejected {
			return !out[i].Rejected
		}
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Seeders > out[j].Seeders
	})

	return MultiSearchResponse{
		Query:    q,
		Kind:     req.Kind,
		Releases: out,
		Sources:  sources,
	}
}

// TestConfiguredIndexers probes every supplied IndexerConfig in parallel and
// updates circuit-breaker health accordingly.
func (c *Client) TestConfiguredIndexers(ctx context.Context, list []IndexerConfig) []IndexerHealth {
	out := make([]IndexerHealth, len(list))
	cb := c.getBreaker()
	var wg sync.WaitGroup
	for i, cfg := range list {
		wg.Add(1)
		go func(idx int, ic IndexerConfig) {
			defer wg.Done()
			start := time.Now()
			pctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			err := c.TestIndexer(pctx, ic)
			h := IndexerHealth{
				ID:         ic.ID,
				Name:       ic.Name,
				Type:       ic.Type,
				Categories: ic.Categories,
				Enabled:    ic.Enabled,
				OK:         err == nil,
				LatencyMS:  time.Since(start).Milliseconds(),
			}
			if err != nil {
				cb.RecordFailure(ic.ID, err)
				h.Error = err.Error()
			} else {
				cb.RecordSuccess(ic.ID)
			}
			out[idx] = h
		}(i, cfg)
	}
	wg.Wait()
	return out
}

// RedactURLSecrets scrubs sensitive query parameters (apikey, passkey, key,
// token) from u so tracker credentials are never leaked in error strings or logs.
func RedactURLSecrets(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.RawQuery == "" {
		return rawURL
	}
	q := parsed.Query()
	changed := false
	for key := range q {
		switch strings.ToLower(key) {
		case "apikey", "api_key", "passkey", "key", "token", "secret":
			q.Set(key, "REDACTED")
			changed = true
		}
	}
	if !changed {
		return rawURL
	}
	parsed.RawQuery = q.Encode()
	return parsed.String()
}

func (c *Client) getBytes(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Flintarr/1.0")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request %s: %s", RedactURLSecrets(u), strings.ReplaceAll(err.Error(), u, RedactURLSecrets(u)))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, RedactURLSecrets(u))
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

func containsStr(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// checkReleaseRelevance rejects obvious episode, season, batch-pack, or movie-year
// mismatches so auto-grab and interactive search rank only matching releases as eligible.
// Later-year movie re-releases (Encore, Remastered, Anniversary, IMAX, etc.) are allowed
// with a small score penalty so original-year releases still rank slightly ahead.
func checkReleaseRelevance(title string, req MultiSearchRequest) (string, int) {
	if req.Episode > 0 {
		if reBatch.MatchString(title) {
			return "batch pack (single episode requested)", 0
		}
		if m := reRelSxxEx.FindStringSubmatch(title); len(m) == 3 {
			s, _ := strconv.Atoi(m[1])
			e, _ := strconv.Atoi(m[2])
			if req.Season > 0 && s != req.Season {
				return fmt.Sprintf("wrong season (S%02d != S%02d)", s, req.Season), 0
			}
			if e != req.Episode {
				return fmt.Sprintf("wrong episode (E%02d != E%02d)", e, req.Episode), 0
			}
		} else if m := reRelDashE.FindStringSubmatch(title); len(m) == 2 {
			e, _ := strconv.Atoi(m[1])
			if e != req.Episode {
				return fmt.Sprintf("wrong episode (E%02d != E%02d)", e, req.Episode), 0
			}
		}
	}

	if req.Kind == "movie" {
		targetYear := req.Year
		if targetYear == 0 {
			if m := reRelYear.FindAllString(req.Query, -1); len(m) > 0 {
				targetYear, _ = strconv.Atoi(m[len(m)-1])
			}
		}
		if targetYear > 0 {
			found := reRelYear.FindAllString(title, -1)
			if len(found) > 0 {
				matched := false
				laterYear := false
				first := 0
				for _, ys := range found {
					y, _ := strconv.Atoi(ys)
					if first == 0 {
						first = y
					}
					if y >= targetYear-1 && y <= targetYear+1 {
						matched = true
						break
					}
					if y > targetYear+1 {
						laterYear = true
					}
				}
				if !matched {
					if laterYear && reReRelease.MatchString(title) {
						return "", -15
					}
					return fmt.Sprintf("wrong year (%d != %d)", first, targetYear), 0
				}
			}
		}
	}
	return "", 0
}

// episodeSizeScoreDelta nudges TV and anime episode ranking toward compact
// <=1 GiB 1080p encodes (e.g. x265/HEVC) over bloated 3+ GiB H.264 rips,
// without hard-rejecting oversized releases when nothing smaller exists.
func episodeSizeScoreDelta(sizeBytes int64, kind string) (int, string) {
	return episodeSizeScoreDeltaWithPrefs(sizeBytes, kind, nil)
}

func episodeSizeScoreDeltaWithPrefs(sizeBytes int64, kind string, prefs *state.SearchPreferences) (int, string) {
	if kind == "movie" || sizeBytes <= 0 {
		return 0, ""
	}
	minMB := int64(100)
	compactMB := int64(1024)
	largeMB := int64(1536)
	bloatedMB := int64(2560)
	if prefs != nil {
		if prefs.EpisodeMinMB > 0 {
			minMB = int64(prefs.EpisodeMinMB)
		}
		if prefs.EpisodeCompactMB > 0 {
			compactMB = int64(prefs.EpisodeCompactMB)
		}
		if prefs.EpisodeLargeMB > 0 {
			largeMB = int64(prefs.EpisodeLargeMB)
		}
		if prefs.EpisodeBloatedMB > 0 {
			bloatedMB = int64(prefs.EpisodeBloatedMB)
		}
	}
	minCompact := minMB << 20
	maxCompact := compactMB << 20
	largeEp := largeMB << 20
	bloatedEp := bloatedMB << 20
	switch {
	case sizeBytes >= minCompact && sizeBytes <= maxCompact:
		return 45, fmt.Sprintf("Compact <=%dMB (+45)", compactMB)
	case bloatedMB > 0 && sizeBytes > bloatedEp:
		return -80, fmt.Sprintf("Oversized >%dMB (-80)", bloatedMB)
	case largeMB > 0 && sizeBytes > largeEp:
		return -45, fmt.Sprintf("Large >%dMB (-45)", largeMB)
	default:
		return 0, ""
	}
}
