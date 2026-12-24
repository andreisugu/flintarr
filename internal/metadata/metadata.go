package metadata

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andreisugu/flintarr/internal/scanner"
	"github.com/andreisugu/flintarr/internal/watchlist"
)

type Episode struct {
	Season         int    `json:"season"`
	Number         int    `json:"number"`
	AbsoluteNumber int    `json:"absolute_number,omitempty"`
	Title          string `json:"title,omitempty"`
	AirTime        string `json:"air_time,omitempty"` // RFC3339 UTC
	AirDate        string `json:"air_date,omitempty"` // YYYY-MM-DD
	Runtime        int    `json:"runtime,omitempty"`
}

type SeasonMeta struct {
	Number       int    `json:"number"`
	Name         string `json:"name,omitempty"`
	EpisodeCount int    `json:"episode_count,omitempty"`
	Status       string `json:"status,omitempty"`
	AirDate      string `json:"air_date,omitempty"`
	AniListID    int    `json:"anilist_id,omitempty"`
}

type NewSeasonAlert struct {
	DetectedSeason int    `json:"detected_season"`
	SeasonTitle    string `json:"season_title,omitempty"`
	Status         string `json:"status,omitempty"`
}

type XEMEntry struct {
	TVDBSeason   int `json:"tvdb_season"`
	TVDBEpisode  int `json:"tvdb_episode"`
	SceneSeason  int `json:"scene_season"`
	SceneEpisode int `json:"scene_episode"`
	Absolute     int `json:"absolute"`
}

type SeriesMeta struct {
	SeriesID         string                 `json:"series_id"`
	Title            string                 `json:"title"`
	Kind             watchlist.Kind         `json:"kind"`
	Status           string                 `json:"status,omitempty"` // airing | continuing | ended | upcoming
	PosterURL        string                 `json:"poster_url,omitempty"`
	BannerURL        string                 `json:"banner_url,omitempty"`
	Overview         string                 `json:"overview,omitempty"`
	Network          string                 `json:"network,omitempty"`
	Year             int                    `json:"year,omitempty"`
	AniListID        int                    `json:"anilist_id,omitempty"`
	TVMazeID         int                    `json:"tvmaze_id,omitempty"`
	TVDBID           int                    `json:"tvdb_id,omitempty"`
	IMDbID           string                 `json:"imdb_id,omitempty"`
	RomajiTitle      string                 `json:"romaji_title,omitempty"`
	EnglishTitle     string                 `json:"english_title,omitempty"`
	SuggestedAliases []string               `json:"suggested_aliases,omitempty"`
	Seasons          []SeasonMeta           `json:"seasons,omitempty"`
	Episodes         []Episode              `json:"episodes,omitempty"`
	XEM              []XEMEntry             `json:"xem,omitempty"`
	NextEpisode      *Episode               `json:"next_episode,omitempty"`
	NewSeasonAlert   *NewSeasonAlert        `json:"new_season_alert,omitempty"`
	EndedAlert       bool                   `json:"ended_alert,omitempty"`
	Disk             scanner.SeriesDiskInfo `json:"disk"`
	UpdatedAt        time.Time              `json:"updated_at"`
}

type DiscoverItem struct {
	Title            string         `json:"title"`
	Subtitle         string         `json:"subtitle,omitempty"`
	Kind             watchlist.Kind `json:"kind"`
	PosterURL        string         `json:"poster_url,omitempty"`
	Year             int            `json:"year,omitempty"`
	Status           string         `json:"status,omitempty"`
	Episodes         int            `json:"episodes,omitempty"`
	ActiveSeason     int            `json:"active_season"`
	AniListID        int            `json:"anilist_id,omitempty"`
	TVMazeID         int            `json:"tvmaze_id,omitempty"`
	IMDbID           string         `json:"imdb_id,omitempty"`
	SuggestedAliases []string       `json:"suggested_aliases,omitempty"`
	Overview         string         `json:"overview,omitempty"`
}

type CacheSnapshot struct {
	RefreshedAt time.Time              `json:"refreshed_at"`
	Series      map[string]*SeriesMeta `json:"series"`
}

type Manager struct {
	cachePath      string
	mediaMountRoot string
	http           *http.Client

	mu          sync.RWMutex
	refreshedAt time.Time
	refreshing  bool
	series      map[string]*SeriesMeta

	aniMu   sync.Mutex
	lastAni time.Time

	browseMu    sync.Mutex
	browseCache map[string]browseCacheEntry
}

type browseCacheEntry struct {
	FetchedAt time.Time
	Items     []DiscoverItem
}

var reHTMLTags = regexp.MustCompile(`<[^>]*>`)

func NewManager(cachePath, mediaMountRoot string) *Manager {
	m := &Manager{
		cachePath:      cachePath,
		mediaMountRoot: mediaMountRoot,
		http:           &http.Client{Timeout: 15 * time.Second},
		series:         make(map[string]*SeriesMeta),
	}
	_ = m.loadFromDisk()
	return m
}

func (m *Manager) loadFromDisk() error {
	raw, err := os.ReadFile(m.cachePath)
	if err != nil {
		return err
	}
	var snap CacheSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refreshedAt = snap.RefreshedAt
	if snap.Series != nil {
		m.series = snap.Series
	}
	return nil
}

func (m *Manager) saveToDisk() error {
	m.mu.RLock()
	snap := CacheSnapshot{
		RefreshedAt: m.refreshedAt,
		Series:      m.series,
	}
	raw, err := json.Marshal(snap)
	m.mu.RUnlock()
	if err != nil {
		return err
	}
	dir := filepath.Dir(m.cachePath)
	tmp, err := os.CreateTemp(dir, ".flintarr-cache-*.json")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	_ = tmp.Chmod(0o640)
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, m.cachePath)
}

func (m *Manager) Snapshot() (map[string]*SeriesMeta, time.Time, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cp := make(map[string]*SeriesMeta, len(m.series))
	for k, v := range m.series {
		cp[k] = v
	}
	return cp, m.refreshedAt, m.refreshing
}

func (m *Manager) Get(id string) (*SeriesMeta, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.series[id]
	return v, ok
}

func (m *Manager) Delete(id string) {
	m.mu.Lock()
	delete(m.series, id)
	m.mu.Unlock()
	_ = m.saveToDisk()
}

// RescanDisk scans all series directories OUTSIDE m.mu so API readers never block on sshfs I/O.
func (m *Manager) RescanDisk(wl watchlist.Watchlist) {
	all := wl.All()
	scanned := make(map[string]scanner.SeriesDiskInfo, len(all))
	for _, s := range all {
		sub := "Anime"
		if s.Kind == watchlist.KindShows {
			sub = "Shows"
		}
		scanned[s.ID] = scanner.ScanSeries(m.mediaMountRoot, sub, s.Folder)
	}
	m.mu.Lock()
	for _, s := range all {
		disk := scanned[s.ID]
		if existing, ok := m.series[s.ID]; ok {
			cp := *existing
			cp.Disk = disk
			m.series[s.ID] = &cp
		} else {
			m.series[s.ID] = &SeriesMeta{
				SeriesID: s.ID,
				Title:    s.Title,
				Kind:     s.Kind,
				Status:   s.Status,
				Disk:     disk,
			}
		}
	}
	m.mu.Unlock()
	_ = m.saveToDisk()
}

// RescanSeries performs a fast, targeted disk scan for a single series (used by torrent-done webhook).
func (m *Manager) RescanSeries(s watchlist.Series) {
	sub := "Anime"
	if s.Kind == watchlist.KindShows {
		sub = "Shows"
	}
	disk := scanner.ScanSeries(m.mediaMountRoot, sub, s.Folder)
	m.mu.Lock()
	if existing, ok := m.series[s.ID]; ok {
		cp := *existing
		cp.Disk = disk
		m.series[s.ID] = &cp
	} else {
		m.series[s.ID] = &SeriesMeta{
			SeriesID: s.ID,
			Title:    s.Title,
			Kind:     s.Kind,
			Status:   s.Status,
			Disk:     disk,
		}
	}
	m.mu.Unlock()
	_ = m.saveToDisk()
}

func (m *Manager) RefreshOne(ctx context.Context, s watchlist.Series) (*SeriesMeta, error) {
	meta, err := m.fetchSeriesMeta(ctx, s)
	if err != nil {
		sub := "Anime"
		if s.Kind == watchlist.KindShows {
			sub = "Shows"
		}
		disk := scanner.ScanSeries(m.mediaMountRoot, sub, s.Folder)
		m.mu.Lock()
		if cur, ok := m.series[s.ID]; ok {
			cp := *cur
			cp.Disk = disk
			m.series[s.ID] = &cp
			m.mu.Unlock()
			return &cp, err
		}
		fallback := &SeriesMeta{
			SeriesID: s.ID,
			Title:    s.Title,
			Kind:     s.Kind,
			Status:   s.Status,
			Disk:     disk,
		}
		m.series[s.ID] = fallback
		m.mu.Unlock()
		return fallback, err
	}
	m.mu.Lock()
	m.series[s.ID] = meta
	m.mu.Unlock()
	_ = m.saveToDisk()
	return meta, nil
}

func (m *Manager) RefreshAll(ctx context.Context, wl watchlist.Watchlist) error {
	m.mu.Lock()
	if m.refreshing {
		m.mu.Unlock()
		return nil
	}
	m.refreshing = true
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		m.refreshing = false
		m.refreshedAt = time.Now().UTC()
		m.mu.Unlock()
		_ = m.saveToDisk()
	}()

	all := wl.All()
	keep := make(map[string]bool, len(all))
	for _, s := range all {
		keep[s.ID] = true
	}

	for _, s := range all {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		meta, err := m.fetchSeriesMeta(ctx, s)
		if err == nil && meta != nil {
			m.mu.Lock()
			m.series[s.ID] = meta
			m.mu.Unlock()
		} else {
			sub := "Anime"
			if s.Kind == watchlist.KindShows {
				sub = "Shows"
			}
			disk := scanner.ScanSeries(m.mediaMountRoot, sub, s.Folder)
			m.mu.Lock()
			if cur, ok := m.series[s.ID]; ok {
				cp := *cur
				cp.Disk = disk
				m.series[s.ID] = &cp
			} else {
				m.series[s.ID] = &SeriesMeta{
					SeriesID: s.ID,
					Title:    s.Title,
					Kind:     s.Kind,
					Status:   s.Status,
					Disk:     disk,
				}
			}
			m.mu.Unlock()
		}
		delay := 150 * time.Millisecond
		if s.Kind == watchlist.KindAnime {
			delay = 300 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}

	m.mu.Lock()
	for id := range m.series {
		if !keep[id] {
			delete(m.series, id)
		}
	}
	m.mu.Unlock()
	return nil
}

func (m *Manager) fetchSeriesMeta(ctx context.Context, s watchlist.Series) (*SeriesMeta, error) {
	sub := "Anime"
	if s.Kind == watchlist.KindShows {
		sub = "Shows"
	}
	disk := scanner.ScanSeries(m.mediaMountRoot, sub, s.Folder)

	var meta *SeriesMeta
	var err error
	if s.Kind == watchlist.KindAnime {
		meta, err = m.fetchAnimeMeta(ctx, s)
	} else {
		meta, err = m.fetchShowMeta(ctx, s)
	}
	if err != nil {
		return nil, err
	}
	meta.SeriesID = s.ID
	meta.Title = s.Title
	meta.Kind = s.Kind
	meta.Disk = disk
	meta.UpdatedAt = time.Now().UTC()

	now := time.Now().UTC()
	var next *Episode
	for i := range meta.Episodes {
		ep := meta.Episodes[i]
		if ep.AirTime == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, ep.AirTime)
		if err != nil {
			continue
		}
		if t.After(now.Add(-2 * time.Hour)) {
			if next == nil {
				cp := ep
				next = &cp
			} else {
				nt, _ := time.Parse(time.RFC3339, next.AirTime)
				if t.Before(nt) {
					cp := ep
					next = &cp
				}
			}
		}
	}
	meta.NextEpisode = next

	if s.Monitored && meta.Status == "ended" {
		meta.EndedAlert = true
	}
	return meta, nil
}

// --- AniList GraphQL ---

type aniListMedia struct {
	ID    int `json:"id"`
	Title struct {
		Romaji  string `json:"romaji"`
		English string `json:"english"`
	} `json:"title"`
	Synonyms    []string `json:"synonyms"`
	Format      string   `json:"format"`
	Status      string   `json:"status"`
	Episodes    int      `json:"episodes"`
	Duration    int      `json:"duration"`
	SeasonYear  int      `json:"seasonYear"`
	Description string   `json:"description"`
	CoverImage  struct {
		Large string `json:"large"`
	} `json:"coverImage"`
	BannerImage string `json:"bannerImage"`
	StartDate   struct {
		Year  int `json:"year"`
		Month int `json:"month"`
		Day   int `json:"day"`
	} `json:"startDate"`
	NextAiringEpisode *struct {
		Episode  int   `json:"episode"`
		AiringAt int64 `json:"airingAt"`
	} `json:"nextAiringEpisode"`
	AiringSchedule struct {
		Nodes []struct {
			Episode  int   `json:"episode"`
			AiringAt int64 `json:"airingAt"`
		} `json:"nodes"`
	} `json:"airingSchedule"`
	Relations struct {
		Edges []struct {
			RelationType string `json:"relationType"`
			Node         struct {
				ID     int    `json:"id"`
				Type   string `json:"type"`
				Format string `json:"format"`
				Status string `json:"status"`
				Title  struct {
					Romaji  string `json:"romaji"`
					English string `json:"english"`
				} `json:"title"`
			} `json:"node"`
		} `json:"edges"`
	} `json:"relations"`
}

const aniListQueryBySearch = `
query ($search: String, $id: Int) {
  Media(search: $search, id: $id, type: ANIME, sort: [POPULARITY_DESC]) {
    id
    title { romaji english }
    synonyms
    format
    status
    episodes
    duration
    seasonYear
    description(asHtml: false)
    coverImage { large }
    bannerImage
    startDate { year month day }
    nextAiringEpisode { episode airingAt }
    airingSchedule(perPage: 50) { nodes { episode airingAt } }
    relations {
      edges {
        relationType
        node { id type format status title { romaji english } }
      }
    }
  }
}`

func (m *Manager) doAniList(ctx context.Context, payload []byte) (*http.Response, error) {
	for attempt := 0; attempt < 2; attempt++ {
		// Enforce <= 28 req/min globally across AniList calls to avoid HTTP 429 bursts
		m.aniMu.Lock()
		wait := time.Until(m.lastAni.Add(2150 * time.Millisecond))
		if wait > 0 {
			m.aniMu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
			m.aniMu.Lock()
		}
		m.lastAni = time.Now()
		m.aniMu.Unlock()

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://graphql.anilist.co", bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "Flintarr/1.0")
		resp, err := m.http.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt == 0 {
			ra, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
			resp.Body.Close()
			if ra <= 0 || ra > 15 {
				ra = 5
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(ra) * time.Second):
			}
			continue
		}
		return resp, nil
	}
	return nil, fmt.Errorf("anilist rate-limited (HTTP 429)")
}

func (m *Manager) queryAniListSingle(ctx context.Context, search string, id int) (*aniListMedia, error) {
	vars := map[string]any{}
	if id > 0 {
		vars["id"] = id
	} else {
		vars["search"] = search
	}
	payload, _ := json.Marshal(map[string]any{
		"query":     aniListQueryBySearch,
		"variables": vars,
	})
	resp, err := m.doAniList(ctx, payload)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("anilist HTTP %d", resp.StatusCode)
	}
	var out struct {
		Data struct {
			Media *aniListMedia `json:"Media"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if out.Data.Media == nil {
		return nil, fmt.Errorf("anilist no match for %q", search)
	}
	return out.Data.Media, nil
}

func (m *Manager) fetchAnimeMeta(ctx context.Context, s watchlist.Series) (*SeriesMeta, error) {
	query := s.Title
	if idx := strings.Index(query, " ("); idx > 0 {
		query = strings.TrimSpace(query[:idx])
	}
	root, err := m.queryAniListSingle(ctx, query, s.AniListID)
	if err != nil && len(s.AlternateNames) > 0 {
		root, err = m.queryAniListSingle(ctx, s.AlternateNames[0], 0)
	}
	if err != nil {
		return nil, err
	}

	chain := []*aniListMedia{root}
	seen := map[int]bool{root.ID: true}
	cur := root
	maxHops := 5
	if !s.Monitored || s.Status == "ended" {
		maxHops = 1
	}
	for hop := 0; hop < maxHops; hop++ {
		nextID := 0
		for _, edge := range cur.Relations.Edges {
			if edge.RelationType != "SEQUEL" || edge.Node.Type != "ANIME" {
				continue
			}
			if edge.Node.Format != "TV" && edge.Node.Format != "ONA" {
				continue
			}
			if seen[edge.Node.ID] {
				continue
			}
			nextID = edge.Node.ID
			break
		}
		if nextID == 0 {
			break
		}
		seen[nextID] = true
		nxt, err := m.queryAniListSingle(ctx, "", nextID)
		if err != nil {
			break
		}
		chain = append(chain, nxt)
		cur = nxt
	}

	latest := chain[len(chain)-1]
	overallStatus := "continuing"
	switch latest.Status {
	case "RELEASING":
		overallStatus = "airing"
	case "NOT_YET_RELEASED":
		overallStatus = "upcoming"
	case "FINISHED":
		if s.Status == "ended" {
			overallStatus = "ended"
		} else {
			overallStatus = "continuing"
		}
	}

	meta := &SeriesMeta{
		AniListID:        root.ID,
		PosterURL:        root.CoverImage.Large,
		BannerURL:        root.BannerImage,
		Overview:         cleanHTML(root.Description),
		Year:             root.SeasonYear,
		Status:           overallStatus,
		RomajiTitle:      root.Title.Romaji,
		EnglishTitle:     root.Title.English,
		SuggestedAliases: collectAliases(s.Title, root.Title.Romaji, root.Title.English, root.Synonyms),
	}

	for idx, node := range chain {
		sNum := idx + 1
		ad := ""
		if node.StartDate.Year > 0 {
			mo, dy := node.StartDate.Month, node.StartDate.Day
			if mo == 0 {
				mo = 1
			}
			if dy == 0 {
				dy = 1
			}
			ad = fmt.Sprintf("%04d-%02d-%02d", node.StartDate.Year, mo, dy)
		}
		name := node.Title.English
		if name == "" {
			name = node.Title.Romaji
		}
		meta.Seasons = append(meta.Seasons, SeasonMeta{
			Number:       sNum,
			Name:         name,
			EpisodeCount: node.Episodes,
			Status:       strings.ToLower(node.Status),
			AirDate:      ad,
			AniListID:    node.ID,
		})
		for _, a := range node.AiringSchedule.Nodes {
			t := time.Unix(a.AiringAt, 0).UTC()
			meta.Episodes = append(meta.Episodes, Episode{
				Season:  sNum,
				Number:  a.Episode,
				Title:   fmt.Sprintf("Episode %d", a.Episode),
				AirTime: t.Format(time.RFC3339),
				AirDate: t.Format("2006-01-02"),
				Runtime: node.Duration,
			})
		}
	}

	if len(chain) > s.ActiveSeason && s.IsSeasonMonitored(len(chain)) && (latest.Status == "RELEASING" || latest.Status == "NOT_YET_RELEASED") {
		stitle := latest.Title.English
		if stitle == "" {
			stitle = latest.Title.Romaji
		}
		meta.NewSeasonAlert = &NewSeasonAlert{
			DetectedSeason: len(chain),
			SeasonTitle:    stitle,
			Status:         strings.ToLower(latest.Status),
		}
	}

	if tvMeta, err := m.fetchTVMazeShow(ctx, s.Title, s.TVMazeID); err == nil && tvMeta != nil && len(tvMeta.Episodes) > 0 {
		meta.TVMazeID = tvMeta.TVMazeID
		meta.TVDBID = tvMeta.TVDBID
		meta.IMDbID = tvMeta.IMDbID
		meta.Network = tvMeta.Network
		if tvMeta.TVDBID > 0 {
			if xem, xerr := m.fetchTheXEM(ctx, tvMeta.TVDBID); xerr == nil && len(xem) > 0 {
				meta.XEM = xem
			}
		}
		aniAir := map[string]Episode{}
		for _, ep := range meta.Episodes {
			aniAir[fmt.Sprintf("%d:%d", ep.Season, ep.Number)] = ep
		}
		merged := make([]Episode, 0, len(tvMeta.Episodes))
		seenEp := map[string]bool{}
		for _, ep := range tvMeta.Episodes {
			key := fmt.Sprintf("%d:%d", ep.Season, ep.Number)
			seenEp[key] = true
			if ae, ok := aniAir[key]; ok && ae.AirTime != "" {
				ep.AirTime = ae.AirTime
				ep.AirDate = ae.AirDate
			}
			merged = append(merged, ep)
		}
		for _, ae := range meta.Episodes {
			key := fmt.Sprintf("%d:%d", ae.Season, ae.Number)
			if !seenEp[key] {
				merged = append(merged, ae)
			}
		}
		meta.Episodes = merged
		if len(tvMeta.Seasons) > len(meta.Seasons) {
			meta.Seasons = tvMeta.Seasons
		}
	}

	return meta, nil
}

// --- TVMaze REST ---

type tvMazeShow struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Premiered string `json:"premiered"`
	Summary   string `json:"summary"`
	Externals struct {
		IMDb    string `json:"imdb"`
		TheTVDB int    `json:"thetvdb"`
	} `json:"externals"`
	Image *struct {
		Medium   string `json:"medium"`
		Original string `json:"original"`
	} `json:"image"`
	Network *struct {
		Name string `json:"name"`
	} `json:"network"`
	WebChannel *struct {
		Name string `json:"name"`
	} `json:"webChannel"`
	Embedded struct {
		Seasons []struct {
			Number       int    `json:"number"`
			Name         string `json:"name"`
			EpisodeOrder int    `json:"episodeOrder"`
			PremiereDate string `json:"premiereDate"`
		} `json:"seasons"`
		Episodes []struct {
			Season   int    `json:"season"`
			Number   int    `json:"number"`
			Name     string `json:"name"`
			Airdate  string `json:"airdate"`
			Airstamp string `json:"airstamp"`
			Runtime  int    `json:"runtime"`
		} `json:"episodes"`
	} `json:"_embedded"`
}

func (m *Manager) fetchTVMazeShow(ctx context.Context, title string, tvMazeID int) (*SeriesMeta, error) {
	var u string
	if tvMazeID > 0 {
		u = fmt.Sprintf("https://api.tvmaze.com/shows/%d?embed[]=episodes&embed[]=seasons", tvMazeID)
	} else {
		q := title
		if idx := strings.Index(q, " ("); idx > 0 {
			q = strings.TrimSpace(q[:idx])
		}
		u = fmt.Sprintf("https://api.tvmaze.com/singlesearch/shows?q=%s&embed[]=episodes&embed[]=seasons", url.QueryEscape(q))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Flintarr/1.0")
	resp, err := m.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tvmaze HTTP %d", resp.StatusCode)
	}
	var show tvMazeShow
	if err := json.NewDecoder(resp.Body).Decode(&show); err != nil {
		return nil, err
	}
	poster := ""
	if show.Image != nil {
		poster = show.Image.Medium
		if poster == "" {
			poster = show.Image.Original
		}
	}
	netName := ""
	if show.Network != nil && show.Network.Name != "" {
		netName = show.Network.Name
	} else if show.WebChannel != nil {
		netName = show.WebChannel.Name
	}
	st := "continuing"
	switch strings.ToLower(show.Status) {
	case "ended":
		st = "ended"
	case "running":
		st = "airing"
	case "in development", "to be determined":
		st = "upcoming"
	}
	year := 0
	if len(show.Premiered) >= 4 {
		fmt.Sscanf(show.Premiered[:4], "%d", &year)
	}
	meta := &SeriesMeta{
		TVMazeID:  show.ID,
		TVDBID:    show.Externals.TheTVDB,
		IMDbID:    show.Externals.IMDb,
		PosterURL: poster,
		Overview:  cleanHTML(show.Summary),
		Network:   netName,
		Year:      year,
		Status:    st,
	}
	for _, sn := range show.Embedded.Seasons {
		meta.Seasons = append(meta.Seasons, SeasonMeta{
			Number:       sn.Number,
			Name:         sn.Name,
			EpisodeCount: sn.EpisodeOrder,
			AirDate:      sn.PremiereDate,
		})
	}
	for _, ep := range show.Embedded.Episodes {
		if ep.Number <= 0 {
			continue
		}
		airTime := ep.Airstamp
		if airTime != "" {
			if t, err := time.Parse(time.RFC3339, airTime); err == nil {
				airTime = t.UTC().Format(time.RFC3339)
			}
		} else if ep.Airdate != "" {
			airTime = ep.Airdate + "T12:00:00Z"
		}
		meta.Episodes = append(meta.Episodes, Episode{
			Season:  ep.Season,
			Number:  ep.Number,
			Title:   ep.Name,
			AirTime: airTime,
			AirDate: ep.Airdate,
			Runtime: ep.Runtime,
		})
	}
	return meta, nil
}

func (m *Manager) fetchShowMeta(ctx context.Context, s watchlist.Series) (*SeriesMeta, error) {
	// TV shows always use FlexGet's dynamic `Season {{ series_season|pad(2) }}` path,
	// so they never need an active fallback season or a "Bump Season" banner.
	return m.fetchTVMazeShow(ctx, s.Title, s.TVMazeID)
}

// --- Live Discover (Add Show Search) ---

const aniListDiscoverQuery = `
query ($search: String) {
  Page(perPage: 10) {
    media(search: $search, type: ANIME, sort: [SEARCH_MATCH, POPULARITY_DESC]) {
      id
      title { romaji english }
      synonyms
      status
      episodes
      seasonYear
      description(asHtml: false)
      coverImage { large }
    }
  }
}`

func (m *Manager) Discover(ctx context.Context, kind watchlist.Kind, query string) ([]DiscoverItem, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil
	}
	if kind == watchlist.KindAnime {
		return m.discoverAnime(ctx, q)
	}
	return m.discoverShows(ctx, q)
}

func (m *Manager) discoverAnime(ctx context.Context, query string) ([]DiscoverItem, error) {
	payload, _ := json.Marshal(map[string]any{
		"query":     aniListDiscoverQuery,
		"variables": map[string]any{"search": query},
	})
	resp, err := m.doAniList(ctx, payload)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("anilist discover HTTP %d", resp.StatusCode)
	}
	var out struct {
		Data struct {
			Page struct {
				Media []aniListMedia `json:"media"`
			} `json:"Page"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	items := make([]DiscoverItem, 0, len(out.Data.Page.Media))
	for _, nd := range out.Data.Page.Media {
		title := nd.Title.English
		sub := nd.Title.Romaji
		if title == "" {
			title = nd.Title.Romaji
			sub = ""
		} else if strings.EqualFold(title, sub) {
			sub = ""
		}
		items = append(items, DiscoverItem{
			Title:            title,
			Subtitle:         sub,
			Kind:             watchlist.KindAnime,
			PosterURL:        nd.CoverImage.Large,
			Year:             nd.SeasonYear,
			Status:           strings.ToLower(nd.Status),
			Episodes:         nd.Episodes,
			ActiveSeason:     1,
			AniListID:        nd.ID,
			SuggestedAliases: collectAliases(title, nd.Title.Romaji, nd.Title.English, nd.Synonyms),
			Overview:         truncate(cleanHTML(nd.Description), 220),
		})
	}
	return items, nil
}

func (m *Manager) discoverShows(ctx context.Context, query string) ([]DiscoverItem, error) {
	u := "https://api.tvmaze.com/search/shows?q=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Flintarr/1.0")
	resp, err := m.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tvmaze discover HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	var results []struct {
		Show tvMazeShow `json:"show"`
	}
	if err := json.Unmarshal(body, &results); err != nil {
		return nil, err
	}
	items := make([]DiscoverItem, 0, len(results))
	for _, r := range results {
		sh := r.Show
		poster := ""
		if sh.Image != nil {
			poster = sh.Image.Medium
		}
		year := 0
		if len(sh.Premiered) >= 4 {
			fmt.Sscanf(sh.Premiered[:4], "%d", &year)
		}
		netName := ""
		if sh.Network != nil {
			netName = sh.Network.Name
		} else if sh.WebChannel != nil {
			netName = sh.WebChannel.Name
		}
		items = append(items, DiscoverItem{
			Title:        sh.Name,
			Subtitle:     netName,
			Kind:         watchlist.KindShows,
			PosterURL:    poster,
			Year:         year,
			Status:       strings.ToLower(sh.Status),
			ActiveSeason: 1,
			TVMazeID:     sh.ID,
			IMDbID:       sh.Externals.IMDb,
			Overview:     truncate(cleanHTML(sh.Summary), 220),
		})
	}
	return items, nil
}

// --- TheXEM Scene/Absolute Mapping ---

func (m *Manager) fetchTheXEM(ctx context.Context, tvdbID int) ([]XEMEntry, error) {
	u := fmt.Sprintf("https://thexem.info/map/all?id=%d&origin=tvdb", tvdbID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Flintarr/3.0")
	resp, err := m.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("thexem HTTP %d", resp.StatusCode)
	}
	var out struct {
		Result string `json:"result"`
		Data   []struct {
			TVDB struct {
				Season   int `json:"season"`
				Episode  int `json:"episode"`
				Absolute int `json:"absolute"`
			} `json:"tvdb"`
			Scene struct {
				Season   int `json:"season"`
				Episode  int `json:"episode"`
				Absolute int `json:"absolute"`
			} `json:"scene"`
			AniDB struct {
				Absolute int `json:"absolute"`
			} `json:"anidb"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if out.Result != "success" {
		return nil, nil
	}
	entries := make([]XEMEntry, 0, len(out.Data))
	for _, row := range out.Data {
		abs := row.Scene.Absolute
		if abs == 0 {
			abs = row.AniDB.Absolute
		}
		if abs == 0 {
			abs = row.TVDB.Absolute
		}
		if row.TVDB.Season <= 0 && row.Scene.Season <= 0 {
			continue
		}
		entries = append(entries, XEMEntry{
			TVDBSeason:   row.TVDB.Season,
			TVDBEpisode:  row.TVDB.Episode,
			SceneSeason:  row.Scene.Season,
			SceneEpisode: row.Scene.Episode,
			Absolute:     abs,
		})
	}
	return entries, nil
}

// --- Mini-Seerr Browse Discover Feeds (30m in-memory cache) ---

const aniListBrowseQuery = `
query ($status: MediaStatus, $sort: [MediaSort]) {
  Page(perPage: 20) {
    media(type: ANIME, status: $status, sort: $sort, isAdult: false) {
      id
      title { romaji english }
      synonyms
      status
      episodes
      seasonYear
      averageScore
      description(asHtml: false)
      coverImage { large }
      nextAiringEpisode { episode airingAt }
    }
  }
}`

func (m *Manager) BrowseDiscover(ctx context.Context, tab string) ([]DiscoverItem, error) {
	m.browseMu.Lock()
	if m.browseCache == nil {
		m.browseCache = make(map[string]browseCacheEntry)
	}
	if ce, ok := m.browseCache[tab]; ok && time.Since(ce.FetchedAt) < 30*time.Minute {
		items := ce.Items
		m.browseMu.Unlock()
		return items, nil
	}
	m.browseMu.Unlock()

	var items []DiscoverItem
	var err error
	switch tab {
	case "anime_airing":
		items, err = m.browseAniList(ctx, "RELEASING", []string{"POPULARITY_DESC"})
	case "anime_upcoming":
		items, err = m.browseAniList(ctx, "NOT_YET_RELEASED", []string{"POPULARITY_DESC"})
	case "anime_trending":
		items, err = m.browseAniList(ctx, "", []string{"TRENDING_DESC"})
	case "tv_popular":
		items, err = m.browseTVMazePopular(ctx)
	default:
		return nil, fmt.Errorf("unknown discover tab %q", tab)
	}
	if err != nil {
		return nil, err
	}
	m.browseMu.Lock()
	m.browseCache[tab] = browseCacheEntry{FetchedAt: time.Now(), Items: items}
	m.browseMu.Unlock()
	return items, nil
}

func (m *Manager) browseAniList(ctx context.Context, status string, sortBy []string) ([]DiscoverItem, error) {
	vars := map[string]any{"sort": sortBy}
	if status != "" {
		vars["status"] = status
	}
	payload, _ := json.Marshal(map[string]any{"query": aniListBrowseQuery, "variables": vars})
	resp, err := m.doAniList(ctx, payload)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("anilist browse HTTP %d", resp.StatusCode)
	}
	var out struct {
		Data struct {
			Page struct {
				Media []struct {
					aniListMedia
					AverageScore int `json:"averageScore"`
				} `json:"media"`
			} `json:"Page"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	items := make([]DiscoverItem, 0, len(out.Data.Page.Media))
	for _, nd := range out.Data.Page.Media {
		title := nd.Title.English
		sub := nd.Title.Romaji
		if title == "" {
			title = nd.Title.Romaji
			sub = ""
		} else if strings.EqualFold(title, sub) {
			sub = ""
		}
		if nd.AverageScore > 0 {
			scoreTag := fmt.Sprintf("★ %d%%", nd.AverageScore)
			if sub != "" {
				sub = scoreTag + " · " + sub
			} else {
				sub = scoreTag
			}
		}
		items = append(items, DiscoverItem{
			Title:            title,
			Subtitle:         sub,
			Kind:             watchlist.KindAnime,
			PosterURL:        nd.CoverImage.Large,
			Year:             nd.SeasonYear,
			Status:           strings.ToLower(nd.Status),
			Episodes:         nd.Episodes,
			ActiveSeason:     1,
			AniListID:        nd.ID,
			SuggestedAliases: collectAliases(title, nd.Title.Romaji, nd.Title.English, nd.Synonyms),
			Overview:         truncate(cleanHTML(nd.Description), 200),
		})
	}
	return items, nil
}

func (m *Manager) browseTVMazePopular(ctx context.Context) ([]DiscoverItem, error) {
	u := "https://api.tvmaze.com/schedule/web"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Flintarr/3.0")
	resp, err := m.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tvmaze schedule HTTP %d", resp.StatusCode)
	}
	var sched []struct {
		Embedded struct {
			Show struct {
				ID        int    `json:"id"`
				Name      string `json:"name"`
				Language  string `json:"language"`
				Status    string `json:"status"`
				Premiered string `json:"premiered"`
				Weight    int    `json:"weight"`
				Summary   string `json:"summary"`
				Externals struct {
					IMDb string `json:"imdb"`
				} `json:"externals"`
				Image *struct {
					Medium string `json:"medium"`
				} `json:"image"`
				WebChannel *struct {
					Name string `json:"name"`
				} `json:"webChannel"`
				Network *struct {
					Name string `json:"name"`
				} `json:"network"`
			} `json:"show"`
		} `json:"_embedded"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&sched); err != nil {
		return nil, err
	}
	seen := map[int]bool{}
	type scoredShow struct {
		weight int
		item   DiscoverItem
	}
	var ranked []scoredShow
	for _, row := range sched {
		sh := row.Embedded.Show
		if sh.ID == 0 || seen[sh.ID] || sh.Language != "English" || sh.Weight < 70 {
			continue
		}
		seen[sh.ID] = true
		poster := ""
		if sh.Image != nil {
			poster = sh.Image.Medium
		}
		year := 0
		if len(sh.Premiered) >= 4 {
			fmt.Sscanf(sh.Premiered[:4], "%d", &year)
		}
		net := ""
		if sh.WebChannel != nil && sh.WebChannel.Name != "" {
			net = sh.WebChannel.Name
		} else if sh.Network != nil {
			net = sh.Network.Name
		}
		ranked = append(ranked, scoredShow{
			weight: sh.Weight,
			item: DiscoverItem{
				Title:        sh.Name,
				Subtitle:     net,
				Kind:         watchlist.KindShows,
				PosterURL:    poster,
				Year:         year,
				Status:       strings.ToLower(sh.Status),
				ActiveSeason: 1,
				TVMazeID:     sh.ID,
				IMDbID:       sh.Externals.IMDb,
				Overview:     truncate(cleanHTML(sh.Summary), 200),
			},
		})
	}
	sort.Slice(ranked, func(i, j int) bool { return ranked[i].weight > ranked[j].weight })
	if len(ranked) > 24 {
		ranked = ranked[:24]
	}
	out := make([]DiscoverItem, len(ranked))
	for i, r := range ranked {
		out[i] = r.item
	}
	return out, nil
}

// --- iCalendar (.ics) Export ---

func BuildICS(wl watchlist.Watchlist, meta map[string]*SeriesMeta, now time.Time) string {
	from := now.AddDate(0, 0, -14)
	to := now.AddDate(0, 0, 90)
	type ev struct {
		uid     string
		start   time.Time
		end     time.Time
		summary string
		desc    string
	}
	var events []ev
	for _, s := range wl.All() {
		if !s.Monitored {
			continue
		}
		sm, ok := meta[s.ID]
		if !ok {
			continue
		}
		for _, ep := range sm.Episodes {
			if ep.AirTime == "" {
				continue
			}
			t, err := time.Parse(time.RFC3339, ep.AirTime)
			if err != nil || t.Before(from) || t.After(to) {
				continue
			}
			dur := time.Duration(ep.Runtime) * time.Minute
			if dur <= 0 {
				dur = 25 * time.Minute
			}
			summary := fmt.Sprintf("%s S%02dE%02d", s.Title, ep.Season, ep.Number)
			if ep.Title != "" && !strings.HasPrefix(ep.Title, "Episode ") {
				summary += " - " + ep.Title
			}
			events = append(events, ev{
				uid:     fmt.Sprintf("flintarr-%s-s%02de%02d@flintarr.local", s.ID, ep.Season, ep.Number),
				start:   t.UTC(),
				end:     t.UTC().Add(dur),
				summary: summary,
				desc:    fmt.Sprintf("Flintarr (%s) - %s", s.Kind, s.Title),
			})
		}
	}
	sort.Slice(events, func(i, j int) bool { return events[i].start.Before(events[j].start) })

	var b strings.Builder
	b.WriteString("BEGIN:VCALENDAR\r\n")
	b.WriteString("VERSION:2.0\r\n")
	b.WriteString("PRODID:-//Flintarr//Flintarr//EN\r\n")
	b.WriteString("X-WR-CALNAME:Flintarr Releases\r\n")
	for _, e := range events {
		b.WriteString("BEGIN:VEVENT\r\n")
		b.WriteString("UID:" + e.uid + "\r\n")
		b.WriteString("DTSTAMP:" + now.UTC().Format("20060102T150405Z") + "\r\n")
		b.WriteString("DTSTART:" + e.start.Format("20060102T150405Z") + "\r\n")
		b.WriteString("DTEND:" + e.end.Format("20060102T150405Z") + "\r\n")
		b.WriteString("SUMMARY:" + escapeICS(e.summary) + "\r\n")
		b.WriteString("DESCRIPTION:" + escapeICS(e.desc) + "\r\n")
		b.WriteString("END:VEVENT\r\n")
	}
	b.WriteString("END:VCALENDAR\r\n")
	return b.String()
}

func escapeICS(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, ";", "\\;")
	s = strings.ReplaceAll(s, ",", "\\,")
	s = strings.ReplaceAll(s, "\n", "\\n")
	return s
}

func cleanHTML(s string) string {
	s = reHTMLTags.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "&amp;", "&")
	s = strings.ReplaceAll(s, "&quot;", "\"")
	s = strings.ReplaceAll(s, "&#039;", "'")
	return strings.TrimSpace(s)
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

func collectAliases(primary, romaji, english string, synonyms []string) []string {
	seen := map[string]bool{strings.ToLower(strings.TrimSpace(primary)): true}
	var out []string
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" || len(v) < 3 {
			return
		}
		for _, r := range v {
			if r > 0x024F {
				return
			}
		}
		low := strings.ToLower(v)
		if seen[low] {
			return
		}
		seen[low] = true
		out = append(out, v)
	}
	add(romaji)
	add(english)
	for _, syn := range synonyms {
		if len(out) >= 4 {
			break
		}
		add(syn)
	}
	return out
}
