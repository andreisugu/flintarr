package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/andreisugu/flintarr/internal/downloader"
	"github.com/andreisugu/flintarr/internal/naming"
	"github.com/andreisugu/flintarr/internal/scanner"
	"github.com/andreisugu/flintarr/internal/search"
	"github.com/andreisugu/flintarr/internal/state"
	"github.com/andreisugu/flintarr/internal/storage"
	"github.com/andreisugu/flintarr/internal/subtitles"
	"github.com/andreisugu/flintarr/internal/transmission"
	"github.com/andreisugu/flintarr/internal/webdav"
)

type downloaderConfigUpdReq struct {
	Enabled     bool    `json:"enabled"`
	Backend     string  `json:"backend"`
	Host        string  `json:"host"`
	Port        int     `json:"port"`
	URL         string  `json:"url"`
	User        string  `json:"user"`
	Pass        *string `json:"pass"`
	ClearPass   bool    `json:"clear_pass"`
	APIKey      *string `json:"api_key"`
	ClearAPIKey bool    `json:"clear_api_key"`
	WebUIURL    string  `json:"web_ui_url"`
}

type storageConfigUpdReq struct {
	Enabled         bool    `json:"enabled"`
	Mode            string  `json:"mode"`
	UseHardlinks    bool    `json:"use_hardlinks"`
	WebDAVURL       string  `json:"webdav_url"`
	WebDAVUser      string  `json:"webdav_user"`
	WebDAVPass      *string `json:"webdav_pass"`
	ClearWebDAVPass bool    `json:"clear_webdav_pass"`
	WebDAVPrefix    string  `json:"webdav_prefix"`
	DownloadPathMap string  `json:"download_path_map"`
}

func downloaderConfigRedactedView(cfg state.DownloaderOverride) map[string]any {
	return map[string]any{
		"enabled":            cfg.Enabled,
		"backend":            cfg.Backend,
		"host":               cfg.Host,
		"port":               cfg.Port,
		"url":                cfg.URL,
		"user":               cfg.User,
		"pass_configured":    cfg.Pass != "",
		"api_key_configured": cfg.APIKey != "",
		"web_ui_url":         cfg.WebUIURL,
	}
}

func storageConfigRedactedView(cfg state.StorageOverride) map[string]any {
	return map[string]any{
		"enabled":                cfg.Enabled,
		"mode":                   cfg.Mode,
		"use_hardlinks":          cfg.UseHardlinks,
		"webdav_url":             cfg.WebDAVURL,
		"webdav_user":            cfg.WebDAVUser,
		"webdav_pass_configured": cfg.WebDAVPass != "",
		"webdav_prefix":          cfg.WebDAVPrefix,
		"download_path_map":      cfg.DownloadPathMap,
	}
}

func buildDownloaderFromOverride(cfg state.DownloaderOverride) (downloader.Client, error) {
	backend := strings.ToLower(strings.TrimSpace(cfg.Backend))
	switch backend {
	case "transmission":
		host := strings.TrimSpace(cfg.Host)
		if host == "" {
			return nil, fmt.Errorf("transmission host is required")
		}
		port := cfg.Port
		if port <= 0 {
			port = 9091
		}
		return downloader.NewTransmission(transmission.New(host, port, strings.TrimSpace(cfg.User), cfg.Pass)), nil
	case "qbittorrent":
		u := strings.TrimSpace(cfg.URL)
		if u == "" {
			return nil, fmt.Errorf("qbittorrent url is required")
		}
		return downloader.NewQBittorrent(u, strings.TrimSpace(cfg.User), cfg.Pass), nil
	case "sabnzbd":
		u := strings.TrimSpace(cfg.URL)
		if u == "" {
			return nil, fmt.Errorf("sabnzbd url is required")
		}
		return downloader.NewSABnzbd(u, cfg.APIKey), nil
	case "nzbget":
		u := strings.TrimSpace(cfg.URL)
		if u == "" {
			return nil, fmt.Errorf("nzbget url is required")
		}
		return downloader.NewNZBGet(u, strings.TrimSpace(cfg.User), cfg.Pass), nil
	default:
		return nil, fmt.Errorf("unsupported downloader backend %q", cfg.Backend)
	}
}

func (s *Server) buildStorageFromOverride(cfg state.StorageOverride) (storage.Backend, *storage.PathMapper, error) {
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "" {
		mode = "auto"
	}
	pm := storage.ParsePathMap(cfg.DownloadPathMap)
	switch mode {
	case "local":
		return storage.NewLocalFSWithSources(s.mediaMountRoot, cfg.UseHardlinks, pm.LocalRoots()...), pm, nil
	case "webdav":
		u := strings.TrimSpace(cfg.WebDAVURL)
		if u == "" {
			return nil, nil, fmt.Errorf("webdav url is required when storage mode is webdav")
		}
		prefix := strings.TrimSpace(cfg.WebDAVPrefix)
		if prefix == "" {
			prefix = "/media/"
		}
		return storage.NewWebDAV(webdav.New(u, strings.TrimSpace(cfg.WebDAVUser), cfg.WebDAVPass, prefix)), pm, nil
	case "auto":
		if u := strings.TrimSpace(cfg.WebDAVURL); u != "" {
			prefix := strings.TrimSpace(cfg.WebDAVPrefix)
			if prefix == "" {
				prefix = "/media/"
			}
			return storage.NewWebDAV(webdav.New(u, strings.TrimSpace(cfg.WebDAVUser), cfg.WebDAVPass, prefix)), pm, nil
		}
		return storage.NewLocalFSWithSources(s.mediaMountRoot, cfg.UseHardlinks, pm.LocalRoots()...), pm, nil
	default:
		return nil, nil, fmt.Errorf("unsupported storage mode %q", cfg.Mode)
	}
}

// applyRuntimeOverrides hot-reloads downloader, storage, subtitle languages,
// rescan webhook, and Web UI URL from stateStore overrides (or restores the
// startup CLI/secrets defaults when an override is disabled/empty).
func (s *Server) applyRuntimeOverrides() {
	if s.stateStore == nil {
		return
	}
	snap := s.stateStore.Snapshot()
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()

	if snap.Downloader.Enabled {
		if c, err := buildDownloaderFromOverride(snap.Downloader); err == nil {
			s.tx = c
		}
		if u := strings.TrimSpace(snap.Downloader.WebUIURL); u != "" {
			s.transmissionWebURL = u
		} else {
			s.transmissionWebURL = s.baseTransmissionWebURL
		}
	} else {
		s.tx = s.baseTx
		s.transmissionWebURL = s.baseTransmissionWebURL
	}

	if snap.Storage.Enabled {
		if sb, pm, err := s.buildStorageFromOverride(snap.Storage); err == nil {
			s.storage = sb
			if pm != nil {
				s.pathMapper = pm
			} else {
				s.pathMapper = s.basePathMapper
			}
		}
	} else {
		s.storage = s.baseStorage
		s.pathMapper = s.basePathMapper
	}

	if langs := strings.TrimSpace(snap.General.SubtitleLangs); langs != "" {
		s.subs = subtitles.New(langs)
	} else {
		s.subs = s.baseSubs
	}

	if hook := strings.TrimSpace(snap.General.RescanWebhookURL); hook != "" {
		s.rescanWebhookURL = hook
	} else {
		s.rescanWebhookURL = s.baseRescanWebhookURL
	}
}

func (s *Server) handleNamingPreview(w http.ResponseWriter, r *http.Request) {
	var cfg state.NamingConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	writeJSON(w, http.StatusOK, naming.Preview(cfg))
}

func (s *Server) handleTestDownloader(w http.ResponseWriter, r *http.Request) {
	var req downloaderConfigUpdReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	stored := s.stateStore.Snapshot().Downloader
	ov := state.DownloaderOverride{
		Enabled:  true,
		Backend:  strings.ToLower(strings.TrimSpace(req.Backend)),
		Host:     strings.TrimSpace(req.Host),
		Port:     req.Port,
		URL:      strings.TrimSpace(req.URL),
		User:     strings.TrimSpace(req.User),
		Pass:     stored.Pass,
		APIKey:   stored.APIKey,
		WebUIURL: strings.TrimSpace(req.WebUIURL),
	}
	if req.ClearPass {
		ov.Pass = ""
	} else if req.Pass != nil && strings.TrimSpace(*req.Pass) != "" && strings.TrimSpace(*req.Pass) != "[REDACTED]" {
		ov.Pass = *req.Pass
	}
	if req.ClearAPIKey {
		ov.APIKey = ""
	} else if req.APIKey != nil && strings.TrimSpace(*req.APIKey) != "" && strings.TrimSpace(*req.APIKey) != "[REDACTED]" {
		ov.APIKey = strings.TrimSpace(*req.APIKey)
	}

	client, err := buildDownloaderFromOverride(ov)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	start := time.Now()
	tctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	ver, err := client.Ping(tctx)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         false,
			"latency_ms": time.Since(start).Milliseconds(),
			"error":      err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"version":    ver,
		"backend":    client.Name(),
		"latency_ms": time.Since(start).Milliseconds(),
	})
}

func (s *Server) handleTestStorage(w http.ResponseWriter, r *http.Request) {
	var req storageConfigUpdReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	stored := s.stateStore.Snapshot().Storage
	ov := state.StorageOverride{
		Enabled:         true,
		Mode:            strings.ToLower(strings.TrimSpace(req.Mode)),
		UseHardlinks:    req.UseHardlinks,
		WebDAVURL:       strings.TrimSpace(req.WebDAVURL),
		WebDAVUser:      strings.TrimSpace(req.WebDAVUser),
		WebDAVPass:      stored.WebDAVPass,
		WebDAVPrefix:    strings.TrimSpace(req.WebDAVPrefix),
		DownloadPathMap: strings.TrimSpace(req.DownloadPathMap),
	}
	if req.ClearWebDAVPass {
		ov.WebDAVPass = ""
	} else if req.WebDAVPass != nil && strings.TrimSpace(*req.WebDAVPass) != "" && strings.TrimSpace(*req.WebDAVPass) != "[REDACTED]" {
		ov.WebDAVPass = *req.WebDAVPass
	}

	start := time.Now()
	sb, _, err := s.buildStorageFromOverride(ov)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if sb.Name() == "local" {
		mounted := scanner.IsMounted(s.mediaMountRoot)
		if !mounted {
			if st, serr := os.Stat(s.mediaMountRoot); serr != nil || !st.IsDir() {
				writeJSON(w, http.StatusOK, map[string]any{
					"ok":         false,
					"backend":    sb.Name(),
					"hardlinks":  sb.SupportsHardlinks(),
					"latency_ms": time.Since(start).Milliseconds(),
					"error":      fmt.Sprintf("media mount root %s is not accessible", filepath.Clean(s.mediaMountRoot)),
				})
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"backend":    sb.Name(),
			"hardlinks":  sb.SupportsHardlinks(),
			"latency_ms": time.Since(start).Milliseconds(),
		})
		return
	}
	// WebDAV connectivity check: verify configured URL accepts an authenticated OPTIONS/PROPFIND request.
	tctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(tctx, http.MethodOptions, strings.TrimRight(ov.WebDAVURL, "/")+"/", nil)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if ov.WebDAVUser != "" || ov.WebDAVPass != "" {
		httpReq.SetBasicAuth(ov.WebDAVUser, ov.WebDAVPass)
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(httpReq)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         false,
			"backend":    sb.Name(),
			"latency_ms": time.Since(start).Milliseconds(),
			"error":      err.Error(),
		})
		return
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 && resp.StatusCode != http.StatusMethodNotAllowed {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         false,
			"backend":    sb.Name(),
			"latency_ms": time.Since(start).Milliseconds(),
			"error":      fmt.Sprintf("WebDAV returned HTTP %d", resp.StatusCode),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"backend":    sb.Name(),
		"hardlinks":  sb.SupportsHardlinks(),
		"latency_ms": time.Since(start).Milliseconds(),
	})
}

func (s *Server) handleImportIndexersYAML(w http.ResponseWriter, r *http.Request) {
	var req struct {
		YAML string `json:"yaml"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	raw := strings.TrimSpace(req.YAML)
	if raw == "" {
		writeErr(w, http.StatusBadRequest, "yaml content is required")
		return
	}
	parsed, err := search.LoadIndexersBytes([]byte(raw))
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("invalid YAML: %v", err))
		return
	}
	if len(parsed) == 0 {
		writeErr(w, http.StatusBadRequest, "no indexers found in YAML")
		return
	}

	imported := 0
	updated, err := s.stateStore.Mutate(func(d *state.Data) error {
		existingIdx := make(map[string]int, len(d.CustomIndexers))
		for i, ex := range d.CustomIndexers {
			existingIdx[ex.ID] = i
		}
		for _, in := range parsed {
			typ := strings.ToLower(strings.TrimSpace(in.Type))
			if typ != "torznab" && typ != "newznab" && typ != "rss" {
				typ = "torznab"
			}
			ci := state.CustomIndexer{
				ID:         in.ID,
				Name:       in.Name,
				Type:       typ,
				URL:        in.URL,
				APIKey:     in.APIKey,
				Categories: cleanStrings(in.Categories),
				Enabled:    in.Enabled,
			}
			if pos, ok := existingIdx[ci.ID]; ok {
				if ci.APIKey == "" {
					ci.APIKey = d.CustomIndexers[pos].APIKey
				}
				d.CustomIndexers[pos] = ci
			} else {
				existingIdx[ci.ID] = len(d.CustomIndexers)
				d.CustomIndexers = append(d.CustomIndexers, ci)
			}
			imported++
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"imported": imported,
		"total":    len(updated.CustomIndexers),
	})
}

func sanitizeQualityProfiles(in []state.QualityProfile) ([]state.QualityProfile, error) {
	if len(in) == 0 {
		return nil, fmt.Errorf("at least one quality profile is required")
	}
	out := make([]state.QualityProfile, 0, len(in))
	seen := make(map[string]bool, len(in))
	for i, p := range in {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			name = fmt.Sprintf("Profile %d", i+1)
		}
		id := strings.TrimSpace(p.ID)
		if id == "" {
			id = sanitizeIndexerID(name)
		}
		if seen[id] {
			id = fmt.Sprintf("%s-%d", id, i+1)
		}
		seen[id] = true
		tq := strings.ToLower(strings.TrimSpace(p.TargetQuality))
		if tq == "" {
			tq = "1080p"
		}
		minSeed := p.MinSeeders
		if minSeed < 0 {
			minSeed = 0
		}
		out = append(out, state.QualityProfile{
			ID:             id,
			Name:           name,
			TargetQuality:  tq,
			UpgradeCutoff:  strings.ToLower(strings.TrimSpace(p.UpgradeCutoff)),
			MinSeeders:     minSeed,
			MinScore:       p.MinScore,
			MustContain:    cleanStrings(p.MustContain),
			MustNotContain: cleanStrings(p.MustNotContain),
			ScoreOverrides: p.ScoreOverrides,
		})
	}
	return out, nil
}
