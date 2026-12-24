package state

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andreisugu/flintarr/internal/library"
	"github.com/andreisugu/flintarr/internal/lists"
)

type CustomFormat struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Pattern string `json:"pattern"` // regex matched against release title (or "TRUSTED")
	Score   int    `json:"score"`
	Enabled bool   `json:"enabled"`
}

type QualityProfile struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	TargetQuality  string         `json:"target_quality"` // "1080p" | "2160p" | "720p"
	UpgradeCutoff  string         `json:"upgrade_cutoff,omitempty"`
	MinSeeders     int            `json:"min_seeders"`
	MinScore       int            `json:"min_score"`
	MustContain    []string       `json:"must_contain,omitempty"`
	MustNotContain []string       `json:"must_not_contain,omitempty"`
	ScoreOverrides map[string]int `json:"score_overrides,omitempty"` // format_id -> override score
}

type SearchPreferences struct {
	EpisodeMinMB     int      `json:"episode_min_mb"`     // ignore tiny/broken rips below this (default 100)
	EpisodeCompactMB int      `json:"episode_compact_mb"` // sweet-spot bonus ceiling (default 1024)
	EpisodeLargeMB   int      `json:"episode_large_mb"`   // soft penalty threshold (default 1536)
	EpisodeBloatedMB int      `json:"episode_bloated_mb"` // strong penalty threshold (default 2560)
	MovieMaxGB       int      `json:"movie_max_gb"`       // 0 = unlimited
	MustContain      []string `json:"must_contain,omitempty"`
	MustNotContain   []string `json:"must_not_contain,omitempty"`
}

type NamingConfig struct {
	UseSeasonFolders    bool   `json:"use_season_folders"`
	SeasonFolderFormat  string `json:"season_folder_format"`
	EpisodeFormat       string `json:"episode_format"`
	IncludeEpisodeTitle bool   `json:"include_episode_title"`
	IncludeQualityTitle bool   `json:"include_quality_title"`
	MovieFolderFormat   string `json:"movie_folder_format"`
	MovieFileFormat     string `json:"movie_file_format"`
}

type UIPreferences struct {
	DefaultRoute      string   `json:"default_route"`       // "calendar" | "series" | "movies" | "discover" | "wanted" | "queue"
	CalendarWeekStart string   `json:"calendar_week_start"` // "monday" | "sunday"
	TimeFormat        string   `json:"time_format"`         // "24h" | "12h"
	EnabledLibraries  []string `json:"enabled_libraries"`   // ["movies", "book", "comic", "music"]
}

type DownloaderOverride struct {
	Enabled  bool   `json:"enabled"`
	Backend  string `json:"backend,omitempty"` // "transmission" | "qbittorrent" | "sabnzbd" | "nzbget"
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	URL      string `json:"url,omitempty"`
	User     string `json:"user,omitempty"`
	Pass     string `json:"pass,omitempty"`
	APIKey   string `json:"api_key,omitempty"`
	WebUIURL string `json:"web_ui_url,omitempty"`
}

type StorageOverride struct {
	Enabled         bool   `json:"enabled"`
	Mode            string `json:"mode,omitempty"` // "auto" | "local" | "webdav"
	UseHardlinks    bool   `json:"use_hardlinks"`
	WebDAVURL       string `json:"webdav_url,omitempty"`
	WebDAVUser      string `json:"webdav_user,omitempty"`
	WebDAVPass      string `json:"webdav_pass,omitempty"`
	WebDAVPrefix    string `json:"webdav_prefix,omitempty"`
	DownloadPathMap string `json:"download_path_map,omitempty"`
}

type GeneralOverrides struct {
	SubtitleLangs       string `json:"subtitle_langs,omitempty"`
	RescanWebhookURL    string `json:"rescan_webhook_url,omitempty"`
	WantedCooldownHours int    `json:"wanted_cooldown_hours,omitempty"`
}

type ScoringConfig struct {
	MinSeeders int            `json:"min_seeders"`
	MinScore   int            `json:"min_score"`
	Formats    []CustomFormat `json:"formats"`
}

type NotifySettings struct {
	Type       string `json:"type"` // "" | "ntfy" | "discord" | "webhook" | "apprise"
	URL        string `json:"url"`
	Secret     string `json:"secret,omitempty"`
	OnGrab     bool   `json:"on_grab"`
	OnComplete bool   `json:"on_complete"`
}

type BlocklistEntry struct {
	Hash     string    `json:"hash"`
	Title    string    `json:"title"`
	SeriesID string    `json:"series_id,omitempty"`
	Season   int       `json:"season,omitempty"`
	Episode  int       `json:"episode,omitempty"`
	Reason   string    `json:"reason,omitempty"`
	AddedAt  time.Time `json:"added_at"`
}

type WantedMovie struct {
	ID            string    `json:"id"`
	Title         string    `json:"title"`
	Year          int       `json:"year,omitempty"`
	IMDbID        string    `json:"imdb_id,omitempty"`
	PosterURL     string    `json:"poster_url,omitempty"`
	Rating        float64   `json:"rating,omitempty"`
	Notes         string    `json:"notes,omitempty"`
	Monitored     bool      `json:"monitored"`
	Quality       string    `json:"quality,omitempty"`
	ProfileID     string    `json:"profile_id,omitempty"`
	AniListID     int       `json:"anilist_id,omitempty"`
	Overview      string    `json:"overview,omitempty"`
	LastGrabbedAt time.Time `json:"last_grabbed_at,omitempty"`
	AddedAt       time.Time `json:"added_at"`
}

// UnmarshalJSON keeps state files written before Monitored existed backwards
// compatible: an entry without the field defaults to monitored, while an
// explicit false is preserved.
func (m *WantedMovie) UnmarshalJSON(raw []byte) error {
	type alias WantedMovie
	aux := struct {
		*alias
		Monitored *bool `json:"monitored"`
	}{
		alias: (*alias)(m),
	}
	if err := json.Unmarshal(raw, &aux); err != nil {
		return err
	}
	if aux.Monitored != nil {
		m.Monitored = *aux.Monitored
	} else {
		m.Monitored = true
	}
	return nil
}

type SubtitleHistoryEntry struct {
	ID          int       `json:"id"`
	Kind        string    `json:"kind"` // "episode" | "movie"
	TargetID    string    `json:"target_id"`
	Title       string    `json:"title"`
	Season      int       `json:"season,omitempty"`
	Episode     int       `json:"episode,omitempty"`
	Language    string    `json:"language"`
	Provider    string    `json:"provider"`
	SubPath     string    `json:"sub_path,omitempty"`
	Description string    `json:"description,omitempty"`
	Timestamp   time.Time `json:"timestamp"`
}

// CustomIndexer persists a user-supplied indexer (Torznab, RSS, or JSON
// endpoint). APIKey is stored at 0600 on disk and scrubbed to "[REDACTED]" in
// JSON backups.
type CustomIndexer struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Type       string   `json:"type,omitempty"` // "torznab" (default) | "rss"
	URL        string   `json:"url"`
	APIKey     string   `json:"api_key,omitempty"`
	Categories []string `json:"categories,omitempty"`
	Enabled    bool     `json:"enabled"`
}

type MediaServerConfig struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Type       string   `json:"type"` // "jellyfin" | "emby" | "plex"
	URL        string   `json:"url"`
	APIKey     string   `json:"api_key,omitempty"`
	SectionIDs []string `json:"section_ids,omitempty"`
	Enabled    bool     `json:"enabled"`
}

type RootFolder struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Label     string `json:"label,omitempty"`
	MediaType string `json:"media_type,omitempty"` // "" (any) | "anime" | "shows" | "movie" | "book" | "comic" | "music"
}

type Data struct {
	APIKey                string                   `json:"api_key,omitempty"`
	CompatIDs             map[string]int           `json:"compat_ids,omitempty"`
	NextCompatID          int                      `json:"next_compat_id,omitempty"`
	CompatTags            []string                 `json:"compat_tags,omitempty"`
	SubtitleHistory       []SubtitleHistoryEntry   `json:"subtitle_history,omitempty"`
	Indexers              map[string]bool          `json:"indexers"`
	CustomIndexers        []CustomIndexer          `json:"custom_indexers,omitempty"`
	Scoring               ScoringConfig            `json:"scoring"`
	Profiles              []QualityProfile         `json:"profiles"`
	Notify                NotifySettings           `json:"notify"`
	Blocklist             []BlocklistEntry         `json:"blocklist"`
	WantedMovies          []WantedMovie            `json:"wanted_movies"`
	MediaItems            []library.MediaItem      `json:"media_items,omitempty"`
	MediaServers          []MediaServerConfig      `json:"media_servers,omitempty"`
	RootFolders           []RootFolder             `json:"root_folders,omitempty"`
	ImportLists           []lists.ImportListConfig `json:"import_lists,omitempty"`
	SearchPrefs           SearchPreferences        `json:"search_prefs"`
	Naming                NamingConfig             `json:"naming"`
	UIPrefs               UIPreferences            `json:"ui_prefs"`
	Downloader            DownloaderOverride       `json:"downloader,omitempty"`
	Storage               StorageOverride          `json:"storage,omitempty"`
	General               GeneralOverrides         `json:"general,omitempty"`
	AutoCleanCompleted    bool                     `json:"auto_clean_completed"`
	AutoOrganizeCompleted bool                     `json:"auto_organize_completed"`
}

type Store struct {
	path string
	mu   sync.RWMutex
	data Data
}

func DefaultIndexers() map[string]bool {
	return map[string]bool{}
}

func DefaultScoring() ScoringConfig {
	return ScoringConfig{
		MinSeeders: 1,
		MinScore:   0,
		Formats: []CustomFormat{
			{ID: "cf-1080p", Name: "1080p", Pattern: `(?i)\b1080p\b`, Score: 100, Enabled: true},
			{ID: "cf-2160p", Name: "2160p / 4K", Pattern: `(?i)\b(2160p|4K|UHD)\b`, Score: 60, Enabled: true},
			{ID: "cf-720p", Name: "720p", Pattern: `(?i)\b720p\b`, Score: 25, Enabled: true},
			{ID: "cf-webdl", Name: "WEB-DL", Pattern: `(?i)\bWEB[- .]?DL\b`, Score: 40, Enabled: true},
			{ID: "cf-webrip", Name: "WEBRip", Pattern: `(?i)\bWEBRip\b`, Score: 20, Enabled: true},
			{ID: "cf-trusted", Name: "Trusted Uploader", Pattern: `TRUSTED`, Score: 30, Enabled: true},
			{ID: "cf-multisub", Name: "MultiSub / Dual Audio", Pattern: `(?i)(Multi[- ]?Sub|Dual[- ]?Audio)`, Score: 15, Enabled: true},
			{ID: "cf-hevc", Name: "HEVC / x265 / AV1", Pattern: `(?i)\b(HEVC|x265|H\.?265|AV1)\b`, Score: 55, Enabled: true},
			{ID: "cf-proper", Name: "PROPER / REPACK / v2", Pattern: `(?i)(\bPROPER\b|\bREPACK\b|\bv[2-9]\b)`, Score: 25, Enabled: true},
			{ID: "cf-480p", Name: "480p Penalty", Pattern: `(?i)\b480p\b`, Score: -150, Enabled: true},
			{ID: "cf-cam", Name: "CAM / TS / TeleSync", Pattern: `(?i)\b(CAM|HDCAM|TS|TELESYNC|TC)\b`, Score: -500, Enabled: true},
			{ID: "cf-noneng", Name: "Non-English Only", Pattern: `(?i)\b(VOSTFR|FRENCH|Castellano|BIG5)\b`, Score: -300, Enabled: true},
		},
	}
}

func DefaultProfiles() []QualityProfile {
	return []QualityProfile{
		{
			ID:            "anime-1080p",
			Name:          "Anime 1080p",
			TargetQuality: "1080p",
			MinSeeders:    1,
			MinScore:      0,
		},
		{
			ID:            "movie-1080p",
			Name:          "Movies 1080p (BluRay / WEB-DL)",
			TargetQuality: "1080p",
			MinSeeders:    1,
			MinScore:      0,
		},
		{
			ID:            "tv-1080p",
			Name:          "TV 1080p WEB-DL",
			TargetQuality: "1080p",
			MinSeeders:    1,
			MinScore:      0,
		},
		{
			ID:            "compact-hevc",
			Name:          "Compact 720p/1080p HEVC",
			TargetQuality: "720p",
			MinSeeders:    1,
			MinScore:      0,
			ScoreOverrides: map[string]int{
				"cf-hevc":  70,
				"cf-720p":  60,
				"cf-1080p": 80,
			},
		},
		{
			ID:            "uhd-4k",
			Name:          "4K UHD / 2160p",
			TargetQuality: "2160p",
			MinSeeders:    1,
			MinScore:      0,
			ScoreOverrides: map[string]int{
				"cf-2160p": 160,
				"cf-1080p": 60,
			},
		},
	}
}

func generateAPIKey() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%032x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func DefaultSearchPreferences() SearchPreferences {
	return SearchPreferences{
		EpisodeMinMB:     100,
		EpisodeCompactMB: 1024,
		EpisodeLargeMB:   1536,
		EpisodeBloatedMB: 2560,
		MovieMaxGB:       0,
		MustContain:      []string{},
		MustNotContain:   []string{},
	}
}

func DefaultNamingConfig() NamingConfig {
	return NamingConfig{
		UseSeasonFolders:    true,
		SeasonFolderFormat:  "Season {Season:00}",
		EpisodeFormat:       "{Series Title} - S{Season:00}E{Episode:00} - {Episode Title} {Quality Title}",
		IncludeEpisodeTitle: true,
		IncludeQualityTitle: true,
		MovieFolderFormat:   "{Movie Title} ({Year})",
		MovieFileFormat:     "{Movie Title} ({Year}) {Quality Title}",
	}
}

func DefaultUIPreferences() UIPreferences {
	return UIPreferences{
		DefaultRoute:      "calendar",
		CalendarWeekStart: "monday",
		TimeFormat:        "24h",
		EnabledLibraries:  []string{"movies", "book", "comic", "music"},
	}
}

func DefaultData() Data {
	return Data{
		APIKey:             generateAPIKey(),
		CompatIDs:          map[string]int{},
		NextCompatID:       1,
		CompatTags:         []string{},
		SubtitleHistory:    []SubtitleHistoryEntry{},
		Indexers:           DefaultIndexers(),
		CustomIndexers:     []CustomIndexer{},
		Scoring:            DefaultScoring(),
		Profiles:           DefaultProfiles(),
		Notify:             NotifySettings{OnGrab: true, OnComplete: true},
		Blocklist:          []BlocklistEntry{},
		WantedMovies:       []WantedMovie{},
		MediaItems:         []library.MediaItem{},
		MediaServers:       []MediaServerConfig{},
		RootFolders:        []RootFolder{},
		ImportLists:        []lists.ImportListConfig{},
		SearchPrefs:        DefaultSearchPreferences(),
		Naming:             DefaultNamingConfig(),
		UIPrefs:            DefaultUIPreferences(),
		Storage:            StorageOverride{UseHardlinks: true},
		AutoCleanCompleted: true,
	}
}

func NewStore(path string) *Store {
	s := &Store{
		path: path,
		data: DefaultData(),
	}
	if err := s.load(); err != nil {
		_ = s.saveLocked()
	} else if s.data.APIKey == "" {
		s.data.APIKey = generateAPIKey()
		_ = s.saveLocked()
	}
	return s
}

func (s *Store) load() error {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return err
	}
	var d Data
	if err := json.Unmarshal(raw, &d); err != nil {
		return err
	}
	if d.Indexers == nil {
		d.Indexers = DefaultIndexers()
	} else {
		for k, v := range DefaultIndexers() {
			if _, ok := d.Indexers[k]; !ok {
				d.Indexers[k] = v
			}
		}
	}
	if len(d.Scoring.Formats) == 0 {
		d.Scoring = DefaultScoring()
	}
	if len(d.Profiles) == 0 {
		d.Profiles = DefaultProfiles()
	}
	if d.Blocklist == nil {
		d.Blocklist = []BlocklistEntry{}
	}
	if d.WantedMovies == nil {
		d.WantedMovies = []WantedMovie{}
	}
	if d.MediaItems == nil {
		d.MediaItems = []library.MediaItem{}
	}
	if d.MediaServers == nil {
		d.MediaServers = []MediaServerConfig{}
	}
	if d.RootFolders == nil {
		d.RootFolders = []RootFolder{}
	}
	if d.ImportLists == nil {
		d.ImportLists = []lists.ImportListConfig{}
	}
	if d.SearchPrefs.EpisodeMinMB == 0 && d.SearchPrefs.EpisodeCompactMB == 0 && d.SearchPrefs.EpisodeLargeMB == 0 && d.SearchPrefs.EpisodeBloatedMB == 0 {
		def := DefaultSearchPreferences()
		d.SearchPrefs.EpisodeMinMB = def.EpisodeMinMB
		d.SearchPrefs.EpisodeCompactMB = def.EpisodeCompactMB
		d.SearchPrefs.EpisodeLargeMB = def.EpisodeLargeMB
		d.SearchPrefs.EpisodeBloatedMB = def.EpisodeBloatedMB
	}
	if d.SearchPrefs.MustContain == nil {
		d.SearchPrefs.MustContain = []string{}
	}
	if d.SearchPrefs.MustNotContain == nil {
		d.SearchPrefs.MustNotContain = []string{}
	}
	if d.Naming.EpisodeFormat == "" && d.Naming.MovieFileFormat == "" && d.Naming.SeasonFolderFormat == "" {
		d.Naming = DefaultNamingConfig()
	} else {
		def := DefaultNamingConfig()
		if d.Naming.SeasonFolderFormat == "" {
			d.Naming.SeasonFolderFormat = def.SeasonFolderFormat
		}
		if d.Naming.EpisodeFormat == "" {
			d.Naming.EpisodeFormat = def.EpisodeFormat
		}
		if d.Naming.MovieFolderFormat == "" {
			d.Naming.MovieFolderFormat = def.MovieFolderFormat
		}
		if d.Naming.MovieFileFormat == "" {
			d.Naming.MovieFileFormat = def.MovieFileFormat
		}
	}
	if d.UIPrefs.DefaultRoute == "" {
		d.UIPrefs.DefaultRoute = "calendar"
	}
	if d.UIPrefs.CalendarWeekStart == "" {
		d.UIPrefs.CalendarWeekStart = "monday"
	}
	if d.UIPrefs.TimeFormat == "" {
		d.UIPrefs.TimeFormat = "24h"
	}
	if d.UIPrefs.EnabledLibraries == nil {
		d.UIPrefs.EnabledLibraries = DefaultUIPreferences().EnabledLibraries
	}
	if d.CompatIDs == nil {
		d.CompatIDs = map[string]int{}
	}
	if d.NextCompatID <= 0 {
		maxID := 0
		for _, id := range d.CompatIDs {
			if id > maxID {
				maxID = id
			}
		}
		d.NextCompatID = maxID + 1
	}
	if d.CompatTags == nil {
		d.CompatTags = []string{}
	}
	if d.SubtitleHistory == nil {
		d.SubtitleHistory = []SubtitleHistoryEntry{}
	}
	if d.CustomIndexers == nil {
		d.CustomIndexers = []CustomIndexer{}
	}
	// One-way migration: lift legacy wanted movies into the unified library
	// without duplicating items that already exist as media items.
	existingMovies := make(map[string]bool, len(d.MediaItems))
	for _, item := range d.MediaItems {
		if item.Type == library.TypeMovie {
			existingMovies[item.ID] = true
		}
	}
	for _, wm := range d.WantedMovies {
		if existingMovies[wm.ID] {
			continue
		}
		item := library.MediaItem{
			ID:              wm.ID,
			Type:            library.TypeMovie,
			Title:           wm.Title,
			Year:            wm.Year,
			Folder:          library.Slug(library.TypeMovie, wm.Title, wm.Year),
			Monitored:       wm.Monitored,
			MinAvailability: "released",
			Quality:         wm.Quality,
			ProfileID:       wm.ProfileID,
			PosterURL:       wm.PosterURL,
			Overview:        wm.Overview,
			Rating:          wm.Rating,
			Notes:           wm.Notes,
			AddedAt:         wm.AddedAt,
			LastGrabbedAt:   wm.LastGrabbedAt,
		}
		if wm.IMDbID != "" || wm.AniListID != 0 {
			item.ExternalIDs = make(map[string]string)
			if wm.IMDbID != "" {
				item.ExternalIDs["imdb"] = wm.IMDbID
			}
			if wm.AniListID != 0 {
				item.ExternalIDs["anilist"] = strconv.Itoa(wm.AniListID)
			}
		}
		d.MediaItems = append(d.MediaItems, item)
		existingMovies[wm.ID] = true
	}
	s.mu.Lock()
	s.data = d
	s.mu.Unlock()
	return nil
}

const maxRollingStateBackups = 5

func (s *Store) rotateBackupLocked() {
	raw, err := os.ReadFile(s.path)
	if err != nil || len(raw) == 0 {
		return
	}
	for i := maxRollingStateBackups; i >= 2; i-- {
		src := fmt.Sprintf("%s.bak.%d", s.path, i-1)
		dst := fmt.Sprintf("%s.bak.%d", s.path, i)
		_ = os.Rename(src, dst)
	}
	bak1 := fmt.Sprintf("%s.bak.1", s.path)
	if tmp, err := os.CreateTemp(filepath.Dir(s.path), ".flintarr-bak-*.tmp"); err == nil {
		tmpPath := tmp.Name()
		if _, werr := tmp.Write(raw); werr == nil {
			_ = tmp.Chmod(0o600)
			_ = tmp.Sync()
			if cerr := tmp.Close(); cerr == nil {
				if rerr := os.Rename(tmpPath, bak1); rerr == nil {
					return
				}
			}
		} else {
			_ = tmp.Close()
		}
		_ = os.Remove(tmpPath)
	}
}

func (s *Store) saveLocked() error {
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	s.rotateBackupLocked()
	tmp, err := os.CreateTemp(dir, ".flintarr-state-*.json")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	// 0600 because Notify.URL webhook and custom Torznab API keys may be stored here
	_ = tmp.Chmod(0o600)
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, s.path)
}

func (s *Store) Snapshot() Data {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.data
	cp.Indexers = make(map[string]bool, len(s.data.Indexers))
	for k, v := range s.data.Indexers {
		cp.Indexers[k] = v
	}
	cp.CompatIDs = make(map[string]int, len(s.data.CompatIDs))
	for k, v := range s.data.CompatIDs {
		cp.CompatIDs[k] = v
	}
	cp.CompatTags = append([]string(nil), s.data.CompatTags...)
	cp.SubtitleHistory = append([]SubtitleHistoryEntry(nil), s.data.SubtitleHistory...)
	if s.data.CustomIndexers != nil {
		cp.CustomIndexers = make([]CustomIndexer, len(s.data.CustomIndexers))
		for i, ci := range s.data.CustomIndexers {
			ci.Categories = append([]string(nil), ci.Categories...)
			cp.CustomIndexers[i] = ci
		}
	} else {
		cp.CustomIndexers = []CustomIndexer{}
	}
	cp.Scoring.Formats = append([]CustomFormat(nil), s.data.Scoring.Formats...)
	cp.Profiles = make([]QualityProfile, len(s.data.Profiles))
	for i, p := range s.data.Profiles {
		p.MustContain = append([]string(nil), p.MustContain...)
		p.MustNotContain = append([]string(nil), p.MustNotContain...)
		if p.ScoreOverrides != nil {
			ov := make(map[string]int, len(p.ScoreOverrides))
			for k, v := range p.ScoreOverrides {
				ov[k] = v
			}
			p.ScoreOverrides = ov
		}
		cp.Profiles[i] = p
	}
	cp.Blocklist = append([]BlocklistEntry(nil), s.data.Blocklist...)
	cp.WantedMovies = append([]WantedMovie(nil), s.data.WantedMovies...)
	cp.MediaItems = copyMediaItems(s.data.MediaItems)
	if s.data.MediaServers != nil {
		cp.MediaServers = make([]MediaServerConfig, len(s.data.MediaServers))
		for i, ms := range s.data.MediaServers {
			ms.SectionIDs = append([]string(nil), ms.SectionIDs...)
			cp.MediaServers[i] = ms
		}
	} else {
		cp.MediaServers = []MediaServerConfig{}
	}
	cp.RootFolders = append([]RootFolder(nil), s.data.RootFolders...)
	if cp.RootFolders == nil {
		cp.RootFolders = []RootFolder{}
	}
	cp.ImportLists = append([]lists.ImportListConfig(nil), s.data.ImportLists...)
	if cp.ImportLists == nil {
		cp.ImportLists = []lists.ImportListConfig{}
	}
	cp.SearchPrefs.MustContain = append([]string(nil), s.data.SearchPrefs.MustContain...)
	if cp.SearchPrefs.MustContain == nil {
		cp.SearchPrefs.MustContain = []string{}
	}
	cp.SearchPrefs.MustNotContain = append([]string(nil), s.data.SearchPrefs.MustNotContain...)
	if cp.SearchPrefs.MustNotContain == nil {
		cp.SearchPrefs.MustNotContain = []string{}
	}
	cp.UIPrefs.EnabledLibraries = append([]string(nil), s.data.UIPrefs.EnabledLibraries...)
	if cp.UIPrefs.EnabledLibraries == nil {
		cp.UIPrefs.EnabledLibraries = DefaultUIPreferences().EnabledLibraries
	}
	return cp
}

func copyMediaItem(item library.MediaItem) library.MediaItem {
	if item.Tags != nil {
		item.Tags = append([]string(nil), item.Tags...)
	}
	if item.MustContain != nil {
		item.MustContain = append([]string(nil), item.MustContain...)
	}
	if item.MustNotContain != nil {
		item.MustNotContain = append([]string(nil), item.MustNotContain...)
	}
	if item.ExternalIDs != nil {
		ids := make(map[string]string, len(item.ExternalIDs))
		for k, v := range item.ExternalIDs {
			ids[k] = v
		}
		item.ExternalIDs = ids
	}
	return item
}

func copyMediaItems(items []library.MediaItem) []library.MediaItem {
	if items == nil {
		return []library.MediaItem{}
	}
	out := make([]library.MediaItem, len(items))
	for i, item := range items {
		out[i] = copyMediaItem(item)
	}
	return out
}

func (s *Store) MediaItemsByType(t library.MediaType) []library.MediaItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]library.MediaItem, 0)
	for _, item := range s.data.MediaItems {
		if item.Type == t {
			out = append(out, copyMediaItem(item))
		}
	}
	return out
}

func (s *Store) FindMediaItem(t library.MediaType, id string) (library.MediaItem, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, item := range s.data.MediaItems {
		if item.Type == t && item.ID == id {
			return copyMediaItem(item), true
		}
	}
	return library.MediaItem{}, false
}

func (s *Store) AddMediaItem(item library.MediaItem) (library.MediaItem, error) {
	if item.ID == "" {
		return library.MediaItem{}, fmt.Errorf("media item id is required")
	}
	if item.AddedAt.IsZero() {
		item.AddedAt = time.Now().UTC()
	}
	if item.MinAvailability == "" {
		item.MinAvailability = "released"
	}
	if item.Folder == "" {
		item.Folder = library.Slug(item.Type, item.Title, item.Year)
	}
	item = copyMediaItem(item)
	_, err := s.Mutate(func(d *Data) error {
		for _, cur := range d.MediaItems {
			if cur.Type == item.Type && cur.ID == item.ID {
				return fmt.Errorf("media item %s/%s already exists", item.Type, item.ID)
			}
		}
		d.MediaItems = append(d.MediaItems, item)
		return nil
	})
	if err != nil {
		return library.MediaItem{}, err
	}
	return copyMediaItem(item), nil
}

func (s *Store) UpdateMediaItem(t library.MediaType, id string, fn func(*library.MediaItem) error) (library.MediaItem, error) {
	var updated library.MediaItem
	_, err := s.Mutate(func(d *Data) error {
		for i := range d.MediaItems {
			if d.MediaItems[i].Type == t && d.MediaItems[i].ID == id {
				cp := copyMediaItem(d.MediaItems[i])
				if err := fn(&cp); err != nil {
					return err
				}
				cp.Type = t
				cp.ID = id
				d.MediaItems[i] = copyMediaItem(cp)
				updated = copyMediaItem(cp)
				return nil
			}
		}
		return fmt.Errorf("media item %s/%s not found", t, id)
	})
	if err != nil {
		return library.MediaItem{}, err
	}
	return updated, nil
}

func (s *Store) DeleteMediaItem(t library.MediaType, id string) error {
	_, err := s.Mutate(func(d *Data) error {
		out := make([]library.MediaItem, 0, len(d.MediaItems))
		found := false
		for _, item := range d.MediaItems {
			if item.Type == t && item.ID == id {
				found = true
				continue
			}
			out = append(out, item)
		}
		if !found {
			return fmt.Errorf("media item %s/%s not found", t, id)
		}
		d.MediaItems = out
		if t == library.TypeMovie {
			legacy := make([]WantedMovie, 0, len(d.WantedMovies))
			for _, wm := range d.WantedMovies {
				if wm.ID != id {
					legacy = append(legacy, wm)
				}
			}
			d.WantedMovies = legacy
		}
		return nil
	})
	return err
}

func (s *Store) FindProfile(id string) *QualityProfile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.data.Profiles {
		if s.data.Profiles[i].ID == id {
			cp := s.data.Profiles[i]
			return &cp
		}
	}
	return nil
}

func (s *Store) Mutate(fn func(*Data) error) (Data, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := fn(&s.data); err != nil {
		return Data{}, err
	}
	if err := s.saveLocked(); err != nil {
		return Data{}, fmt.Errorf("save state: %w", err)
	}
	return s.data, nil
}

func (s *Store) BlockedHashes() map[string]bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m := make(map[string]bool, len(s.data.Blocklist))
	for _, b := range s.data.Blocklist {
		if h := strings.ToLower(strings.TrimSpace(b.Hash)); h != "" {
			m[h] = true
		}
	}
	return m
}

func (s *Store) AddBlocklist(entry BlocklistEntry) error {
	h := strings.ToLower(strings.TrimSpace(entry.Hash))
	if h == "" {
		return fmt.Errorf("hash is required for blocklist")
	}
	entry.Hash = h
	if entry.AddedAt.IsZero() {
		entry.AddedAt = time.Now().UTC()
	}
	_, err := s.Mutate(func(d *Data) error {
		for _, cur := range d.Blocklist {
			if strings.EqualFold(cur.Hash, h) {
				return nil
			}
		}
		d.Blocklist = append([]BlocklistEntry{entry}, d.Blocklist...)
		return nil
	})
	return err
}

func (s *Store) RemoveBlocklist(hash string) error {
	h := strings.ToLower(strings.TrimSpace(hash))
	_, err := s.Mutate(func(d *Data) error {
		out := make([]BlocklistEntry, 0, len(d.Blocklist))
		for _, cur := range d.Blocklist {
			if !strings.EqualFold(cur.Hash, h) {
				out = append(out, cur)
			}
		}
		d.Blocklist = out
		return nil
	})
	return err
}

// APIKey returns the persisted API key, generating one if somehow unset.
func (s *Store) APIKey() string {
	s.mu.RLock()
	k := s.data.APIKey
	s.mu.RUnlock()
	if k != "" {
		return k
	}
	var gen string
	_, _ = s.Mutate(func(d *Data) error {
		if d.APIKey == "" {
			d.APIKey = generateAPIKey()
		}
		gen = d.APIKey
		return nil
	})
	return gen
}

// RegenerateAPIKey replaces the persisted API key with a fresh 32-char hex token.
func (s *Store) RegenerateAPIKey() (string, error) {
	key := generateAPIKey()
	_, err := s.Mutate(func(d *Data) error {
		d.APIKey = key
		return nil
	})
	return key, err
}

// CompatID returns a stable positive integer ID for the given logical key
// (e.g. "series:anime-frieren", "movie:movie-inception-2010", "profile:anime-1080p").
func (s *Store) CompatID(key string) int {
	key = strings.TrimSpace(key)
	if key == "" {
		return 0
	}
	s.mu.RLock()
	if id, ok := s.data.CompatIDs[key]; ok && id > 0 {
		s.mu.RUnlock()
		return id
	}
	s.mu.RUnlock()

	var assigned int
	_, _ = s.Mutate(func(d *Data) error {
		if d.CompatIDs == nil {
			d.CompatIDs = map[string]int{}
		}
		if id, ok := d.CompatIDs[key]; ok && id > 0 {
			assigned = id
			return nil
		}
		if d.NextCompatID <= 0 {
			d.NextCompatID = 1
		}
		assigned = d.NextCompatID
		d.NextCompatID++
		d.CompatIDs[key] = assigned
		return nil
	})
	return assigned
}

// CompatKeyByID resolves a numeric ID back to the suffix after prefix (e.g. prefix "series:").
func (s *Store) CompatKeyByID(prefix string, id int) (string, bool) {
	if id <= 0 {
		return "", false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for k, v := range s.data.CompatIDs {
		if v == id && strings.HasPrefix(k, prefix) {
			return strings.TrimPrefix(k, prefix), true
		}
	}
	return "", false
}

// RecordSubtitleHistory prepends a subtitle download/action event, keeping the most recent 200.
func (s *Store) RecordSubtitleHistory(entry SubtitleHistoryEntry) {
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now().UTC()
	}
	_, _ = s.Mutate(func(d *Data) error {
		maxID := 0
		for _, cur := range d.SubtitleHistory {
			if cur.ID > maxID {
				maxID = cur.ID
			}
		}
		entry.ID = maxID + 1
		d.SubtitleHistory = append([]SubtitleHistoryEntry{entry}, d.SubtitleHistory...)
		if len(d.SubtitleHistory) > 200 {
			d.SubtitleHistory = d.SubtitleHistory[:200]
		}
		return nil
	})
}
