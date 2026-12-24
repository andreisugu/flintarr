package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/andreisugu/flintarr/internal/library"
	"github.com/andreisugu/flintarr/internal/scanner"
	"github.com/andreisugu/flintarr/internal/search"
	"github.com/andreisugu/flintarr/internal/transmission"
)

func (s *Server) registerRadarrRoutes() {
	reg := func(pattern string, h http.HandlerFunc) {
		s.mux.HandleFunc(pattern, s.requireAPIKey(h))
	}

	reg("GET /radarr/api", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"current": "v3", "deprecated": []string{}})
	})
	reg("GET /radarr/api/v3/system/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrSystemStatus("Radarr", "5.22.4.9896", "/radarr"))
	})
	reg("GET /radarr/api/v3/diskspace", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrDiskSpace())
	})
	reg("GET /radarr/api/v3/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrHealth(r.Context()))
	})
	reg("GET /radarr/api/v3/system/backup", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrBackups())
	})
	reg("DELETE /radarr/api/v3/system/backup/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{})
	})
	reg("GET /radarr/api/v3/system/task", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrSystemTasks("radarr"))
	})
	reg("GET /radarr/api/v3/update", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrUpdates("5.22.4.9896"))
	})
	reg("GET /radarr/api/v3/log", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrLogPage(r))
	})
	reg("GET /radarr/api/v3/log/file", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /radarr/api/v3/customfilter", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /radarr/api/v3/collection", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("PUT /radarr/api/v3/collection", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /radarr/api/v3/filesystem", s.handleArrFilesystem)
	reg("GET /radarr/api/v3/manualimport", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /radarr/api/v3/parse", s.handleRadarrParse)

	// Config / metadata projections & writable CRUD
	reg("GET /radarr/api/v3/rootfolder", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrRootFolders("radarr"))
	})
	reg("GET /radarr/api/v3/qualityprofile", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrQualityProfiles())
	})
	reg("GET /radarr/api/v3/qualityprofile/schema", s.handleArrQualityProfileSchema)
	reg("POST /radarr/api/v3/qualityprofile", s.handleArrCreateQualityProfile)
	reg("PUT /radarr/api/v3/qualityprofile/{id}", s.handleArrUpdateQualityProfile)
	reg("DELETE /radarr/api/v3/qualityprofile/{id}", s.handleArrDeleteQualityProfile)
	reg("GET /radarr/api/v3/qualitydefinition", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrQualityDefinitions())
	})
	reg("PUT /radarr/api/v3/qualitydefinition/update", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrQualityDefinitions())
	})
	reg("GET /radarr/api/v3/customformat", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrCustomFormats())
	})
	reg("GET /radarr/api/v3/customformat/schema", s.handleArrCustomFormatSchema)
	reg("POST /radarr/api/v3/customformat", s.handleArrCreateCustomFormat)
	reg("PUT /radarr/api/v3/customformat/{id}", s.handleArrUpdateCustomFormat)
	reg("DELETE /radarr/api/v3/customformat/{id}", s.handleArrDeleteCustomFormat)
	reg("GET /radarr/api/v3/indexer", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrIndexersFor("movie"))
	})
	reg("GET /radarr/api/v3/indexer/schema", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("PUT /radarr/api/v3/indexer/{id}", s.handleProwlarrUpdateIndexer)
	reg("POST /radarr/api/v3/indexer/test", s.handleArrTestIndexer)
	reg("GET /radarr/api/v3/downloadclient", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrDownloadClients())
	})
	reg("GET /radarr/api/v3/downloadclient/schema", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("POST /radarr/api/v3/downloadclient/test", s.handleArrTestDownloadClient)
	reg("GET /radarr/api/v3/notification", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrNotifications())
	})
	reg("GET /radarr/api/v3/notification/schema", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("POST /radarr/api/v3/notification/test", s.handleArrTestNotification)
	reg("GET /radarr/api/v3/delayprofile", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrDelayProfiles())
	})
	reg("GET /radarr/api/v3/importlist", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /radarr/api/v3/importlist/schema", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /radarr/api/v3/remotepathmapping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /radarr/api/v3/metadata", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /radarr/api/v3/metadata/schema", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /radarr/api/v3/exclusions", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /radarr/api/v3/config/host", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigHost("/radarr"))
	})
	reg("PUT /radarr/api/v3/config/host/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigHost("/radarr"))
	})
	reg("GET /radarr/api/v3/config/naming", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigNaming("radarr"))
	})
	reg("PUT /radarr/api/v3/config/naming/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigNaming("radarr"))
	})
	reg("GET /radarr/api/v3/config/mediamanagement", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigMediaManagement())
	})
	reg("PUT /radarr/api/v3/config/mediamanagement/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigMediaManagement())
	})
	reg("GET /radarr/api/v3/config/ui", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigUI())
	})
	reg("PUT /radarr/api/v3/config/ui/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigUI())
	})
	reg("GET /radarr/api/v3/config/indexer", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigIndexer())
	})
	reg("PUT /radarr/api/v3/config/indexer/{id}", s.handleArrUpdateConfigIndexer)
	reg("GET /radarr/api/v3/config/downloadclient", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigDownloadClient())
	})
	reg("PUT /radarr/api/v3/config/downloadclient/{id}", s.handleArrUpdateConfigDownloadClient)
	reg("GET /radarr/api/v3/config/importlist", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigImportList())
	})
	reg("PUT /radarr/api/v3/config/importlist/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigImportList())
	})
	s.mux.HandleFunc("GET /radarr/MediaCover/{id}/{file}", s.handleRadarrMediaCover)

	// Movie bulk editor
	reg("PUT /radarr/api/v3/movie/editor", s.handleRadarrMovieEditorUpdate)
	reg("DELETE /radarr/api/v3/movie/editor", s.handleRadarrMovieEditorDelete)

	// Tags
	reg("GET /radarr/api/v3/tag", s.handleArrTags)
	reg("GET /radarr/api/v3/tag/detail", s.handleArrTagDetail)
	reg("POST /radarr/api/v3/tag", s.handleArrCreateTag)
	reg("PUT /radarr/api/v3/tag/{id}", s.handleArrUpdateTag)
	reg("DELETE /radarr/api/v3/tag/{id}", s.handleArrDeleteTag)

	// Movie CRUD + lookup
	reg("GET /radarr/api/v3/movie", s.handleRadarrListMovies)
	reg("GET /radarr/api/v3/movie/lookup", s.handleRadarrLookupMovie)
	reg("GET /radarr/api/v3/movie/lookup/imdb", s.handleRadarrLookupMovie)
	reg("GET /radarr/api/v3/movie/lookup/tmdb", s.handleRadarrLookupMovie)
	reg("POST /radarr/api/v3/movie", s.handleRadarrAddMovie)
	reg("PUT /radarr/api/v3/movie", s.handleRadarrUpdateMovie)
	reg("GET /radarr/api/v3/movie/{id}", s.handleRadarrGetMovie)
	reg("PUT /radarr/api/v3/movie/{id}", s.handleRadarrUpdateMovie)
	reg("DELETE /radarr/api/v3/movie/{id}", s.handleRadarrDeleteMovie)

	// Movie files & rename
	reg("GET /radarr/api/v3/moviefile", s.handleRadarrListMovieFiles)
	reg("GET /radarr/api/v3/moviefile/{id}", s.handleRadarrGetMovieFile)
	reg("DELETE /radarr/api/v3/moviefile/{id}", s.handleRadarrDeleteMovieFile)
	reg("GET /radarr/api/v3/rename", s.handleRadarrRenamePreview)

	// Calendar, wanted, queue, history, blocklist
	reg("GET /radarr/api/v3/calendar", s.handleRadarrCalendar)
	reg("GET /radarr/api/v3/wanted/missing", s.handleRadarrWantedMissing)
	reg("GET /radarr/api/v3/wanted/cutoff", s.handleRadarrWantedCutoff)
	reg("GET /radarr/api/v3/queue", s.handleRadarrQueue)
	reg("GET /radarr/api/v3/queue/details", s.handleRadarrQueueDetails)
	reg("GET /radarr/api/v3/queue/status", s.handleRadarrQueueStatus)
	reg("POST /radarr/api/v3/queue/grab/bulk", s.handleArrQueueGrabBulk)
	reg("POST /radarr/api/v3/queue/grab/{id}", s.handleArrQueueGrab)
	reg("DELETE /radarr/api/v3/queue/bulk", s.handleRadarrQueueBulkDelete)
	reg("DELETE /radarr/api/v3/queue/{id}", s.handleRadarrQueueDelete)
	reg("GET /radarr/api/v3/history", s.handleRadarrHistory)
	reg("GET /radarr/api/v3/history/movie", s.handleRadarrHistoryMovie)
	reg("POST /radarr/api/v3/history/failed/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{})
	})
	reg("GET /radarr/api/v3/blocklist", s.handleRadarrBlocklist)
	reg("DELETE /radarr/api/v3/blocklist/bulk", s.handleRadarrBlocklistBulkDelete)
	reg("DELETE /radarr/api/v3/blocklist/{id}", s.handleRadarrBlocklistDelete)

	// Interactive release search & grab
	reg("GET /radarr/api/v3/release", s.handleRadarrSearchReleases)
	reg("POST /radarr/api/v3/release", s.handleRadarrGrabRelease)

	// Commands
	reg("GET /radarr/api/v3/command", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrCmds.list("radarr"))
	})
	reg("GET /radarr/api/v3/command/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		cmd, ok := s.arrCmds.get("radarr", id)
		if !ok {
			writeErr(w, http.StatusNotFound, "command not found")
			return
		}
		writeJSON(w, http.StatusOK, cmd)
	})
	reg("POST /radarr/api/v3/command", s.handleRadarrCommand)
	reg("DELETE /radarr/api/v3/command/{id}", s.handleArrDeleteCommand)
}

// --- Radarr Payload Builders ---

func (s *Server) radarrMovieFileObject(item library.MediaItem, f library.DiskFile) map[string]any {
	fullPath := s.arrMediaRoot() + "/Movies/" + filepath.ToSlash(f.RelPath)
	return map[string]any{
		"id":                  s.movieFileNumID(item.ID, f.RelPath),
		"movieId":             s.movieNumID(item.ID),
		"relativePath":        f.Filename,
		"path":                fullPath,
		"size":                f.Size,
		"dateAdded":           f.ModTime.UTC().Format(time.RFC3339),
		"sceneName":           strings.TrimSuffix(f.Filename, filepath.Ext(f.Filename)),
		"quality":             arrQualityObject(f.Source, f.Quality, f.Proper),
		"qualityCutoffNotMet": false,
		"languages":           []map[string]any{{"id": 1, "name": "English"}},
		"customFormats":       []any{},
		"customFormatScore":   0,
	}
}

func (s *Server) radarrMovieObject(spec library.TypeSpec, item library.MediaItem, files []library.DiskFile) map[string]any {
	numID := s.movieNumID(item.ID)
	rootPath := s.arrMediaRoot() + "/Movies"
	folder := item.Folder
	if folder == "" && spec.FormatFolder != nil {
		folder = spec.FormatFolder(item.Title, item.Year)
	}
	fullPath := rootPath + "/" + folder

	hasFile := len(files) > 0
	var sizeOnDisk int64
	for _, f := range files {
		sizeOnDisk += f.Size
	}
	var movieFile map[string]any
	movieFileID := 0
	if hasFile {
		best := bestDiskFile(files)
		movieFileID = s.movieFileNumID(item.ID, best.RelPath)
		movieFile = s.radarrMovieFileObject(item, best)
	}

	imdbID := externalID(item, "imdb")
	tmdbID, _ := strconv.Atoi(externalID(item, "tmdb"))
	if tmdbID <= 0 {
		tmdbID = 80000000 + numID
	}

	images := []map[string]any{}
	if item.PosterURL != "" {
		images = append(images,
			map[string]any{"coverType": "poster", "url": item.PosterURL, "remoteUrl": item.PosterURL},
			map[string]any{"coverType": "fanart", "url": item.PosterURL, "remoteUrl": item.PosterURL},
		)
	}

	minAvail := item.MinAvailability
	switch minAvail {
	case "announced", "inCinemas", "released":
	case "in_cinemas":
		minAvail = "inCinemas"
	default:
		minAvail = "released"
	}

	status := "released"
	if !library.IsAvailable(item, time.Now().UTC()) {
		status = "announced"
	}

	profID := 1
	if item.ProfileID != "" {
		profID = s.profileNumID(item.ProfileID)
	} else if p := s.stateStore.FindProfile(spec.DefaultProfileID); p != nil {
		profID = s.profileNumID(p.ID)
	}

	added := item.AddedAt
	if added.IsZero() {
		added = s.startedAt
	}

	obj := map[string]any{
		"id":                  numID,
		"title":               item.Title,
		"originalTitle":       item.Title,
		"sortTitle":           strings.ToLower(item.Title),
		"sizeOnDisk":          sizeOnDisk,
		"status":              status,
		"overview":            item.Overview,
		"images":              images,
		"year":                item.Year,
		"hasFile":             hasFile,
		"movieFileId":         movieFileID,
		"path":                fullPath,
		"rootFolderPath":      rootPath,
		"folderName":          fullPath,
		"qualityProfileId":    profID,
		"monitored":           item.Monitored,
		"minimumAvailability": minAvail,
		"isAvailable":         library.IsAvailable(item, time.Now().UTC()),
		"runtime":             110,
		"cleanTitle":          library.NormalizeTitle(item.Title),
		"imdbId":              imdbID,
		"tmdbId":              tmdbID,
		"titleSlug":           item.ID,
		"tags":                s.arrTagIDsFor(item.Tags),
		"added":               added.UTC().Format(time.RFC3339),
		"ratings": map[string]any{
			"imdb": map[string]any{"value": item.Rating, "votes": 0, "type": "user"},
		},
		"statistics": map[string]any{
			"movieFileCount":     len(files),
			"sizeOnDisk":         sizeOnDisk,
			"releaseGroups":      []string{},
			"movieFileQualities": radarrFileQualities(files),
		},
	}
	if item.ReleaseDate != "" {
		obj["digitalRelease"] = item.ReleaseDate + "T00:00:00Z"
		obj["physicalRelease"] = item.ReleaseDate + "T00:00:00Z"
	}
	if movieFile != nil {
		obj["movieFile"] = movieFile
	}
	return obj
}

// --- Radarr Handlers ---

func (s *Server) handleRadarrListMovies(w http.ResponseWriter, r *http.Request) {
	spec, ok := library.GetSpec(library.TypeMovie)
	if !ok {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	tmdbFilter, _ := strconv.Atoi(r.URL.Query().Get("tmdbId"))
	imdbFilter := strings.TrimSpace(r.URL.Query().Get("imdbId"))
	scan := library.ScanTypeDir(s.mediaMountRoot, spec)
	items := s.stateStore.MediaItemsByType(library.TypeMovie)
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		obj := s.radarrMovieObject(spec, it, diskFilesFromScan(scan, spec, it))
		if tmdbFilter > 0 && obj["tmdbId"].(int) != tmdbFilter {
			continue
		}
		if imdbFilter != "" && !strings.EqualFold(externalID(it, "imdb"), imdbFilter) {
			continue
		}
		out = append(out, obj)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRadarrGetMovie(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid movie id")
		return
	}
	item, ok := s.resolveMovieByNumID(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "movie not found")
		return
	}
	spec, _ := library.GetSpec(library.TypeMovie)
	files := library.ScanItemFiles(s.mediaMountRoot, spec, item)
	writeJSON(w, http.StatusOK, s.radarrMovieObject(spec, item, files))
}

func (s *Server) handleRadarrLookupMovie(w http.ResponseWriter, r *http.Request) {
	term := strings.TrimSpace(r.URL.Query().Get("term"))
	imdbQ := strings.TrimSpace(r.URL.Query().Get("imdbId"))
	tmdbQ, _ := strconv.Atoi(r.URL.Query().Get("tmdbId"))
	spec, _ := library.GetSpec(library.TypeMovie)
	scan := library.ScanTypeDir(s.mediaMountRoot, spec)
	existing := s.stateStore.MediaItemsByType(library.TypeMovie)

	// Direct lookup by tmdbId or imdbId in library first.
	if tmdbQ > 0 || imdbQ != "" {
		for _, it := range existing {
			obj := s.radarrMovieObject(spec, it, diskFilesFromScan(scan, spec, it))
			if (tmdbQ > 0 && obj["tmdbId"].(int) == tmdbQ) || (imdbQ != "" && strings.EqualFold(externalID(it, "imdb"), imdbQ)) {
				writeJSON(w, http.StatusOK, obj)
				return
			}
		}
		if term == "" {
			term = imdbQ
		}
	}
	if strings.HasPrefix(strings.ToLower(term), "imdb:") {
		want := strings.TrimPrefix(strings.ToLower(term), "imdb:")
		for _, it := range existing {
			if strings.EqualFold(externalID(it, "imdb"), want) {
				writeJSON(w, http.StatusOK, []any{s.radarrMovieObject(spec, it, diskFilesFromScan(scan, spec, it))})
				return
			}
		}
		term = want
	}
	if strings.HasPrefix(strings.ToLower(term), "tmdb:") {
		want, _ := strconv.Atoi(strings.TrimPrefix(strings.ToLower(term), "tmdb:"))
		for _, it := range existing {
			obj := s.radarrMovieObject(spec, it, diskFilesFromScan(scan, spec, it))
			if obj["tmdbId"].(int) == want {
				writeJSON(w, http.StatusOK, []any{obj})
				return
			}
		}
	}

	if term == "" {
		writeJSON(w, http.StatusOK, []any{})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	results, _ := s.searchLibraryMovieMeta(ctx, term)
	out := make([]map[string]any, 0, len(results))
	for _, m := range results {
		for _, it := range existing {
			if (m.IMDbID != "" && strings.EqualFold(externalID(it, "imdb"), m.IMDbID)) ||
				(strings.EqualFold(it.Title, m.Title) && (m.Year == 0 || it.Year == m.Year)) {
				out = append(out, s.radarrMovieObject(spec, it, diskFilesFromScan(scan, spec, it)))
				goto next
			}
		}
		{
			imgs := []map[string]any{}
			if m.PosterURL != "" {
				imgs = append(imgs, map[string]any{"coverType": "poster", "url": m.PosterURL, "remoteUrl": m.PosterURL})
			}
			slug := library.Slug(library.TypeMovie, m.Title, m.Year)
			tmdb := s.stateStore.CompatID("lookup:movie:" + slug)
			out = append(out, map[string]any{
				"title":         m.Title,
				"originalTitle": m.Title,
				"sortTitle":     strings.ToLower(m.Title),
				"status":        "released",
				"overview":      m.Overview,
				"images":        imgs,
				"year":          m.Year,
				"imdbId":        m.IMDbID,
				"tmdbId":        tmdb,
				"titleSlug":     slug,
				"cleanTitle":    library.NormalizeTitle(m.Title),
				"ratings":       map[string]any{"imdb": map[string]any{"value": m.Rating}},
				"tags":          []int{},
			})
		}
	next:
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRadarrAddMovie(w http.ResponseWriter, r *http.Request) {
	spec, ok := library.GetSpec(library.TypeMovie)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "movie type not registered")
		return
	}
	var req struct {
		Title               string `json:"title"`
		Year                int    `json:"year"`
		IMDbID              string `json:"imdbId"`
		TMDBID              int    `json:"tmdbId"`
		QualityProfileID    int    `json:"qualityProfileId"`
		Monitored           *bool  `json:"monitored"`
		MinimumAvailability string `json:"minimumAvailability"`
		Overview            string `json:"overview"`
		Images              []struct {
			CoverType string `json:"coverType"`
			URL       string `json:"url"`
			RemoteURL string `json:"remoteUrl"`
		} `json:"images"`
		Tags       []int `json:"tags"`
		AddOptions struct {
			SearchForMovie bool `json:"searchForMovie"`
		} `json:"addOptions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	if req.Title == "" {
		writeErr(w, http.StatusBadRequest, "title is required")
		return
	}

	extIDs := map[string]json.RawMessage{}
	if req.IMDbID != "" {
		if raw, err := json.Marshal(strings.TrimSpace(req.IMDbID)); err == nil {
			extIDs["imdb"] = raw
		}
	}
	if req.TMDBID > 0 {
		if raw, err := json.Marshal(strconv.Itoa(req.TMDBID)); err == nil {
			extIDs["tmdb"] = raw
		}
	}
	poster := ""
	for _, img := range req.Images {
		if strings.EqualFold(img.CoverType, "poster") {
			if img.RemoteURL != "" {
				poster = img.RemoteURL
			} else {
				poster = img.URL
			}
			break
		}
	}
	profID := spec.DefaultProfileID
	qual := spec.DefaultQuality
	if p := s.resolveProfileByNumID(req.QualityProfileID); p != nil {
		profID = p.ID
		if p.TargetQuality != "" {
			qual = p.TargetQuality
		}
	}
	minAvail := "released"
	switch strings.ToLower(strings.TrimSpace(req.MinimumAvailability)) {
	case "announced":
		minAvail = "announced"
	case "incinemas", "in_cinemas":
		minAvail = "in_cinemas"
	}

	item, _, _, _, err := s.addLibraryItemFromRequest(r.Context(), spec, libraryAddRequest{
		Title:           req.Title,
		Year:            req.Year,
		ExternalIDs:     extIDs,
		PosterURL:       poster,
		Overview:        req.Overview,
		Quality:         qual,
		ProfileID:       profID,
		Monitored:       req.Monitored,
		MinAvailability: minAvail,
		Tags:            s.arrTagLabelsForIDs(req.Tags),
		AutoGrabNow:     false,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.AddOptions.SearchForMovie {
		s.arrCmds.launch("radarr", "MoviesSearch", map[string]any{"movieIds": []int{s.movieNumID(item.ID)}}, func(ctx context.Context) (string, error) {
			rel, err := s.autoGrabLibraryItem(ctx, spec, item)
			if err != nil {
				return "", err
			}
			if rel != nil {
				s.indexerStats.recordGrab(rel.Indexer)
				return "Grabbed " + rel.Title, nil
			}
			return "No matching release found", nil
		})
	}
	files := library.ScanItemFiles(s.mediaMountRoot, spec, item)
	writeJSON(w, http.StatusCreated, s.radarrMovieObject(spec, item, files))
}

func (s *Server) handleRadarrUpdateMovie(w http.ResponseWriter, r *http.Request) {
	spec, _ := library.GetSpec(library.TypeMovie)
	var req struct {
		ID                  int     `json:"id"`
		Monitored           *bool   `json:"monitored"`
		QualityProfileID    int     `json:"qualityProfileId"`
		MinimumAvailability *string `json:"minimumAvailability"`
		Tags                []int   `json:"tags"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	numID, _ := strconv.Atoi(r.PathValue("id"))
	if numID <= 0 {
		numID = req.ID
	}
	item, ok := s.resolveMovieByNumID(numID)
	if !ok {
		writeErr(w, http.StatusNotFound, "movie not found")
		return
	}
	upd := libraryUpdateRequest{Monitored: req.Monitored}
	if req.QualityProfileID > 0 {
		if p := s.resolveProfileByNumID(req.QualityProfileID); p != nil {
			pid := p.ID
			upd.ProfileID = &pid
			if p.TargetQuality != "" {
				q := p.TargetQuality
				upd.Quality = &q
			}
		}
	}
	if req.MinimumAvailability != nil {
		v := strings.ToLower(strings.TrimSpace(*req.MinimumAvailability))
		if v == "incinemas" {
			v = "in_cinemas"
		}
		upd.MinAvailability = &v
	}
	if req.Tags != nil {
		tags := s.arrTagLabelsForIDs(req.Tags)
		upd.Tags = &tags
	}
	updated, err := s.applyLibraryUpdate(spec, item.ID, upd)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	files := library.ScanItemFiles(s.mediaMountRoot, spec, updated)
	writeJSON(w, http.StatusOK, s.radarrMovieObject(spec, updated, files))
}

func (s *Server) handleRadarrDeleteMovie(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid movie id")
		return
	}
	item, ok := s.resolveMovieByNumID(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "movie not found")
		return
	}
	deleteFiles := queryBoolDefault(r, "deleteFiles", false)
	if deleteFiles {
		spec, _ := library.GetSpec(library.TypeMovie)
		files := library.ScanItemFiles(s.mediaMountRoot, spec, item)
		folder := item.Folder
		if folder == "" && spec.FormatFolder != nil {
			folder = spec.FormatFolder(item.Title, item.Year)
		}
		// If the movie lives in its own folder, delete the folder; if top-level file, delete each file.
		inFolder := false
		for _, f := range files {
			if strings.Contains(filepath.ToSlash(f.RelPath), "/") {
				inFolder = true
				break
			}
		}
		if inFolder && folder != "" {
			if err := s.deleteMediaFolderViaDAV(r.Context(), spec.SubDir, folder); err != nil {
				writeErr(w, http.StatusBadGateway, "deleteFiles failed: "+err.Error())
				return
			}
		} else if len(files) > 0 {
			for _, f := range files {
				if err := s.deleteMediaFileViaDAV(r.Context(), spec.SubDir, "", f.RelPath); err != nil {
					writeErr(w, http.StatusBadGateway, "deleteFiles failed: "+err.Error())
					return
				}
				for _, sc := range f.Sidecars {
					_ = s.deleteMediaFileViaDAV(r.Context(), spec.SubDir, "", sc)
				}
			}
		} else if folder != "" {
			// Best-effort folder deletion if empty or not scanned yet.
			_ = s.deleteMediaFolderViaDAV(r.Context(), spec.SubDir, folder)
		}
	}
	if err := s.stateStore.DeleteMediaItem(library.TypeMovie, item.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if deleteFiles {
		go s.triggerRescanWebhook()
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) handleRadarrListMovieFiles(w http.ResponseWriter, r *http.Request) {
	movieID, _ := strconv.Atoi(r.URL.Query().Get("movieId"))
	spec, _ := library.GetSpec(library.TypeMovie)
	scan := library.ScanTypeDir(s.mediaMountRoot, spec)
	out := make([]map[string]any, 0)
	for _, it := range s.stateStore.MediaItemsByType(library.TypeMovie) {
		if movieID > 0 && s.movieNumID(it.ID) != movieID {
			continue
		}
		for _, f := range diskFilesFromScan(scan, spec, it) {
			out = append(out, s.radarrMovieFileObject(it, f))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) findMovieFileByNumID(fileID int) (library.MediaItem, library.DiskFile, bool) {
	spec, _ := library.GetSpec(library.TypeMovie)
	scan := library.ScanTypeDir(s.mediaMountRoot, spec)
	for _, it := range s.stateStore.MediaItemsByType(library.TypeMovie) {
		for _, f := range diskFilesFromScan(scan, spec, it) {
			if s.movieFileNumID(it.ID, f.RelPath) == fileID {
				return it, f, true
			}
		}
	}
	return library.MediaItem{}, library.DiskFile{}, false
}

func (s *Server) handleRadarrGetMovieFile(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid movieFile id")
		return
	}
	it, f, ok := s.findMovieFileByNumID(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "movieFile not found")
		return
	}
	writeJSON(w, http.StatusOK, s.radarrMovieFileObject(it, f))
}

func (s *Server) handleRadarrDeleteMovieFile(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid movieFile id")
		return
	}
	_, f, ok := s.findMovieFileByNumID(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "movieFile not found")
		return
	}
	if err := s.deleteMediaFileViaDAV(r.Context(), "Movies", "", f.RelPath); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	for _, sc := range f.Sidecars {
		_ = s.deleteMediaFileViaDAV(r.Context(), "Movies", "", sc)
	}
	go s.triggerRescanWebhook()
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) handleRadarrRenamePreview(w http.ResponseWriter, r *http.Request) {
	movieID, _ := strconv.Atoi(r.URL.Query().Get("movieId"))
	item, ok := s.resolveMovieByNumID(movieID)
	if !ok {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	spec, _ := library.GetSpec(library.TypeMovie)
	plan := s.buildLibraryRenamePlan(r.Context(), spec, item)
	out := make([]map[string]any, 0, len(plan))
	for _, c := range plan {
		out = append(out, map[string]any{
			"movieId":      movieID,
			"movieFileId":  s.movieFileNumID(item.ID, c.OldRelPath),
			"existingPath": c.OldRelPath,
			"newPath":      c.NewRelPath,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRadarrCalendar(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	from := now.AddDate(0, 0, -30)
	to := now.AddDate(0, 0, 90)
	if raw := r.URL.Query().Get("start"); raw != "" {
		if t, err := parseArrDate(raw); err == nil {
			from = t
		}
	}
	if raw := r.URL.Query().Get("end"); raw != "" {
		if t, err := parseArrDate(raw); err == nil {
			to = t
		}
	}
	unmon := queryBoolDefault(r, "unmonitored", false)
	spec, _ := library.GetSpec(library.TypeMovie)
	scan := library.ScanTypeDir(s.mediaMountRoot, spec)
	out := make([]map[string]any, 0)
	for _, it := range s.stateStore.MediaItemsByType(library.TypeMovie) {
		if !unmon && !it.Monitored {
			continue
		}
		if it.ReleaseDate == "" {
			continue
		}
		t, err := time.Parse("2006-01-02", it.ReleaseDate)
		if err != nil || t.Before(from) || t.After(to) {
			continue
		}
		out = append(out, s.radarrMovieObject(spec, it, diskFilesFromScan(scan, spec, it)))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRadarrWantedMissing(w http.ResponseWriter, r *http.Request) {
	s.handleRadarrWanted(w, r, false)
}

func (s *Server) handleRadarrWantedCutoff(w http.ResponseWriter, r *http.Request) {
	s.handleRadarrWanted(w, r, true)
}

func (s *Server) handleRadarrWanted(w http.ResponseWriter, r *http.Request, cutoffOnly bool) {
	page, pageSize, sortKey, sortDir := arrPaginationParams(r)
	if sortKey == "" {
		sortKey = "title"
	}
	spec, _ := library.GetSpec(library.TypeMovie)
	scan := library.ScanTypeDir(s.mediaMountRoot, spec)
	missing, cutoff := s.buildLibraryWanted(nil)
	src := missing
	if cutoffOnly {
		src = cutoff
	}
	records := make([]map[string]any, 0, len(src))
	for _, wItem := range src {
		if it, ok := s.stateStore.FindMediaItem(library.TypeMovie, wItem.ID); ok {
			records = append(records, s.radarrMovieObject(spec, it, diskFilesFromScan(scan, spec, it)))
		}
	}
	writeJSON(w, http.StatusOK, arrPageResult(records, page, pageSize, sortKey, sortDir))
}

func (s *Server) radarrQueueItems(ctx context.Context) []map[string]any {
	if s.tx == nil {
		return []map[string]any{}
	}
	torrents, err := s.tx.List(ctx)
	if err != nil {
		return []map[string]any{}
	}
	spec, _ := library.GetSpec(library.TypeMovie)
	movies := s.stateStore.MediaItemsByType(library.TypeMovie)
	out := make([]map[string]any, 0)
	for _, t := range torrents {
		lowDir := strings.ToLower(filepath.ToSlash(t.DownloadDir))
		if !strings.Contains(lowDir, "/movies") {
			continue
		}
		st, tState, tStatus := arrTorrentStatus(t)
		src, qual, proper := scanner.ParseReleaseMeta(t.Name)
		rec := map[string]any{
			"id":                    t.ID,
			"title":                 t.Name,
			"size":                  float64(t.TotalSize),
			"sizeleft":              float64(t.LeftUntilDone),
			"status":                st,
			"trackedDownloadStatus": tStatus,
			"trackedDownloadState":  tState,
			"statusMessages":        []any{},
			"errorMessage":          t.ErrorString,
			"downloadId":            strings.ToUpper(t.Hash),
			"protocol":              "torrent",
			"downloadClient":        "Transmission",
			"indexer":               "Flintarr",
			"outputPath":            t.DownloadDir,
			"timeleft":              arrTimeLeft(t.ETA),
			"quality":               arrQualityObject(src, qual, proper),
			"languages":             []map[string]any{{"id": 1, "name": "English"}},
		}
		for _, mv := range movies {
			if matchLibraryTorrent([]transmission.Torrent{t}, spec, mv) != nil {
				rec["movieId"] = s.movieNumID(mv.ID)
				rec["movie"] = s.radarrMovieObject(spec, mv, nil)
				break
			}
		}
		out = append(out, rec)
	}
	return out
}

func (s *Server) handleRadarrQueue(w http.ResponseWriter, r *http.Request) {
	page, pageSize, sortKey, sortDir := arrPaginationParams(r)
	if sortKey == "" {
		sortKey = "timeleft"
	}
	writeJSON(w, http.StatusOK, arrPageResult(s.radarrQueueItems(r.Context()), page, pageSize, sortKey, sortDir))
}

func (s *Server) handleRadarrQueueStatus(w http.ResponseWriter, r *http.Request) {
	items := s.radarrQueueItems(r.Context())
	errs := 0
	for _, it := range items {
		if msg, _ := it["errorMessage"].(string); msg != "" {
			errs++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"totalCount":      len(items),
		"count":           len(items),
		"unknownCount":    0,
		"errors":          errs > 0,
		"warnings":        false,
		"unknownErrors":   false,
		"unknownWarnings": false,
	})
}

func (s *Server) handleRadarrQueueDelete(w http.ResponseWriter, r *http.Request) {
	s.handleSonarrQueueDelete(w, r)
}

func (s *Server) handleRadarrQueueBulkDelete(w http.ResponseWriter, r *http.Request) {
	s.handleSonarrQueueBulkDelete(w, r)
}

func (s *Server) radarrHistoryItems(filterMovieID int) []map[string]any {
	spec, _ := library.GetSpec(library.TypeMovie)
	scan := library.ScanTypeDir(s.mediaMountRoot, spec)
	records := make([]map[string]any, 0)
	id := 1
	for _, it := range s.stateStore.MediaItemsByType(library.TypeMovie) {
		mid := s.movieNumID(it.ID)
		if filterMovieID > 0 && mid != filterMovieID {
			continue
		}
		files := diskFilesFromScan(scan, spec, it)
		for _, f := range files {
			records = append(records, map[string]any{
				"id":          id,
				"movieId":     mid,
				"sourceTitle": strings.TrimSuffix(f.Filename, filepath.Ext(f.Filename)),
				"quality":     arrQualityObject(f.Source, f.Quality, f.Proper),
				"languages":   []map[string]any{{"id": 1, "name": "English"}},
				"date":        f.ModTime.UTC().Format(time.RFC3339),
				"eventType":   "downloadFolderImported",
				"data":        map[string]any{"droppedPath": f.RelPath, "importedPath": f.RelPath},
				"movie":       s.radarrMovieObject(spec, it, files),
			})
			id++
		}
	}
	sort.Slice(records, func(i, j int) bool {
		return records[i]["date"].(string) > records[j]["date"].(string)
	})
	return records
}

func (s *Server) handleRadarrHistory(w http.ResponseWriter, r *http.Request) {
	page, pageSize, sortKey, sortDir := arrPaginationParams(r)
	if sortKey == "" {
		sortKey = "date"
	}
	movieID, _ := strconv.Atoi(r.URL.Query().Get("movieId"))
	writeJSON(w, http.StatusOK, arrPageResult(s.radarrHistoryItems(movieID), page, pageSize, sortKey, sortDir))
}

func (s *Server) handleRadarrHistoryMovie(w http.ResponseWriter, r *http.Request) {
	movieID, _ := strconv.Atoi(r.URL.Query().Get("movieId"))
	writeJSON(w, http.StatusOK, s.radarrHistoryItems(movieID))
}

func (s *Server) handleRadarrBlocklist(w http.ResponseWriter, r *http.Request) {
	page, pageSize, sortKey, sortDir := arrPaginationParams(r)
	if sortKey == "" {
		sortKey = "date"
	}
	bl := s.stateStore.Snapshot().Blocklist
	recs := make([]map[string]any, 0, len(bl))
	for _, b := range bl {
		src, qual, proper := scanner.ParseReleaseMeta(b.Title)
		recs = append(recs, map[string]any{
			"id":          s.stateStore.CompatID("blocklist:" + b.Hash),
			"movieId":     0,
			"sourceTitle": b.Title,
			"quality":     arrQualityObject(src, qual, proper),
			"languages":   []map[string]any{{"id": 1, "name": "English"}},
			"date":        b.AddedAt.UTC().Format(time.RFC3339),
			"protocol":    "torrent",
			"indexer":     "Flintarr",
			"message":     b.Reason,
		})
	}
	writeJSON(w, http.StatusOK, arrPageResult(recs, page, pageSize, sortKey, sortDir))
}

func (s *Server) handleRadarrBlocklistDelete(w http.ResponseWriter, r *http.Request) {
	s.handleSonarrBlocklistDelete(w, r)
}

func (s *Server) handleRadarrBlocklistBulkDelete(w http.ResponseWriter, r *http.Request) {
	s.handleSonarrBlocklistBulkDelete(w, r)
}

func (s *Server) handleRadarrSearchReleases(w http.ResponseWriter, r *http.Request) {
	movieID, _ := strconv.Atoi(r.URL.Query().Get("movieId"))
	item, ok := s.resolveMovieByNumID(movieID)
	if !ok {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	spec, _ := library.GetSpec(library.TypeMovie)
	q := item.Title
	if spec.FormatSearchQuery != nil {
		q = spec.FormatSearchQuery(item)
	}
	stSnap := s.stateStore.Snapshot()
	start := time.Now()
	res := s.multiSearch(r.Context(), search.MultiSearchRequest{
		Query:          q,
		Kind:           "movie",
		IMDbID:         externalID(item, "imdb"),
		Year:           item.Year,
		Enabled:        stSnap.Indexers,
		Scoring:        stSnap.Scoring,
		Profile:        s.stateStore.FindProfile(item.ProfileID),
		MustContain:    item.MustContain,
		MustNotContain: item.MustNotContain,
		Blocked:        s.stateStore.BlockedHashes(),
	})
	elapsed := time.Since(start).Milliseconds()
	for _, src := range res.Sources {
		s.indexerStats.recordQuery(src.Indexer, elapsed, src.Error == "")
	}

	out := make([]map[string]any, 0, len(res.Releases))
	for _, rel := range res.Releases {
		src, qual, proper := scanner.ParseReleaseMeta(rel.Title)
		if qual == "" {
			qual = rel.Quality
		}
		rejections := []string{}
		if rel.Rejected && rel.RejectReason != "" {
			rejections = append(rejections, rel.RejectReason)
		}
		guid := encodeArrReleaseGUID(arrReleaseRef{
			URL:     rel.DownloadURL,
			Title:   rel.Title,
			Indexer: rel.Indexer,
			Movie:   movieID,
		})
		out = append(out, map[string]any{
			"guid":              guid,
			"quality":           arrQualityObject(src, qual, proper),
			"customFormatScore": rel.Score,
			"qualityWeight":     rel.Score,
			"age":               0,
			"size":              rel.SizeBytes,
			"indexerId":         s.indexerNumID(rel.Indexer),
			"indexer":           rel.Indexer,
			"releaseGroup":      rel.Group,
			"title":             rel.Title,
			"approved":          !rel.Rejected,
			"rejected":          rel.Rejected,
			"rejections":        rejections,
			"publishDate":       arrNormalizeDate(rel.PubDate),
			"downloadUrl":       rel.DownloadURL,
			"infoUrl":           rel.InfoURL,
			"infoHash":          rel.InfoHash,
			"seeders":           rel.Seeders,
			"leechers":          rel.Leechers,
			"protocol":          "torrent",
			"languages":         []map[string]any{{"id": 1, "name": "English"}},
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRadarrGrabRelease(w http.ResponseWriter, r *http.Request) {
	if s.tx == nil {
		writeErr(w, http.StatusServiceUnavailable, "transmission not configured")
		return
	}
	var req struct {
		GUID      string `json:"guid"`
		IndexerID int    `json:"indexerId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	ref, ok := decodeArrReleaseGUID(req.GUID)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid or unrecognized release guid")
		return
	}
	item, found := s.resolveMovieByNumID(ref.Movie)
	if !found {
		writeErr(w, http.StatusNotFound, "movie not found for release")
		return
	}
	spec, _ := library.GetSpec(library.TypeMovie)
	dlDir := s.libraryDownloadDir(spec, item)
	res, _, status, err := s.doGrab(r.Context(), grabReq{
		URL:         ref.URL,
		DownloadDir: dlDir,
		MovieTitle:  item.Title,
		Label:       ref.Title,
	})
	if err != nil {
		writeErr(w, status, err.Error())
		return
	}
	s.indexerStats.recordGrab(ref.Indexer)
	writeJSON(w, http.StatusOK, map[string]any{
		"guid":      req.GUID,
		"indexerId": req.IndexerID,
		"title":     ref.Title,
		"approved":  true,
		"download":  res,
	})
}

func (s *Server) handleRadarrCommand(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	name, _ := body["name"].(string)
	if name == "" {
		writeErr(w, http.StatusBadRequest, "command name is required")
		return
	}
	intSlice := func(k string) []int {
		var out []int
		if arr, ok := body[k].([]any); ok {
			for _, it := range arr {
				if v, ok := it.(float64); ok {
					out = append(out, int(v))
				}
			}
		}
		return out
	}
	spec, _ := library.GetSpec(library.TypeMovie)

	cmd := s.arrCmds.launch("radarr", name, body, func(ctx context.Context) (string, error) {
		switch strings.ToLower(name) {
		case "rsssync", "missingmoviessearch", "cutoffunmetmoviessearch":
			checked, grabbed, errs := s.CheckLibraryItems(ctx, library.TypeMovie)
			if len(errs) > 0 && len(grabbed) == 0 {
				return fmt.Sprintf("Checked %d movie(s)", checked), fmt.Errorf("%s", strings.Join(errs, "; "))
			}
			return fmt.Sprintf("Checked %d movie(s), grabbed %d", checked, len(grabbed)), nil
		case "moviessearch":
			ids := intSlice("movieIds")
			grabbed := 0
			for _, id := range ids {
				if item, ok := s.resolveMovieByNumID(id); ok {
					if rel, err := s.autoGrabLibraryItem(ctx, spec, item); err == nil && rel != nil {
						s.indexerStats.recordGrab(rel.Indexer)
						grabbed++
					}
				}
			}
			return fmt.Sprintf("Searched %d movie(s), grabbed %d", len(ids), grabbed), nil
		case "refreshmovie", "rescanmovie":
			return "Movie scan refreshed", nil
		case "renamefiles", "renamemovie":
			ids := intSlice("movieIds")
			if len(ids) > 0 {
				ren := 0
				for _, id := range ids {
					if item, ok := s.resolveMovieByNumID(id); ok {
						plan := s.buildLibraryRenamePlan(ctx, spec, item)
						rCount, _, _ := s.executeLibraryRenamePlan(ctx, spec, plan)
						ren += rCount
					}
				}
				return fmt.Sprintf("Renamed %d movie file(s)", ren), nil
			}
			ren, _, _ := s.organizeLibrarySpec(ctx, spec)
			return fmt.Sprintf("Renamed %d movie file(s)", ren), nil
		case "refreshmonitoreddownloads":
			ren := s.organizeLibraryItems(ctx)
			return fmt.Sprintf("Checked downloads, organized %d movie file(s)", ren), nil
		case "backup":
			return "Backup ready at /api/backup", nil
		default:
			return "Completed " + name, nil
		}
	})
	writeJSON(w, http.StatusCreated, cmd)
}

func radarrFileQualities(files []library.DiskFile) []map[string]any {
	out := make([]map[string]any, 0, len(files))
	for _, f := range files {
		q := arrQualityObject(f.Source, f.Quality, f.Proper)["quality"].(map[string]any)
		out = append(out, map[string]any{"id": q["id"], "name": q["name"]})
	}
	return out
}

func (s *Server) handleRadarrMediaCover(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	item, ok := s.resolveMovieByNumID(id)
	if !ok || item.PosterURL == "" {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, item.PosterURL, http.StatusFound)
}

func (s *Server) handleRadarrQueueDetails(w http.ResponseWriter, r *http.Request) {
	movieID, _ := strconv.Atoi(r.URL.Query().Get("movieId"))
	items := s.radarrQueueItems(r.Context())
	if movieID <= 0 {
		writeJSON(w, http.StatusOK, items)
		return
	}
	filtered := make([]map[string]any, 0)
	for _, it := range items {
		if mid, _ := it["movieId"].(int); mid == movieID {
			filtered = append(filtered, it)
		}
	}
	writeJSON(w, http.StatusOK, filtered)
}

func (s *Server) handleRadarrParse(w http.ResponseWriter, r *http.Request) {
	title := strings.TrimSpace(r.URL.Query().Get("title"))
	parsedTitle, yr := library.ParseFolderTitleYear(title)
	src, qual, proper := scanner.ParseReleaseMeta(title)
	resp := map[string]any{
		"title": title,
		"parsedMovieInfo": map[string]any{
			"movieTitles":       []string{parsedTitle},
			"primaryMovieTitle": parsedTitle,
			"year":              yr,
			"quality":           arrQualityObject(src, qual, proper),
			"languages":         []map[string]any{{"id": 1, "name": "English"}},
		},
	}
	spec, _ := library.GetSpec(library.TypeMovie)
	norm := library.NormalizeTitle(title)
	for _, it := range s.stateStore.MediaItemsByType(library.TypeMovie) {
		if k := library.NormalizeTitle(it.Title); k != "" && strings.Contains(norm, k) {
			resp["movie"] = s.radarrMovieObject(spec, it, library.ScanItemFiles(s.mediaMountRoot, spec, it))
			break
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRadarrMovieEditorUpdate(w http.ResponseWriter, r *http.Request) {
	spec, _ := library.GetSpec(library.TypeMovie)
	var req struct {
		MovieIDs            []int   `json:"movieIds"`
		Monitored           *bool   `json:"monitored"`
		QualityProfileID    *int    `json:"qualityProfileId"`
		MinimumAvailability *string `json:"minimumAvailability"`
		Tags                []int   `json:"tags"`
		ApplyTags           string  `json:"applyTags"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	scan := library.ScanTypeDir(s.mediaMountRoot, spec)
	out := make([]map[string]any, 0, len(req.MovieIDs))
	for _, id := range req.MovieIDs {
		item, ok := s.resolveMovieByNumID(id)
		if !ok {
			continue
		}
		upd := libraryUpdateRequest{Monitored: req.Monitored}
		if req.QualityProfileID != nil && *req.QualityProfileID > 0 {
			if p := s.resolveProfileByNumID(*req.QualityProfileID); p != nil {
				pid := p.ID
				upd.ProfileID = &pid
				if p.TargetQuality != "" {
					q := p.TargetQuality
					upd.Quality = &q
				}
			}
		}
		if req.MinimumAvailability != nil {
			v := strings.ToLower(strings.TrimSpace(*req.MinimumAvailability))
			if v == "incinemas" {
				v = "in_cinemas"
			}
			upd.MinAvailability = &v
		}
		if req.ApplyTags != "" {
			nextTags := applyTagEdit(item.Tags, s.arrTagLabelsForIDs(req.Tags), req.ApplyTags)
			upd.Tags = &nextTags
		}
		if updated, err := s.applyLibraryUpdate(spec, item.ID, upd); err == nil {
			out = append(out, s.radarrMovieObject(spec, updated, diskFilesFromScan(scan, spec, updated)))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRadarrMovieEditorDelete(w http.ResponseWriter, r *http.Request) {
	spec, _ := library.GetSpec(library.TypeMovie)
	var req struct {
		MovieIDs    []int `json:"movieIds"`
		DeleteFiles bool  `json:"deleteFiles"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	for _, id := range req.MovieIDs {
		item, ok := s.resolveMovieByNumID(id)
		if !ok {
			continue
		}
		if req.DeleteFiles {
			folder := item.Folder
			if folder == "" && spec.FormatFolder != nil {
				folder = spec.FormatFolder(item.Title, item.Year)
			}
			if folder != "" {
				_ = s.deleteMediaFolderViaDAV(r.Context(), spec.SubDir, folder)
			}
		}
		_ = s.stateStore.DeleteMediaItem(library.TypeMovie, item.ID)
	}
	if req.DeleteFiles {
		go s.triggerRescanWebhook()
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}
