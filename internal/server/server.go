package server

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/andreisugu/flintarr/internal/downloader"
	"github.com/andreisugu/flintarr/internal/flexget"
	"github.com/andreisugu/flintarr/internal/library"
	"github.com/andreisugu/flintarr/internal/lists"
	"github.com/andreisugu/flintarr/internal/mediaserver"
	"github.com/andreisugu/flintarr/internal/metadata"
	"github.com/andreisugu/flintarr/internal/naming"
	"github.com/andreisugu/flintarr/internal/notify"
	"github.com/andreisugu/flintarr/internal/scanner"
	"github.com/andreisugu/flintarr/internal/scoring"
	"github.com/andreisugu/flintarr/internal/search"
	"github.com/andreisugu/flintarr/internal/state"
	"github.com/andreisugu/flintarr/internal/storage"
	"github.com/andreisugu/flintarr/internal/subtitles"
	"github.com/andreisugu/flintarr/internal/transmission"
	"github.com/andreisugu/flintarr/internal/watchlist"
	"github.com/andreisugu/flintarr/internal/webdav"
)

type Server struct {
	store                  *watchlist.Store
	stateStore             *state.Store
	meta                   *metadata.Manager
	searcher               *search.Client
	subs                   *subtitles.Client
	storage                storage.Backend
	pathMapper             *storage.PathMapper
	tx                     downloader.Client
	fg                     *flexget.Runner
	envNotifier            *notify.Notifier
	mediaServerClient      *mediaserver.Client
	listsClient            *lists.Client
	mediaMountRoot         string
	rescanWebhookURL       string
	transmissionWebURL     string
	cfgMu                  sync.RWMutex
	baseSubs               *subtitles.Client
	baseStorage            storage.Backend
	basePathMapper         *storage.PathMapper
	baseTx                 downloader.Client
	baseRescanWebhookURL   string
	baseTransmissionWebURL string
	basePath               string
	webhookSecret          string
	authMode               string
	authHeader             string
	authToken              string
	authTokenHash          string
	apiKeyOverride         string
	trustedProxies         []netip.Prefix
	allowPublicICS         bool
	enableMetrics          bool
	metrics                *metricsCollector
	loginLimiter           *loginRateLimiter
	startedAt              time.Time
	arrCmds                *arrCommandTracker
	indexerStats           *arrIndexerStats
	seerrCache             *seerrMediaCache
	version                string
	webFS                  fs.FS
	mux                    *http.ServeMux
	movieMetaSearch        func(context.Context, string) ([]metadata.MovieDiscoverResult, error)
}

type Dependencies struct {
	Store              *watchlist.Store
	StateStore         *state.Store
	Meta               *metadata.Manager
	Searcher           *search.Client
	Subtitles          *subtitles.Client
	WebDAV             *webdav.Client
	Storage            storage.Backend
	PathMapper         *storage.PathMapper
	Downloader         downloader.Client
	Transmission       *transmission.Client
	Flexget            *flexget.Runner
	Notifier           *notify.Notifier
	MediaMountRoot     string
	RescanWebhookURL   string
	TransmissionWebURL string
	BasePath           string
	WebhookSecret      string
	AuthMode           string // "none" | "header" | "token"
	AuthHeader         string // default "Remote-User"
	AuthToken          string // bearer / session cookie secret
	APIKey             string // optional override for *arr compat API key
	TrustedProxies     string // comma-separated CIDRs, default "127.0.0.1/32,::1/128"
	EnableMetrics      bool
	AllowPublicICS     bool
	Version            string
	WebFS              fs.FS
}

// normalizeBasePath trims spaces; "" or "/" becomes ""; otherwise ensures a
// single leading "/" and no trailing "/".
func normalizeBasePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "/" {
		return ""
	}
	// Collapse leading slashes to a single one.
	p = "/" + strings.TrimLeft(p, "/")
	return strings.TrimRight(p, "/")
}

func New(deps Dependencies) *Server {
	st := deps.StateStore
	if st == nil {
		st = state.NewStore(filepath.Join(os.TempDir(), "flintarr-state-default.json"))
	}
	srch := deps.Searcher
	if srch == nil {
		srch = search.New()
	}
	subc := deps.Subtitles
	if subc == nil {
		subc = subtitles.New()
	}

	authMode := strings.ToLower(strings.TrimSpace(deps.AuthMode))
	if authMode == "" {
		authMode = "none"
	}
	authHeader := strings.TrimSpace(deps.AuthHeader)
	if authHeader == "" {
		authHeader = "Remote-User"
	}
	trustedProxiesRaw := strings.TrimSpace(deps.TrustedProxies)
	if trustedProxiesRaw == "" {
		trustedProxiesRaw = "127.0.0.1/32,::1/128"
	}
	authToken := deps.AuthToken
	var authTokenHash string
	if authToken != "" {
		authTokenHash = tokenHash(authToken)
	}

	var storeBackend storage.Backend = deps.Storage
	if storeBackend == nil {
		storeBackend = storage.NewWebDAV(deps.WebDAV)
	}
	var dlClient downloader.Client = deps.Downloader
	if dlClient == nil && deps.Transmission != nil {
		dlClient = downloader.NewTransmission(deps.Transmission)
	}

	s := &Server{
		store:                  deps.Store,
		stateStore:             st,
		meta:                   deps.Meta,
		searcher:               srch,
		subs:                   subc,
		storage:                storeBackend,
		pathMapper:             deps.PathMapper,
		tx:                     dlClient,
		fg:                     deps.Flexget,
		envNotifier:            deps.Notifier,
		mediaServerClient:      mediaserver.New(),
		listsClient:            lists.New(),
		mediaMountRoot:         deps.MediaMountRoot,
		rescanWebhookURL:       strings.TrimSpace(deps.RescanWebhookURL),
		transmissionWebURL:     strings.TrimSpace(deps.TransmissionWebURL),
		baseSubs:               subc,
		baseStorage:            storeBackend,
		basePathMapper:         deps.PathMapper,
		baseTx:                 dlClient,
		baseRescanWebhookURL:   strings.TrimSpace(deps.RescanWebhookURL),
		baseTransmissionWebURL: strings.TrimSpace(deps.TransmissionWebURL),
		basePath:               normalizeBasePath(deps.BasePath),
		webhookSecret:          deps.WebhookSecret,
		authMode:               authMode,
		authHeader:             authHeader,
		authToken:              authToken,
		authTokenHash:          authTokenHash,
		apiKeyOverride:         strings.TrimSpace(deps.APIKey),
		trustedProxies:         parseTrustedProxies(trustedProxiesRaw),
		allowPublicICS:         deps.AllowPublicICS,
		enableMetrics:          deps.EnableMetrics,
		metrics:                newMetricsCollector(),
		loginLimiter:           newLoginRateLimiter(10, 256),
		startedAt:              time.Now().UTC(),
		arrCmds:                newArrCommandTracker(),
		indexerStats:           newArrIndexerStats(),
		seerrCache:             newSeerrMediaCache(),
		version:                deps.Version,
		webFS:                  deps.WebFS,
		mux:                    http.NewServeMux(),
	}
	s.applyRuntimeOverrides()
	s.registerRoutes()
	return s
}

func (s *Server) activeNotifier() (*notify.Notifier, state.NotifySettings) {
	ns := s.stateStore.Snapshot().Notify
	if ns.URL != "" && (ns.Type == "ntfy" || ns.Type == "discord" || ns.Type == "webhook" || ns.Type == "apprise") {
		secret := ns.Secret
		if secret == "" {
			secret = s.webhookSecret
		}
		return notify.NewWithSecret(ns.Type, ns.URL, secret), ns
	}
	return s.envNotifier, state.NotifySettings{OnGrab: true, OnComplete: true}
}

// Handler builds the full middleware chain:
//  1. Metrics recording (when enabled)
//  2. Base-path handling (redirect / 404 / strip prefix)
//  3. Auth middleware (when authMode != "none")
//  4. Cache-Control: no-store on /api/*
//  5. mux
func (s *Server) Handler() http.Handler {
	var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isAPIPath(r.URL.Path) {
			w.Header().Set("Cache-Control", "no-store")
		}
		s.mux.ServeHTTP(w, r)
	})

	// Auth middleware (inner).
	if s.authMode != "none" {
		h = s.authMiddleware(h)
	}

	// Base-path handling.
	if s.basePath != "" {
		h = s.basePathMiddleware(h)
	}

	// Metrics recording (outermost).
	if s.enableMetrics {
		h = s.metricsMiddleware(h)
	}

	return h
}

// basePathMiddleware handles requests when a base path is configured:
//   - Exact GET/HEAD <basePath> redirects to <basePath>/ (308).
//   - Paths outside <basePath>/ return 404.
//   - The prefix is stripped before passing to the next handler.
func (s *Server) basePathMiddleware(next http.Handler) http.Handler {
	bp := s.basePath
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == bp {
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				http.Redirect(w, r, bp+"/", http.StatusPermanentRedirect)
				return
			}
			http.NotFound(w, r)
			return
		}
		if !strings.HasPrefix(p, bp+"/") {
			http.NotFound(w, r)
			return
		}
		// Strip the base path prefix.
		r2 := new(http.Request)
		*r2 = *r
		r2.URL = new(url.URL)
		*r2.URL = *r.URL
		r2.URL.Path = strings.TrimPrefix(p, bp)
		if r2.URL.Path == "" {
			r2.URL.Path = "/"
		}
		next.ServeHTTP(w, r2)
	})
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/series", s.handleListSeries)
	s.mux.HandleFunc("POST /api/series", s.handleAddSeries)
	s.mux.HandleFunc("POST /api/series/bulk", s.handleBulkSeries)
	s.mux.HandleFunc("GET /api/series/{id}", s.handleGetSeries)
	s.mux.HandleFunc("PUT /api/series/{id}", s.handleUpdateSeries)
	s.mux.HandleFunc("DELETE /api/series/{id}", s.handleDeleteSeries)
	s.mux.HandleFunc("POST /api/series/{id}/monitor", s.handleToggleMonitorItem)
	s.mux.HandleFunc("POST /api/series/{id}/monitor-preset", s.handleApplyMonitorPreset)
	s.mux.HandleFunc("GET /api/series/{id}/rename-preview", s.handleRenamePreview)
	s.mux.HandleFunc("POST /api/series/{id}/rename", s.handleRenameExecute)
	s.mux.HandleFunc("GET /api/calendar", s.handleCalendar)
	s.mux.HandleFunc("GET /calendar.ics", s.handleICS)
	s.mux.HandleFunc("GET /api/wanted", s.handleWanted)
	s.mux.HandleFunc("GET /api/discover", s.handleDiscover)
	s.mux.HandleFunc("GET /api/discover/browse", s.handleDiscoverBrowse)
	s.mux.HandleFunc("GET /api/search", s.handleSearch)
	s.mux.HandleFunc("POST /api/grab", s.handleGrab)
	s.mux.HandleFunc("POST /api/auto-grab", s.handleAutoGrab)
	s.mux.HandleFunc("GET /api/subtitles", s.handleSearchSubtitles)
	s.mux.HandleFunc("POST /api/subtitles/download", s.handleDownloadSubtitle)
	s.mux.HandleFunc("GET /api/queue", s.handleQueue)
	s.mux.HandleFunc("POST /api/queue/alt-speed", s.handleAltSpeed)
	s.mux.HandleFunc("POST /api/queue/{id}/blocklist-retry", s.handleBlocklistRetry)
	s.mux.HandleFunc("POST /api/queue/{id}/{action}", s.handleQueueAction)
	s.mux.HandleFunc("GET /api/blocklist", s.handleGetBlocklist)
	s.mux.HandleFunc("POST /api/blocklist", s.handleAddBlocklist)
	s.mux.HandleFunc("DELETE /api/blocklist/{hash}", s.handleDeleteBlocklist)
	s.mux.HandleFunc("GET /api/history", s.handleHistory)
	s.mux.HandleFunc("GET /api/logs", s.handleLogs)
	s.mux.HandleFunc("POST /api/actions/poll", s.handlePollNow)
	s.mux.HandleFunc("POST /api/actions/refresh", s.handleRefreshMeta)
	s.mux.HandleFunc("POST /api/actions/test-notify", s.handleTestNotify)
	s.mux.HandleFunc("POST /api/hooks/torrent-done", s.handleTorrentDoneHook)
	s.mux.HandleFunc("GET /api/library/types", s.handleLibraryTypes)
	s.mux.HandleFunc("GET /api/library/{type}", s.handleListLibraryItems)
	s.mux.HandleFunc("POST /api/library/{type}", s.handleAddLibraryItem)
	s.mux.HandleFunc("POST /api/library/{type}/bulk", s.handleBulkLibraryItems)
	s.mux.HandleFunc("POST /api/library/{type}/import", s.handleImportLibraryItems)
	s.mux.HandleFunc("POST /api/library/{type}/grab-all", s.handleGrabAllLibraryItems)
	s.mux.HandleFunc("GET /api/library/{type}/{id}", s.handleGetLibraryItem)
	s.mux.HandleFunc("PUT /api/library/{type}/{id}", s.handleUpdateLibraryItem)
	s.mux.HandleFunc("DELETE /api/library/{type}/{id}", s.handleDeleteLibraryItem)
	s.mux.HandleFunc("GET /api/library/{type}/{id}/rename-preview", s.handleLibraryRenamePreview)
	s.mux.HandleFunc("POST /api/library/{type}/{id}/rename", s.handleLibraryRenameExecute)
	s.mux.HandleFunc("GET /api/movies", s.handleMovies)
	s.mux.HandleFunc("GET /api/movies/search", s.handleSearchMovies)
	s.mux.HandleFunc("POST /api/movies/wanted", s.handleAddWantedMovie)
	s.mux.HandleFunc("POST /api/movies/wanted/grab-all", s.handleGrabAllWantedMovies)
	s.mux.HandleFunc("PUT /api/movies/wanted/{id}", s.handleUpdateWantedMovie)
	s.mux.HandleFunc("DELETE /api/movies/wanted/{id}", s.handleDeleteWantedMovie)
	s.mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	s.mux.HandleFunc("PUT /api/settings", s.handleUpdateSettings)
	s.mux.HandleFunc("POST /api/settings/api-key/regenerate", s.handleRegenerateAPIKey)
	s.mux.HandleFunc("GET /api/indexers/test", s.handleTestIndexers)
	s.mux.HandleFunc("POST /api/indexers/torznab/test", s.handleTestTorznab)
	s.mux.HandleFunc("POST /api/indexers/breaker/reset", s.handleResetBreaker)
	s.mux.HandleFunc("POST /api/media-servers/test", s.handleTestMediaServer)
	s.mux.HandleFunc("POST /api/naming/preview", s.handleNamingPreview)
	s.mux.HandleFunc("POST /api/downloader/test", s.handleTestDownloader)
	s.mux.HandleFunc("POST /api/storage/test", s.handleTestStorage)
	s.mux.HandleFunc("POST /api/indexers/import-yaml", s.handleImportIndexersYAML)
	s.mux.HandleFunc("GET /api/scoring/presets", s.handleScoringPresets)
	s.mux.HandleFunc("POST /api/scoring/presets/{id}/apply", s.handleApplyScoringPreset)
	s.mux.HandleFunc("POST /api/lists/sync", s.handleSyncImportLists)
	s.mux.HandleFunc("PUT /api/feeds", s.handleUpdateFeeds)
	s.mux.HandleFunc("POST /api/sandbox", s.handleSandbox)
	s.mux.HandleFunc("GET /api/backup", s.handleBackup)
	s.mux.HandleFunc("POST /api/backup/restore", s.handleBackupRestore)
	s.mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	s.mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)

	if s.enableMetrics {
		s.mux.HandleFunc("GET /metrics", s.handleMetrics)
	}

	s.registerArrRoutes()

	if s.webFS != nil {
		fileServer := http.FileServer(http.FS(s.webFS))
		s.mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-cache")
			p := strings.TrimPrefix(r.URL.Path, "/")
			if p == "" {
				p = "index.html"
			}
			if _, err := fs.Stat(s.webFS, p); err == nil && p != "index.html" {
				fileServer.ServeHTTP(w, r)
				return
			}
			raw, err := fs.ReadFile(s.webFS, "index.html")
			if err != nil {
				http.NotFound(w, r)
				return
			}
			// Inject <base href> and window.__flintarrBasePath before </head>.
			injected := s.injectBasePath(raw)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(injected)
		})
	}
}

// injectBasePath inserts <base href> and a window.__flintarrBasePath script
// tag right before </head> in the index.html content. When basePath is empty
// only the script tag (with an empty string) is injected so the frontend always
// has the variable defined.
func (s *Server) injectBasePath(raw []byte) []byte {
	var injection strings.Builder
	if s.basePath != "" {
		injection.WriteString(`<base href="`)
		injection.WriteString(html.EscapeString(s.basePath + "/"))
		injection.WriteString(`">` + "\n")
	}
	bpJSON, _ := json.Marshal(s.basePath)
	injection.WriteString(`<script>window.__flintarrBasePath=`)
	injection.Write(bpJSON)
	injection.WriteString(`;</script>` + "\n")

	idx := strings.Index(string(raw), "</head>")
	if idx < 0 {
		return raw
	}
	var out strings.Builder
	out.Grow(len(raw) + injection.Len() + 16)
	out.Write(raw[:idx])
	out.WriteString(injection.String())
	out.Write(raw[idx:])
	return []byte(out.String())
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	wl, wlErr := s.store.Load()
	metaMap, refreshedAt, refreshing := s.meta.Snapshot()
	stSnap := s.stateStore.Snapshot()

	monitored, paused := 0, 0
	for _, sr := range wl.All() {
		if sr.Monitored {
			monitored++
		} else {
			paused++
		}
	}

	missCnt, cutCnt := s.countWanted(wl, metaMap)
	diskStats := scanner.StatDisk(s.mediaMountRoot)
	notifier, _ := s.activeNotifier()

	txOK := false
	txVer := ""
	var speedState transmission.SpeedState
	if s.tx != nil {
		if ver, err := s.tx.Ping(r.Context()); err == nil {
			txOK = true
			txVer = ver
			speedState, _ = s.tx.GetSpeedState(r.Context())
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                   wlErr == nil,
		"version":              s.version,
		"media_root":           s.store.RouterMediaRoot(),
		"transmission_ok":      txOK,
		"transmission_version": txVer,
		"downloader":           s.downloaderName(),
		"transmission_web_url": s.transmissionWebURL,
		"auth_mode":            s.authMode,
		"alt_speed_enabled":    speedState.AltSpeedEnabled,
		"webdav_enabled":       s.storageEnabled(),
		"storage_backend":      s.storageName(),
		"storage_hardlinks":    s.storageHardlinks(),
		"media_mounted":        diskStats.Mounted,
		"disk":                 diskStats,
		"cache_refreshed_at":   refreshedAt,
		"cache_refreshing":     refreshing,
		"monitored_count":      monitored,
		"paused_count":         paused,
		"total_series":         monitored + paused,
		"wanted_missing":       missCnt,
		"cutoff_unmet":         cutCnt,
		"blocklist_count":      len(stSnap.Blocklist),
		"auto_clean_completed": stSnap.AutoCleanCompleted,
		"notify_enabled":       notifier != nil && notifier.Enabled(),
		"ui_prefs":             stSnap.UIPrefs,
	})
}

type SeriesSummary struct {
	watchlist.Series
	EffectiveMonitorMode string                   `json:"effective_monitor_mode"`
	PosterURL            string                   `json:"poster_url,omitempty"`
	Overview             string                   `json:"overview,omitempty"`
	Network              string                   `json:"network,omitempty"`
	Year                 int                      `json:"year,omitempty"`
	MetaStatus           string                   `json:"meta_status,omitempty"`
	NextEpisode          *metadata.Episode        `json:"next_episode,omitempty"`
	NewSeasonAlert       *metadata.NewSeasonAlert `json:"new_season_alert,omitempty"`
	EndedAlert           bool                     `json:"ended_alert,omitempty"`
	OnDiskCount          int                      `json:"on_disk_count"`
	SeasonCount          int                      `json:"season_count"`
	TotalBytes           int64                    `json:"total_bytes"`
	MissingCount         int                      `json:"missing_count"`
}

func effectiveMonitorMode(sr watchlist.Series, diskFiles int) string {
	if !sr.Monitored {
		return "none"
	}
	if sr.MonitorMode != "" {
		return sr.MonitorMode
	}
	if diskFiles == 0 {
		return "future"
	}
	return "current"
}

func (s *Server) handleListSeries(w http.ResponseWriter, r *http.Request) {
	wl, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	metaMap, refreshedAt, refreshing := s.meta.Snapshot()
	missingAll, _ := s.buildWanted(wl, metaMap, nil)
	missBySeries := map[string]int{}
	for _, m := range missingAll {
		missBySeries[m.SeriesID]++
	}

	out := make([]SeriesSummary, 0, len(wl.Anime)+len(wl.Shows))
	for _, sr := range wl.All() {
		item := SeriesSummary{Series: sr}
		diskCount := 0
		if sm, ok := metaMap[sr.ID]; ok && sm != nil {
			diskCount = len(sm.Disk.Files)
			item.PosterURL = sm.PosterURL
			item.Overview = sm.Overview
			item.Network = sm.Network
			item.Year = sm.Year
			item.MetaStatus = sm.Status
			item.NextEpisode = sm.NextEpisode
			if sr.Kind == watchlist.KindAnime {
				item.NewSeasonAlert = sm.NewSeasonAlert
			}
			item.EndedAlert = sm.EndedAlert
			item.OnDiskCount = diskCount
			item.SeasonCount = len(sm.Seasons)
			if item.SeasonCount == 0 {
				item.SeasonCount = len(sm.Disk.SeasonsOnDisk)
			}
			item.TotalBytes = sm.Disk.TotalBytes
			if item.IMDbID == "" {
				item.IMDbID = sm.IMDbID
			}
			if item.AniListID == 0 {
				item.AniListID = sm.AniListID
			}
			if item.TVMazeID == 0 {
				item.TVMazeID = sm.TVMazeID
			}
		}
		item.EffectiveMonitorMode = effectiveMonitorMode(sr, diskCount)
		item.MissingCount = missBySeries[sr.ID]
		out = append(out, item)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"refreshed_at":  refreshedAt,
		"refreshing":    refreshing,
		"media_mounted": scanner.IsMounted(s.mediaMountRoot),
		"profiles":      s.stateStore.Snapshot().Profiles,
		"series":        out,
	})
}

type EpisodeView struct {
	Season         int                   `json:"season"`
	Number         int                   `json:"number"`
	AbsoluteNumber int                   `json:"absolute_number,omitempty"`
	Title          string                `json:"title"`
	AirTime        string                `json:"air_time,omitempty"`
	AirDate        string                `json:"air_date,omitempty"`
	Status         string                `json:"status"` // downloaded | downloading | unaired | missing
	Monitored      bool                  `json:"monitored"`
	Ignored        bool                  `json:"ignored"`
	File           *scanner.EpisodeFile  `json:"file,omitempty"`
	Torrent        *transmission.Torrent `json:"torrent,omitempty"`
	DownloadDir    string                `json:"download_dir"`
}

type SeasonView struct {
	Number      int           `json:"number"`
	Name        string        `json:"name,omitempty"`
	Status      string        `json:"status,omitempty"`
	AirDate     string        `json:"air_date,omitempty"`
	Monitored   bool          `json:"monitored"`
	Ignored     bool          `json:"ignored"`
	OnDisk      int           `json:"on_disk"`
	Total       int           `json:"total"`
	DownloadDir string        `json:"download_dir"`
	Episodes    []EpisodeView `json:"episodes"`
}

func (s *Server) handleGetSeries(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	wl, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	sr, ok := wl.FindByID(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "series not found")
		return
	}

	sm, _ := s.meta.Get(sr.ID)
	sub := "Anime"
	if sr.Kind == watchlist.KindShows {
		sub = "Shows"
	}
	disk := scanner.ScanSeries(s.mediaMountRoot, sub, sr.Folder)

	var torrents []transmission.Torrent
	if s.tx != nil {
		torrents, _ = s.tx.List(r.Context())
	}

	var metaSeasons []metadata.SeasonMeta
	var xemList []metadata.XEMEntry
	if sm != nil {
		metaSeasons = sm.Seasons
		xemList = sm.XEM
	}
	seasonOffsets := computeSeasonOffsets(metaSeasons)
	xemByTVDB := map[string]metadata.XEMEntry{}
	xemByAbs := map[int]metadata.XEMEntry{}
	for _, x := range xemList {
		if x.TVDBSeason > 0 && x.TVDBEpisode > 0 {
			xemByTVDB[epKey(x.TVDBSeason, x.TVDBEpisode)] = x
		}
		if x.Absolute > 0 {
			xemByAbs[x.Absolute] = x
		}
	}

	now := time.Now().UTC()
	diskMap := map[string]scanner.EpisodeFile{}
	usedFile := map[string]bool{}
	for _, f := range disk.Files {
		if f.Episode > 0 {
			k := epKey(f.Season, f.Episode)
			if _, exists := diskMap[k]; !exists {
				diskMap[k] = f
			}
			if x, ok := xemByAbs[f.Episode]; ok && x.TVDBSeason > 0 {
				xk := epKey(x.TVDBSeason, x.TVDBEpisode)
				if _, exists := diskMap[xk]; !exists {
					diskMap[xk] = f
				}
			}
			if off := seasonOffsets[f.Season]; off > 0 && f.Episode > off {
				relK := epKey(f.Season, f.Episode-off)
				if _, exists := diskMap[relK]; !exists {
					diskMap[relK] = f
				}
			}
		}
	}

	seasonMap := map[int]*SeasonView{}
	ensureSeason := func(n int) *SeasonView {
		if sv, exists := seasonMap[n]; exists {
			return sv
		}
		dd, _ := s.store.DownloadDir(sr, n)
		snMon := sr.IsSeasonMonitored(n)
		sv := &SeasonView{
			Number:      n,
			Name:        fmt.Sprintf("Season %02d", n),
			Monitored:   snMon,
			Ignored:     !snMon,
			DownloadDir: dd,
		}
		if n == 0 {
			sv.Name = "Specials"
		}
		seasonMap[n] = sv
		return sv
	}

	if sm != nil {
		for _, sn := range sm.Seasons {
			sv := ensureSeason(sn.Number)
			if sn.Name != "" {
				sv.Name = sn.Name
			}
			sv.Status = sn.Status
			sv.AirDate = sn.AirDate
		}
		for _, ep := range sm.Episodes {
			sv := ensureSeason(ep.Season)
			dd, _ := s.store.DownloadDir(sr, ep.Season)
			absNum := ep.AbsoluteNumber
			if x, ok := xemByTVDB[epKey(ep.Season, ep.Number)]; ok && x.Absolute > 0 {
				absNum = x.Absolute
			} else if absNum == 0 && sr.Kind == watchlist.KindAnime && ep.Season > 1 {
				if off := seasonOffsets[ep.Season]; off > 0 {
					absNum = off + ep.Number
				}
			}
			epMon := sr.IsEpisodeMonitored(ep.Season, ep.Number)
			ev := EpisodeView{
				Season:         ep.Season,
				Number:         ep.Number,
				AbsoluteNumber: absNum,
				Title:          ep.Title,
				AirTime:        ep.AirTime,
				AirDate:        ep.AirDate,
				Monitored:      epMon,
				Ignored:        !epMon,
				DownloadDir:    dd,
			}
			if ev.Title == "" {
				ev.Title = fmt.Sprintf("Episode %d", ep.Number)
			}
			k := epKey(ep.Season, ep.Number)
			if f, ok := diskMap[k]; ok {
				cp := f
				ev.File = &cp
				ev.Status = "downloaded"
				usedFile[f.RelPath] = true
				sv.OnDisk++
			} else if tor := matchTorrent(torrents, sr, ep.Season, ep.Number); tor != nil {
				cp := *tor
				ev.Torrent = &cp
				ev.Status = "downloading"
			} else if ep.AirTime != "" {
				if t, err := time.Parse(time.RFC3339, ep.AirTime); err == nil && t.After(now) {
					ev.Status = "unaired"
				} else {
					ev.Status = "missing"
				}
			} else {
				ev.Status = "unaired"
			}
			sv.Episodes = append(sv.Episodes, ev)
			sv.Total++
		}
	}

	for _, f := range disk.Files {
		if usedFile[f.RelPath] {
			continue
		}
		sv := ensureSeason(f.Season)
		dd, _ := s.store.DownloadDir(sr, f.Season)
		cp := f
		epMon := sr.IsEpisodeMonitored(f.Season, f.Episode)
		sv.Episodes = append(sv.Episodes, EpisodeView{
			Season:      f.Season,
			Number:      f.Episode,
			Title:       f.Filename,
			Status:      "downloaded",
			Monitored:   epMon,
			Ignored:     !epMon,
			File:        &cp,
			DownloadDir: dd,
		})
		sv.OnDisk++
		sv.Total++
	}

	seasons := make([]SeasonView, 0, len(seasonMap))
	for _, sv := range seasonMap {
		sort.Slice(sv.Episodes, func(i, j int) bool {
			return sv.Episodes[i].Number < sv.Episodes[j].Number
		})
		seasons = append(seasons, *sv)
	}
	sort.Slice(seasons, func(i, j int) bool {
		return seasons[i].Number > seasons[j].Number
	})

	resp := map[string]any{
		"series":                 sr,
		"effective_monitor_mode": effectiveMonitorMode(sr, len(disk.Files)),
		"profiles":               s.stateStore.Snapshot().Profiles,
		"webdav_enabled":         s.storageEnabled(),
		"disk":                   disk,
		"seasons":                seasons,
	}
	if sm != nil {
		var nsAlert *metadata.NewSeasonAlert
		if sr.Kind == watchlist.KindAnime {
			nsAlert = sm.NewSeasonAlert
		}
		resp["meta"] = map[string]any{
			"poster_url":        sm.PosterURL,
			"banner_url":        sm.BannerURL,
			"overview":          sm.Overview,
			"network":           sm.Network,
			"year":              sm.Year,
			"status":            sm.Status,
			"anilist_id":        sm.AniListID,
			"tvmaze_id":         sm.TVMazeID,
			"tvdb_id":           sm.TVDBID,
			"imdb_id":           sm.IMDbID,
			"xem_count":         len(sm.XEM),
			"romaji_title":      sm.RomajiTitle,
			"english_title":     sm.EnglishTitle,
			"suggested_aliases": sm.SuggestedAliases,
			"next_episode":      sm.NextEpisode,
			"new_season_alert":  nsAlert,
			"ended_alert":       sm.EndedAlert,
			"updated_at":        sm.UpdatedAt,
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

type addSeriesReq struct {
	Title             string         `json:"title"`
	Kind              watchlist.Kind `json:"kind"`
	Monitored         *bool          `json:"monitored"`
	MonitorNewSeasons *bool          `json:"monitor_new_seasons"`
	MonitorPreset     string         `json:"monitor_preset"`
	MonitorMode       string         `json:"monitor_mode"`
	AlternateNames    []string       `json:"alternate_names"`
	Begin             string         `json:"begin"`
	Quality           string         `json:"quality"`
	FromGroup         string         `json:"from_group"`
	ProfileID         string         `json:"profile_id"`
	Tags              []string       `json:"tags"`
	MustContain       []string       `json:"must_contain"`
	MustNotContain    []string       `json:"must_not_contain"`
	Folder            string         `json:"folder"`
	ActiveSeason      int            `json:"active_season"`
	AniListID         int            `json:"anilist_id"`
	TVMazeID          int            `json:"tvmaze_id"`
	IMDbID            string         `json:"imdb_id"`
}

func (s *Server) handleAddSeries(w http.ResponseWriter, r *http.Request) {
	var req addSeriesReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	if req.Title == "" {
		writeErr(w, http.StatusBadRequest, "title is required")
		return
	}
	if req.Kind != watchlist.KindAnime && req.Kind != watchlist.KindShows {
		writeErr(w, http.StatusBadRequest, "kind must be 'anime' or 'shows'")
		return
	}
	monitored := true
	if req.Monitored != nil {
		monitored = *req.Monitored
	}
	monNew := true
	if req.MonitorNewSeasons != nil {
		monNew = *req.MonitorNewSeasons
	}
	activeSeason := req.ActiveSeason
	if activeSeason < 1 {
		activeSeason = 1
	}
	folder := strings.TrimSpace(req.Folder)
	if folder == "" {
		folder = watchlist.SanitizeFolderName(req.Title)
	} else {
		folder = watchlist.SanitizeFolderName(folder)
	}

	preset := strings.TrimSpace(req.MonitorPreset)
	if preset == "" && req.MonitorMode != "" {
		preset = strings.TrimSpace(req.MonitorMode)
	}

	newSeries := watchlist.Series{
		ID:                watchlist.Slug(req.Kind, req.Title),
		Title:             req.Title,
		Kind:              req.Kind,
		Monitored:         monitored,
		MonitorNewSeasons: monNew,
		MonitorMode:       strings.TrimSpace(req.MonitorMode),
		AlternateNames:    cleanStrings(req.AlternateNames),
		Begin:             strings.TrimSpace(req.Begin),
		Quality:           strings.TrimSpace(req.Quality),
		FromGroup:         strings.TrimSpace(req.FromGroup),
		ProfileID:         strings.TrimSpace(req.ProfileID),
		Tags:              cleanStrings(req.Tags),
		MustContain:       cleanStrings(req.MustContain),
		MustNotContain:    cleanStrings(req.MustNotContain),
		Folder:            folder,
		ActiveSeason:      activeSeason,
		AniListID:         req.AniListID,
		TVMazeID:          req.TVMazeID,
		IMDbID:            strings.TrimSpace(req.IMDbID),
	}

	var meta *metadata.SeriesMeta
	if preset != "" && s.meta != nil {
		mctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		meta, _ = s.meta.RefreshOne(mctx, newSeries)
		cancel()
		if meta != nil && (len(meta.Seasons) > 0 || len(meta.Episodes) > 0) {
			knownSeasons, epRefs := metaToMonitorRefs(meta)
			_ = newSeries.ApplyMonitorPreset(preset, knownSeasons, epRefs, s.store.RouterMediaRoot())
			if req.MonitorNewSeasons != nil {
				newSeries.MonitorNewSeasons = *req.MonitorNewSeasons
			}
		}
	}

	_, err := s.store.Mutate(r.Context(), func(wl *watchlist.Watchlist) error {
		if _, exists := wl.FindByID(newSeries.ID); exists {
			return errors.New("series already exists in watchlist")
		}
		if req.Kind == watchlist.KindAnime {
			wl.Anime = append(wl.Anime, newSeries)
		} else {
			wl.Shows = append(wl.Shows, newSeries)
		}
		return nil
	})
	if err != nil {
		code := http.StatusBadRequest
		if strings.Contains(err.Error(), "already exists") {
			code = http.StatusConflict
		}
		writeErr(w, code, err.Error())
		return
	}

	if meta == nil && s.meta != nil {
		mctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		meta, _ = s.meta.RefreshOne(mctx, newSeries)
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"series": newSeries,
		"meta":   meta,
	})
}

type bulkSeriesReq struct {
	IDs          []string `json:"ids"`
	Monitored    *bool    `json:"monitored"`
	MonitorMode  *string  `json:"monitor_mode"`
	Quality      *string  `json:"quality"`
	ProfileID    *string  `json:"profile_id"`
	FromGroup    *string  `json:"from_group"`
	ActiveSeason *int     `json:"active_season"`
}

func (s *Server) handleBulkSeries(w http.ResponseWriter, r *http.Request) {
	var req bulkSeriesReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	if len(req.IDs) == 0 {
		writeErr(w, http.StatusBadRequest, "ids list is required")
		return
	}
	idSet := map[string]bool{}
	for _, id := range req.IDs {
		idSet[id] = true
	}
	changed := 0
	_, err := s.store.Mutate(r.Context(), func(wl *watchlist.Watchlist) error {
		apply := func(list []watchlist.Series) {
			for i := range list {
				if !idSet[list[i].ID] {
					continue
				}
				changed++
				if req.Monitored != nil {
					list[i].Monitored = *req.Monitored
				}
				if req.MonitorMode != nil {
					list[i].MonitorMode = strings.TrimSpace(*req.MonitorMode)
				}
				if req.Quality != nil {
					list[i].Quality = strings.TrimSpace(*req.Quality)
				}
				if req.ProfileID != nil {
					list[i].ProfileID = strings.TrimSpace(*req.ProfileID)
				}
				if req.FromGroup != nil {
					list[i].FromGroup = strings.TrimSpace(*req.FromGroup)
				}
				if req.ActiveSeason != nil && *req.ActiveSeason >= 1 {
					list[i].ActiveSeason = *req.ActiveSeason
					list[i].PathTemplate = ""
				}
			}
		}
		apply(wl.Anime)
		apply(wl.Shows)
		if changed == 0 {
			return errors.New("no matching series IDs found")
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "updated": changed})
}

type updateSeriesReq struct {
	Monitored         *bool     `json:"monitored"`
	MonitorNewSeasons *bool     `json:"monitor_new_seasons"`
	MonitorMode       *string   `json:"monitor_mode"`
	Status            *string   `json:"status"`
	AlternateNames    *[]string `json:"alternate_names"`
	Begin             *string   `json:"begin"`
	Quality           *string   `json:"quality"`
	FromGroup         *string   `json:"from_group"`
	ProfileID         *string   `json:"profile_id"`
	Tags              *[]string `json:"tags"`
	MustContain       *[]string `json:"must_contain"`
	MustNotContain    *[]string `json:"must_not_contain"`
	Folder            *string   `json:"folder"`
	ActiveSeason      *int      `json:"active_season"`
	SeasonOffset      *int      `json:"season_offset"`
	EpisodeOffset     *int      `json:"episode_offset"`
}

func (s *Server) handleUpdateSeries(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req updateSeriesReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}

	var updated watchlist.Series
	_, err := s.store.Mutate(r.Context(), func(wl *watchlist.Watchlist) error {
		apply := func(list []watchlist.Series) bool {
			for i := range list {
				if list[i].ID != id {
					continue
				}
				sr := &list[i]
				if req.Monitored != nil {
					sr.Monitored = *req.Monitored
				}
				if req.MonitorNewSeasons != nil && *req.MonitorNewSeasons != sr.MonitorNewSeasons {
					if !*req.MonitorNewSeasons {
						// Materialize currently monitored known seasons so turning off new-season auto-monitor keeps current seasons monitored.
						var keep []int
						if sm, ok := s.meta.Get(sr.ID); ok && sm != nil {
							ks, _ := metaToMonitorRefs(sm)
							for _, sn := range ks {
								if sr.IsSeasonMonitored(sn) {
									keep = append(keep, sn)
								}
							}
						}
						sr.MonitorNewSeasons = false
						sr.MonitoredSeasons = keep
					} else {
						sr.MonitorNewSeasons = true
						sr.MonitoredSeasons = nil
					}
				}
				if req.MonitorMode != nil {
					sr.MonitorMode = strings.TrimSpace(*req.MonitorMode)
				}
				if req.Status != nil {
					sr.Status = strings.TrimSpace(*req.Status)
				}
				if req.AlternateNames != nil {
					sr.AlternateNames = cleanStrings(*req.AlternateNames)
				}
				if req.Begin != nil {
					sr.Begin = strings.TrimSpace(*req.Begin)
				}
				if req.Quality != nil {
					sr.Quality = strings.TrimSpace(*req.Quality)
				}
				if req.FromGroup != nil {
					sr.FromGroup = strings.TrimSpace(*req.FromGroup)
				}
				if req.ProfileID != nil {
					sr.ProfileID = strings.TrimSpace(*req.ProfileID)
				}
				if req.Tags != nil {
					sr.Tags = cleanStrings(*req.Tags)
				}
				if req.MustContain != nil {
					sr.MustContain = cleanStrings(*req.MustContain)
				}
				if req.MustNotContain != nil {
					sr.MustNotContain = cleanStrings(*req.MustNotContain)
				}
				if req.SeasonOffset != nil {
					sr.SeasonOffset = *req.SeasonOffset
				}
				if req.EpisodeOffset != nil {
					sr.EpisodeOffset = *req.EpisodeOffset
				}
				pathDirty := false
				if req.Folder != nil && strings.TrimSpace(*req.Folder) != "" {
					sr.Folder = watchlist.SanitizeFolderName(*req.Folder)
					pathDirty = true
				}
				if req.ActiveSeason != nil && *req.ActiveSeason >= 1 {
					sr.ActiveSeason = *req.ActiveSeason
					pathDirty = true
				}
				if pathDirty {
					sr.PathTemplate = ""
				}
				updated = *sr
				return true
			}
			return false
		}
		if !apply(wl.Anime) && !apply(wl.Shows) {
			return os.ErrNotExist
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeErr(w, http.StatusNotFound, "series not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	go func(sr watchlist.Series) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = s.meta.RefreshOne(ctx, sr)
	}(updated)

	writeJSON(w, http.StatusOK, map[string]any{"series": updated})
}

func metaToMonitorRefs(sm *metadata.SeriesMeta) (knownSeasons []int, eps []watchlist.EpisodeRef) {
	if sm == nil {
		return nil, nil
	}
	now := time.Now().UTC()
	seenSeason := map[int]bool{}
	for _, sn := range sm.Seasons {
		if !seenSeason[sn.Number] {
			seenSeason[sn.Number] = true
			knownSeasons = append(knownSeasons, sn.Number)
		}
	}
	for _, sn := range sm.Disk.SeasonsOnDisk {
		if !seenSeason[sn] {
			seenSeason[sn] = true
			knownSeasons = append(knownSeasons, sn)
		}
	}
	diskSet := buildDiskSet(sm.Disk.Files, sm.Seasons, sm.XEM)
	for _, ep := range sm.Episodes {
		if !seenSeason[ep.Season] {
			seenSeason[ep.Season] = true
			knownSeasons = append(knownSeasons, ep.Season)
		}
		aired := false
		if ep.AirTime != "" {
			if t, err := time.Parse(time.RFC3339, ep.AirTime); err == nil && !t.After(now) {
				aired = true
			}
		}
		eps = append(eps, watchlist.EpisodeRef{
			Season: ep.Season,
			Number: ep.Number,
			Aired:  aired,
			OnDisk: diskSet[epKey(ep.Season, ep.Number)],
		})
	}
	sort.Ints(knownSeasons)
	return knownSeasons, eps
}

func (s *Server) handleToggleMonitorItem(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Season    int   `json:"season"`
		Episode   int   `json:"episode"`
		Monitored *bool `json:"monitored"`
		Ignored   *bool `json:"ignored"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Season < 0 {
		writeErr(w, http.StatusBadRequest, "invalid season")
		return
	}
	monitored := true
	if req.Monitored != nil {
		monitored = *req.Monitored
	} else if req.Ignored != nil {
		monitored = !*req.Ignored
	}

	var seasonEps []int
	if req.Episode > 0 && s.meta != nil {
		if sm, ok := s.meta.Get(id); ok && sm != nil {
			seen := map[int]bool{}
			for _, ep := range sm.Episodes {
				if ep.Season == req.Season && !seen[ep.Number] {
					seen[ep.Number] = true
					seasonEps = append(seasonEps, ep.Number)
				}
			}
			for _, f := range sm.Disk.Files {
				if f.Season == req.Season && f.Episode > 0 && !seen[f.Episode] {
					seen[f.Episode] = true
					seasonEps = append(seasonEps, f.Episode)
				}
			}
			sort.Ints(seasonEps)
		}
	}

	var updated watchlist.Series
	_, err := s.store.Mutate(r.Context(), func(wl *watchlist.Watchlist) error {
		apply := func(list []watchlist.Series) bool {
			for i := range list {
				if list[i].ID != id {
					continue
				}
				sr := &list[i]
				if req.Episode > 0 {
					sr.SetEpisodeMonitored(req.Season, req.Episode, monitored, seasonEps, s.store.RouterMediaRoot())
				} else {
					sr.SetSeasonMonitored(req.Season, monitored, s.store.RouterMediaRoot())
				}
				updated = *sr
				return true
			}
			return false
		}
		if !apply(wl.Anime) && !apply(wl.Shows) {
			return os.ErrNotExist
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeErr(w, http.StatusNotFound, "series not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "series": updated})
}

func (s *Server) handleApplyMonitorPreset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Preset string `json:"preset"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	var knownSeasons []int
	var epRefs []watchlist.EpisodeRef
	if s.meta != nil {
		if sm, ok := s.meta.Get(id); ok && sm != nil {
			knownSeasons, epRefs = metaToMonitorRefs(sm)
		}
	}

	var updated watchlist.Series
	_, err := s.store.Mutate(r.Context(), func(wl *watchlist.Watchlist) error {
		apply := func(list []watchlist.Series) bool {
			for i := range list {
				if list[i].ID != id {
					continue
				}
				if err := list[i].ApplyMonitorPreset(req.Preset, knownSeasons, epRefs, s.store.RouterMediaRoot()); err != nil {
					return false
				}
				updated = list[i]
				return true
			}
			return false
		}
		if !apply(wl.Anime) && !apply(wl.Shows) {
			if _, ok := wl.FindByID(id); !ok {
				return os.ErrNotExist
			}
			return fmt.Errorf("unknown preset %q", req.Preset)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeErr(w, http.StatusNotFound, "series not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "series": updated})
}

func (s *Server) handleDeleteSeries(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, err := s.store.Mutate(r.Context(), func(wl *watchlist.Watchlist) error {
		removed := false
		filter := func(list []watchlist.Series) []watchlist.Series {
			out := make([]watchlist.Series, 0, len(list))
			for _, sr := range list {
				if sr.ID == id {
					removed = true
					continue
				}
				out = append(out, sr)
			}
			return out
		}
		wl.Anime = filter(wl.Anime)
		wl.Shows = filter(wl.Shows)
		if !removed {
			return os.ErrNotExist
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeErr(w, http.StatusNotFound, "series not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.meta.Delete(id)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

// --- Safe Preview Rename & Execute via Router WebDAV MOVE ---

type RenameCandidate struct {
	Season     int    `json:"season"`
	Episode    int    `json:"episode"`
	OldRelPath string `json:"old_rel_path"`
	NewRelPath string `json:"new_rel_path"`
	OldWebDAV  string `json:"old_webdav"`
	NewWebDAV  string `json:"new_webdav"`
	Seeding    bool   `json:"seeding"`
}

func (s *Server) downloaderName() string {
	if s.tx == nil {
		return "none"
	}
	return s.tx.Name()
}

func (s *Server) storageEnabled() bool {
	return s.storage != nil && s.storage.Enabled()
}

func (s *Server) storageName() string {
	if s.storage == nil {
		return "none"
	}
	return s.storage.Name()
}

func (s *Server) storageHardlinks() bool {
	return s.storage != nil && s.storage.Enabled() && s.storage.SupportsHardlinks()
}

// davPrefix reports the storage path prefix that media lives under, falling
// back to the historical /media/ layout when no storage backend is configured.
func (s *Server) davPrefix() string {
	if s.storage != nil && s.storage.Enabled() {
		return s.storage.Prefix()
	}
	return "/media/"
}

func (s *Server) buildRenamePlan(ctx context.Context, sr watchlist.Series, sm *metadata.SeriesMeta) []RenameCandidate {
	sub := "Anime"
	if sr.Kind == watchlist.KindShows {
		sub = "Shows"
	}
	disk := scanner.ScanSeries(s.mediaMountRoot, sub, sr.Folder)
	var torrents []transmission.Torrent
	if s.tx != nil {
		torrents, _ = s.tx.List(ctx)
	}
	// Map episode titles from metadata
	epTitles := map[string]string{}
	if sm != nil {
		for _, ep := range sm.Episodes {
			if ep.Title != "" && !isPlaceholderEpisodeTitle(ep.Title) {
				epTitles[epKey(ep.Season, ep.Number)] = ep.Title
			}
		}
	}

	// Series prefix follows the display title (falling back to the folder),
	// sanitized to avoid unsafe filesystem characters.
	seriesPrefix := strings.TrimSpace(sr.Title)
	if seriesPrefix == "" {
		seriesPrefix = sr.Folder
	}
	seriesPrefix = watchlist.SanitizeFolderName(seriesPrefix)

	isSeeding := func(filename string) bool {
		low := strings.ToLower(filename)
		for _, t := range torrents {
			if t.Status == 0 { // stopped
				continue
			}
			if strings.Contains(strings.ToLower(t.Name), low) || strings.Contains(low, strings.ToLower(t.Name)) {
				return true
			}
		}
		return false
	}

	existingRel := make(map[string]bool, len(disk.Files))
	for _, f := range disk.Files {
		existingRel[filepath.ToSlash(f.RelPath)] = true
	}

	namingCfg := s.stateStore.Snapshot().Naming
	var plan []RenameCandidate
	for _, f := range disk.Files {
		if f.Season <= 0 || f.Episode <= 0 {
			continue
		}
		ext := filepath.Ext(f.Filename)
		epTitle := epTitles[epKey(f.Season, f.Episode)]
		qTitle := scanner.FormatQualityTitle(f.Source, f.Quality, f.Proper)
		newRel := naming.FormatEpisodePath(namingCfg, naming.EpisodeInput{
			SeriesTitle:  seriesPrefix,
			Season:       f.Season,
			Episode:      f.Episode,
			EpisodeTitle: epTitle,
			QualityTitle: qTitle,
			Ext:          ext,
		})
		oldRel := filepath.ToSlash(f.RelPath)
		if oldRel == newRel {
			continue
		}
		seeding := isSeeding(f.Filename)
		if seeding && existingRel[newRel] {
			// Already hardlinked/copied to target while source keeps seeding.
			continue
		}
		baseDAV := fmt.Sprintf("%s/%s/%s", strings.TrimRight(s.davPrefix(), "/"), sub, sr.Folder)
		plan = append(plan, RenameCandidate{
			Season:     f.Season,
			Episode:    f.Episode,
			OldRelPath: oldRel,
			NewRelPath: newRel,
			OldWebDAV:  baseDAV + "/" + oldRel,
			NewWebDAV:  baseDAV + "/" + newRel,
			Seeding:    seeding,
		})
	}
	return plan
}

// organizeSeries organizes eligible files of a single series into the
// Sonarr-compatible naming schema. When the storage backend supports hardlinks,
// seeding files are hardlinked (or atomically copied on EXDEV) without moving
// or touching the active seed.
func (s *Server) organizeSeries(ctx context.Context, sr watchlist.Series) (renamed int, skippedSeeding int, errs []string) {
	if !s.storageEnabled() {
		return 0, 0, nil
	}
	sm, _ := s.meta.Get(sr.ID)
	plan := s.buildRenamePlan(ctx, sr, sm)
	for _, it := range plan {
		if it.Seeding {
			if !s.storageHardlinks() {
				skippedSeeding++
				continue
			}
			if err := s.storage.LinkOrMove(ctx, it.OldWebDAV, it.NewWebDAV); err != nil {
				if !errors.Is(err, os.ErrExist) {
					errs = append(errs, fmt.Sprintf("%s: %v", it.OldRelPath, err))
				}
			} else {
				renamed++
			}
			continue
		}
		if err := s.storage.Move(ctx, it.OldWebDAV, it.NewWebDAV); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", it.OldRelPath, err))
		} else {
			renamed++
		}
	}
	if renamed > 0 {
		s.meta.RescanSeries(sr)
	}
	return renamed, skippedSeeding, errs
}

// OrganizeCompleted runs automatic organization when enabled and media is
// mounted. It is a cheap no-op otherwise (zero disk/storage I/O).
func (s *Server) OrganizeCompleted(ctx context.Context) int {
	if !s.stateStore.Snapshot().AutoOrganizeCompleted || !s.storageEnabled() || !scanner.IsMounted(s.mediaMountRoot) {
		return 0
	}
	wl, err := s.store.Load()
	if err != nil {
		log.Printf("auto-organize: load watchlist: %v", err)
		return 0
	}
	total := 0
	for _, sr := range wl.All() {
		renamed, _, errs := s.organizeSeries(ctx, sr)
		if renamed > 0 {
			total += renamed
		}
		for _, e := range errs {
			log.Printf("auto-organize %s: %s", sr.Folder, e)
		}
	}
	if renamed := s.organizeLibraryItems(ctx); renamed > 0 {
		total += renamed
	}
	if total > 0 {
		s.triggerRescanWebhook()
	}
	return total
}

func (s *Server) handleRenamePreview(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	wl, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	sr, ok := wl.FindByID(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "series not found")
		return
	}
	sm, _ := s.meta.Get(sr.ID)
	plan := s.buildRenamePlan(r.Context(), sr, sm)
	if plan == nil {
		plan = []RenameCandidate{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"webdav_enabled": s.storageEnabled(),
		"items":          plan,
	})
}

func (s *Server) handleRenameExecute(w http.ResponseWriter, r *http.Request) {
	if !s.storageEnabled() {
		writeErr(w, http.StatusServiceUnavailable, "storage backend not configured")
		return
	}
	id := r.PathValue("id")
	wl, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	sr, ok := wl.FindByID(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "series not found")
		return
	}
	renamed, skippedSeeding, errs := s.organizeSeries(r.Context(), sr)
	if renamed > 0 {
		sub := "Anime"
		if sr.Kind == watchlist.KindShows {
			sub = "Shows"
		}
		go s.triggerRescanWithPath(filepath.Join(s.mediaMountRoot, sub, sr.Folder))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              len(errs) == 0,
		"renamed":         renamed,
		"skipped_seeding": skippedSeeding,
		"errors":          errs,
	})
}

// --- On-Demand Subtitles (Keyless OpenSubtitles v3 + WebDAV PUT) ---

func (s *Server) handleSearchSubtitles(w http.ResponseWriter, r *http.Request) {
	imdb := strings.TrimSpace(r.URL.Query().Get("imdb"))
	seriesID := strings.TrimSpace(r.URL.Query().Get("series_id"))
	season, _ := strconv.Atoi(r.URL.Query().Get("season"))
	ep, _ := strconv.Atoi(r.URL.Query().Get("ep"))
	if imdb == "" && seriesID != "" {
		if sm, ok := s.meta.Get(seriesID); ok && sm != nil {
			imdb = sm.IMDbID
		}
	}
	if imdb == "" {
		writeErr(w, http.StatusBadRequest, "imdb_id required for subtitle search")
		return
	}
	list, err := s.subs.Search(r.Context(), imdb, season, ep)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"imdb_id":        imdb,
		"webdav_enabled": s.storageEnabled(),
		"subtitles":      list,
	})
}

// sanitizeSubtitleLang picks the short tag used in the sidecar filename, normalized
// to a canonical language and stripped to [a-z0-9-] so it can never contain a path
// separator.
func sanitizeSubtitleLang(lang string) string {
	var b strings.Builder
	for _, r := range subtitles.NormalizeLang(lang) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "en"
	}
	return b.String()
}

func (s *Server) handleDownloadSubtitle(w http.ResponseWriter, r *http.Request) {
	if !s.storageEnabled() {
		writeErr(w, http.StatusServiceUnavailable, "storage backend not configured")
		return
	}
	var req struct {
		URL      string `json:"url"`
		Lang     string `json:"lang"`
		SeriesID string `json:"series_id"`
		VideoRel string `json:"video_rel_path"`
		MovieRel string `json:"movie_rel_path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	lang := sanitizeSubtitleLang(req.Lang)

	var davTarget string
	if req.SeriesID != "" && req.VideoRel != "" {
		wl, err := s.store.Load()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		sr, ok := wl.FindByID(req.SeriesID)
		if !ok {
			writeErr(w, http.StatusNotFound, "series not found")
			return
		}
		sub := "Anime"
		if sr.Kind == watchlist.KindShows {
			sub = "Shows"
		}
		rel := filepath.ToSlash(req.VideoRel)
		base := strings.TrimSuffix(rel, path.Ext(rel))
		davTarget = fmt.Sprintf("%s/%s/%s/%s.%s.srt", strings.TrimRight(s.davPrefix(), "/"), sub, sr.Folder, base, lang)
	} else if req.MovieRel != "" {
		rel := strings.TrimPrefix(filepath.ToSlash(req.MovieRel), "/")
		sub := "Movies"
		for _, spec := range library.AllSpecs() {
			prefix := spec.SubDir + "/"
			if strings.HasPrefix(rel, prefix) {
				sub = spec.SubDir
				rel = strings.TrimPrefix(rel, prefix)
				break
			}
		}
		if rel == "" || strings.Contains(rel, "..") {
			writeErr(w, http.StatusBadRequest, "invalid movie_rel_path")
			return
		}
		base := strings.TrimSuffix(rel, path.Ext(rel))
		davTarget = fmt.Sprintf("%s/%s/%s.%s.srt", strings.TrimRight(s.davPrefix(), "/"), sub, base, lang)
	} else {
		writeErr(w, http.StatusBadRequest, "series_id+video_rel_path or movie_rel_path required")
		return
	}

	raw, err := s.subs.Download(r.Context(), req.URL)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if err := s.storage.Put(r.Context(), davTarget, raw); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if req.SeriesID != "" {
		s.stateStore.RecordSubtitleHistory(state.SubtitleHistoryEntry{
			Kind:        "episode",
			TargetID:    req.SeriesID,
			Title:       path.Base(req.VideoRel),
			Language:    lang,
			Provider:    "opensubtitles",
			SubPath:     davTarget,
			Description: "Downloaded subtitle via Flintarr",
		})
	} else if req.MovieRel != "" {
		s.stateStore.RecordSubtitleHistory(state.SubtitleHistoryEntry{
			Kind:        "movie",
			TargetID:    req.MovieRel,
			Title:       path.Base(req.MovieRel),
			Language:    lang,
			Provider:    "opensubtitles",
			SubPath:     davTarget,
			Description: "Downloaded subtitle via Flintarr",
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "saved_to": davTarget, "bytes": len(raw)})
}

// --- Wanted (Missing & Cutoff Unmet — respects MonitorMode, Begin, Ignored) ---

type WantedItem struct {
	SeriesID       string         `json:"series_id"`
	SeriesTitle    string         `json:"series_title"`
	Kind           watchlist.Kind `json:"kind"`
	PosterURL      string         `json:"poster_url,omitempty"`
	IMDbID         string         `json:"imdb_id,omitempty"`
	Season         int            `json:"season"`
	Number         int            `json:"number"`
	Title          string         `json:"title"`
	AirDate        string         `json:"air_date,omitempty"`
	AirTime        string         `json:"air_time,omitempty"`
	CurrentQuality string         `json:"current_quality,omitempty"`
	TargetQuality  string         `json:"target_quality,omitempty"`
	Filename       string         `json:"filename,omitempty"`
	SearchQuery    string         `json:"search_query"`
	DownloadDir    string         `json:"download_dir"`
}

func (s *Server) resolveProfile(sr watchlist.Series) *state.QualityProfile {
	if sr.ProfileID != "" {
		if p := s.stateStore.FindProfile(sr.ProfileID); p != nil {
			return p
		}
	}
	if sr.Kind == watchlist.KindShows {
		return s.stateStore.FindProfile("tv-1080p")
	}
	return s.stateStore.FindProfile("anime-1080p")
}

func (s *Server) buildWanted(wl watchlist.Watchlist, metaMap map[string]*metadata.SeriesMeta, torrents []transmission.Torrent) (missing []WantedItem, cutoff []WantedItem) {
	now := time.Now().UTC()
	missing = []WantedItem{}
	cutoff = []WantedItem{}

	for _, sr := range wl.All() {
		if !sr.Monitored {
			continue
		}
		sm, ok := metaMap[sr.ID]
		if !ok || sm == nil {
			continue
		}
		explicit := sr.HasExplicitMonitoring() || sr.Begin != ""
		mode := effectiveMonitorMode(sr, len(sm.Disk.Files))
		if !explicit && mode == "none" {
			continue
		}
		latestSeason := sr.ActiveSeason
		for _, sn := range sm.Seasons {
			if sn.Number > latestSeason {
				latestSeason = sn.Number
			}
		}
		for _, sn := range sm.Disk.SeasonsOnDisk {
			if sn > latestSeason {
				latestSeason = sn
			}
		}

		diskSet := buildDiskSet(sm.Disk.Files, sm.Seasons, sm.XEM)
		imdb := sr.IMDbID
		if imdb == "" {
			imdb = sm.IMDbID
		}
		stem := sr.Title
		if sr.Kind == watchlist.KindAnime && len(sr.AlternateNames) > 0 {
			stem = sr.AlternateNames[0]
		}
		prof := s.resolveProfile(sr)
		targetQ := sr.Quality
		if targetQ == "" && prof != nil && prof.TargetQuality != "" {
			targetQ = prof.TargetQuality
		}
		if targetQ == "" {
			targetQ = "1080p"
		}

		for _, ep := range sm.Episodes {
			if ep.AirTime == "" {
				continue
			}
			t, err := time.Parse(time.RFC3339, ep.AirTime)
			if err != nil || !t.Before(now) {
				continue
			}
			if !sr.IsEpisodeMonitored(ep.Season, ep.Number) {
				continue
			}
			if !explicit {
				switch mode {
				case "future":
					// Only flag recently aired misses (last 14 days) when no explicit season selection exists
					if t.Before(now.AddDate(0, 0, -14)) {
						continue
					}
				case "current":
					if ep.Season != latestSeason {
						continue
					}
				}
			}
			if diskSet[epKey(ep.Season, ep.Number)] {
				continue
			}
			if matchTorrent(torrents, sr, ep.Season, ep.Number) != nil {
				continue
			}
			dd, _ := s.store.DownloadDir(sr, ep.Season)
			qSeason, qEp := sr.ApplySceneOffset(ep.Season, ep.Number)
			sq := fmt.Sprintf("%s S%02dE%02d", sr.Title, qSeason, qEp)
			if sr.Kind == watchlist.KindAnime {
				sq = fmt.Sprintf("%s %02d 1080p", stem, qEp)
			}
			missing = append(missing, WantedItem{
				SeriesID:      sr.ID,
				SeriesTitle:   sr.Title,
				Kind:          sr.Kind,
				PosterURL:     sm.PosterURL,
				IMDbID:        imdb,
				Season:        ep.Season,
				Number:        ep.Number,
				Title:         ep.Title,
				AirDate:       ep.AirDate,
				AirTime:       ep.AirTime,
				TargetQuality: targetQ,
				SearchQuery:   sq,
				DownloadDir:   dd,
			})
		}

		// Cutoff unmet
		if strings.Contains(targetQ, "1080p") || strings.Contains(targetQ, "2160p") {
			for _, f := range sm.Disk.Files {
				if !sr.IsSeasonMonitored(f.Season) || sr.IsEpisodeExplicitlyUnmonitored(f.Season, f.Episode) {
					continue
				}
				if strings.Contains(targetQ, "2160p") {
					if f.Quality == "2160p" {
						continue
					}
				} else if f.Quality == "1080p" || f.Quality == "2160p" {
					continue
				}
				dd, _ := s.store.DownloadDir(sr, f.Season)
				qSeason, qEp := sr.ApplySceneOffset(f.Season, f.Episode)
				sq := fmt.Sprintf("%s S%02dE%02d %s", sr.Title, qSeason, qEp, targetQ)
				if sr.Kind == watchlist.KindAnime {
					sq = fmt.Sprintf("%s %02d %s", stem, qEp, targetQ)
				}
				cq := f.Quality
				if cq == "" {
					cq = "unknown"
				}
				cutoff = append(cutoff, WantedItem{
					SeriesID:       sr.ID,
					SeriesTitle:    sr.Title,
					Kind:           sr.Kind,
					PosterURL:      sm.PosterURL,
					IMDbID:         imdb,
					Season:         f.Season,
					Number:         f.Episode,
					Title:          f.Filename,
					CurrentQuality: cq,
					TargetQuality:  targetQ,
					Filename:       f.Filename,
					SearchQuery:    sq,
					DownloadDir:    dd,
				})
			}
		}
	}

	sort.Slice(missing, func(i, j int) bool { return missing[i].AirTime > missing[j].AirTime })
	sort.Slice(cutoff, func(i, j int) bool {
		if cutoff[i].SeriesTitle != cutoff[j].SeriesTitle {
			return cutoff[i].SeriesTitle < cutoff[j].SeriesTitle
		}
		if cutoff[i].Season != cutoff[j].Season {
			return cutoff[i].Season > cutoff[j].Season
		}
		return cutoff[i].Number > cutoff[j].Number
	})
	return missing, cutoff
}

func (s *Server) countWanted(wl watchlist.Watchlist, metaMap map[string]*metadata.SeriesMeta) (int, int) {
	m, c := s.buildWanted(wl, metaMap, nil)
	lm, lc := s.buildLibraryWanted(nil)
	return len(m) + len(lm), len(c) + len(lc)
}

func (s *Server) handleWanted(w http.ResponseWriter, r *http.Request) {
	wl, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	metaMap, _, _ := s.meta.Snapshot()
	var torrents []transmission.Torrent
	if s.tx != nil {
		torrents, _ = s.tx.List(r.Context())
	}
	missing, cutoff := s.buildWanted(wl, metaMap, torrents)
	missingItems, cutoffItems := s.buildLibraryWanted(torrents)
	writeJSON(w, http.StatusOK, map[string]any{
		"missing":       missing,
		"cutoff_unmet":  cutoff,
		"missing_items": missingItems,
		"cutoff_items":  cutoffItems,
	})
}

// --- Calendar & ICS ---

type CalendarEvent struct {
	SeriesID    string         `json:"series_id"`
	SeriesTitle string         `json:"series_title"`
	Kind        watchlist.Kind `json:"kind"`
	PosterURL   string         `json:"poster_url,omitempty"`
	IMDbID      string         `json:"imdb_id,omitempty"`
	Year        int            `json:"year,omitempty"`
	Season      int            `json:"season"`
	Number      int            `json:"number"`
	Title       string         `json:"title"`
	AirTime     string         `json:"air_time"`
	AirDate     string         `json:"air_date"`
	Status      string         `json:"status"`
	PercentDone float64        `json:"percent_done,omitempty"`
	DownloadDir string         `json:"download_dir"`
}

func (s *Server) handleCalendar(w http.ResponseWriter, r *http.Request) {
	wl, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	now := time.Now().UTC()
	from := now.AddDate(0, 0, -14)
	to := now.AddDate(0, 0, 45)
	if fs := r.URL.Query().Get("from"); fs != "" {
		if t, err := time.Parse("2006-01-02", fs); err == nil {
			from = t
		}
	}
	if ts := r.URL.Query().Get("to"); ts != "" {
		if t, err := time.Parse("2006-01-02", ts); err == nil {
			to = t.Add(24 * time.Hour)
		}
	}
	includeUnmonitored := r.URL.Query().Get("include_unmonitored") == "1"

	metaMap, refreshedAt, refreshing := s.meta.Snapshot()
	var torrents []transmission.Torrent
	if s.tx != nil {
		torrents, _ = s.tx.List(r.Context())
	}

	events := make([]CalendarEvent, 0, 64)
	for _, sr := range wl.All() {
		if !sr.Monitored && !includeUnmonitored {
			continue
		}
		sm, ok := metaMap[sr.ID]
		if !ok || sm == nil {
			continue
		}
		diskSet := buildDiskSet(sm.Disk.Files, sm.Seasons, sm.XEM)
		for _, ep := range sm.Episodes {
			if ep.AirTime == "" {
				continue
			}
			t, err := time.Parse(time.RFC3339, ep.AirTime)
			if err != nil || t.Before(from) || t.After(to) {
				continue
			}
			if !sr.IsEpisodeMonitored(ep.Season, ep.Number) && !includeUnmonitored {
				continue
			}
			status := "unaired"
			pct := 0.0
			if diskSet[epKey(ep.Season, ep.Number)] {
				status = "downloaded"
				pct = 1.0
			} else if tor := matchTorrent(torrents, sr, ep.Season, ep.Number); tor != nil {
				status = "downloading"
				pct = tor.PercentDone
			} else if t.Before(now) {
				status = "missing"
			}
			dd, _ := s.store.DownloadDir(sr, ep.Season)
			imdb := sr.IMDbID
			if imdb == "" {
				imdb = sm.IMDbID
			}
			events = append(events, CalendarEvent{
				SeriesID:    sr.ID,
				SeriesTitle: sr.Title,
				Kind:        sr.Kind,
				PosterURL:   sm.PosterURL,
				IMDbID:      imdb,
				Season:      ep.Season,
				Number:      ep.Number,
				Title:       ep.Title,
				AirTime:     ep.AirTime,
				AirDate:     t.Format("2006-01-02"),
				Status:      status,
				PercentDone: pct,
				DownloadDir: dd,
			})
		}
	}
	events = append(events, s.libraryCalendarEvents(now, from, to, includeUnmonitored, torrents)...)
	sort.Slice(events, func(i, j int) bool { return events[i].AirTime < events[j].AirTime })

	writeJSON(w, http.StatusOK, map[string]any{
		"from":         from.Format("2006-01-02"),
		"to":           to.Format("2006-01-02"),
		"refreshed_at": refreshedAt,
		"refreshing":   refreshing,
		"events":       events,
	})
}

func (s *Server) handleICS(w http.ResponseWriter, r *http.Request) {
	wl, err := s.store.Load()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	metaMap, _, _ := s.meta.Snapshot()
	now := time.Now().UTC()
	ics := s.injectLibraryICS(metadata.BuildICS(wl, metaMap, now), now)
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="flintarr-calendar.ics"`)
	_, _ = w.Write([]byte(ics))
}

// --- Mini-Seerr Discover & Search ---

func (s *Server) handleDiscover(w http.ResponseWriter, r *http.Request) {
	rawKind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind")))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	switch rawKind {
	case "book", "books", "comic", "comics", "manga", "music":
		s.handleCatalogDiscover(w, r, rawKind, q)
		return
	}
	if rawKind == "movie" || rawKind == "movies" {
		if q == "" {
			writeJSON(w, http.StatusOK, map[string]any{"results": []any{}})
			return
		}
		items, err := s.meta.SearchMoviesMeta(r.Context(), q)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		diskMovies := scanner.ScanMovies(s.mediaMountRoot)
		stSnap := s.stateStore.Snapshot()
		mediaItems := s.stateStore.MediaItemsByType(library.TypeMovie)
		type movieDiscoverItem struct {
			Title     string  `json:"title"`
			Subtitle  string  `json:"subtitle,omitempty"`
			Year      int     `json:"year,omitempty"`
			PosterURL string  `json:"poster_url,omitempty"`
			IMDbID    string  `json:"imdb_id,omitempty"`
			AniListID int     `json:"anilist_id,omitempty"`
			Rating    float64 `json:"rating,omitempty"`
			Status    string  `json:"status,omitempty"`
			Overview  string  `json:"overview,omitempty"`
			InLibrary bool    `json:"in_library"`
			InWanted  bool    `json:"in_wanted"`
		}
		out := make([]movieDiscoverItem, 0, len(items))
		for _, it := range items {
			onDisk := movieOnDisk(diskMovies, it.Title, it.Year)
			inTracked := isMovieInLibraryItems(mediaItems, it.Title, it.IMDbID, it.Year)
			inLegacy := isMovieInWanted(stSnap.WantedMovies, it.Title, it.IMDbID, it.Year)
			out = append(out, movieDiscoverItem{
				Title:     it.Title,
				Subtitle:  it.Subtitle,
				Year:      it.Year,
				PosterURL: it.PosterURL,
				IMDbID:    it.IMDbID,
				AniListID: it.AniListID,
				Rating:    it.Rating,
				Status:    it.Status,
				Overview:  it.Overview,
				InLibrary: onDisk || inTracked || inLegacy,
				InWanted:  onDisk || inTracked || inLegacy,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"results": out})
		return
	}
	kind := watchlist.Kind(rawKind)
	if kind != watchlist.KindAnime && kind != watchlist.KindShows {
		kind = watchlist.KindAnime
	}
	if q == "" {
		writeJSON(w, http.StatusOK, map[string]any{"results": []any{}})
		return
	}
	items, err := s.meta.Discover(r.Context(), kind, q)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": items})
}

func (s *Server) handleDiscoverBrowse(w http.ResponseWriter, r *http.Request) {
	tab := strings.TrimSpace(r.URL.Query().Get("tab"))
	if tab == "" {
		tab = "anime_airing"
	}
	if tab == "movies_trending" {
		movies, err := s.searcher.TrendingMovies(r.Context(), s.configuredIndexers())
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		if movies == nil {
			movies = []search.CatalogMovie{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"tab": tab, "movies": movies})
		return
	}

	items, err := s.meta.BrowseDiscover(r.Context(), tab)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}

	// Mark items already in library
	wl, _ := s.store.Load()
	metaMap, _, _ := s.meta.Snapshot()
	inLibByTitle := map[string]string{}
	inLibByAni := map[int]string{}
	inLibByTV := map[int]string{}
	for _, sr := range wl.All() {
		inLibByTitle[strings.ToLower(sr.Title)] = sr.ID
		for _, a := range sr.AlternateNames {
			inLibByTitle[strings.ToLower(a)] = sr.ID
		}
		if sr.AniListID > 0 {
			inLibByAni[sr.AniListID] = sr.ID
		}
		if sr.TVMazeID > 0 {
			inLibByTV[sr.TVMazeID] = sr.ID
		}
		if sm, ok := metaMap[sr.ID]; ok && sm != nil {
			if sm.AniListID > 0 {
				inLibByAni[sm.AniListID] = sr.ID
			}
			if sm.TVMazeID > 0 {
				inLibByTV[sm.TVMazeID] = sr.ID
			}
		}
	}

	type browseItem struct {
		metadata.DiscoverItem
		InLibrary bool   `json:"in_library"`
		SeriesID  string `json:"series_id,omitempty"`
	}
	out := make([]browseItem, 0, len(items))
	for _, it := range items {
		bi := browseItem{DiscoverItem: it}
		if id, ok := inLibByAni[it.AniListID]; ok && it.AniListID > 0 {
			bi.InLibrary = true
			bi.SeriesID = id
		} else if id, ok := inLibByTV[it.TVMazeID]; ok && it.TVMazeID > 0 {
			bi.InLibrary = true
			bi.SeriesID = id
		} else if id, ok := inLibByTitle[strings.ToLower(it.Title)]; ok {
			bi.InLibrary = true
			bi.SeriesID = id
		}
		out = append(out, bi)
	}
	writeJSON(w, http.StatusOK, map[string]any{"tab": tab, "items": out})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	imdb := strings.TrimSpace(r.URL.Query().Get("imdb"))
	seriesID := strings.TrimSpace(r.URL.Query().Get("series_id"))
	onlyIdx := strings.TrimSpace(r.URL.Query().Get("indexer"))
	season, _ := strconv.Atoi(r.URL.Query().Get("season"))
	epStr := r.URL.Query().Get("ep")
	if epStr == "" {
		epStr = r.URL.Query().Get("episode")
	}
	episode, _ := strconv.Atoi(epStr)
	year, _ := strconv.Atoi(r.URL.Query().Get("year"))

	var prof *state.QualityProfile
	var mustC, mustNot []string

	if seriesID != "" {
		if wl, err := s.store.Load(); err == nil {
			if sr, ok := wl.FindByID(seriesID); ok {
				prof = s.resolveProfile(sr)
				mustC = sr.MustContain
				mustNot = sr.MustNotContain
				if kind == "" {
					kind = string(sr.Kind)
				}
				if imdb == "" {
					imdb = sr.IMDbID
				}
			}
		}
		if sm, ok := s.meta.Get(seriesID); ok && sm != nil {
			if imdb == "" {
				imdb = sm.IMDbID
			}
			if q == "" {
				q = sm.Title
			}
		}
	}
	if kind == "" {
		kind = "anime"
	}
	if q == "" && imdb == "" {
		writeErr(w, http.StatusBadRequest, "query q or imdb is required")
		return
	}

	stSnap := s.stateStore.Snapshot()
	res := s.multiSearch(r.Context(), search.MultiSearchRequest{
		Query:          q,
		Kind:           kind,
		IMDbID:         imdb,
		Season:         season,
		Episode:        episode,
		Year:           year,
		OnlyIndexer:    onlyIdx,
		Enabled:        stSnap.Indexers,
		Scoring:        stSnap.Scoring,
		Profile:        prof,
		MustContain:    mustC,
		MustNotContain: mustNot,
		Blocked:        s.stateStore.BlockedHashes(),
	})
	writeJSON(w, http.StatusOK, res)
}

type grabReq struct {
	URL         string `json:"url"`
	DownloadDir string `json:"download_dir"`
	SeriesID    string `json:"series_id"`
	Season      int    `json:"season"`
	MovieTitle  string `json:"movie_title"`
	Label       string `json:"label"`
}

func (s *Server) handleGrab(w http.ResponseWriter, r *http.Request) {
	if s.tx == nil {
		writeErr(w, http.StatusServiceUnavailable, "transmission client not configured")
		return
	}
	var req grabReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	res, targetDir, status, err := s.doGrab(r.Context(), req)
	if err != nil {
		writeErr(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"download_dir": targetDir,
		"result":       res,
	})
}

func (s *Server) doGrab(ctx context.Context, req grabReq) (transmission.AddResult, string, int, error) {
	req.URL = strings.TrimSpace(req.URL)
	if req.URL == "" || (!strings.HasPrefix(req.URL, "magnet:") && !strings.HasPrefix(req.URL, "http://") && !strings.HasPrefix(req.URL, "https://")) {
		return transmission.AddResult{}, "", http.StatusBadRequest, errors.New("url must be a magnet link or http(s) torrent URL")
	}
	if !scanner.IsMounted(s.mediaMountRoot) {
		return transmission.AddResult{}, "", http.StatusServiceUnavailable, errors.New("media drive is not mounted")
	}

	var targetDir string
	var err error
	switch {
	case req.DownloadDir != "":
		targetDir, err = s.store.ValidateTargetDir(req.DownloadDir)
	case req.SeriesID != "":
		wl, lerr := s.store.Load()
		if lerr != nil {
			return transmission.AddResult{}, "", http.StatusInternalServerError, lerr
		}
		sr, ok := wl.FindByID(req.SeriesID)
		if !ok {
			return transmission.AddResult{}, "", http.StatusNotFound, errors.New("series not found")
		}
		targetDir, err = s.store.DownloadDir(sr, req.Season)
	case req.MovieTitle != "":
		targetDir, err = s.store.MovieDownloadDir(req.MovieTitle)
	default:
		return transmission.AddResult{}, "", http.StatusBadRequest, errors.New("download_dir, series_id, or movie_title is required")
	}
	if err != nil {
		return transmission.AddResult{}, "", http.StatusBadRequest, err
	}

	res, err := s.addTorrentURL(ctx, req.URL, req.Label, targetDir, false)
	if err != nil {
		return transmission.AddResult{}, "", http.StatusBadGateway, err
	}
	if notifier, ns := s.activeNotifier(); notifier != nil && notifier.Enabled() && ns.OnGrab {
		name := res.Name
		if name == "" {
			name = req.Label
		}
		go func() {
			nctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			_ = notifier.SendEvent(nctx, "grab", "Flintarr Grabbed", fmt.Sprintf("%s -> %s", name, targetDir))
		}()
	}
	return res, targetDir, http.StatusOK, nil
}

type autoGrabReq struct {
	Query       string `json:"query"`
	Kind        string `json:"kind"`
	IMDbID      string `json:"imdb_id"`
	SeriesID    string `json:"series_id"`
	Season      int    `json:"season"`
	Episode     int    `json:"episode"`
	DownloadDir string `json:"download_dir"`
	MovieTitle  string `json:"movie_title"`
}

func (s *Server) handleAutoGrab(w http.ResponseWriter, r *http.Request) {
	if s.tx == nil {
		writeErr(w, http.StatusServiceUnavailable, "transmission not configured")
		return
	}
	var req autoGrabReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	var prof *state.QualityProfile
	var mustC, mustNot []string
	if req.SeriesID != "" {
		if wl, err := s.store.Load(); err == nil {
			if sr, ok := wl.FindByID(req.SeriesID); ok {
				prof = s.resolveProfile(sr)
				mustC = sr.MustContain
				mustNot = sr.MustNotContain
				if req.Kind == "" {
					req.Kind = string(sr.Kind)
				}
			}
		}
		if sm, ok := s.meta.Get(req.SeriesID); ok && sm != nil {
			if req.IMDbID == "" {
				req.IMDbID = sm.IMDbID
			}
		}
	}
	stSnap := s.stateStore.Snapshot()
	movieYear := 0
	if req.Kind == "movie" && req.MovieTitle != "" {
		_, movieYear = library.ParseFolderTitleYear(req.MovieTitle)
	}
	srchRes := s.multiSearch(r.Context(), search.MultiSearchRequest{
		Query:          req.Query,
		Kind:           req.Kind,
		IMDbID:         req.IMDbID,
		Season:         req.Season,
		Episode:        req.Episode,
		Year:           movieYear,
		Enabled:        stSnap.Indexers,
		Scoring:        stSnap.Scoring,
		Profile:        prof,
		MustContain:    mustC,
		MustNotContain: mustNot,
		Blocked:        s.stateStore.BlockedHashes(),
	})

	var best *search.Release
	for i := range srchRes.Releases {
		if !srchRes.Releases[i].Rejected && srchRes.Releases[i].DownloadURL != "" {
			best = &srchRes.Releases[i]
			break
		}
	}
	if best == nil {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("no eligible release passed scoring/blocklist across %d candidates", len(srchRes.Releases)))
		return
	}

	addRes, targetDir, status, err := s.doGrab(r.Context(), grabReq{
		URL:         best.DownloadURL,
		DownloadDir: req.DownloadDir,
		SeriesID:    req.SeriesID,
		Season:      req.Season,
		MovieTitle:  req.MovieTitle,
		Label:       best.Title,
	})
	if err != nil {
		writeErr(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"grabbed":      best,
		"download_dir": targetDir,
		"result":       addRes,
	})
}

// --- Queue, Turtle Mode (Alt-Speed), Blocklist & Blocklist-Retry ---

func (s *Server) handleQueue(w http.ResponseWriter, r *http.Request) {
	if s.tx == nil {
		writeErr(w, http.StatusServiceUnavailable, "transmission not configured")
		return
	}
	list, err := s.tx.List(r.Context())
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	speed, _ := s.tx.GetSpeedState(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"torrents":             list,
		"speed":                speed,
		"downloader":           s.downloaderName(),
		"transmission_web_url": s.transmissionWebURL,
	})
}

func (s *Server) handleAltSpeed(w http.ResponseWriter, r *http.Request) {
	if s.tx == nil {
		writeErr(w, http.StatusServiceUnavailable, "transmission not configured")
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := s.tx.SetAltSpeed(r.Context(), req.Enabled); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	speed, _ := s.tx.GetSpeedState(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "speed": speed})
}

func (s *Server) handleQueueAction(w http.ResponseWriter, r *http.Request) {
	if s.tx == nil {
		writeErr(w, http.StatusServiceUnavailable, "transmission not configured")
		return
	}
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid torrent id")
		return
	}
	action := r.PathValue("action")
	if err := s.tx.Action(r.Context(), id, action); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "action": action})
}

func (s *Server) handleBlocklistRetry(w http.ResponseWriter, r *http.Request) {
	if s.tx == nil {
		writeErr(w, http.StatusServiceUnavailable, "transmission not configured")
		return
	}
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid torrent id")
		return
	}
	tor, err := s.tx.Get(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	_ = s.stateStore.AddBlocklist(state.BlocklistEntry{
		Hash:   tor.Hash,
		Title:  tor.Name,
		Reason: "Blocklist & Retry from Queue",
	})
	if err := s.tx.Action(r.Context(), id, "delete"); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}

	kind := "anime"
	if strings.Contains(tor.DownloadDir, "/Shows/") {
		kind = "shows"
	} else if strings.Contains(tor.DownloadDir, "/Movies/") {
		kind = "movie"
	}
	season, ep, _, _ := scanner.ParseEpisodeFilename(tor.Name, 1)
	query := tor.Name
	imdb := ""
	var prof *state.QualityProfile
	var mustC, mustNot []string

	if wl, err := s.store.Load(); err == nil {
		for _, sr := range wl.All() {
			if strings.Contains(strings.ToLower(tor.DownloadDir), "/"+strings.ToLower(sr.Folder)) {
				kind = string(sr.Kind)
				prof = s.resolveProfile(sr)
				mustC = sr.MustContain
				mustNot = sr.MustNotContain
				if sm, ok := s.meta.Get(sr.ID); ok && sm != nil && sm.IMDbID != "" {
					imdb = sm.IMDbID
				}
				qSeason, qEp := sr.ApplySceneOffset(season, ep)
				season, ep = qSeason, qEp
				if sr.Kind == watchlist.KindAnime {
					stem := sr.Title
					if len(sr.AlternateNames) > 0 {
						stem = sr.AlternateNames[0]
					}
					if ep > 0 {
						query = fmt.Sprintf("%s %02d 1080p", stem, ep)
					} else {
						query = stem + " 1080p"
					}
				} else if ep > 0 {
					query = fmt.Sprintf("%s S%02dE%02d", sr.Title, season, ep)
				} else {
					query = sr.Title
				}
				break
			}
		}
	}

	stSnap := s.stateStore.Snapshot()
	srchRes := s.multiSearch(r.Context(), search.MultiSearchRequest{
		Query:          query,
		Kind:           kind,
		IMDbID:         imdb,
		Season:         season,
		Episode:        ep,
		Enabled:        stSnap.Indexers,
		Scoring:        stSnap.Scoring,
		Profile:        prof,
		MustContain:    mustC,
		MustNotContain: mustNot,
		Blocked:        s.stateStore.BlockedHashes(),
	})

	var replacement *search.Release
	for i := range srchRes.Releases {
		if !srchRes.Releases[i].Rejected && srchRes.Releases[i].DownloadURL != "" {
			replacement = &srchRes.Releases[i]
			break
		}
	}
	if replacement == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"blocklisted": tor.Hash,
			"replacement": nil,
			"message":     "Removed & blocklisted; no alternate release passed scoring automatically.",
		})
		return
	}

	addRes, targetDir, _, gerr := s.doGrab(r.Context(), grabReq{
		URL:         replacement.DownloadURL,
		DownloadDir: tor.DownloadDir,
		Label:       replacement.Title,
	})
	if gerr != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"blocklisted": tor.Hash,
			"replacement": nil,
			"message":     "Removed & blocklisted; replacement grab failed: " + gerr.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"blocklisted":  tor.Hash,
		"replacement":  replacement,
		"download_dir": targetDir,
		"result":       addRes,
	})
}

func (s *Server) handleGetBlocklist(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"blocklist": s.stateStore.Snapshot().Blocklist,
	})
}

func (s *Server) handleAddBlocklist(w http.ResponseWriter, r *http.Request) {
	var entry state.BlocklistEntry
	if err := json.NewDecoder(r.Body).Decode(&entry); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	if err := s.stateStore.AddBlocklist(entry); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true})
}

func (s *Server) handleDeleteBlocklist(w http.ResponseWriter, r *http.Request) {
	hash := r.PathValue("hash")
	if err := s.stateStore.RemoveBlocklist(hash); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": hash})
}

// --- History, Logs, Actions & Targeted Torrent-Done Webhook ---

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	hist, err := s.fg.History(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, hist)
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	unit := strings.TrimSpace(r.URL.Query().Get("unit"))
	if unit == "" {
		unit = "flexget.service"
	}
	lines, _ := strconv.Atoi(r.URL.Query().Get("lines"))
	out, err := flexget.RecentLogs(r.Context(), unit, lines)
	if err != nil {
		if errors.Is(err, flexget.ErrJournaldUnavailable) {
			writeJSON(w, http.StatusOK, map[string]any{
				"unit":      unit,
				"logs":      "",
				"available": false,
				"message":   "journalctl is not available on this host; view container stdout or service logs directly.",
			})
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"unit": unit, "logs": out, "available": true})
}

func (s *Server) handlePollNow(w http.ResponseWriter, r *http.Request) {
	res, err := s.fg.RunNow(r.Context())
	if s.tx != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			checked, grabbed, errs := s.CheckWantedMovies(ctx)
			if checked > 0 || len(grabbed) > 0 || len(errs) > 0 {
				log.Printf("wanted movie check: checked=%d grabbed=%d errors=%d", checked, len(grabbed), len(errs))
			}
		}()
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error":  err.Error(),
			"result": res,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

func (s *Server) handleRefreshMeta(w http.ResponseWriter, r *http.Request) {
	wl, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if r.URL.Query().Get("mode") == "disk" {
		go s.meta.RescanDisk(wl)
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "mode": "disk"})
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
		defer cancel()
		if err := s.meta.RefreshAll(ctx, wl); err != nil {
			log.Printf("metadata refresh failed: %v", err)
		}
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "status": "refreshing"})
}

func (s *Server) handleTestNotify(w http.ResponseWriter, r *http.Request) {
	notifier, _ := s.activeNotifier()
	if notifier == nil || !notifier.Enabled() {
		writeErr(w, http.StatusBadRequest, "no notification webhook configured yet")
		return
	}
	if err := notifier.SendEvent(r.Context(), "test", "Flintarr Test Alert", "Notifications from Flintarr are working!"); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTorrentDoneHook(w http.ResponseWriter, r *http.Request) {
	// Cap the request body at 1 MiB.
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	rawBody, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "failed to read request body")
		return
	}

	// Verify webhook authenticity when a secret is configured. Accept either
	// a valid HMAC signature header or a Bearer token matching the secret.
	if s.webhookSecret != "" {
		sigOK := notify.VerifySignature(s.webhookSecret, rawBody, r.Header.Get("X-Flintarr-Signature-256"))
		bearerOK := false
		if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
			provided := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
			bearerOK = subtle.ConstantTimeCompare([]byte(provided), []byte(s.webhookSecret)) == 1
		}
		if !sigOK && !bearerOK {
			writeErr(w, http.StatusUnauthorized, "invalid webhook signature")
			return
		}
	}

	var body struct {
		Name string `json:"name"`
		Dir  string `json:"dir"`
		Hash string `json:"hash"`
	}
	_ = json.Unmarshal(rawBody, &body)
	log.Printf("torrent-done webhook: name=%q dir=%q", body.Name, body.Dir)

	go func() {
		var matchedSeries *watchlist.Series
		var matchedSpec *library.TypeSpec
		lowDir := strings.ToLower(filepath.ToSlash(body.Dir))
		for _, spec := range library.AllSpecs() {
			seg := "/" + strings.ToLower(spec.SubDir)
			if strings.Contains(lowDir, seg+"/") || strings.HasSuffix(lowDir, seg) {
				cp := spec
				matchedSpec = &cp
				break
			}
		}
		if wl, err := s.store.Load(); err == nil {
			for _, sr := range wl.All() {
				if strings.Contains(lowDir, "/"+strings.ToLower(sr.Folder)) {
					cp := sr
					matchedSeries = &cp
					break
				}
			}
			if matchedSeries == nil && matchedSpec == nil {
				lowRoot := strings.ToLower(strings.TrimRight(s.store.RouterMediaRoot(), "/"))
				if (lowRoot != "" && strings.Contains(lowDir, lowRoot)) || strings.Contains(lowDir, "/media/") {
					s.meta.RescanDisk(wl)
				}
			}
		}
		if matchedSeries != nil {
			renamed := 0
			if s.stateStore.Snapshot().AutoOrganizeCompleted && s.storageEnabled() {
				octx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				var errs []string
				renamed, _, errs = s.organizeSeries(octx, *matchedSeries)
				cancel()
				if renamed > 0 {
					log.Printf("torrent-done auto-organized %d files for %q", renamed, matchedSeries.Folder)
				}
				for _, e := range errs {
					log.Printf("torrent-done auto-organize %s: %s", matchedSeries.Folder, e)
				}
			}
			if renamed == 0 {
				s.meta.RescanSeries(*matchedSeries)
			}
		}
		if matchedSpec != nil {
			renamed := 0
			if s.stateStore.Snapshot().AutoOrganizeCompleted && s.storageEnabled() {
				octx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				var errs []string
				renamed, _, errs = s.organizeLibrarySpec(octx, *matchedSpec)
				cancel()
				if renamed > 0 {
					log.Printf("torrent-done auto-organized %d files for %s", renamed, matchedSpec.SubDir)
				}
				for _, e := range errs {
					log.Printf("torrent-done auto-organize %s: %s", matchedSpec.SubDir, e)
				}
			}
		}
		rescanPath := ""
		if matchedSeries != nil {
			sub := "Anime"
			if matchedSeries.Kind == watchlist.KindShows {
				sub = "Shows"
			}
			rescanPath = filepath.Join(s.mediaMountRoot, sub, matchedSeries.Folder)
		} else if matchedSpec != nil {
			rescanPath = filepath.Join(s.mediaMountRoot, matchedSpec.SubDir)
		}
		s.triggerRescanWithPath(rescanPath)
		if notifier, ns := s.activeNotifier(); notifier != nil && notifier.Enabled() && ns.OnComplete && body.Name != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			_ = notifier.SendEvent(ctx, "complete", "Flintarr Ready to Watch", fmt.Sprintf("%s finished in %s", body.Name, body.Dir))
		}
	}()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Movies, Catalog Search & Wanted Movies ---

// normalizeMovieTitle lowercases a title and collapses punctuation/whitespace
// into single spaces for fuzzy title comparisons.
func normalizeMovieTitle(title string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteRune(r)
			space = false
		} else {
			space = true
		}
	}
	return b.String()
}

// movieTitleKey returns the canonical normalized title with a trailing year
// stripped, so "Inception" and "Inception (2010)" compare equal.
func movieTitleKey(title string, year int) string {
	n := normalizeMovieTitle(title)
	if year > 0 {
		n = strings.TrimSpace(strings.TrimSuffix(n, " "+strconv.Itoa(year)))
	}
	parts := strings.Fields(n)
	if len(parts) > 1 {
		if y, err := strconv.Atoi(parts[len(parts)-1]); err == nil && y >= 1800 && y <= 2200 {
			parts = parts[:len(parts)-1]
		}
	}
	return strings.Join(parts, " ")
}

// movieDiskTitleKey parses an optional trailing release year from an on-disk
// folder/filename title alongside its normalized key.
func movieDiskTitleKey(title string) (key string, year int) {
	t := strings.TrimSpace(title)
	if strings.HasSuffix(t, ")") {
		if i := strings.LastIndex(t, "("); i > 0 {
			ys := strings.TrimSpace(t[i+1 : len(t)-1])
			if len(ys) == 4 {
				if y, err := strconv.Atoi(ys); err == nil {
					return movieTitleKey(strings.TrimSpace(t[:i]), y), y
				}
			}
		}
	}
	fields := strings.Fields(t)
	if len(fields) > 1 {
		if y, err := strconv.Atoi(fields[len(fields)-1]); err == nil && y >= 1800 && y <= 2200 {
			return movieTitleKey(strings.Join(fields[:len(fields)-1], " "), y), y
		}
	}
	return movieTitleKey(t, 0), 0
}

func movieOnDisk(movies []scanner.MovieFile, title string, year int) bool {
	key := movieTitleKey(title, year)
	if key == "" {
		return false
	}
	for _, mf := range movies {
		dkey, dyear := movieDiskTitleKey(mf.Title)
		if dkey != key {
			continue
		}
		if year > 0 && dyear > 0 && year != dyear {
			continue
		}
		return true
	}
	return false
}

func isMovieInWanted(wanted []state.WantedMovie, title, imdbID string, year int) bool {
	titleKey := movieTitleKey(title, year)
	imdb := strings.TrimSpace(imdbID)
	for _, w := range wanted {
		if imdb != "" && w.IMDbID != "" && strings.EqualFold(strings.TrimSpace(w.IMDbID), imdb) {
			return true
		}
		if titleKey == "" {
			continue
		}
		if movieTitleKey(w.Title, w.Year) != titleKey {
			continue
		}
		if w.Year > 0 && year > 0 && w.Year != year {
			continue
		}
		return true
	}
	return false
}

func (s *Server) handleMovies(w http.ResponseWriter, r *http.Request) {
	movies := scanner.ScanMovies(s.mediaMountRoot)
	if movies == nil {
		movies = []scanner.MovieFile{}
	}
	type wantedMovieView struct {
		state.WantedMovie
		OnDisk bool `json:"on_disk"`
	}
	spec, _ := library.GetSpec(library.TypeMovie)
	scan := library.ScanTypeDir(s.mediaMountRoot, spec)
	snapItems := s.stateStore.MediaItemsByType(library.TypeMovie)
	wanted := make([]wantedMovieView, 0, len(snapItems))
	for _, item := range snapItems {
		onDisk := movieOnDisk(movies, item.Title, item.Year) || len(diskFilesFromScan(scan, spec, item)) > 0
		wanted = append(wanted, wantedMovieView{
			WantedMovie: s.libraryItemToWantedMovie(item),
			OnDisk:      onDisk,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"media_mounted": scanner.IsMounted(s.mediaMountRoot),
		"movies":        movies,
		"wanted":        wanted,
	})
}

func (s *Server) handleSearchMovies(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeErr(w, http.StatusBadRequest, "q is required")
		return
	}
	catalogMovies, catErr := s.searcher.SearchMovieCatalog(r.Context(), s.configuredIndexers(), q)
	if catalogMovies == nil {
		catalogMovies = []search.CatalogMovie{}
	}
	stSnap := s.stateStore.Snapshot()
	multi := s.multiSearch(r.Context(), search.MultiSearchRequest{
		Query:   q,
		Kind:    "movie",
		Enabled: stSnap.Indexers,
		Scoring: stSnap.Scoring,
		Blocked: s.stateStore.BlockedHashes(),
	})
	resp := map[string]any{
		"query":          q,
		"catalog_movies": catalogMovies,
		"releases":       multi.Releases,
		"sources":        multi.Sources,
	}
	if catErr != nil {
		resp["catalog_error"] = catErr.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAddWantedMovie(w http.ResponseWriter, r *http.Request) {
	spec, _ := library.GetSpec(library.TypeMovie)
	var req libraryAddRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	item, _, grabbed, grabErr, err := s.addLibraryItemFromRequest(r.Context(), spec, req)
	if err != nil {
		status := libraryErrorStatus(err)
		if status == http.StatusConflict {
			writeErr(w, status, "movie already in wanted list")
			return
		}
		writeErr(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"movie":      s.libraryItemToWantedMovie(item),
		"grabbed":    grabbed,
		"grab_error": grabErr,
	})
}

func (s *Server) handleUpdateWantedMovie(w http.ResponseWriter, r *http.Request) {
	spec, _ := library.GetSpec(library.TypeMovie)
	id := r.PathValue("id")
	var req libraryUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	item, err := s.applyLibraryUpdate(spec, id, req)
	if err != nil {
		writeErr(w, libraryErrorStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"movie": s.libraryItemToWantedMovie(item),
	})
}

func (s *Server) handleGrabAllWantedMovies(w http.ResponseWriter, r *http.Request) {
	checked, grabbed, errs := s.CheckLibraryItems(r.Context(), library.TypeMovie)
	if grabbed == nil {
		grabbed = []string{}
	}
	if errs == nil {
		errs = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"checked": checked,
		"grabbed": grabbed,
		"errors":  errs,
	})
}

// CheckWantedMovies scans the Movies library and attempts a single best-effort
// auto-grab for each monitored wanted movie that is not on disk and has not
// been grabbed within the last 12 hours. Returns how many were attempted, the
// movie titles grabbed, and any error strings.
func (s *Server) CheckWantedMovies(ctx context.Context) (checked int, grabbed []string, errs []string) {
	return s.CheckLibraryItems(ctx, library.TypeMovie)
}

func (s *Server) handleDeleteWantedMovie(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.stateStore.DeleteMediaItem(library.TypeMovie, id); err != nil {
		writeErr(w, libraryErrorStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

// --- Settings, Indexer Health, Profiles, Notify, Feeds, Sandbox, Backup ---

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	wl, _ := s.store.Load()
	snap := s.stateStore.Snapshot()
	// Mask webhook secret slightly? No, user needs to know if configured; show configured bool + type + redacted placeholder unless changed
	notifyView := map[string]any{
		"type":              snap.Notify.Type,
		"configured":        snap.Notify.URL != "",
		"secret_configured": snap.Notify.Secret != "",
		"on_grab":           snap.Notify.OnGrab,
		"on_complete":       snap.Notify.OnComplete,
	}
	customViews := make([]map[string]any, 0, len(snap.CustomIndexers))
	for _, ci := range snap.CustomIndexers {
		typ := strings.ToLower(strings.TrimSpace(ci.Type))
		if typ == "" {
			typ = "torznab"
		}
		customViews = append(customViews, map[string]any{
			"id":                 ci.ID,
			"name":               ci.Name,
			"type":               typ,
			"url":                search.RedactURLSecrets(ci.URL),
			"api_key_configured": ci.APIKey != "",
			"categories":         ci.Categories,
			"enabled":            ci.Enabled,
		})
	}
	mediaServerViews := mediaServerRedactedViews(snap.MediaServers)
	rootFolders := snap.RootFolders
	if rootFolders == nil {
		rootFolders = []state.RootFolder{}
	}
	importLists := snap.ImportLists
	if importLists == nil {
		importLists = []lists.ImportListConfig{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"api_key":                 s.activeAPIKey(),
		"api_key_overridden":      s.apiKeyOverride != "",
		"indexers":                snap.Indexers,
		"indexer_catalog":         s.indexerCatalog(),
		"custom_indexers":         customViews,
		"breaker":                 s.searcher.BreakerSnapshot(),
		"scoring":                 snap.Scoring,
		"search_prefs":            snap.SearchPrefs,
		"naming":                  snap.Naming,
		"naming_preview":          naming.Preview(snap.Naming),
		"ui_prefs":                snap.UIPrefs,
		"profiles":                snap.Profiles,
		"presets":                 scoring.BuiltinPresets(),
		"notify":                  notifyView,
		"media_servers":           mediaServerViews,
		"root_folders":            rootFolders,
		"import_lists":            importLists,
		"media_root":              s.arrMediaRoot(),
		"auto_clean_completed":    snap.AutoCleanCompleted,
		"auto_organize_completed": snap.AutoOrganizeCompleted,
		"webdav_enabled":          s.storageEnabled(),
		"storage_backend":         s.storageName(),
		"storage_hardlinks":       s.storageHardlinks(),
		"storage_config":          storageConfigRedactedView(snap.Storage),
		"downloader":              s.downloaderName(),
		"downloader_config":       downloaderConfigRedactedView(snap.Downloader),
		"general_config": map[string]any{
			"subtitle_langs":               snap.General.SubtitleLangs,
			"rescan_webhook_url":           snap.General.RescanWebhookURL,
			"wanted_cooldown_hours":        snap.General.WantedCooldownHours,
			"effective_rescan_webhook_url": s.rescanWebhookURL,
		},
		"anime_feeds": wl.AnimeFeeds,
		"show_feeds":  wl.ShowFeeds,
	})
}

func (s *Server) handleRegenerateAPIKey(w http.ResponseWriter, r *http.Request) {
	if s.apiKeyOverride != "" {
		writeErr(w, http.StatusBadRequest, "API key is overridden by --api-key / FLINTARR_API_KEY")
		return
	}
	key, err := s.stateStore.RegenerateAPIKey()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "api_key": key})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Indexers              map[string]bool           `json:"indexers"`
		CustomIndexers        *[]customIndexerUpdReq    `json:"custom_indexers"`
		MediaServers          *[]mediaServerUpdReq      `json:"media_servers"`
		RootFolders           *[]state.RootFolder       `json:"root_folders"`
		ImportLists           *[]lists.ImportListConfig `json:"import_lists"`
		Scoring               *state.ScoringConfig      `json:"scoring"`
		SearchPrefs           *state.SearchPreferences  `json:"search_prefs"`
		Naming                *state.NamingConfig       `json:"naming"`
		UIPrefs               *state.UIPreferences      `json:"ui_prefs"`
		DownloaderConfig      *downloaderConfigUpdReq   `json:"downloader_config"`
		StorageConfig         *storageConfigUpdReq      `json:"storage_config"`
		GeneralConfig         *state.GeneralOverrides   `json:"general_config"`
		Profiles              []state.QualityProfile    `json:"profiles"`
		Notify                *notifyUpdateReq          `json:"notify"`
		AutoCleanCompleted    *bool                     `json:"auto_clean_completed"`
		AutoOrganizeCompleted *bool                     `json:"auto_organize_completed"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	if req.Scoring != nil {
		if err := scoring.ValidateFormats(req.Scoring.Formats); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if req.Notify != nil {
		t := strings.ToLower(strings.TrimSpace(req.Notify.Type))
		switch t {
		case "", "ntfy", "discord", "webhook", "apprise":
		default:
			writeErr(w, http.StatusBadRequest, "notify.type must be one of: ntfy, discord, webhook, apprise")
			return
		}
	}
	if req.MediaServers != nil {
		for _, ms := range *req.MediaServers {
			if strings.TrimSpace(ms.URL) == "" {
				continue
			}
			t := strings.ToLower(strings.TrimSpace(ms.Type))
			switch t {
			case "jellyfin", "emby", "plex":
			default:
				writeErr(w, http.StatusBadRequest, "media_servers[].type must be one of: jellyfin, emby, plex")
				return
			}
		}
	}
	if req.RootFolders != nil {
		for _, rf := range *req.RootFolders {
			if strings.TrimSpace(rf.Path) == "" {
				continue
			}
			if _, err := cleanRootPath(rf.Path); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
		}
	}
	if req.ImportLists != nil {
		for _, il := range *req.ImportLists {
			t := strings.ToLower(strings.TrimSpace(il.Type))
			switch t {
			case "anilist", "rss_movies", "rss_shows":
			default:
				writeErr(w, http.StatusBadRequest, "import_lists[].type must be one of: anilist, rss_movies, rss_shows")
				return
			}
		}
	}
	updated, err := s.stateStore.Mutate(func(d *state.Data) error {
		if req.Indexers != nil {
			for k, v := range req.Indexers {
				d.Indexers[k] = v
			}
		}
		if req.CustomIndexers != nil {
			existingByID := make(map[string]state.CustomIndexer, len(d.CustomIndexers))
			for _, ex := range d.CustomIndexers {
				existingByID[ex.ID] = ex
			}
			next := make([]state.CustomIndexer, 0, len(*req.CustomIndexers))
			seenIDs := map[string]bool{}
			for i, in := range *req.CustomIndexers {
				name := strings.TrimSpace(in.Name)
				u := strings.TrimSpace(in.URL)
				if u == "" {
					continue
				}
				if name == "" {
					name = fmt.Sprintf("Torznab %d", i+1)
				}
				id := strings.TrimSpace(in.ID)
				if id == "" {
					id = "torznab-" + sanitizeIndexerID(name)
				}
				if seenIDs[id] {
					id = fmt.Sprintf("%s-%d", id, i+1)
				}
				seenIDs[id] = true
				prev, hasPrev := existingByID[id]
				// Preserve unredacted URL if user did not change it.
				if hasPrev && u == search.RedactURLSecrets(prev.URL) {
					u = prev.URL
				}
				apiKey := ""
				if hasPrev {
					apiKey = prev.APIKey
				}
				if in.ClearAPIKey {
					apiKey = ""
				} else if in.APIKey != nil && strings.TrimSpace(*in.APIKey) != "" && strings.TrimSpace(*in.APIKey) != "[REDACTED]" {
					apiKey = strings.TrimSpace(*in.APIKey)
				}
				typ := strings.ToLower(strings.TrimSpace(in.Type))
				switch typ {
				case "", "torznab":
					typ = "torznab"
				case "newznab":
					typ = "newznab"
				case "rss":
					typ = "rss"
				default:
					typ = "torznab"
				}
				next = append(next, state.CustomIndexer{
					ID:         id,
					Name:       name,
					Type:       typ,
					URL:        u,
					APIKey:     apiKey,
					Categories: cleanStrings(in.Categories),
					Enabled:    in.Enabled,
				})
			}
			d.CustomIndexers = next
		}
		if req.Scoring != nil {
			d.Scoring = *req.Scoring
		}
		if req.Profiles != nil && len(req.Profiles) > 0 {
			cleanProfiles, perr := sanitizeQualityProfiles(req.Profiles)
			if perr != nil {
				return perr
			}
			d.Profiles = cleanProfiles
		}
		if req.SearchPrefs != nil {
			sp := *req.SearchPrefs
			if sp.EpisodeMinMB < 0 {
				sp.EpisodeMinMB = 0
			}
			if sp.EpisodeCompactMB < 0 {
				sp.EpisodeCompactMB = 0
			}
			if sp.EpisodeLargeMB < 0 {
				sp.EpisodeLargeMB = 0
			}
			if sp.EpisodeBloatedMB < 0 {
				sp.EpisodeBloatedMB = 0
			}
			if sp.MovieMaxGB < 0 {
				sp.MovieMaxGB = 0
			}
			sp.MustContain = cleanStrings(sp.MustContain)
			sp.MustNotContain = cleanStrings(sp.MustNotContain)
			d.SearchPrefs = sp
		}
		if req.Naming != nil {
			n := *req.Naming
			def := state.DefaultNamingConfig()
			if strings.TrimSpace(n.SeasonFolderFormat) == "" {
				n.SeasonFolderFormat = def.SeasonFolderFormat
			}
			if strings.TrimSpace(n.EpisodeFormat) == "" {
				n.EpisodeFormat = def.EpisodeFormat
			}
			if strings.TrimSpace(n.MovieFolderFormat) == "" {
				n.MovieFolderFormat = def.MovieFolderFormat
			}
			if strings.TrimSpace(n.MovieFileFormat) == "" {
				n.MovieFileFormat = def.MovieFileFormat
			}
			d.Naming = n
		}
		if req.UIPrefs != nil {
			up := *req.UIPrefs
			switch strings.ToLower(strings.TrimSpace(up.DefaultRoute)) {
			case "calendar", "series", "movies", "discover", "wanted", "queue":
				up.DefaultRoute = strings.ToLower(strings.TrimSpace(up.DefaultRoute))
			default:
				up.DefaultRoute = "calendar"
			}
			if strings.ToLower(strings.TrimSpace(up.CalendarWeekStart)) == "sunday" {
				up.CalendarWeekStart = "sunday"
			} else {
				up.CalendarWeekStart = "monday"
			}
			if strings.ToLower(strings.TrimSpace(up.TimeFormat)) == "12h" {
				up.TimeFormat = "12h"
			} else {
				up.TimeFormat = "24h"
			}
			if up.EnabledLibraries == nil {
				up.EnabledLibraries = []string{}
			} else {
				up.EnabledLibraries = cleanStrings(up.EnabledLibraries)
			}
			d.UIPrefs = up
		}
		if req.DownloaderConfig != nil {
			dc := req.DownloaderConfig
			next := state.DownloaderOverride{
				Enabled:  dc.Enabled,
				Backend:  strings.ToLower(strings.TrimSpace(dc.Backend)),
				Host:     strings.TrimSpace(dc.Host),
				Port:     dc.Port,
				URL:      strings.TrimSpace(dc.URL),
				User:     strings.TrimSpace(dc.User),
				Pass:     d.Downloader.Pass,
				APIKey:   d.Downloader.APIKey,
				WebUIURL: strings.TrimSpace(dc.WebUIURL),
			}
			if dc.ClearPass {
				next.Pass = ""
			} else if dc.Pass != nil && strings.TrimSpace(*dc.Pass) != "" && strings.TrimSpace(*dc.Pass) != "[REDACTED]" {
				next.Pass = *dc.Pass
			}
			if dc.ClearAPIKey {
				next.APIKey = ""
			} else if dc.APIKey != nil && strings.TrimSpace(*dc.APIKey) != "" && strings.TrimSpace(*dc.APIKey) != "[REDACTED]" {
				next.APIKey = strings.TrimSpace(*dc.APIKey)
			}
			if next.Enabled {
				if _, berr := buildDownloaderFromOverride(next); berr != nil {
					return berr
				}
			}
			d.Downloader = next
		}
		if req.StorageConfig != nil {
			sc := req.StorageConfig
			next := state.StorageOverride{
				Enabled:         sc.Enabled,
				Mode:            strings.ToLower(strings.TrimSpace(sc.Mode)),
				UseHardlinks:    sc.UseHardlinks,
				WebDAVURL:       strings.TrimSpace(sc.WebDAVURL),
				WebDAVUser:      strings.TrimSpace(sc.WebDAVUser),
				WebDAVPass:      d.Storage.WebDAVPass,
				WebDAVPrefix:    strings.TrimSpace(sc.WebDAVPrefix),
				DownloadPathMap: strings.TrimSpace(sc.DownloadPathMap),
			}
			if sc.ClearWebDAVPass {
				next.WebDAVPass = ""
			} else if sc.WebDAVPass != nil && strings.TrimSpace(*sc.WebDAVPass) != "" && strings.TrimSpace(*sc.WebDAVPass) != "[REDACTED]" {
				next.WebDAVPass = *sc.WebDAVPass
			}
			if next.Enabled {
				if _, _, serr := s.buildStorageFromOverride(next); serr != nil {
					return serr
				}
			}
			d.Storage = next
		}
		if req.GeneralConfig != nil {
			gc := *req.GeneralConfig
			gc.SubtitleLangs = strings.TrimSpace(gc.SubtitleLangs)
			gc.RescanWebhookURL = strings.TrimSpace(gc.RescanWebhookURL)
			if gc.WantedCooldownHours < 0 {
				gc.WantedCooldownHours = 0
			}
			d.General = gc
		}
		if req.Notify != nil {
			d.Notify.Type = strings.ToLower(strings.TrimSpace(req.Notify.Type))
			if strings.TrimSpace(req.Notify.URL) != "" {
				d.Notify.URL = strings.TrimSpace(req.Notify.URL)
			} else if d.Notify.Type == "" {
				d.Notify.URL = ""
			}
			// Secret handling: explicit clear_secret wipes it; a non-empty
			// secret replaces it; otherwise the existing secret is preserved.
			if req.Notify.ClearSecret {
				d.Notify.Secret = ""
			} else if req.Notify.Secret != nil && strings.TrimSpace(*req.Notify.Secret) != "" {
				d.Notify.Secret = strings.TrimSpace(*req.Notify.Secret)
			}
			d.Notify.OnGrab = req.Notify.OnGrab
			d.Notify.OnComplete = req.Notify.OnComplete
		}
		if req.AutoCleanCompleted != nil {
			d.AutoCleanCompleted = *req.AutoCleanCompleted
		}
		if req.AutoOrganizeCompleted != nil {
			d.AutoOrganizeCompleted = *req.AutoOrganizeCompleted
		}
		if req.MediaServers != nil {
			existingByID := make(map[string]state.MediaServerConfig, len(d.MediaServers))
			for _, ex := range d.MediaServers {
				existingByID[ex.ID] = ex
			}
			next := make([]state.MediaServerConfig, 0, len(*req.MediaServers))
			seenIDs := map[string]bool{}
			for i, in := range *req.MediaServers {
				u := strings.TrimSpace(in.URL)
				if u == "" {
					continue
				}
				typ := strings.ToLower(strings.TrimSpace(in.Type))
				name := strings.TrimSpace(in.Name)
				if name == "" {
					name = fmt.Sprintf("%s %d", strings.ToUpper(typ[:1])+typ[1:], i+1)
				}
				id := strings.TrimSpace(in.ID)
				if id == "" {
					id = "ms-" + sanitizeIndexerID(name)
				}
				if seenIDs[id] {
					id = fmt.Sprintf("%s-%d", id, i+1)
				}
				seenIDs[id] = true
				prev, hasPrev := existingByID[id]
				apiKey := ""
				if hasPrev {
					apiKey = prev.APIKey
				}
				if in.ClearAPIKey {
					apiKey = ""
				} else if in.APIKey != nil && strings.TrimSpace(*in.APIKey) != "" && strings.TrimSpace(*in.APIKey) != "[REDACTED]" {
					apiKey = strings.TrimSpace(*in.APIKey)
				}
				next = append(next, state.MediaServerConfig{
					ID:         id,
					Name:       name,
					Type:       typ,
					URL:        strings.TrimRight(u, "/"),
					APIKey:     apiKey,
					SectionIDs: cleanStrings(in.SectionIDs),
					Enabled:    in.Enabled,
				})
			}
			d.MediaServers = next
		}
		if req.RootFolders != nil {
			next := make([]state.RootFolder, 0, len(*req.RootFolders))
			seenIDs := map[string]bool{}
			seenPaths := map[string]bool{}
			for i, in := range *req.RootFolders {
				p, err := cleanRootPath(in.Path)
				if err != nil {
					return err
				}
				if p == "" || seenPaths[p] {
					continue
				}
				seenPaths[p] = true
				label := strings.TrimSpace(in.Label)
				if label == "" {
					label = filepath.Base(p)
				}
				id := strings.TrimSpace(in.ID)
				if id == "" {
					id = "rf-" + sanitizeIndexerID(label)
				}
				if seenIDs[id] {
					id = fmt.Sprintf("%s-%d", id, i+1)
				}
				seenIDs[id] = true
				mt := strings.ToLower(strings.TrimSpace(in.MediaType))
				switch mt {
				case "", "anime", "shows", "movie", "book", "comic", "music":
				default:
					mt = ""
				}
				next = append(next, state.RootFolder{
					ID:        id,
					Path:      p,
					Label:     label,
					MediaType: mt,
				})
			}
			d.RootFolders = next
		}
		if req.ImportLists != nil {
			existingByID := make(map[string]lists.ImportListConfig, len(d.ImportLists))
			for _, ex := range d.ImportLists {
				existingByID[ex.ID] = ex
			}
			next := make([]lists.ImportListConfig, 0, len(*req.ImportLists))
			seenIDs := map[string]bool{}
			for i, in := range *req.ImportLists {
				typ := strings.ToLower(strings.TrimSpace(in.Type))
				user := strings.TrimSpace(in.Username)
				u := strings.TrimSpace(in.URL)
				if typ == "anilist" && user == "" {
					continue
				}
				if typ != "anilist" && u == "" {
					continue
				}
				name := strings.TrimSpace(in.Name)
				if name == "" {
					if typ == "anilist" {
						name = "AniList: " + user
					} else {
						name = fmt.Sprintf("Import List %d", i+1)
					}
				}
				id := strings.TrimSpace(in.ID)
				if id == "" {
					id = "list-" + sanitizeIndexerID(name)
				}
				if seenIDs[id] {
					id = fmt.Sprintf("%s-%d", id, i+1)
				}
				seenIDs[id] = true
				mt := strings.ToLower(strings.TrimSpace(in.MediaType))
				if mt == "" {
					switch typ {
					case "anilist":
						mt = "anime"
					case "rss_movies":
						mt = "movie"
					case "rss_shows":
						mt = "shows"
					}
				}
				lastSynced := in.LastSyncedAt
				if prev, ok := existingByID[id]; ok && lastSynced.IsZero() {
					lastSynced = prev.LastSyncedAt
				}
				next = append(next, lists.ImportListConfig{
					ID:           id,
					Name:         name,
					Type:         typ,
					Username:     user,
					Status:       strings.ToUpper(strings.TrimSpace(in.Status)),
					URL:          u,
					MediaType:    mt,
					Quality:      strings.TrimSpace(in.Quality),
					AutoMonitor:  in.AutoMonitor,
					Enabled:      in.Enabled,
					LastSyncedAt: lastSynced,
				})
			}
			d.ImportLists = next
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.DownloaderConfig != nil || req.StorageConfig != nil || req.GeneralConfig != nil {
		s.applyRuntimeOverrides()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"indexers":          updated.Indexers,
		"scoring":           updated.Scoring,
		"search_prefs":      updated.SearchPrefs,
		"naming":            updated.Naming,
		"naming_preview":    naming.Preview(updated.Naming),
		"ui_prefs":          updated.UIPrefs,
		"profiles":          updated.Profiles,
		"media_servers":     mediaServerRedactedViews(updated.MediaServers),
		"root_folders":      updated.RootFolders,
		"import_lists":      updated.ImportLists,
		"downloader":        s.downloaderName(),
		"downloader_config": downloaderConfigRedactedView(updated.Downloader),
		"storage_backend":   s.storageName(),
		"storage_hardlinks": s.storageHardlinks(),
		"storage_config":    storageConfigRedactedView(updated.Storage),
		"general_config": map[string]any{
			"subtitle_langs":               updated.General.SubtitleLangs,
			"rescan_webhook_url":           updated.General.RescanWebhookURL,
			"wanted_cooldown_hours":        updated.General.WantedCooldownHours,
			"effective_rescan_webhook_url": s.rescanWebhookURL,
		},
		"auto_clean_completed":    updated.AutoCleanCompleted,
		"auto_organize_completed": updated.AutoOrganizeCompleted,
	})
}

// notifyUpdateReq is the request body for notify settings updates. Secret is a
// *string so we can distinguish "not sent" (preserve existing) from "sent".
type notifyUpdateReq struct {
	Type        string  `json:"type"`
	URL         string  `json:"url"`
	Secret      *string `json:"secret"`
	ClearSecret bool    `json:"clear_secret"`
	OnGrab      bool    `json:"on_grab"`
	OnComplete  bool    `json:"on_complete"`
}

// customIndexerUpdReq allows updating custom Torznab indexers while preserving
// stored API keys when api_key is omitted or left blank.
type customIndexerUpdReq struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	URL         string   `json:"url"`
	APIKey      *string  `json:"api_key"`
	ClearAPIKey bool     `json:"clear_api_key"`
	Categories  []string `json:"categories"`
	Enabled     bool     `json:"enabled"`
}

// mediaServerUpdReq allows updating Jellyfin/Emby/Plex targets while preserving
// stored API keys when api_key is omitted or left blank.
type mediaServerUpdReq struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	URL         string   `json:"url"`
	APIKey      *string  `json:"api_key"`
	ClearAPIKey bool     `json:"clear_api_key"`
	SectionIDs  []string `json:"section_ids"`
	Enabled     bool     `json:"enabled"`
}

func mediaServerRedactedViews(list []state.MediaServerConfig) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, ms := range list {
		secs := ms.SectionIDs
		if secs == nil {
			secs = []string{}
		}
		out = append(out, map[string]any{
			"id":                 ms.ID,
			"name":               ms.Name,
			"type":               ms.Type,
			"url":                ms.URL,
			"api_key_configured": ms.APIKey != "",
			"section_ids":        secs,
			"enabled":            ms.Enabled,
		})
	}
	return out
}

func (s *Server) handleTestMediaServer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID         string   `json:"id"`
		Name       string   `json:"name"`
		Type       string   `json:"type"`
		URL        string   `json:"url"`
		APIKey     string   `json:"api_key"`
		SectionIDs []string `json:"section_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	target := mediaserver.Target{
		ID:         strings.TrimSpace(req.ID),
		Name:       strings.TrimSpace(req.Name),
		Type:       strings.ToLower(strings.TrimSpace(req.Type)),
		URL:        strings.TrimSpace(req.URL),
		APIKey:     strings.TrimSpace(req.APIKey),
		SectionIDs: cleanStrings(req.SectionIDs),
		Enabled:    true,
	}
	if target.ID != "" && s.stateStore != nil {
		for _, ex := range s.stateStore.Snapshot().MediaServers {
			if ex.ID == target.ID {
				if target.APIKey == "" || target.APIKey == "[REDACTED]" {
					target.APIKey = ex.APIKey
				}
				if target.URL == "" {
					target.URL = ex.URL
				}
				if target.Type == "" {
					target.Type = ex.Type
				}
				break
			}
		}
	}
	if target.URL == "" {
		writeErr(w, http.StatusBadRequest, "url is required")
		return
	}
	start := time.Now()
	tctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := s.mediaServerClient.Test(tctx, target); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         false,
			"latency_ms": time.Since(start).Milliseconds(),
			"error":      err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"latency_ms": time.Since(start).Milliseconds(),
	})
}

func sanitizeIndexerID(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 && b.String()[b.Len()-1] != '-' {
			b.WriteByte('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return fmt.Sprintf("%d", time.Now().Unix())
	}
	return res
}

// configuredIndexers merges file-loaded indexers (--indexers YAML) with
// UI-configured custom indexers persisted in state.json, applying any
// per-indexer enable/disable overrides saved in state.Indexers.
func (s *Server) configuredIndexers() []search.IndexerConfig {
	var snap state.Data
	if s.stateStore != nil {
		snap = s.stateStore.Snapshot()
	}
	seen := map[string]bool{}
	var out []search.IndexerConfig
	if s.searcher != nil {
		for _, fi := range s.searcher.FileIndexers() {
			if snap.Indexers != nil {
				if v, ok := snap.Indexers[fi.ID]; ok {
					fi.Enabled = v
				}
			}
			fi.Source = "file"
			seen[fi.ID] = true
			out = append(out, fi)
		}
	}
	for _, ci := range snap.CustomIndexers {
		if ci.ID == "" || seen[ci.ID] {
			continue
		}
		typ := strings.ToLower(strings.TrimSpace(ci.Type))
		if typ == "" {
			typ = "torznab"
		}
		en := ci.Enabled
		if snap.Indexers != nil {
			if v, ok := snap.Indexers[ci.ID]; ok {
				en = v
			}
		}
		seen[ci.ID] = true
		out = append(out, search.IndexerConfig{
			ID:         ci.ID,
			Name:       ci.Name,
			Type:       typ,
			URL:        ci.URL,
			APIKey:     ci.APIKey,
			Categories: ci.Categories,
			Enabled:    en,
			Source:     "ui",
		})
	}
	return out
}

func (s *Server) indexerCatalog() []search.IndexerMeta {
	list := s.configuredIndexers()
	out := make([]search.IndexerMeta, 0, len(list))
	for _, idx := range list {
		out = append(out, idx.Meta())
	}
	return out
}

func (s *Server) multiSearch(ctx context.Context, req search.MultiSearchRequest) search.MultiSearchResponse {
	if len(req.Indexers) == 0 {
		req.Indexers = s.configuredIndexers()
	}
	if req.SearchPrefs == nil && s.stateStore != nil {
		sp := s.stateStore.Snapshot().SearchPrefs
		req.SearchPrefs = &sp
	}
	return s.searcher.MultiSearch(ctx, req)
}

// addTorrentURL hands a magnet or HTTP(S) .torrent URL to the configured
// download client. For HTTP(S) URLs (common on private Torznab trackers that
// forbid magnets), Flintarr fetches the payload server-side: HTTP->magnet
// redirects are forwarded as magnets, while raw bencoded .torrent bytes are
// uploaded via AddTorrentBytes (Transmission base64 metainfo / qBittorrent
// multipart upload).
func (s *Server) addTorrentURL(ctx context.Context, rawURL, label, targetDir string, paused bool) (transmission.AddResult, error) {
	u := strings.TrimSpace(rawURL)
	if strings.HasPrefix(u, "magnet:") {
		return s.tx.Add(ctx, u, targetDir, paused)
	}
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		magnet, torrentBytes, filename, err := fetchTorrentOrMagnet(ctx, u)
		if err != nil {
			return transmission.AddResult{}, err
		}
		if magnet != "" {
			return s.tx.Add(ctx, magnet, targetDir, paused)
		}
		if len(torrentBytes) > 0 {
			if filename == "" {
				filename = strings.TrimSpace(label)
			}
			if filename == "" {
				filename = "release.torrent"
			}
			return s.tx.AddTorrentBytes(ctx, filename, torrentBytes, targetDir, paused)
		}
	}
	return s.tx.Add(ctx, u, targetDir, paused)
}

var errMagnetRedirect = errors.New("redirected to magnet URI")

// fetchTorrentOrMagnet downloads a remote .torrent URL (up to 10 MiB) or
// captures an HTTP->magnet redirect without leaking tracker API keys on error.
func fetchTorrentOrMagnet(ctx context.Context, rawURL string) (magnet string, torrentBytes []byte, filename string, err error) {
	var redirectedMagnet string
	client := &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if strings.HasPrefix(strings.ToLower(req.URL.String()), "magnet:") {
				redirectedMagnet = req.URL.String()
				return errMagnetRedirect
			}
			if len(via) >= 6 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", nil, "", fmt.Errorf("build torrent fetch request: %w", err)
	}
	req.Header.Set("User-Agent", "Flintarr/1.0")
	resp, err := client.Do(req)
	if redirectedMagnet != "" {
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		return redirectedMagnet, nil, "", nil
	}
	if err != nil {
		return "", nil, "", fmt.Errorf("fetch torrent %s: %s", search.RedactURLSecrets(rawURL), strings.ReplaceAll(err.Error(), rawURL, search.RedactURLSecrets(rawURL)))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, "", fmt.Errorf("fetch torrent %s returned HTTP %d", search.RedactURLSecrets(rawURL), resp.StatusCode)
	}
	const maxTorrentSize = 10 << 20 // 10 MiB
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxTorrentSize+1))
	if err != nil {
		return "", nil, "", fmt.Errorf("read torrent %s: %w", search.RedactURLSecrets(rawURL), err)
	}
	if len(raw) > maxTorrentSize {
		return "", nil, "", fmt.Errorf("torrent payload from %s exceeds 10 MiB limit", search.RedactURLSecrets(rawURL))
	}
	// Check if body is a raw magnet URI or a bencoded .torrent dictionary ("d...e").
	trimmed := bytes.TrimSpace(raw)
	if bytes.HasPrefix(trimmed, []byte("magnet:")) {
		return string(trimmed), nil, "", nil
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	isBencoded := len(raw) >= 2 && raw[0] == 'd' && raw[len(raw)-1] == 'e'
	if isBencoded || strings.Contains(ct, "bittorrent") {
		fn := path.Base(resp.Request.URL.Path)
		if fn == "" || fn == "." || fn == "/" {
			fn = "release.torrent"
		}
		return "", raw, fn, nil
	}
	headLen := len(trimmed)
	if headLen > 512 {
		headLen = 512
	}
	isNZB := strings.Contains(ct, "x-nzb") || bytes.Contains(bytes.ToLower(trimmed[:headLen]), []byte("<nzb"))
	if isNZB {
		fn := path.Base(resp.Request.URL.Path)
		if fn == "" || fn == "." || fn == "/" || !strings.HasSuffix(strings.ToLower(fn), ".nzb") {
			fn = "release.nzb"
		}
		return "", raw, fn, nil
	}
	return "", nil, "", fmt.Errorf("response from %s is not a valid .torrent/.nzb file or magnet link", search.RedactURLSecrets(rawURL))
}

func (s *Server) handleTestIndexers(w http.ResponseWriter, r *http.Request) {
	res := s.searcher.TestConfiguredIndexers(r.Context(), s.configuredIndexers())
	writeJSON(w, http.StatusOK, map[string]any{
		"indexers": res,
		"breaker":  s.searcher.BreakerSnapshot(),
	})
}

func (s *Server) handleTestTorznab(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		URL    string `json:"url"`
		APIKey string `json:"api_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	idx := search.TorznabIndexer{
		ID:     strings.TrimSpace(req.ID),
		Name:   strings.TrimSpace(req.Name),
		URL:    strings.TrimSpace(req.URL),
		APIKey: strings.TrimSpace(req.APIKey),
	}
	if idx.ID != "" {
		for _, stored := range s.stateStore.Snapshot().CustomIndexers {
			if stored.ID == idx.ID {
				if idx.APIKey == "" || idx.APIKey == "[REDACTED]" {
					idx.APIKey = stored.APIKey
				}
				if idx.URL == "" || idx.URL == search.RedactURLSecrets(stored.URL) {
					idx.URL = stored.URL
				}
				if idx.Name == "" {
					idx.Name = stored.Name
				}
				break
			}
		}
	}
	if idx.URL == "" {
		writeErr(w, http.StatusBadRequest, "url is required")
		return
	}
	if idx.Name == "" {
		idx.Name = "Torznab"
	}
	start := time.Now()
	tctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	caps, err := s.searcher.FetchTorznabCaps(tctx, idx)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         false,
			"latency_ms": time.Since(start).Milliseconds(),
			"error":      err.Error(),
		})
		return
	}
	if idx.ID != "" {
		s.searcher.ResetBreaker(idx.ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"latency_ms": time.Since(start).Milliseconds(),
		"caps":       caps,
	})
}

func (s *Server) handleResetBreaker(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	s.searcher.ResetBreaker(strings.TrimSpace(req.ID))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"breaker": s.searcher.BreakerSnapshot(),
	})
}

func (s *Server) handleUpdateFeeds(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AnimeFeeds []string `json:"anime_feeds"`
		ShowFeeds  []string `json:"show_feeds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	af := cleanStrings(req.AnimeFeeds)
	sf := cleanStrings(req.ShowFeeds)
	if len(af) == 0 || len(sf) == 0 {
		writeErr(w, http.StatusBadRequest, "at least one anime feed and one show feed are required")
		return
	}
	wl, err := s.store.Mutate(r.Context(), func(w *watchlist.Watchlist) error {
		w.AnimeFeeds = af
		w.ShowFeeds = sf
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"anime_feeds": wl.AnimeFeeds,
		"show_feeds":  wl.ShowFeeds,
	})
}

func (s *Server) handleSandbox(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title   string `json:"title"`
		Trusted bool   `json:"trusted"`
		Seeders int    `json:"seeders"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Seeders <= 0 {
		req.Seeders = 20
	}
	res := scoring.TestReleaseTitle(req.Title, req.Trusted, req.Seeders, s.stateStore.Snapshot().Scoring)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	wl, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	st := s.stateStore.Snapshot()
	if st.APIKey != "" {
		st.APIKey = "[REDACTED]"
	}
	if st.Notify.URL != "" {
		st.Notify.URL = "[REDACTED]"
	}
	if st.Notify.Secret != "" {
		st.Notify.Secret = "[REDACTED]"
	}
	for i := range st.CustomIndexers {
		if st.CustomIndexers[i].APIKey != "" {
			st.CustomIndexers[i].APIKey = "[REDACTED]"
		}
		if st.CustomIndexers[i].URL != "" {
			st.CustomIndexers[i].URL = search.RedactURLSecrets(st.CustomIndexers[i].URL)
		}
	}
	for i := range st.MediaServers {
		if st.MediaServers[i].APIKey != "" {
			st.MediaServers[i].APIKey = "[REDACTED]"
		}
	}
	if st.Downloader.Pass != "" {
		st.Downloader.Pass = "[REDACTED]"
	}
	if st.Downloader.APIKey != "" {
		st.Downloader.APIKey = "[REDACTED]"
	}
	if st.Storage.WebDAVPass != "" {
		st.Storage.WebDAVPass = "[REDACTED]"
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="flintarr-backup-%s.json"`, time.Now().UTC().Format("20060102")))
	_ = json.NewEncoder(w).Encode(map[string]any{
		"exported_at": time.Now().UTC(),
		"watchlist":   wl,
		"state":       st,
	})
}

// handleBackupRestore processes POST /api/backup/restore. It accepts a JSON
// body with optional "watchlist" and "state" keys and atomically restores them.
// Redacted notify URL/secret values ("[REDACTED]") are preserved from the
// existing state rather than overwritten.
func (s *Server) handleBackupRestore(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<20) // 8 MiB

	var req struct {
		Watchlist *watchlist.Watchlist `json:"watchlist"`
		State     *state.Data          `json:"state"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	if req.Watchlist == nil && req.State == nil {
		writeErr(w, http.StatusBadRequest, "at least one of watchlist or state is required")
		return
	}

	restoredState := false
	restoredWatchlist := false

	if req.State != nil {
		incoming := *req.State
		_, err := s.stateStore.Mutate(func(d *state.Data) error {
			// Preserve existing API key & notify URL/secret when incoming value is
			// the redaction placeholder (or empty).
			if incoming.APIKey == "" || incoming.APIKey == "[REDACTED]" {
				incoming.APIKey = d.APIKey
			}
			if incoming.CompatIDs == nil {
				incoming.CompatIDs = d.CompatIDs
				incoming.NextCompatID = d.NextCompatID
			}
			if incoming.Notify.URL == "[REDACTED]" {
				incoming.Notify.URL = d.Notify.URL
			}
			if incoming.Notify.Secret == "[REDACTED]" {
				incoming.Notify.Secret = d.Notify.Secret
			} else if incoming.Notify.Secret == "" && incoming.Notify.URL == d.Notify.URL {
				incoming.Notify.Secret = d.Notify.Secret
			}
			// Preserve existing custom Torznab API keys (and unredacted URLs) when
			// incoming backup entries contain "[REDACTED]" placeholders.
			if len(incoming.CustomIndexers) > 0 && len(d.CustomIndexers) > 0 {
				existingIdx := make(map[string]state.CustomIndexer, len(d.CustomIndexers))
				for _, ex := range d.CustomIndexers {
					existingIdx[ex.ID] = ex
				}
				for i := range incoming.CustomIndexers {
					if ex, ok := existingIdx[incoming.CustomIndexers[i].ID]; ok {
						if incoming.CustomIndexers[i].APIKey == "[REDACTED]" || incoming.CustomIndexers[i].APIKey == "" {
							incoming.CustomIndexers[i].APIKey = ex.APIKey
						}
						if incoming.CustomIndexers[i].URL == search.RedactURLSecrets(ex.URL) {
							incoming.CustomIndexers[i].URL = ex.URL
						}
					}
				}
			}
			// Preserve existing media server API keys when incoming backup entries
			// contain "[REDACTED]" placeholders.
			if len(incoming.MediaServers) > 0 && len(d.MediaServers) > 0 {
				existingMS := make(map[string]state.MediaServerConfig, len(d.MediaServers))
				for _, ex := range d.MediaServers {
					existingMS[ex.ID] = ex
				}
				for i := range incoming.MediaServers {
					if ex, ok := existingMS[incoming.MediaServers[i].ID]; ok {
						if incoming.MediaServers[i].APIKey == "[REDACTED]" || incoming.MediaServers[i].APIKey == "" {
							incoming.MediaServers[i].APIKey = ex.APIKey
						}
					}
				}
			}
			// Ensure maps/slices are non-nil; merge missing default indexers.
			if incoming.Indexers == nil {
				incoming.Indexers = state.DefaultIndexers()
			} else {
				for k, v := range state.DefaultIndexers() {
					if _, ok := incoming.Indexers[k]; !ok {
						incoming.Indexers[k] = v
					}
				}
			}
			if incoming.Blocklist == nil {
				incoming.Blocklist = []state.BlocklistEntry{}
			}
			if incoming.WantedMovies == nil {
				incoming.WantedMovies = []state.WantedMovie{}
			}
			if incoming.MediaItems == nil {
				incoming.MediaItems = []library.MediaItem{}
			}
			if incoming.MediaServers == nil {
				incoming.MediaServers = []state.MediaServerConfig{}
			}
			if incoming.RootFolders == nil {
				incoming.RootFolders = []state.RootFolder{}
			}
			if incoming.Downloader.Pass == "[REDACTED]" || (incoming.Downloader.Pass == "" && incoming.Downloader.Enabled == d.Downloader.Enabled) {
				incoming.Downloader.Pass = d.Downloader.Pass
			}
			if incoming.Downloader.APIKey == "[REDACTED]" || (incoming.Downloader.APIKey == "" && incoming.Downloader.Enabled == d.Downloader.Enabled) {
				incoming.Downloader.APIKey = d.Downloader.APIKey
			}
			if incoming.Storage.WebDAVPass == "[REDACTED]" || (incoming.Storage.WebDAVPass == "" && incoming.Storage.Enabled == d.Storage.Enabled) {
				incoming.Storage.WebDAVPass = d.Storage.WebDAVPass
			}
			if incoming.ImportLists == nil {
				incoming.ImportLists = []lists.ImportListConfig{}
			}
			*d = incoming
			return nil
		})
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.applyRuntimeOverrides()
		restoredState = true
	}

	if req.Watchlist != nil && s.store != nil {
		_, err := s.store.Mutate(r.Context(), func(wl *watchlist.Watchlist) error {
			*wl = *req.Watchlist
			return nil
		})
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		restoredWatchlist = true
		// Trigger a background disk rescan so metadata reflects the restored list.
		if s.meta != nil {
			if wl, lerr := s.store.Load(); lerr == nil {
				go s.meta.RescanDisk(wl)
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                 true,
		"restored_state":     restoredState,
		"restored_watchlist": restoredWatchlist,
	})
}

// --- Helpers ---

func epKey(season, episode int) string {
	return fmt.Sprintf("%d:%d", season, episode)
}

func isPlaceholderEpisodeTitle(title string) bool {
	rest, ok := strings.CutPrefix(strings.TrimSpace(title), "Episode ")
	if !ok {
		return false
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return false
	}
	_, err := strconv.Atoi(rest)
	return err == nil
}

func computeSeasonOffsets(seasons []metadata.SeasonMeta) map[int]int {
	if len(seasons) <= 1 {
		return nil
	}
	cp := append([]metadata.SeasonMeta(nil), seasons...)
	sort.Slice(cp, func(i, j int) bool { return cp[i].Number < cp[j].Number })
	offs := map[int]int{}
	acc := 0
	for _, sn := range cp {
		if sn.Number <= 0 {
			continue
		}
		offs[sn.Number] = acc
		if sn.EpisodeCount > 0 {
			acc += sn.EpisodeCount
		}
	}
	return offs
}

func buildDiskSet(files []scanner.EpisodeFile, seasons []metadata.SeasonMeta, xem []metadata.XEMEntry) map[string]bool {
	offs := computeSeasonOffsets(seasons)
	xemByAbs := map[int]metadata.XEMEntry{}
	for _, x := range xem {
		if x.Absolute > 0 {
			xemByAbs[x.Absolute] = x
		}
	}
	m := make(map[string]bool, len(files)*2)
	for _, f := range files {
		if f.Episode > 0 {
			m[epKey(f.Season, f.Episode)] = true
			if x, ok := xemByAbs[f.Episode]; ok && x.TVDBSeason > 0 {
				m[epKey(x.TVDBSeason, x.TVDBEpisode)] = true
			}
			if off := offs[f.Season]; off > 0 && f.Episode > off {
				m[epKey(f.Season, f.Episode-off)] = true
			}
		}
	}
	return m
}

func matchTorrent(torrents []transmission.Torrent, sr watchlist.Series, season, ep int) *transmission.Torrent {
	needle := "/" + strings.ToLower(sr.Folder)
	for i := range torrents {
		t := &torrents[i]
		if t.PercentDone >= 1.0 && t.StatusLabel != "downloading" {
			continue
		}
		if !strings.Contains(strings.ToLower(filepath.ToSlash(t.DownloadDir)), needle) {
			continue
		}
		ts, te, _, ok := scanner.ParseEpisodeFilename(t.Name, season)
		if ok && ts == season && te == ep {
			return t
		}
	}
	return nil
}

func cleanStrings(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[strings.ToLower(s)] {
			continue
		}
		seen[strings.ToLower(s)] = true
		out = append(out, s)
	}
	return out
}

// triggerRescanWebhook notifies an optional external watcher (for example a NAS
// library rescan service) and any enabled Jellyfin/Emby/Plex media servers that
// media changed. It is a no-op when unconfigured.
func (s *Server) triggerRescanWebhook() {
	s.triggerRescanWithPath("")
}

// triggerRescanWithPath triggers the optional rescan webhook and notifies all
// enabled native media servers (Jellyfin/Emby/Plex), passing itemPath when
// known so servers can perform fast item-scoped refreshes.
func (s *Server) triggerRescanWithPath(itemPath string) {
	itemPath = strings.TrimSpace(itemPath)
	if s.rescanWebhookURL != "" {
		payload := map[string]string{
			"event":     "rescan",
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		}
		if itemPath != "" {
			payload["path"] = itemPath
		}
		body, _ := json.Marshal(payload)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.rescanWebhookURL, strings.NewReader(string(body)))
		if err != nil {
			log.Printf("rescan webhook: %v", err)
		} else {
			req.Header.Set("Content-Type", "application/json")
			if s.webhookSecret != "" {
				req.Header.Set("X-Flintarr-Signature-256", notify.SignPayload(s.webhookSecret, body))
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				log.Printf("rescan webhook failed: %v", err)
			} else {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
			}
		}
		cancel()
	}

	if s.stateStore == nil || s.mediaServerClient == nil {
		return
	}
	snap := s.stateStore.Snapshot()
	if len(snap.MediaServers) == 0 {
		return
	}
	targets := make([]mediaserver.Target, 0, len(snap.MediaServers))
	for _, ms := range snap.MediaServers {
		if !ms.Enabled || strings.TrimSpace(ms.URL) == "" {
			continue
		}
		targets = append(targets, mediaserver.Target{
			ID:         ms.ID,
			Name:       ms.Name,
			Type:       ms.Type,
			URL:        ms.URL,
			APIKey:     ms.APIKey,
			SectionIDs: ms.SectionIDs,
			Enabled:    ms.Enabled,
		})
	}
	if len(targets) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for id, err := range s.mediaServerClient.NotifyAll(ctx, targets, itemPath) {
		log.Printf("media server refresh (%s): %v", id, err)
	}
}
