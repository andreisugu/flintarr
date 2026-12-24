package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/andreisugu/flintarr"
	"github.com/andreisugu/flintarr/internal/config"
	"github.com/andreisugu/flintarr/internal/downloader"
	"github.com/andreisugu/flintarr/internal/flexget"
	"github.com/andreisugu/flintarr/internal/importer"
	"github.com/andreisugu/flintarr/internal/metadata"
	"github.com/andreisugu/flintarr/internal/notify"
	"github.com/andreisugu/flintarr/internal/search"
	"github.com/andreisugu/flintarr/internal/server"
	"github.com/andreisugu/flintarr/internal/state"
	"github.com/andreisugu/flintarr/internal/storage"
	"github.com/andreisugu/flintarr/internal/subtitles"
	"github.com/andreisugu/flintarr/internal/transmission"
	"github.com/andreisugu/flintarr/internal/watchlist"
	"github.com/andreisugu/flintarr/internal/webdav"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "import" {
		os.Exit(runImportSubcommand(os.Args[2:]))
	}
	cfg := config.Default()
	if err := config.ApplyEnv(&cfg, os.Getenv); err != nil {
		log.Fatalf("invalid environment configuration: %v", err)
	}
	showVersion := flag.Bool("version", false, "Print version information and exit")
	flag.StringVar(&cfg.ListenAddr, "listen", cfg.ListenAddr, "HTTP listen address")
	flag.StringVar(&cfg.WatchlistPath, "watchlist", cfg.WatchlistPath, "Path to FlexGet watchlist.yml")
	flag.StringVar(&cfg.SecretsPath, "secrets", cfg.SecretsPath, "Path to FlexGet secrets.yml")
	flag.StringVar(&cfg.CachePath, "cache", cfg.CachePath, "Path to metadata JSON cache")
	flag.StringVar(&cfg.StatePath, "state", cfg.StatePath, "Path to Flintarr state JSON")
	flag.StringVar(&cfg.MediaMountRoot, "media-mount", cfg.MediaMountRoot, "Local read-only mount of media")
	flag.StringVar(&cfg.RouterMediaRoot, "router-media", cfg.RouterMediaRoot, "Media root path on router Transmission")
	flag.StringVar(&cfg.FlexgetCtlPath, "flexget-ctl", cfg.FlexgetCtlPath, "Path to flexget-ctl")
	flag.StringVar(&cfg.WebDir, "web-dir", cfg.WebDir, "Optional directory to serve frontend files from disk (dev mode)")
	flag.StringVar(&cfg.RescanWebhookURL, "rescan-webhook", cfg.RescanWebhookURL, "Optional HTTP POST webhook URL notified on torrent completion or file rename")
	flag.StringVar(&cfg.WebDAVPrefix, "webdav-prefix", cfg.WebDAVPrefix, "WebDAV path prefix that media lives under on the router")
	flag.StringVar(&cfg.SubtitleLangs, "subtitle-langs", cfg.SubtitleLangs, "Comma-separated ISO 639-2/639-1 preferred subtitle languages, e.g. eng,spa")
	flag.DurationVar(&cfg.RefreshInterval, "refresh", cfg.RefreshInterval, "Metadata refresh interval")
	flag.StringVar(&cfg.TransmissionWebURL, "transmission-web-url", cfg.TransmissionWebURL, "Base URL of the Transmission web UI, used for links in the frontend")
	flag.StringVar(&cfg.BasePath, "base-path", cfg.BasePath, "URL path prefix Flintarr is served under (e.g. /flintarr behind a reverse proxy)")
	flag.StringVar(&cfg.WebhookSecret, "webhook-secret", cfg.WebhookSecret, "HMAC-SHA256 secret for signing outbound notifications and verifying inbound webhooks")
	flag.StringVar(&cfg.AuthMode, "auth-mode", cfg.AuthMode, "Authentication mode: none | header | token")
	flag.StringVar(&cfg.AuthHeader, "auth-header", cfg.AuthHeader, "Request header carrying the authenticated username when --auth-mode=header")
	flag.StringVar(&cfg.AuthToken, "auth-token", cfg.AuthToken, "Bearer token required on every request when --auth-mode=token")
	flag.StringVar(&cfg.APIKey, "api-key", cfg.APIKey, "Override API key for Sonarr/Radarr/Prowlarr/Bazarr compatibility APIs (auto-generated in state.json if unset)")
	flag.StringVar(&cfg.TrustedProxies, "trusted-proxies", cfg.TrustedProxies, "Comma-separated CIDRs of trusted reverse proxies")
	flag.BoolVar(&cfg.EnableMetrics, "metrics", cfg.EnableMetrics, "Expose a Prometheus metrics endpoint")
	flag.BoolVar(&cfg.AllowPublicICS, "allow-public-ics", cfg.AllowPublicICS, "Allow unauthenticated access to ICS calendar feeds")
	flag.StringVar(&cfg.StorageMode, "storage-mode", cfg.StorageMode, "Media storage backend: auto | webdav | local")
	flag.BoolVar(&cfg.UseHardlinks, "hardlinks", cfg.UseHardlinks, "Use hardlinks (with atomic copy fallback on EXDEV) when organizing on local storage")
	flag.StringVar(&cfg.DownloadPathMap, "download-path-map", cfg.DownloadPathMap, "Optional comma-separated remote=local path prefix mappings for Docker download clients")
	flag.StringVar(&cfg.Downloader, "downloader", cfg.Downloader, "Download client backend: auto | transmission | qbittorrent | sabnzbd | nzbget")
	flag.StringVar(&cfg.IndexersPath, "indexers", cfg.IndexersPath, "Optional path to YAML file defining user-configured indexers (Torznab/RSS/JSON)")
	flag.Parse()

	if *showVersion {
		fmt.Printf("flintarr %s (commit %s, built %s)\n", version, commit, date)
		os.Exit(0)
	}

	cfg.BasePath = config.NormalizeBasePath(cfg.BasePath)
	cfg.AuthMode = strings.ToLower(strings.TrimSpace(cfg.AuthMode))
	switch cfg.AuthMode {
	case "", "none", "header", "token":
	default:
		log.Fatalf("invalid auth mode %q: must be one of \"none\", \"header\", \"token\"", cfg.AuthMode)
	}
	if cfg.AuthMode == "token" && cfg.AuthToken == "" {
		log.Fatalf("auth mode %q requires a non-empty token (--auth-token or FLINTARR_AUTH_TOKEN)", cfg.AuthMode)
	}
	cfg.StorageMode = strings.ToLower(strings.TrimSpace(cfg.StorageMode))
	switch cfg.StorageMode {
	case "", "auto", "webdav", "local":
	default:
		log.Fatalf("invalid storage mode %q: must be one of \"auto\", \"webdav\", \"local\"", cfg.StorageMode)
	}
	cfg.Downloader = strings.ToLower(strings.TrimSpace(cfg.Downloader))
	switch cfg.Downloader {
	case "", "auto", "transmission", "qbittorrent", "sabnzbd", "nzbget":
	default:
		log.Fatalf("invalid downloader %q: must be one of \"auto\", \"transmission\", \"qbittorrent\", \"sabnzbd\", \"nzbget\"", cfg.Downloader)
	}
	// Inbound/rescan webhook secret; kept separate from the notify secret below.
	webhookSecret := cfg.WebhookSecret

	var txClient *transmission.Client
	var dlClient downloader.Client
	var davClient *webdav.Client
	var notifier *notify.Notifier
	if sec, err := config.LoadSecrets(cfg.SecretsPath); err != nil {
		log.Printf("warning: secrets load failed (%v); download client/WebDAV disabled", err)
	} else {
		cfg.Secrets = sec
		if strings.TrimSpace(sec.Transmission.Host) != "" {
			txClient = transmission.New(sec.Transmission.Host, sec.Transmission.Port, sec.Transmission.User, sec.Transmission.Pass)
		}
		var qbitClient *downloader.QBittorrent
		if strings.TrimSpace(sec.QBittorrent.URL) != "" {
			qbitClient = downloader.NewQBittorrent(sec.QBittorrent.URL, sec.QBittorrent.User, sec.QBittorrent.Pass)
		}
		var sabClient *downloader.SABnzbd
		if strings.TrimSpace(sec.SABnzbd.URL) != "" {
			sabClient = downloader.NewSABnzbd(sec.SABnzbd.URL, sec.SABnzbd.APIKey)
		}
		var nzbClient *downloader.NZBGet
		if strings.TrimSpace(sec.NZBGet.URL) != "" {
			nzbClient = downloader.NewNZBGet(sec.NZBGet.URL, sec.NZBGet.User, sec.NZBGet.Pass)
		}
		switch cfg.Downloader {
		case "qbittorrent":
			if qbitClient != nil {
				dlClient = qbitClient
			} else {
				log.Printf("warning: --downloader=qbittorrent requested but secrets.yml has no qbittorrent.url")
			}
		case "sabnzbd":
			if sabClient != nil {
				dlClient = sabClient
			} else {
				log.Printf("warning: --downloader=sabnzbd requested but secrets.yml has no sabnzbd.url")
			}
		case "nzbget":
			if nzbClient != nil {
				dlClient = nzbClient
			} else {
				log.Printf("warning: --downloader=nzbget requested but secrets.yml has no nzbget.url")
			}
		case "transmission":
			if txClient != nil {
				dlClient = downloader.NewTransmission(txClient)
			} else {
				log.Printf("warning: --downloader=transmission requested but secrets.yml has no transmission.host")
			}
		default: // "auto" — preserve Transmission as zero-regression default when configured
			if txClient != nil {
				dlClient = downloader.NewTransmission(txClient)
			} else if qbitClient != nil {
				dlClient = qbitClient
			} else if sabClient != nil {
				dlClient = sabClient
			} else if nzbClient != nil {
				dlClient = nzbClient
			}
		}
		if sec.WebDAV.URL != "" {
			davPrefix := cfg.WebDAVPrefix
			if sec.WebDAV.Prefix != "" {
				davPrefix = sec.WebDAV.Prefix
			}
			davClient = webdav.New(sec.WebDAV.URL, sec.WebDAV.User, sec.WebDAV.Pass, davPrefix)
		}
		notifySecret := sec.Notify.Secret
		if notifySecret == "" {
			notifySecret = webhookSecret
		}
		notifier = notify.NewWithSecret(sec.Notify.Type, sec.Notify.URL, notifySecret)
	}

	fg := flexget.New(cfg.FlexgetCtlPath)
	store := watchlist.NewStore(cfg.WatchlistPath, cfg.RouterMediaRoot, fg.CheckFile, fg.Check)
	stateStore := state.NewStore(cfg.StatePath)
	metaMgr := metadata.NewManager(cfg.CachePath, cfg.MediaMountRoot)

	var webFS fs.FS
	if cfg.WebDir != "" {
		log.Printf("serving frontend live from disk: %s", cfg.WebDir)
		webFS = os.DirFS(cfg.WebDir)
	} else {
		sub, err := fs.Sub(flintarr.EmbeddedWeb, "web")
		if err != nil {
			log.Fatalf("embed web fs: %v", err)
		}
		webFS = sub
	}

	pathMapper := storage.ParsePathMap(cfg.DownloadPathMap)
	var storageBackend storage.Backend
	switch cfg.StorageMode {
	case "webdav":
		storageBackend = storage.NewWebDAV(davClient)
	case "local":
		storageBackend = storage.NewLocalFSWithSources(cfg.MediaMountRoot, cfg.UseHardlinks, pathMapper.LocalRoots()...)
	default: // "auto" — preserve WebDAV as zero-regression default when configured
		if davClient != nil && davClient.Enabled() {
			storageBackend = storage.NewWebDAV(davClient)
		} else if strings.TrimSpace(cfg.MediaMountRoot) != "" {
			storageBackend = storage.NewLocalFSWithSources(cfg.MediaMountRoot, cfg.UseHardlinks, pathMapper.LocalRoots()...)
		} else {
			storageBackend = storage.NewWebDAV(nil)
		}
	}

	searcher := search.New()
	if cfg.IndexersPath != "" {
		if idxList, err := search.LoadIndexersFile(cfg.IndexersPath); err != nil {
			log.Printf("warning: indexers load failed (%v); only UI-configured indexers active", err)
		} else {
			searcher.SetFileIndexers(idxList)
			log.Printf("loaded %d indexers from %s", len(idxList), cfg.IndexersPath)
		}
	}

	srv := server.New(server.Dependencies{
		Store:              store,
		StateStore:         stateStore,
		Meta:               metaMgr,
		Searcher:           searcher,
		Subtitles:          subtitles.New(cfg.SubtitleLangs),
		WebDAV:             davClient,
		Storage:            storageBackend,
		PathMapper:         pathMapper,
		Downloader:         dlClient,
		Transmission:       txClient,
		Flexget:            fg,
		Notifier:           notifier,
		MediaMountRoot:     cfg.MediaMountRoot,
		RescanWebhookURL:   cfg.RescanWebhookURL,
		TransmissionWebURL: cfg.TransmissionWebURL,
		BasePath:           cfg.BasePath,
		WebhookSecret:      webhookSecret,
		AuthMode:           cfg.AuthMode,
		AuthHeader:         cfg.AuthHeader,
		AuthToken:          cfg.AuthToken,
		APIKey:             cfg.APIKey,
		TrustedProxies:     cfg.TrustedProxies,
		EnableMetrics:      cfg.EnableMetrics,
		AllowPublicICS:     cfg.AllowPublicICS,
		Version:            version,
		WebFS:              webFS,
	})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Background metadata + disk refresh loop
	go func() {
		if wl, err := store.Load(); err == nil {
			metaMap, refreshedAt, _ := metaMgr.Snapshot()
			if len(metaMap) == 0 || time.Since(refreshedAt) > cfg.RefreshInterval {
				log.Printf("starting initial metadata refresh for %d series", len(wl.All()))
				if err := metaMgr.RefreshAll(ctx, wl); err != nil && ctx.Err() == nil {
					log.Printf("initial metadata refresh error: %v", err)
				}
			} else {
				metaMgr.RescanDisk(wl)
			}
		}
		ticker := time.NewTicker(cfg.RefreshInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if wl, err := store.Load(); err == nil {
					log.Printf("running scheduled metadata refresh")
					if err := metaMgr.RefreshAll(ctx, wl); err != nil && ctx.Err() == nil {
						log.Printf("scheduled metadata refresh error: %v", err)
					}
				}
				if ctx.Err() == nil {
					wctx, wcancel := context.WithTimeout(ctx, 60*time.Second)
					checked, grabbed, errs := srv.CheckWantedMovies(wctx)
					if checked > 0 || len(grabbed) > 0 || len(errs) > 0 {
						log.Printf("wanted movie check: checked=%d grabbed=%d errors=%d", checked, len(grabbed), len(errs))
					}
					wcancel()
				}
				if ctx.Err() == nil {
					lctx, lcancel := context.WithTimeout(ctx, 45*time.Second)
					added, skipped, lerrs := srv.SyncImportLists(lctx, "")
					if added > 0 || len(lerrs) > 0 {
						log.Printf("import lists sync: added=%d skipped=%d errors=%d", added, skipped, len(lerrs))
					}
					lcancel()
				}
			}
		}
	}()

	// Background completed+stopped torrent auto-cleaner (never deletes local media files)
	if dlClient != nil {
		go func() {
			ticker := time.NewTicker(15 * time.Minute)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					cleaned := 0
					if stateStore.Snapshot().AutoCleanCompleted {
						cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
						torrents, err := dlClient.List(cctx)
						if err == nil {
							for _, t := range torrents {
								if t.PercentDone >= 1.0 && t.Status == 0 {
									if rerr := dlClient.Action(cctx, t.ID, "remove"); rerr == nil {
										cleaned++
										log.Printf("auto-cleaned finished stopped torrent: %q (kept local files)", t.Name)
									}
								}
							}
						}
						cancel()
						if cleaned > 0 {
							if wl, werr := store.Load(); werr == nil {
								metaMgr.RescanDisk(wl)
							}
						}
					}
					if stateStore.Snapshot().AutoOrganizeCompleted {
						octx, ocancel := context.WithTimeout(ctx, 30*time.Second)
						if n := srv.OrganizeCompleted(octx); n > 0 {
							log.Printf("auto-organized %d completed files", n)
						}
						ocancel()
					}
				}
			}
		}()
	}

	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("Flintarr %s listening on http://%s", version, cfg.ListenAddr)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Printf("shutting down Flintarr...")
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutCtx)
}

func runImportSubcommand(args []string) int {
	cfg := config.Default()
	_ = config.ApplyEnv(&cfg, os.Getenv)

	fs := flag.NewFlagSet("flintarr import", flag.ContinueOnError)
	var opts importer.Options
	opts.WatchlistPath = cfg.WatchlistPath
	opts.StatePath = cfg.StatePath
	opts.RouterMediaRoot = cfg.RouterMediaRoot

	fs.StringVar(&opts.SonarrURL, "sonarr-url", "", "Sonarr v3 base URL (e.g. http://127.0.0.1:8989)")
	fs.StringVar(&opts.SonarrAPIKey, "sonarr-api-key", "", "Sonarr API key")
	fs.StringVar(&opts.RadarrURL, "radarr-url", "", "Radarr v3 base URL (e.g. http://127.0.0.1:7878)")
	fs.StringVar(&opts.RadarrAPIKey, "radarr-api-key", "", "Radarr API key")
	fs.StringVar(&opts.WatchlistPath, "watchlist", opts.WatchlistPath, "Target Flintarr watchlist.yml path")
	fs.StringVar(&opts.StatePath, "state", opts.StatePath, "Target Flintarr state JSON path")
	fs.StringVar(&opts.RouterMediaRoot, "router-media", opts.RouterMediaRoot, "Media root path for watchlist path templates")
	fs.BoolVar(&opts.DryRun, "dry-run", false, "Preview what would be imported without writing any files")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	summary, err := importer.Run(ctx, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "import failed: %v\n", err)
		return 1
	}
	mode := "Imported"
	if opts.DryRun {
		mode = "Dry-run preview"
	}
	fmt.Printf("%s:\n", mode)
	if opts.SonarrURL != "" {
		fmt.Printf("  Sonarr series: fetched=%d added=%d skipped=%d -> %s\n",
			summary.SeriesFetched, summary.SeriesAdded, summary.SeriesSkipped, opts.WatchlistPath)
	}
	if opts.RadarrURL != "" {
		fmt.Printf("  Radarr movies: fetched=%d added=%d skipped=%d -> %s\n",
			summary.MoviesFetched, summary.MoviesAdded, summary.MoviesSkipped, opts.StatePath)
	}
	for _, w := range summary.Warnings {
		fmt.Fprintf(os.Stderr, "warning: %s\n", w)
	}
	return 0
}
