package server

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/andreisugu/flintarr/internal/flexget"
	"github.com/andreisugu/flintarr/internal/library"
	"github.com/andreisugu/flintarr/internal/metadata"
	"github.com/andreisugu/flintarr/internal/scanner"
	"github.com/andreisugu/flintarr/internal/state"
	"github.com/andreisugu/flintarr/internal/subtitles"
	"github.com/andreisugu/flintarr/internal/watchlist"
)

type bazarrLangMeta struct {
	Code2 string
	Code3 string
	Name  string
}

var bazarrKnownLangs = []bazarrLangMeta{
	{"en", "eng", "English"},
	{"ro", "ron", "Romanian"},
	{"es", "spa", "Spanish"},
	{"fr", "fra", "French"},
	{"de", "deu", "German"},
	{"pt", "por", "Portuguese"},
	{"it", "ita", "Italian"},
	{"ja", "jpn", "Japanese"},
}

func bazarrLangFor(code string) bazarrLangMeta {
	c := subtitles.NormalizeLang(code)
	for _, l := range bazarrKnownLangs {
		if l.Code2 == c || l.Code3 == c {
			return l
		}
	}
	if c == "" {
		return bazarrKnownLangs[0]
	}
	return bazarrLangMeta{Code2: c, Code3: c, Name: strings.ToUpper(c)}
}

func (s *Server) registerBazarrRoutes() {
	reg := func(pattern string, h http.HandlerFunc) {
		s.mux.HandleFunc(pattern, s.requireAPIKey(h))
	}

	// Bazarr's ping is unauthenticated by design.
	s.mux.HandleFunc("GET /bazarr/api/system/ping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "pong"})
	})
	reg("GET /bazarr/api/system/status", s.handleBazarrStatus)
	reg("GET /bazarr/api/system/health", s.handleBazarrHealth)
	reg("GET /bazarr/api/system/tasks", s.handleBazarrTasks)
	reg("POST /bazarr/api/system/tasks", s.handleBazarrRunTask)
	reg("GET /bazarr/api/system/backups", s.handleBazarrBackups)
	reg("POST /bazarr/api/system/backups", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	reg("DELETE /bazarr/api/system/backups", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	reg("GET /bazarr/api/system/settings", s.handleBazarrGetSettings)
	reg("POST /bazarr/api/system/settings", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	reg("GET /bazarr/api/system/languages", s.handleBazarrLanguages)
	reg("GET /bazarr/api/system/languages/profiles", s.handleBazarrLanguageProfiles)
	reg("GET /bazarr/api/system/logs", s.handleBazarrLogs)
	reg("DELETE /bazarr/api/system/logs", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	reg("GET /bazarr/api/badges", s.handleBazarrBadges)
	reg("GET /bazarr/api/providers", s.handleBazarrProviders)
	reg("POST /bazarr/api/providers", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	// Series & Episodes subtitles
	reg("GET /bazarr/api/series", s.handleBazarrSeries)
	reg("GET /bazarr/api/episodes", s.handleBazarrEpisodes)
	reg("GET /bazarr/api/episodes/wanted", s.handleBazarrEpisodesWanted)
	reg("GET /bazarr/api/episodes/history", s.handleBazarrEpisodesHistory)
	reg("GET /bazarr/api/episodes/blacklist", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"data": []any{}})
	})
	reg("DELETE /bazarr/api/episodes/blacklist", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	reg("GET /bazarr/api/providers/episodes", s.handleBazarrSearchEpisodeSubs)
	reg("POST /bazarr/api/providers/episodes", s.handleBazarrDownloadEpisodeSub)
	reg("POST /bazarr/api/episodes/subtitles", s.handleBazarrDownloadEpisodeSub)
	reg("PATCH /bazarr/api/episodes/subtitles", s.handleBazarrDownloadEpisodeSub)
	reg("DELETE /bazarr/api/episodes/subtitles", s.handleBazarrDeleteSub)

	// Movies subtitles
	reg("GET /bazarr/api/movies", s.handleBazarrMovies)
	reg("GET /bazarr/api/movies/wanted", s.handleBazarrMoviesWanted)
	reg("GET /bazarr/api/movies/history", s.handleBazarrMoviesHistory)
	reg("GET /bazarr/api/movies/blacklist", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"data": []any{}})
	})
	reg("DELETE /bazarr/api/movies/blacklist", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	reg("GET /bazarr/api/providers/movies", s.handleBazarrSearchMovieSubs)
	reg("POST /bazarr/api/providers/movies", s.handleBazarrDownloadMovieSub)
	reg("POST /bazarr/api/movies/subtitles", s.handleBazarrDownloadMovieSub)
	reg("PATCH /bazarr/api/movies/subtitles", s.handleBazarrDownloadMovieSub)
	reg("DELETE /bazarr/api/movies/subtitles", s.handleBazarrDeleteSub)
}

func bazarrDetectLangFromSidecar(filename string) string {
	base := strings.TrimSuffix(filename, path.Ext(filename))
	parts := strings.Split(base, ".")
	if len(parts) >= 2 {
		last := strings.ToLower(strings.TrimSpace(parts[len(parts)-1]))
		if last == "forced" || last == "hi" || last == "sdh" || last == "default" {
			if len(parts) >= 3 {
				last = strings.ToLower(strings.TrimSpace(parts[len(parts)-2]))
			}
		}
		if len(last) >= 2 && len(last) <= 3 {
			return subtitles.NormalizeLang(last)
		}
	}
	return "en"
}

func (s *Server) bazarrSubStatus(sidecars []string, baseDir string) (present []map[string]any, missing []map[string]any) {
	present = make([]map[string]any, 0, len(sidecars))
	haveLangs := map[string]bool{}
	for _, sc := range sidecars {
		ext := strings.ToLower(path.Ext(sc))
		if ext != ".srt" && ext != ".vtt" && ext != ".ass" && ext != ".ssa" && ext != ".sub" {
			continue
		}
		code := bazarrDetectLangFromSidecar(path.Base(sc))
		haveLangs[code] = true
		lm := bazarrLangFor(code)
		present = append(present, map[string]any{
			"name":   lm.Name,
			"code2":  lm.Code2,
			"code3":  lm.Code3,
			"path":   baseDir + "/" + filepath.ToSlash(sc),
			"forced": strings.Contains(strings.ToLower(sc), ".forced."),
			"hi":     strings.Contains(strings.ToLower(sc), ".hi."),
		})
	}
	missing = make([]map[string]any, 0)
	for _, want := range s.subs.Langs() {
		if !haveLangs[want] {
			lm := bazarrLangFor(want)
			missing = append(missing, map[string]any{
				"name":   lm.Name,
				"code2":  lm.Code2,
				"code3":  lm.Code3,
				"forced": false,
				"hi":     false,
			})
		}
	}
	return present, missing
}

func bazarrSliceParams(r *http.Request) (start, length int) {
	start, _ = strconv.Atoi(r.URL.Query().Get("start"))
	if start < 0 {
		start = 0
	}
	length, _ = strconv.Atoi(r.URL.Query().Get("length"))
	if length <= 0 {
		length = -1
	}
	return start, length
}

func bazarrPaginate[T any](all []T, start, length int) ([]T, int) {
	total := len(all)
	if start > total {
		start = total
	}
	end := total
	if length > 0 && start+length < end {
		end = start + length
	}
	slice := all[start:end]
	if slice == nil {
		slice = []T{}
	}
	return slice, total
}

func (s *Server) handleBazarrStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"bazarr_version":          "1.5.1",
			"package_version":         "Flintarr " + s.version,
			"sonarr_version":          "4.0.14.2939",
			"radarr_version":          "5.22.4.9896",
			"operating_system":        runtime.GOOS + " " + runtime.GOARCH,
			"python_version":          runtime.Version(),
			"database_engine":         "JSON",
			"database_migration":      "1",
			"cpu_cores":               runtime.NumCPU(),
			"bazarr_directory":        "/usr/local/bin",
			"bazarr_config_directory": filepath.Dir(s.mediaMountRoot),
			"start_time":              float64(s.startedAt.Unix()),
			"timezone":                time.Now().Location().String(),
		},
	})
}

func (s *Server) handleBazarrTasks(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"data": []map[string]any{
			{"job_id": "update_series", "name": "Update Series list from Sonarr", "interval": "6 hours", "job_running": false, "next_run_in": "1 hour"},
			{"job_id": "update_movies", "name": "Update Movies list from Radarr", "interval": "6 hours", "job_running": false, "next_run_in": "1 hour"},
			{"job_id": "rescan_disk", "name": "Rescan disk for subtitle sidecars", "interval": "15 minutes", "job_running": false, "next_run_in": "15 minutes"},
			{"job_id": "backup", "name": "Backup configuration", "interval": "1 day", "job_running": false, "next_run_in": "1 day"},
		},
	})
}

func (s *Server) handleBazarrRunTask(w http.ResponseWriter, r *http.Request) {
	taskID := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("taskid")))
	if taskID == "update_series" || taskID == "rescan_disk" {
		if wl, err := s.store.Load(); err == nil {
			s.meta.RescanDisk(wl)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleBazarrBackups(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"data": []map[string]any{{
			"type":     "Manual",
			"filename": fmt.Sprintf("flintarr-backup-%s.json", time.Now().UTC().Format("20060102")),
			"date":     time.Now().UTC().Format("2006-01-02 15:04"),
		}},
	})
}

func (s *Server) handleBazarrGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"general": map[string]any{
				"enabled_providers": []string{"opensubtitlescom"},
				"use_sonarr":        true,
				"use_radarr":        true,
				"base_url":          s.basePath + "/bazarr",
			},
			"opensubtitlescom": map[string]any{
				"username": "",
				"password": "",
			},
		},
	})
}

func (s *Server) handleBazarrHealth(w http.ResponseWriter, r *http.Request) {
	issues := make([]map[string]any, 0)
	if !scanner.IsMounted(s.mediaMountRoot) {
		issues = append(issues, map[string]any{
			"object": "Media Mount",
			"issue":  "Media storage is not mounted",
		})
	}
	if !s.storageEnabled() {
		issues = append(issues, map[string]any{
			"object": "Storage",
			"issue":  "Storage backend not configured (subtitle downloads disabled)",
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": issues})
}

func (s *Server) handleBazarrLanguages(w http.ResponseWriter, r *http.Request) {
	active := map[string]bool{}
	for _, l := range s.subs.Langs() {
		active[l] = true
	}
	out := make([]map[string]any, 0, len(bazarrKnownLangs))
	for _, l := range bazarrKnownLangs {
		out = append(out, map[string]any{
			"name":    l.Name,
			"code2":   l.Code2,
			"code3":   l.Code3,
			"enabled": active[l.Code2],
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleBazarrLanguageProfiles(w http.ResponseWriter, r *http.Request) {
	items := make([]map[string]any, 0, len(s.subs.Langs()))
	for i, code := range s.subs.Langs() {
		lm := bazarrLangFor(code)
		items = append(items, map[string]any{
			"id":            i + 1,
			"language":      lm.Code2,
			"audio_exclude": "False",
			"hi":            "False",
			"forced":        "False",
		})
	}
	writeJSON(w, http.StatusOK, []map[string]any{{
		"profileId":      1,
		"name":           "Flintarr Preferred",
		"cutoff":         nil,
		"items":          items,
		"mustContain":    []string{},
		"mustNotContain": []string{},
		"originalFormat": 0,
	}})
}

func (s *Server) handleBazarrLogs(w http.ResponseWriter, r *http.Request) {
	out := make([]map[string]any, 0)
	if raw, err := flexget.RecentLogs(r.Context(), "flexget", 50); err == nil && strings.TrimSpace(raw) != "" {
		ts := time.Now().UTC().Format("2006-01-02 15:04:05")
		for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
			out = append(out, map[string]any{
				"timestamp": ts,
				"date":      ts,
				"type":      "INFO",
				"message":   line,
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (s *Server) handleBazarrProviders(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"data": []map[string]any{{
			"name":   "opensubtitlescom",
			"status": "Good",
			"retry":  "-",
		}},
	})
}

func (s *Server) handleBazarrBadges(w http.ResponseWriter, r *http.Request) {
	epMissing := len(s.bazarrWantedEpisodes())
	mvMissing := len(s.bazarrWantedMovies())
	healthCount := 0
	if !scanner.IsMounted(s.mediaMountRoot) {
		healthCount++
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"episodes":       epMissing,
		"movies":         mvMissing,
		"providers":      0,
		"status":         healthCount,
		"sonarr_signalr": "online",
		"radarr_signalr": "online",
	})
}

func (s *Server) handleBazarrSeries(w http.ResponseWriter, r *http.Request) {
	wl, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	filterIDs := map[int]bool{}
	for _, k := range []string{"seriesid[]", "seriesid"} {
		for _, raw := range r.URL.Query()[k] {
			if id, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && id > 0 {
				filterIDs[id] = true
			}
		}
	}
	metaMap, _, _ := s.meta.Snapshot()
	all := make([]map[string]any, 0)
	for _, sr := range wl.All() {
		sid := s.seriesNumID(sr.ID)
		if len(filterIDs) > 0 && !filterIDs[sid] {
			continue
		}
		sm := metaMap[sr.ID]
		subDir := "Anime"
		if sr.Kind == watchlist.KindShows {
			subDir = "Shows"
		}
		baseDir := s.arrMediaRoot() + "/" + subDir + "/" + sr.Folder
		fileCount, missingCount := 0, 0
		var poster, overview, imdb string
		var year, tvdbID int
		if sm != nil {
			poster = sm.PosterURL
			overview = sm.Overview
			imdb = sm.IMDbID
			year = sm.Year
			tvdbID = sm.TVDBID
			fileCount = len(sm.Disk.Files)
			for _, f := range sm.Disk.Files {
				_, miss := s.bazarrSubStatus(f.Subtitles, baseDir)
				if len(miss) > 0 {
					missingCount++
				}
			}
		}
		if imdb == "" {
			imdb = sr.IMDbID
		}
		all = append(all, map[string]any{
			"sonarrSeriesId":      sid,
			"title":               sr.Title,
			"year":                strconv.Itoa(year),
			"imdbId":              imdb,
			"tvdbId":              tvdbID,
			"poster":              poster,
			"fanart":              poster,
			"overview":            overview,
			"path":                baseDir,
			"profileId":           1,
			"episodeFileCount":    fileCount,
			"episodeMissingCount": missingCount,
			"monitored":           sr.Monitored,
			"tags":                sr.Tags,
			"seriesType":          string(sr.Kind),
		})
	}
	start, length := bazarrSliceParams(r)
	page, total := bazarrPaginate(all, start, length)
	writeJSON(w, http.StatusOK, map[string]any{"data": page, "total": total})
}

func (s *Server) bazarrEpisodeRecord(sr watchlist.Series, sm *metadata.SeriesMeta, f scanner.EpisodeFile) map[string]any {
	sid := s.seriesNumID(sr.ID)
	subDir := "Anime"
	if sr.Kind == watchlist.KindShows {
		subDir = "Shows"
	}
	baseDir := s.arrMediaRoot() + "/" + subDir + "/" + sr.Folder
	present, missing := s.bazarrSubStatus(f.Subtitles, baseDir)
	epTitle := fmt.Sprintf("Episode %d", f.Episode)
	if sm != nil {
		for _, ep := range sm.Episodes {
			if ep.Season == f.Season && ep.Number == f.Episode && ep.Title != "" {
				epTitle = ep.Title
				break
			}
		}
	}
	return map[string]any{
		"sonarrSeriesId":    sid,
		"sonarrEpisodeId":   episodeNumID(sid, f.Season, f.Episode),
		"seriesTitle":       sr.Title,
		"episodeTitle":      epTitle,
		"title":             epTitle,
		"season":            f.Season,
		"episode":           f.Episode,
		"episode_number":    fmt.Sprintf("%dx%02d", f.Season, f.Episode),
		"path":              baseDir + "/" + filepath.ToSlash(f.RelPath),
		"sceneName":         strings.TrimSuffix(f.Filename, filepath.Ext(f.Filename)),
		"monitored":         sr.IsEpisodeMonitored(f.Season, f.Episode),
		"subtitles":         present,
		"missing_subtitles": missing,
		"audio_language":    []map[string]any{{"name": "English", "code2": "en", "code3": "eng"}},
	}
}

func (s *Server) handleBazarrEpisodes(w http.ResponseWriter, r *http.Request) {
	wl, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	seriesFilter := map[int]bool{}
	for _, k := range []string{"seriesid[]", "seriesid"} {
		for _, raw := range r.URL.Query()[k] {
			if id, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && id > 0 {
				seriesFilter[id] = true
			}
		}
	}
	epFilter := map[int]bool{}
	for _, k := range []string{"episodeid[]", "episodeid"} {
		for _, raw := range r.URL.Query()[k] {
			if id, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && id > 0 {
				epFilter[id] = true
			}
		}
	}
	metaMap, _, _ := s.meta.Snapshot()
	out := make([]map[string]any, 0)
	for _, sr := range wl.All() {
		sid := s.seriesNumID(sr.ID)
		if len(seriesFilter) > 0 && !seriesFilter[sid] {
			continue
		}
		sm := metaMap[sr.ID]
		if sm == nil {
			continue
		}
		for _, f := range sm.Disk.Files {
			rec := s.bazarrEpisodeRecord(sr, sm, f)
			if len(epFilter) > 0 && !epFilter[rec["sonarrEpisodeId"].(int)] {
				continue
			}
			out = append(out, rec)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (s *Server) bazarrWantedEpisodes() []map[string]any {
	wl, err := s.store.Load()
	if err != nil {
		return []map[string]any{}
	}
	metaMap, _, _ := s.meta.Snapshot()
	out := make([]map[string]any, 0)
	for _, sr := range wl.All() {
		sm := metaMap[sr.ID]
		if sm == nil {
			continue
		}
		for _, f := range sm.Disk.Files {
			rec := s.bazarrEpisodeRecord(sr, sm, f)
			miss, _ := rec["missing_subtitles"].([]map[string]any)
			if len(miss) > 0 {
				out = append(out, rec)
			}
		}
	}
	return out
}

func (s *Server) handleBazarrEpisodesWanted(w http.ResponseWriter, r *http.Request) {
	all := s.bazarrWantedEpisodes()
	start, length := bazarrSliceParams(r)
	page, total := bazarrPaginate(all, start, length)
	writeJSON(w, http.StatusOK, map[string]any{"data": page, "total": total})
}

func (s *Server) handleBazarrEpisodesHistory(w http.ResponseWriter, r *http.Request) {
	all := s.bazarrHistoryFor("episode")
	start, length := bazarrSliceParams(r)
	page, total := bazarrPaginate(all, start, length)
	writeJSON(w, http.StatusOK, map[string]any{"data": page, "total": total})
}

func (s *Server) bazarrMovieRecord(spec library.TypeSpec, item library.MediaItem, files []library.DiskFile) map[string]any {
	mid := s.movieNumID(item.ID)
	baseDir := s.arrMediaRoot() + "/Movies"
	var videoPath string
	var sidecars []string
	if len(files) > 0 {
		best := bestDiskFile(files)
		videoPath = baseDir + "/" + filepath.ToSlash(best.RelPath)
		sidecars = best.Sidecars
	}
	present, missing := s.bazarrSubStatus(sidecars, baseDir)
	if len(files) == 0 {
		missing = []map[string]any{}
	}
	tmdb, _ := strconv.Atoi(externalID(item, "tmdb"))
	return map[string]any{
		"radarrId":          mid,
		"title":             item.Title,
		"year":              strconv.Itoa(item.Year),
		"imdbId":            externalID(item, "imdb"),
		"tmdbId":            tmdb,
		"poster":            item.PosterURL,
		"fanart":            item.PosterURL,
		"overview":          item.Overview,
		"path":              videoPath,
		"profileId":         1,
		"monitored":         item.Monitored,
		"subtitles":         present,
		"missing_subtitles": missing,
		"tags":              item.Tags,
		"audio_language":    []map[string]any{{"name": "English", "code2": "en", "code3": "eng"}},
	}
}

func (s *Server) handleBazarrMovies(w http.ResponseWriter, r *http.Request) {
	spec, _ := library.GetSpec(library.TypeMovie)
	scan := library.ScanTypeDir(s.mediaMountRoot, spec)
	filterIDs := map[int]bool{}
	for _, k := range []string{"radarrid[]", "radarrid"} {
		for _, raw := range r.URL.Query()[k] {
			if id, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && id > 0 {
				filterIDs[id] = true
			}
		}
	}
	all := make([]map[string]any, 0)
	for _, it := range s.stateStore.MediaItemsByType(library.TypeMovie) {
		mid := s.movieNumID(it.ID)
		if len(filterIDs) > 0 && !filterIDs[mid] {
			continue
		}
		all = append(all, s.bazarrMovieRecord(spec, it, diskFilesFromScan(scan, spec, it)))
	}
	start, length := bazarrSliceParams(r)
	page, total := bazarrPaginate(all, start, length)
	writeJSON(w, http.StatusOK, map[string]any{"data": page, "total": total})
}

func (s *Server) bazarrWantedMovies() []map[string]any {
	spec, _ := library.GetSpec(library.TypeMovie)
	scan := library.ScanTypeDir(s.mediaMountRoot, spec)
	out := make([]map[string]any, 0)
	for _, it := range s.stateStore.MediaItemsByType(library.TypeMovie) {
		files := diskFilesFromScan(scan, spec, it)
		if len(files) == 0 {
			continue
		}
		rec := s.bazarrMovieRecord(spec, it, files)
		miss, _ := rec["missing_subtitles"].([]map[string]any)
		if len(miss) > 0 {
			out = append(out, rec)
		}
	}
	return out
}

func (s *Server) handleBazarrMoviesWanted(w http.ResponseWriter, r *http.Request) {
	all := s.bazarrWantedMovies()
	start, length := bazarrSliceParams(r)
	page, total := bazarrPaginate(all, start, length)
	writeJSON(w, http.StatusOK, map[string]any{"data": page, "total": total})
}

func (s *Server) handleBazarrMoviesHistory(w http.ResponseWriter, r *http.Request) {
	all := s.bazarrHistoryFor("movie")
	start, length := bazarrSliceParams(r)
	page, total := bazarrPaginate(all, start, length)
	writeJSON(w, http.StatusOK, map[string]any{"data": page, "total": total})
}

func (s *Server) bazarrHistoryFor(kind string) []map[string]any {
	hist := s.stateStore.Snapshot().SubtitleHistory
	out := make([]map[string]any, 0)
	for _, h := range hist {
		if h.Kind != kind {
			continue
		}
		lm := bazarrLangFor(h.Language)
		epNum := ""
		if h.Season > 0 || h.Episode > 0 {
			epNum = fmt.Sprintf("%dx%02d", h.Season, h.Episode)
		}
		out = append(out, map[string]any{
			"id":               h.ID,
			"action":           1,
			"description":      h.Description,
			"seriesTitle":      h.Title,
			"title":            h.Title,
			"episodeTitle":     h.Title,
			"episode_title":    h.Title,
			"episode_number":   epNum,
			"timestamp":        h.Timestamp.UTC().Format(time.RFC3339),
			"parsed_timestamp": h.Timestamp.UTC().Format("2006-01-02 15:04"),
			"provider":         h.Provider,
			"score":            "100%",
			"blacklisted":      false,
			"language":         map[string]any{"name": lm.Name, "code2": lm.Code2, "code3": lm.Code3},
			"subtitles_path":   h.SubPath,
		})
	}
	return out
}

// --- Bazarr Live Subtitle Search & Download ---

func encodeBazarrSubToken(sub subtitles.Subtitle) string {
	raw, _ := json.Marshal(sub)
	return base64.StdEncoding.EncodeToString(raw)
}

func decodeBazarrSubToken(tok string) (subtitles.Subtitle, bool) {
	tok = strings.TrimSpace(tok)
	if strings.HasPrefix(tok, "http://") || strings.HasPrefix(tok, "https://") {
		return subtitles.Subtitle{URL: tok}, true
	}
	raw, err := base64.StdEncoding.DecodeString(tok)
	if err != nil {
		return subtitles.Subtitle{}, false
	}
	var sub subtitles.Subtitle
	if err := json.Unmarshal(raw, &sub); err != nil || sub.URL == "" {
		return subtitles.Subtitle{}, false
	}
	return sub, true
}

func (s *Server) handleBazarrSearchEpisodeSubs(w http.ResponseWriter, r *http.Request) {
	epID, _ := strconv.Atoi(r.URL.Query().Get("episodeid"))
	sid, sn, en := decodeEpisodeNumID(epID)
	_, sr, ok := s.resolveSeriesByNumID(sid)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"data": []any{}})
		return
	}
	sm, _ := s.meta.Get(sr.ID)
	imdb := sr.IMDbID
	if imdb == "" && sm != nil {
		imdb = sm.IMDbID
	}
	if imdb == "" {
		writeJSON(w, http.StatusOK, map[string]any{"data": []any{}})
		return
	}
	subs, err := s.subs.Search(r.Context(), imdb, sn, en)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": bazarrFormatProviderSubs(subs)})
}

func (s *Server) handleBazarrSearchMovieSubs(w http.ResponseWriter, r *http.Request) {
	mid, _ := strconv.Atoi(r.URL.Query().Get("radarrid"))
	item, ok := s.resolveMovieByNumID(mid)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"data": []any{}})
		return
	}
	imdb := externalID(item, "imdb")
	if imdb == "" {
		writeJSON(w, http.StatusOK, map[string]any{"data": []any{}})
		return
	}
	subs, err := s.subs.Search(r.Context(), imdb, 0, 0)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": bazarrFormatProviderSubs(subs)})
}

func bazarrFormatProviderSubs(subs []subtitles.Subtitle) []map[string]any {
	out := make([]map[string]any, 0, len(subs))
	for i, sub := range subs {
		lm := bazarrLangFor(sub.Lang)
		out = append(out, map[string]any{
			"score":            100 - i,
			"orig_score":       100 - i,
			"provider":         "opensubtitlescom",
			"language":         lm.Code2,
			"release_info":     []string{sub.ID},
			"hearing_impaired": "False",
			"forced":           "False",
			"original_format":  "False",
			"matches":          []string{"imdb_id"},
			"dont_matches":     []string{},
			"subtitle":         encodeBazarrSubToken(sub),
			"url":              sub.URL,
		})
	}
	return out
}

func (s *Server) handleBazarrDownloadEpisodeSub(w http.ResponseWriter, r *http.Request) {
	if !s.storageEnabled() {
		writeErr(w, http.StatusServiceUnavailable, "storage backend not configured")
		return
	}
	epID, _ := strconv.Atoi(r.URL.Query().Get("episodeid"))
	langParam := strings.TrimSpace(r.URL.Query().Get("language"))
	subTok := strings.TrimSpace(r.URL.Query().Get("subtitle"))
	if r.Body != nil {
		var body struct {
			EpisodeID int    `json:"episodeid"`
			Language  string `json:"language"`
			Subtitle  string `json:"subtitle"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err == nil {
			if epID == 0 {
				epID = body.EpisodeID
			}
			if langParam == "" {
				langParam = body.Language
			}
			if subTok == "" {
				subTok = body.Subtitle
			}
		}
	}
	sid, sn, en := decodeEpisodeNumID(epID)
	_, sr, ok := s.resolveSeriesByNumID(sid)
	if !ok {
		writeErr(w, http.StatusNotFound, "episode not found")
		return
	}
	sm, _ := s.meta.Get(sr.ID)
	var targetFile *scanner.EpisodeFile
	if sm != nil {
		for i := range sm.Disk.Files {
			if sm.Disk.Files[i].Season == sn && sm.Disk.Files[i].Episode == en {
				targetFile = &sm.Disk.Files[i]
				break
			}
		}
	}
	if targetFile == nil {
		writeErr(w, http.StatusNotFound, "episode file not found on disk")
		return
	}

	subURL := ""
	if sub, ok := decodeBazarrSubToken(subTok); ok {
		subURL = sub.URL
		if langParam == "" {
			langParam = sub.Lang
		}
	} else {
		imdb := sr.IMDbID
		if imdb == "" && sm != nil {
			imdb = sm.IMDbID
		}
		list, err := s.subs.Search(r.Context(), imdb, sn, en)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		want := subtitles.NormalizeLang(langParam)
		for _, cand := range list {
			if want == "" || subtitles.NormalizeLang(cand.Lang) == want {
				subURL = cand.URL
				if langParam == "" {
					langParam = cand.Lang
				}
				break
			}
		}
	}
	if subURL == "" {
		writeErr(w, http.StatusNotFound, "no matching subtitle found")
		return
	}

	raw, err := s.subs.Download(r.Context(), subURL)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	lang := sanitizeSubtitleLang(langParam)
	subDir := "Anime"
	if sr.Kind == watchlist.KindShows {
		subDir = "Shows"
	}
	rel := filepath.ToSlash(targetFile.RelPath)
	base := strings.TrimSuffix(rel, path.Ext(rel))
	davTarget := fmt.Sprintf("%s/%s/%s/%s.%s.srt", strings.TrimRight(s.davPrefix(), "/"), subDir, sr.Folder, base, lang)
	if err := s.storage.Put(r.Context(), davTarget, raw); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	s.stateStore.RecordSubtitleHistory(state.SubtitleHistoryEntry{
		Kind:        "episode",
		TargetID:    sr.ID,
		Title:       fmt.Sprintf("%s S%02dE%02d", sr.Title, sn, en),
		Season:      sn,
		Episode:     en,
		Language:    lang,
		Provider:    "opensubtitlescom",
		SubPath:     davTarget,
		Description: fmt.Sprintf("Downloaded %s subtitle via Bazarr API", lang),
	})
	if wl, err := s.store.Load(); err == nil {
		s.meta.RescanDisk(wl)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleBazarrDownloadMovieSub(w http.ResponseWriter, r *http.Request) {
	if !s.storageEnabled() {
		writeErr(w, http.StatusServiceUnavailable, "storage backend not configured")
		return
	}
	mid, _ := strconv.Atoi(r.URL.Query().Get("radarrid"))
	langParam := strings.TrimSpace(r.URL.Query().Get("language"))
	subTok := strings.TrimSpace(r.URL.Query().Get("subtitle"))
	if r.Body != nil {
		var body struct {
			RadarrID int    `json:"radarrid"`
			Language string `json:"language"`
			Subtitle string `json:"subtitle"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err == nil {
			if mid == 0 {
				mid = body.RadarrID
			}
			if langParam == "" {
				langParam = body.Language
			}
			if subTok == "" {
				subTok = body.Subtitle
			}
		}
	}
	item, ok := s.resolveMovieByNumID(mid)
	if !ok {
		writeErr(w, http.StatusNotFound, "movie not found")
		return
	}
	spec, _ := library.GetSpec(library.TypeMovie)
	files := library.ScanItemFiles(s.mediaMountRoot, spec, item)
	if len(files) == 0 {
		writeErr(w, http.StatusNotFound, "movie file not found on disk")
		return
	}
	best := bestDiskFile(files)

	subURL := ""
	if sub, ok := decodeBazarrSubToken(subTok); ok {
		subURL = sub.URL
		if langParam == "" {
			langParam = sub.Lang
		}
	} else {
		list, err := s.subs.Search(r.Context(), externalID(item, "imdb"), 0, 0)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		want := subtitles.NormalizeLang(langParam)
		for _, cand := range list {
			if want == "" || subtitles.NormalizeLang(cand.Lang) == want {
				subURL = cand.URL
				if langParam == "" {
					langParam = cand.Lang
				}
				break
			}
		}
	}
	if subURL == "" {
		writeErr(w, http.StatusNotFound, "no matching subtitle found")
		return
	}
	raw, err := s.subs.Download(r.Context(), subURL)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	lang := sanitizeSubtitleLang(langParam)
	rel := filepath.ToSlash(best.RelPath)
	base := strings.TrimSuffix(rel, path.Ext(rel))
	davTarget := fmt.Sprintf("%s/Movies/%s.%s.srt", strings.TrimRight(s.davPrefix(), "/"), base, lang)
	if err := s.storage.Put(r.Context(), davTarget, raw); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	s.stateStore.RecordSubtitleHistory(state.SubtitleHistoryEntry{
		Kind:        "movie",
		TargetID:    item.ID,
		Title:       item.Title,
		Language:    lang,
		Provider:    "opensubtitlescom",
		SubPath:     davTarget,
		Description: fmt.Sprintf("Downloaded %s subtitle via Bazarr API", lang),
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleBazarrDeleteSub(w http.ResponseWriter, r *http.Request) {
	if !s.storageEnabled() {
		writeErr(w, http.StatusServiceUnavailable, "storage backend not configured")
		return
	}
	subPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if subPath == "" && r.Body != nil {
		var body struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err == nil {
			subPath = strings.TrimSpace(body.Path)
		}
	}
	if subPath == "" {
		writeErr(w, http.StatusBadRequest, "path is required")
		return
	}
	ext := strings.ToLower(path.Ext(subPath))
	if ext != ".srt" && ext != ".vtt" && ext != ".ass" && ext != ".ssa" && ext != ".sub" {
		writeErr(w, http.StatusBadRequest, "path must point to a subtitle file")
		return
	}
	rel := strings.TrimPrefix(filepath.ToSlash(subPath), s.arrMediaRoot())
	rel = strings.TrimPrefix(rel, "/")
	davTarget := strings.TrimRight(s.davPrefix(), "/") + "/" + rel
	if err := s.storage.Delete(r.Context(), davTarget); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if wl, err := s.store.Load(); err == nil {
		s.meta.RescanDisk(wl)
	}
	w.WriteHeader(http.StatusNoContent)
}
