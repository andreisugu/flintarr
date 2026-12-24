package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/andreisugu/flintarr/internal/library"
	"github.com/andreisugu/flintarr/internal/metadata"
	"github.com/andreisugu/flintarr/internal/scanner"
	"github.com/andreisugu/flintarr/internal/search"
	"github.com/andreisugu/flintarr/internal/transmission"
	"github.com/andreisugu/flintarr/internal/watchlist"
)

func (s *Server) registerSonarrRoutes() {
	reg := func(pattern string, h http.HandlerFunc) {
		s.mux.HandleFunc(pattern, s.requireAPIKey(h))
	}

	reg("GET /sonarr/api", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"current": "v3", "deprecated": []string{}})
	})
	reg("GET /sonarr/api/v3/system/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrSystemStatus("Sonarr", "4.0.14.2939", "/sonarr"))
	})
	reg("GET /sonarr/api/v3/diskspace", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrDiskSpace())
	})
	reg("GET /sonarr/api/v3/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrHealth(r.Context()))
	})
	reg("GET /sonarr/api/v3/system/backup", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrBackups())
	})
	reg("DELETE /sonarr/api/v3/system/backup/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{})
	})
	reg("GET /sonarr/api/v3/system/task", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrSystemTasks("sonarr"))
	})
	reg("GET /sonarr/api/v3/update", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrUpdates("4.0.14.2939"))
	})
	reg("GET /sonarr/api/v3/log", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrLogPage(r))
	})
	reg("GET /sonarr/api/v3/log/file", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /sonarr/api/v3/customfilter", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /sonarr/api/v3/filesystem", s.handleArrFilesystem)
	reg("GET /sonarr/api/v3/manualimport", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /sonarr/api/v3/parse", s.handleSonarrParse)

	// Configuration / metadata projections & writable CRUD
	reg("GET /sonarr/api/v3/rootfolder", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrRootFolders("sonarr"))
	})
	reg("GET /sonarr/api/v3/qualityprofile", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrQualityProfiles())
	})
	reg("GET /sonarr/api/v3/qualityprofile/schema", s.handleArrQualityProfileSchema)
	reg("POST /sonarr/api/v3/qualityprofile", s.handleArrCreateQualityProfile)
	reg("PUT /sonarr/api/v3/qualityprofile/{id}", s.handleArrUpdateQualityProfile)
	reg("DELETE /sonarr/api/v3/qualityprofile/{id}", s.handleArrDeleteQualityProfile)
	reg("GET /sonarr/api/v3/qualitydefinition", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrQualityDefinitions())
	})
	reg("PUT /sonarr/api/v3/qualitydefinition/update", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrQualityDefinitions())
	})
	reg("GET /sonarr/api/v3/languageprofile", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []map[string]any{{
			"id":             1,
			"name":           "English",
			"upgradeAllowed": false,
			"cutoff":         map[string]any{"id": 1, "name": "English"},
			"languages":      []map[string]any{{"language": map[string]any{"id": 1, "name": "English"}, "allowed": true}},
		}})
	})
	reg("GET /sonarr/api/v3/customformat", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrCustomFormats())
	})
	reg("GET /sonarr/api/v3/customformat/schema", s.handleArrCustomFormatSchema)
	reg("POST /sonarr/api/v3/customformat", s.handleArrCreateCustomFormat)
	reg("PUT /sonarr/api/v3/customformat/{id}", s.handleArrUpdateCustomFormat)
	reg("DELETE /sonarr/api/v3/customformat/{id}", s.handleArrDeleteCustomFormat)
	reg("GET /sonarr/api/v3/indexer", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrIndexersFor("anime", "shows"))
	})
	reg("GET /sonarr/api/v3/indexer/schema", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("PUT /sonarr/api/v3/indexer/{id}", s.handleProwlarrUpdateIndexer)
	reg("POST /sonarr/api/v3/indexer/test", s.handleArrTestIndexer)
	reg("GET /sonarr/api/v3/downloadclient", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrDownloadClients())
	})
	reg("GET /sonarr/api/v3/downloadclient/schema", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("POST /sonarr/api/v3/downloadclient/test", s.handleArrTestDownloadClient)
	reg("GET /sonarr/api/v3/notification", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrNotifications())
	})
	reg("GET /sonarr/api/v3/notification/schema", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("POST /sonarr/api/v3/notification/test", s.handleArrTestNotification)
	reg("GET /sonarr/api/v3/delayprofile", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrDelayProfiles())
	})
	reg("GET /sonarr/api/v3/releaseprofile", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /sonarr/api/v3/importlist", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /sonarr/api/v3/importlist/schema", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /sonarr/api/v3/remotepathmapping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /sonarr/api/v3/metadata", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /sonarr/api/v3/metadata/schema", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	reg("GET /sonarr/api/v3/config/host", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigHost("/sonarr"))
	})
	reg("PUT /sonarr/api/v3/config/host/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigHost("/sonarr"))
	})
	reg("GET /sonarr/api/v3/config/naming", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigNaming("sonarr"))
	})
	reg("PUT /sonarr/api/v3/config/naming/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigNaming("sonarr"))
	})
	reg("GET /sonarr/api/v3/config/mediamanagement", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigMediaManagement())
	})
	reg("PUT /sonarr/api/v3/config/mediamanagement/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigMediaManagement())
	})
	reg("GET /sonarr/api/v3/config/ui", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigUI())
	})
	reg("PUT /sonarr/api/v3/config/ui/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigUI())
	})
	reg("GET /sonarr/api/v3/config/indexer", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigIndexer())
	})
	reg("PUT /sonarr/api/v3/config/indexer/{id}", s.handleArrUpdateConfigIndexer)
	reg("GET /sonarr/api/v3/config/downloadclient", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigDownloadClient())
	})
	reg("PUT /sonarr/api/v3/config/downloadclient/{id}", s.handleArrUpdateConfigDownloadClient)
	reg("GET /sonarr/api/v3/config/importlist", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigImportList())
	})
	reg("PUT /sonarr/api/v3/config/importlist/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrConfigImportList())
	})
	s.mux.HandleFunc("GET /sonarr/MediaCover/{id}/{file}", s.handleSonarrMediaCover)

	// Series bulk editor & season pass
	reg("POST /sonarr/api/v3/seasonpass", s.handleSonarrSeasonPass)
	reg("PUT /sonarr/api/v3/series/editor", s.handleSonarrSeriesEditorUpdate)
	reg("DELETE /sonarr/api/v3/series/editor", s.handleSonarrSeriesEditorDelete)

	// Tags
	reg("GET /sonarr/api/v3/tag", s.handleArrTags)
	reg("GET /sonarr/api/v3/tag/detail", s.handleArrTagDetail)
	reg("POST /sonarr/api/v3/tag", s.handleArrCreateTag)
	reg("PUT /sonarr/api/v3/tag/{id}", s.handleArrUpdateTag)
	reg("DELETE /sonarr/api/v3/tag/{id}", s.handleArrDeleteTag)

	// Series CRUD + lookup
	reg("GET /sonarr/api/v3/series", s.handleSonarrListSeries)
	reg("GET /sonarr/api/v3/series/lookup", s.handleSonarrLookupSeries)
	reg("POST /sonarr/api/v3/series", s.handleSonarrAddSeries)
	reg("PUT /sonarr/api/v3/series", s.handleSonarrUpdateSeries)
	reg("GET /sonarr/api/v3/series/{id}", s.handleSonarrGetSeries)
	reg("PUT /sonarr/api/v3/series/{id}", s.handleSonarrUpdateSeries)
	reg("DELETE /sonarr/api/v3/series/{id}", s.handleSonarrDeleteSeries)

	// Episodes & files
	reg("GET /sonarr/api/v3/episode", s.handleSonarrListEpisodes)
	reg("GET /sonarr/api/v3/episode/{id}", s.handleSonarrGetEpisode)
	reg("PUT /sonarr/api/v3/episode/{id}", s.handleSonarrUpdateEpisode)
	reg("PUT /sonarr/api/v3/episode/monitor", s.handleSonarrMonitorEpisodes)
	reg("GET /sonarr/api/v3/episodefile", s.handleSonarrListEpisodeFiles)
	reg("GET /sonarr/api/v3/episodefile/{id}", s.handleSonarrGetEpisodeFile)
	reg("DELETE /sonarr/api/v3/episodefile/{id}", s.handleSonarrDeleteEpisodeFile)
	reg("GET /sonarr/api/v3/rename", s.handleSonarrRenamePreview)

	// Calendar, wanted, queue, history, blocklist
	reg("GET /sonarr/api/v3/calendar", s.handleSonarrCalendar)
	reg("GET /sonarr/api/v3/wanted/missing", s.handleSonarrWantedMissing)
	reg("GET /sonarr/api/v3/wanted/cutoff", s.handleSonarrWantedCutoff)
	reg("GET /sonarr/api/v3/queue", s.handleSonarrQueue)
	reg("GET /sonarr/api/v3/queue/details", s.handleSonarrQueueDetails)
	reg("GET /sonarr/api/v3/queue/status", s.handleSonarrQueueStatus)
	reg("POST /sonarr/api/v3/queue/grab/bulk", s.handleArrQueueGrabBulk)
	reg("POST /sonarr/api/v3/queue/grab/{id}", s.handleArrQueueGrab)
	reg("DELETE /sonarr/api/v3/queue/bulk", s.handleSonarrQueueBulkDelete)
	reg("DELETE /sonarr/api/v3/queue/{id}", s.handleSonarrQueueDelete)
	reg("GET /sonarr/api/v3/history", s.handleSonarrHistory)
	reg("GET /sonarr/api/v3/history/series", s.handleSonarrHistorySeries)
	reg("POST /sonarr/api/v3/history/failed/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{})
	})
	reg("GET /sonarr/api/v3/blocklist", s.handleSonarrBlocklist)
	reg("DELETE /sonarr/api/v3/blocklist/bulk", s.handleSonarrBlocklistBulkDelete)
	reg("DELETE /sonarr/api/v3/blocklist/{id}", s.handleSonarrBlocklistDelete)

	// Interactive release search & grab
	reg("GET /sonarr/api/v3/release", s.handleSonarrSearchReleases)
	reg("POST /sonarr/api/v3/release", s.handleSonarrGrabRelease)

	// Commands
	reg("GET /sonarr/api/v3/command", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.arrCmds.list("sonarr"))
	})
	reg("GET /sonarr/api/v3/command/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		cmd, ok := s.arrCmds.get("sonarr", id)
		if !ok {
			writeErr(w, http.StatusNotFound, "command not found")
			return
		}
		writeJSON(w, http.StatusOK, cmd)
	})
	reg("POST /sonarr/api/v3/command", s.handleSonarrCommand)
	reg("DELETE /sonarr/api/v3/command/{id}", s.handleArrDeleteCommand)
}

// --- Sonarr Payload Builders ---

func (s *Server) sonarrSeriesObject(sr watchlist.Series, sm *metadata.SeriesMeta) map[string]any {
	numID := s.seriesNumID(sr.ID)
	subDir := "Anime"
	seriesType := "anime"
	if sr.Kind == watchlist.KindShows {
		subDir = "Shows"
		seriesType = "standard"
	}
	rootPath := s.arrMediaRoot() + "/" + subDir
	fullPath := rootPath + "/" + sr.Folder

	var overview, network, status, poster, imdb string
	var year, tvdbID, tvMazeID int
	status = "continuing"
	if sm != nil {
		overview = sm.Overview
		network = sm.Network
		year = sm.Year
		tvdbID = sm.TVDBID
		tvMazeID = sm.TVMazeID
		imdb = sm.IMDbID
		poster = sm.PosterURL
		if strings.EqualFold(sm.Status, "ended") || strings.EqualFold(sm.Status, "finished") {
			status = "ended"
		}
	}
	if imdb == "" {
		imdb = sr.IMDbID
	}
	if tvMazeID == 0 {
		tvMazeID = sr.TVMazeID
	}
	if tvdbID == 0 {
		// Provide a stable non-zero synthetic fallback only if TVDB is unknown.
		tvdbID = 90000000 + numID
	}

	images := []map[string]any{}
	if poster != "" {
		images = append(images,
			map[string]any{"coverType": "poster", "url": poster, "remoteUrl": poster},
			map[string]any{"coverType": "banner", "url": poster, "remoteUrl": poster},
			map[string]any{"coverType": "fanart", "url": poster, "remoteUrl": poster},
		)
	}

	// Build seasons + statistics
	seasonEpTotal := map[int]int{}
	seasonEpAired := map[int]int{}
	seasonEpFiles := map[int]int{}
	seasonBytes := map[int]int64{}
	seasonNums := map[int]bool{}
	now := time.Now().UTC()

	fileMap := map[string]scanner.EpisodeFile{}
	var totalBytes int64
	if sm != nil {
		totalBytes = sm.Disk.TotalBytes
		for _, f := range sm.Disk.Files {
			seasonNums[f.Season] = true
			seasonEpFiles[f.Season]++
			seasonBytes[f.Season] += f.Size
			fileMap[fmt.Sprintf("S%02dE%02d", f.Season, f.Episode)] = f
		}
		for _, ep := range sm.Episodes {
			seasonNums[ep.Season] = true
			seasonEpTotal[ep.Season]++
			if ep.AirTime != "" {
				if t, err := parseArrDate(ep.AirTime); err == nil && !t.After(now) {
					seasonEpAired[ep.Season]++
				}
			} else if ep.AirDate != "" {
				if t, err := time.Parse("2006-01-02", ep.AirDate); err == nil && !t.After(now) {
					seasonEpAired[ep.Season]++
				}
			}
		}
		for _, sn := range sm.Seasons {
			seasonNums[sn.Number] = true
		}
	}
	if len(seasonNums) == 0 {
		sn := sr.ActiveSeason
		if sn <= 0 {
			sn = 1
		}
		seasonNums[sn] = true
	}

	sortedSeasons := make([]int, 0, len(seasonNums))
	for sn := range seasonNums {
		sortedSeasons = append(sortedSeasons, sn)
	}
	sort.Ints(sortedSeasons)

	seasonsOut := make([]map[string]any, 0, len(sortedSeasons))
	totalEpCount, totalAiredCount, totalFileCount := 0, 0, 0
	for _, sn := range sortedSeasons {
		tot := seasonEpTotal[sn]
		aired := seasonEpAired[sn]
		files := seasonEpFiles[sn]
		if files > tot {
			tot = files
		}
		if files > aired {
			aired = files
		}
		pct := 0.0
		if tot > 0 {
			pct = float64(files) * 100.0 / float64(tot)
		}
		if sn > 0 {
			totalEpCount += tot
			totalAiredCount += aired
			totalFileCount += files
		}
		seasonsOut = append(seasonsOut, map[string]any{
			"seasonNumber": sn,
			"monitored":    sr.IsSeasonMonitored(sn),
			"statistics": map[string]any{
				"episodeFileCount":  files,
				"episodeCount":      aired,
				"totalEpisodeCount": tot,
				"sizeOnDisk":        seasonBytes[sn],
				"percentOfEpisodes": pct,
			},
		})
	}

	prof := s.resolveProfile(sr)
	profID := 1
	if prof != nil {
		profID = s.profileNumID(prof.ID)
	}
	overallPct := 0.0
	if totalEpCount > 0 {
		overallPct = float64(totalFileCount) * 100.0 / float64(totalEpCount)
	}

	var nextAiring, prevAiring string
	if sm != nil {
		for _, ep := range sm.Episodes {
			air := ep.AirTime
			if air == "" && ep.AirDate != "" {
				air = ep.AirDate + "T00:00:00Z"
			}
			if air == "" {
				continue
			}
			if t, err := parseArrDate(air); err == nil {
				if t.After(now) {
					if nextAiring == "" || air < nextAiring {
						nextAiring = t.UTC().Format(time.RFC3339)
					}
				} else {
					if prevAiring == "" || air > prevAiring {
						prevAiring = t.UTC().Format(time.RFC3339)
					}
				}
			}
		}
	}

	res := map[string]any{
		"id":                numID,
		"title":             sr.Title,
		"sortTitle":         strings.ToLower(sr.Title),
		"status":            status,
		"ended":             status == "ended",
		"overview":          overview,
		"network":           network,
		"images":            images,
		"seasons":           seasonsOut,
		"year":              year,
		"path":              fullPath,
		"rootFolderPath":    rootPath,
		"qualityProfileId":  profID,
		"languageProfileId": 1,
		"seasonFolder":      true,
		"monitored":         sr.Monitored,
		"monitorNewItems":   boolToMonitorNew(sr.MonitorNewSeasons),
		"useSceneNumbering": sr.Kind == watchlist.KindAnime,
		"runtime":           24,
		"tvdbId":            tvdbID,
		"tvMazeId":          tvMazeID,
		"imdbId":            imdb,
		"titleSlug":         sr.ID,
		"seriesType":        seriesType,
		"cleanTitle":        library.NormalizeTitle(sr.Title),
		"tags":              s.arrTagIDsFor(sr.Tags),
		"added":             s.startedAt.UTC().Format(time.RFC3339),
		"statistics": map[string]any{
			"seasonCount":       len(sortedSeasons),
			"episodeFileCount":  totalFileCount,
			"episodeCount":      totalAiredCount,
			"totalEpisodeCount": totalEpCount,
			"sizeOnDisk":        totalBytes,
			"percentOfEpisodes": overallPct,
			"releaseGroups":     []string{},
		},
	}
	if nextAiring != "" {
		res["nextAiring"] = nextAiring
	}
	if prevAiring != "" {
		res["previousAiring"] = prevAiring
	}
	return res
}

func boolToMonitorNew(b bool) string {
	if b {
		return "all"
	}
	return "none"
}

func (s *Server) sonarrEpisodeFileObject(sr watchlist.Series, f scanner.EpisodeFile) map[string]any {
	subDir := "Anime"
	if sr.Kind == watchlist.KindShows {
		subDir = "Shows"
	}
	fullPath := s.arrMediaRoot() + "/" + subDir + "/" + sr.Folder + "/" + filepath.ToSlash(f.RelPath)
	return map[string]any{
		"id":                  s.episodeFileNumID(sr.ID, f.RelPath),
		"seriesId":            s.seriesNumID(sr.ID),
		"seasonNumber":        f.Season,
		"relativePath":        filepath.ToSlash(f.RelPath),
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

func (s *Server) sonarrEpisodesForSeries(sr watchlist.Series, sm *metadata.SeriesMeta, includeSeries bool) []map[string]any {
	seriesID := s.seriesNumID(sr.ID)
	fileByKey := map[string]scanner.EpisodeFile{}
	if sm != nil {
		for _, f := range sm.Disk.Files {
			fileByKey[fmt.Sprintf("S%02dE%02d", f.Season, f.Episode)] = f
		}
	}

	var seriesObj map[string]any
	if includeSeries {
		seriesObj = s.sonarrSeriesObject(sr, sm)
	}

	seen := map[string]bool{}
	out := make([]map[string]any, 0)
	if sm != nil {
		for _, ep := range sm.Episodes {
			key := fmt.Sprintf("S%02dE%02d", ep.Season, ep.Number)
			seen[key] = true
			f, hasFile := fileByKey[key]
			epFileID := 0
			var epFileObj map[string]any
			if hasFile {
				epFileID = s.episodeFileNumID(sr.ID, f.RelPath)
				epFileObj = s.sonarrEpisodeFileObject(sr, f)
			}
			airUTC := ep.AirTime
			if airUTC == "" && ep.AirDate != "" {
				airUTC = ep.AirDate + "T00:00:00Z"
			}
			item := map[string]any{
				"id":                       episodeNumID(seriesID, ep.Season, ep.Number),
				"seriesId":                 seriesID,
				"tvdbId":                   0,
				"episodeFileId":            epFileID,
				"seasonNumber":             ep.Season,
				"episodeNumber":            ep.Number,
				"absoluteEpisodeNumber":    ep.AbsoluteNumber,
				"runtime":                  ep.Runtime,
				"title":                    ep.Title,
				"airDate":                  ep.AirDate,
				"airDateUtc":               airUTC,
				"overview":                 "",
				"hasFile":                  hasFile,
				"monitored":                sr.IsEpisodeMonitored(ep.Season, ep.Number),
				"unverifiedSceneNumbering": false,
			}
			if epFileObj != nil {
				item["episodeFile"] = epFileObj
			}
			if seriesObj != nil {
				item["series"] = seriesObj
			}
			out = append(out, item)
		}
		// Include any files on disk not listed in metadata episodes.
		for _, f := range sm.Disk.Files {
			key := fmt.Sprintf("S%02dE%02d", f.Season, f.Episode)
			if seen[key] || f.Episode <= 0 {
				continue
			}
			epFileID := s.episodeFileNumID(sr.ID, f.RelPath)
			item := map[string]any{
				"id":            episodeNumID(seriesID, f.Season, f.Episode),
				"seriesId":      seriesID,
				"episodeFileId": epFileID,
				"seasonNumber":  f.Season,
				"episodeNumber": f.Episode,
				"title":         fmt.Sprintf("Episode %d", f.Episode),
				"hasFile":       true,
				"monitored":     sr.IsEpisodeMonitored(f.Season, f.Episode),
				"episodeFile":   s.sonarrEpisodeFileObject(sr, f),
			}
			if seriesObj != nil {
				item["series"] = seriesObj
			}
			out = append(out, item)
		}
	}
	return out
}

// --- Sonarr Handlers ---

func (s *Server) handleSonarrListSeries(w http.ResponseWriter, r *http.Request) {
	wl, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	tvdbFilter, _ := strconv.Atoi(r.URL.Query().Get("tvdbId"))
	metaMap, _, _ := s.meta.Snapshot()
	out := make([]map[string]any, 0, len(wl.All()))
	for _, sr := range wl.All() {
		sm := metaMap[sr.ID]
		obj := s.sonarrSeriesObject(sr, sm)
		if tvdbFilter > 0 {
			if id, _ := obj["tvdbId"].(int); id != tvdbFilter {
				continue
			}
		}
		out = append(out, obj)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSonarrGetSeries(w http.ResponseWriter, r *http.Request) {
	numID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || numID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid series id")
		return
	}
	_, sr, ok := s.resolveSeriesByNumID(numID)
	if !ok {
		writeErr(w, http.StatusNotFound, "series not found")
		return
	}
	sm, _ := s.meta.Get(sr.ID)
	writeJSON(w, http.StatusOK, s.sonarrSeriesObject(sr, sm))
}

func (s *Server) handleSonarrLookupSeries(w http.ResponseWriter, r *http.Request) {
	term := strings.TrimSpace(r.URL.Query().Get("term"))
	if term == "" {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	wl, _ := s.store.Load()
	metaMap, _, _ := s.meta.Snapshot()

	// Check tvdb:<id> lookup against existing library first.
	if strings.HasPrefix(strings.ToLower(term), "tvdb:") {
		wantID, _ := strconv.Atoi(strings.TrimPrefix(strings.ToLower(term), "tvdb:"))
		if wantID > 0 {
			for _, sr := range wl.All() {
				sm := metaMap[sr.ID]
				if sm != nil && sm.TVDBID == wantID {
					writeJSON(w, http.StatusOK, []any{s.sonarrSeriesObject(sr, sm)})
					return
				}
			}
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	shows, _ := s.meta.Discover(ctx, watchlist.KindShows, term)
	anime, _ := s.meta.Discover(ctx, watchlist.KindAnime, term)

	seen := map[string]bool{}
	out := make([]map[string]any, 0, len(shows)+len(anime))
	appendResults := func(list []metadata.DiscoverItem, seriesType string) {
		for _, d := range list {
			key := library.NormalizeTitle(d.Title)
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			// Check if already in library
			for _, sr := range wl.All() {
				if strings.EqualFold(sr.Title, d.Title) || (d.IMDbID != "" && strings.EqualFold(sr.IMDbID, d.IMDbID)) {
					out = append(out, s.sonarrSeriesObject(sr, metaMap[sr.ID]))
					goto next
				}
			}
			{
				imgs := []map[string]any{}
				if d.PosterURL != "" {
					imgs = append(imgs, map[string]any{"coverType": "poster", "url": d.PosterURL, "remoteUrl": d.PosterURL})
				}
				tvdb := d.TVMazeID
				if tvdb == 0 {
					tvdb = d.AniListID
				}
				if tvdb == 0 {
					tvdb = s.stateStore.CompatID("lookup:series:" + key)
				}
				seasons := []map[string]any{}
				n := d.ActiveSeason
				if n < 1 {
					n = 1
				}
				for i := 1; i <= n; i++ {
					seasons = append(seasons, map[string]any{"seasonNumber": i, "monitored": true})
				}
				out = append(out, map[string]any{
					"title":      d.Title,
					"sortTitle":  strings.ToLower(d.Title),
					"status":     strings.ToLower(d.Status),
					"overview":   d.Overview,
					"network":    d.Subtitle,
					"images":     imgs,
					"seasons":    seasons,
					"year":       d.Year,
					"tvdbId":     tvdb,
					"tvMazeId":   d.TVMazeID,
					"imdbId":     d.IMDbID,
					"titleSlug":  watchlist.Slug(watchlist.Kind(d.Kind), d.Title),
					"seriesType": seriesType,
					"cleanTitle": key,
					"tags":       []int{},
				})
			}
		next:
		}
	}
	appendResults(shows, "standard")
	appendResults(anime, "anime")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSonarrAddSeries(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title            string `json:"title"`
		SeriesType       string `json:"seriesType"`
		RootFolderPath   string `json:"rootFolderPath"`
		QualityProfileID int    `json:"qualityProfileId"`
		Monitored        *bool  `json:"monitored"`
		TVMazeID         int    `json:"tvMazeId"`
		IMDbID           string `json:"imdbId"`
		Tags             []int  `json:"tags"`
		Seasons          []struct {
			SeasonNumber int  `json:"seasonNumber"`
			Monitored    bool `json:"monitored"`
		} `json:"seasons"`
		AddOptions struct {
			Monitor                  string `json:"monitor"`
			SearchForMissingEpisodes bool   `json:"searchForMissingEpisodes"`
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
	kind := watchlist.KindShows
	if strings.EqualFold(req.SeriesType, "anime") || strings.Contains(strings.ToLower(req.RootFolderPath), "/anime") {
		kind = watchlist.KindAnime
	}
	monitored := true
	if req.Monitored != nil {
		monitored = *req.Monitored
	}
	var profID string
	if p := s.resolveProfileByNumID(req.QualityProfileID); p != nil {
		profID = p.ID
	}
	var unmonSeasons []int
	maxSeason := 1
	for _, sn := range req.Seasons {
		if sn.SeasonNumber > maxSeason {
			maxSeason = sn.SeasonNumber
		}
		if !sn.Monitored {
			unmonSeasons = append(unmonSeasons, sn.SeasonNumber)
		}
	}
	newSr := watchlist.Series{
		ID:                 watchlist.Slug(kind, req.Title),
		Title:              req.Title,
		Kind:               kind,
		Monitored:          monitored,
		MonitorNewSeasons:  true,
		ProfileID:          profID,
		Tags:               s.arrTagLabelsForIDs(req.Tags),
		UnmonitoredSeasons: unmonSeasons,
		Folder:             watchlist.SanitizeFolderName(req.Title),
		ActiveSeason:       maxSeason,
		TVMazeID:           req.TVMazeID,
		IMDbID:             strings.TrimSpace(req.IMDbID),
	}

	var sm *metadata.SeriesMeta
	if s.meta != nil {
		mctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		sm, _ = s.meta.RefreshOne(mctx, newSr)
		cancel()
		if preset := strings.ToLower(strings.TrimSpace(req.AddOptions.Monitor)); preset != "" && sm != nil {
			knownSeasons, epRefs := metaToMonitorRefs(sm)
			_ = newSr.ApplyMonitorPreset(preset, knownSeasons, epRefs, s.store.RouterMediaRoot())
		}
	}

	_, err := s.store.Mutate(r.Context(), func(wl *watchlist.Watchlist) error {
		if _, exists := wl.FindByID(newSr.ID); exists {
			return fmt.Errorf("series %q already exists", newSr.Title)
		}
		if kind == watchlist.KindAnime {
			wl.Anime = append(wl.Anime, newSr)
		} else {
			wl.Shows = append(wl.Shows, newSr)
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	if req.AddOptions.SearchForMissingEpisodes {
		s.arrCmds.launch("sonarr", "SeriesSearch", map[string]any{"seriesId": s.seriesNumID(newSr.ID)}, func(ctx context.Context) (string, error) {
			return s.arrSearchMissingForSeries(ctx, newSr)
		})
	}
	writeJSON(w, http.StatusCreated, s.sonarrSeriesObject(newSr, sm))
}

func (s *Server) handleSonarrUpdateSeries(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID               int   `json:"id"`
		Monitored        *bool `json:"monitored"`
		QualityProfileID int   `json:"qualityProfileId"`
		Tags             []int `json:"tags"`
		Seasons          []struct {
			SeasonNumber int  `json:"seasonNumber"`
			Monitored    bool `json:"monitored"`
		} `json:"seasons"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	numID, _ := strconv.Atoi(r.PathValue("id"))
	if numID <= 0 {
		numID = req.ID
	}
	_, sr, ok := s.resolveSeriesByNumID(numID)
	if !ok {
		writeErr(w, http.StatusNotFound, "series not found")
		return
	}
	var updated watchlist.Series
	_, err := s.store.Mutate(r.Context(), func(wl *watchlist.Watchlist) error {
		apply := func(list []watchlist.Series) bool {
			for i := range list {
				if list[i].ID != sr.ID {
					continue
				}
				if req.Monitored != nil {
					list[i].Monitored = *req.Monitored
				}
				if req.QualityProfileID > 0 {
					if p := s.resolveProfileByNumID(req.QualityProfileID); p != nil {
						list[i].ProfileID = p.ID
					}
				}
				if req.Tags != nil {
					list[i].Tags = s.arrTagLabelsForIDs(req.Tags)
				}
				if len(req.Seasons) > 0 {
					var unmon []int
					for _, sn := range req.Seasons {
						if !sn.Monitored {
							unmon = append(unmon, sn.SeasonNumber)
						}
					}
					list[i].UnmonitoredSeasons = unmon
					list[i].MonitoredSeasons = nil
				}
				updated = list[i]
				return true
			}
			return false
		}
		if !apply(wl.Anime) && !apply(wl.Shows) {
			return fmt.Errorf("series not found")
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	sm, _ := s.meta.Get(updated.ID)
	writeJSON(w, http.StatusOK, s.sonarrSeriesObject(updated, sm))
}

func (s *Server) handleSonarrDeleteSeries(w http.ResponseWriter, r *http.Request) {
	numID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || numID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid series id")
		return
	}
	_, sr, ok := s.resolveSeriesByNumID(numID)
	if !ok {
		writeErr(w, http.StatusNotFound, "series not found")
		return
	}
	deleteFiles := queryBoolDefault(r, "deleteFiles", false)
	if deleteFiles {
		subDir := "Anime"
		if sr.Kind == watchlist.KindShows {
			subDir = "Shows"
		}
		if err := s.deleteMediaFolderViaDAV(r.Context(), subDir, sr.Folder); err != nil {
			writeErr(w, http.StatusBadGateway, "deleteFiles failed: "+err.Error())
			return
		}
	}
	_, err = s.store.Mutate(r.Context(), func(wl *watchlist.Watchlist) error {
		remove := func(list []watchlist.Series) []watchlist.Series {
			out := make([]watchlist.Series, 0, len(list))
			for _, item := range list {
				if item.ID != sr.ID {
					out = append(out, item)
				}
			}
			return out
		}
		wl.Anime = remove(wl.Anime)
		wl.Shows = remove(wl.Shows)
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if deleteFiles {
		go s.triggerRescanWebhook()
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) handleSonarrListEpisodes(w http.ResponseWriter, r *http.Request) {
	seriesID, _ := strconv.Atoi(r.URL.Query().Get("seriesId"))
	seasonFilter := -1
	if raw := r.URL.Query().Get("seasonNumber"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil {
			seasonFilter = v
		}
	}
	epFileFilter, _ := strconv.Atoi(r.URL.Query().Get("episodeFileId"))
	includeSeries := queryBoolDefault(r, "includeSeries", false)

	epIDSet := map[int]bool{}
	for _, raw := range r.URL.Query()["episodeIds"] {
		for _, part := range strings.Split(raw, ",") {
			if id, err := strconv.Atoi(strings.TrimSpace(part)); err == nil && id > 0 {
				epIDSet[id] = true
			}
		}
	}

	wl, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	metaMap, _, _ := s.meta.Snapshot()
	out := make([]map[string]any, 0)
	for _, sr := range wl.All() {
		if seriesID > 0 && s.seriesNumID(sr.ID) != seriesID {
			continue
		}
		for _, ep := range s.sonarrEpisodesForSeries(sr, metaMap[sr.ID], includeSeries) {
			if seasonFilter >= 0 && ep["seasonNumber"].(int) != seasonFilter {
				continue
			}
			if epFileFilter > 0 && ep["episodeFileId"].(int) != epFileFilter {
				continue
			}
			if len(epIDSet) > 0 && !epIDSet[ep["id"].(int)] {
				continue
			}
			out = append(out, ep)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSonarrGetEpisode(w http.ResponseWriter, r *http.Request) {
	epID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || epID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid episode id")
		return
	}
	seriesID, _, _ := decodeEpisodeNumID(epID)
	_, sr, ok := s.resolveSeriesByNumID(seriesID)
	if !ok {
		writeErr(w, http.StatusNotFound, "episode not found")
		return
	}
	sm, _ := s.meta.Get(sr.ID)
	for _, ep := range s.sonarrEpisodesForSeries(sr, sm, true) {
		if ep["id"].(int) == epID {
			writeJSON(w, http.StatusOK, ep)
			return
		}
	}
	writeErr(w, http.StatusNotFound, "episode not found")
}

func (s *Server) handleSonarrUpdateEpisode(w http.ResponseWriter, r *http.Request) {
	epID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || epID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid episode id")
		return
	}
	var req struct {
		Monitored bool `json:"monitored"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := s.sonarrSetEpisodesMonitored(r.Context(), []int{epID}, req.Monitored); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.handleSonarrGetEpisode(w, r)
}

func (s *Server) handleSonarrMonitorEpisodes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		EpisodeIDs []int `json:"episodeIds"`
		Monitored  bool  `json:"monitored"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := s.sonarrSetEpisodesMonitored(r.Context(), req.EpisodeIDs, req.Monitored); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, []any{})
}

func (s *Server) sonarrSetEpisodesMonitored(ctx context.Context, epIDs []int, monitored bool) error {
	bySeries := map[int][]struct{ s, e int }{}
	for _, id := range epIDs {
		sid, sn, en := decodeEpisodeNumID(id)
		if sid <= 0 || en <= 0 {
			continue
		}
		bySeries[sid] = append(bySeries[sid], struct{ s, e int }{sn, en})
	}
	if len(bySeries) == 0 {
		return nil
	}
	_, err := s.store.Mutate(ctx, func(wl *watchlist.Watchlist) error {
		updateList := func(list []watchlist.Series) {
			for i := range list {
				eps, ok := bySeries[s.seriesNumID(list[i].ID)]
				if !ok {
					continue
				}
				unmon := map[string]bool{}
				for _, k := range list[i].UnmonitoredEpisodes {
					unmon[strings.ToUpper(strings.TrimSpace(k))] = true
				}
				for _, ep := range eps {
					key := fmt.Sprintf("S%02dE%02d", ep.s, ep.e)
					if monitored {
						delete(unmon, key)
					} else {
						unmon[key] = true
					}
				}
				next := make([]string, 0, len(unmon))
				for k := range unmon {
					next = append(next, k)
				}
				sort.Strings(next)
				list[i].UnmonitoredEpisodes = next
			}
		}
		updateList(wl.Anime)
		updateList(wl.Shows)
		return nil
	})
	return err
}

func (s *Server) handleSonarrListEpisodeFiles(w http.ResponseWriter, r *http.Request) {
	seriesID, _ := strconv.Atoi(r.URL.Query().Get("seriesId"))
	wl, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	metaMap, _, _ := s.meta.Snapshot()
	out := make([]map[string]any, 0)
	for _, sr := range wl.All() {
		if seriesID > 0 && s.seriesNumID(sr.ID) != seriesID {
			continue
		}
		sm := metaMap[sr.ID]
		if sm == nil {
			continue
		}
		for _, f := range sm.Disk.Files {
			out = append(out, s.sonarrEpisodeFileObject(sr, f))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) findEpisodeFileByNumID(fileID int) (watchlist.Series, scanner.EpisodeFile, bool) {
	wl, err := s.store.Load()
	if err != nil {
		return watchlist.Series{}, scanner.EpisodeFile{}, false
	}
	metaMap, _, _ := s.meta.Snapshot()
	for _, sr := range wl.All() {
		sm := metaMap[sr.ID]
		if sm == nil {
			continue
		}
		for _, f := range sm.Disk.Files {
			if s.episodeFileNumID(sr.ID, f.RelPath) == fileID {
				return sr, f, true
			}
		}
	}
	return watchlist.Series{}, scanner.EpisodeFile{}, false
}

func (s *Server) handleSonarrGetEpisodeFile(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid episodeFile id")
		return
	}
	sr, f, ok := s.findEpisodeFileByNumID(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "episodeFile not found")
		return
	}
	writeJSON(w, http.StatusOK, s.sonarrEpisodeFileObject(sr, f))
}

func (s *Server) handleSonarrDeleteEpisodeFile(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid episodeFile id")
		return
	}
	sr, f, ok := s.findEpisodeFileByNumID(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "episodeFile not found")
		return
	}
	subDir := "Anime"
	if sr.Kind == watchlist.KindShows {
		subDir = "Shows"
	}
	if err := s.deleteMediaFileViaDAV(r.Context(), subDir, sr.Folder, f.RelPath); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	for _, sc := range f.Subtitles {
		_ = s.deleteMediaFileViaDAV(r.Context(), subDir, sr.Folder, sc)
	}
	if wl, err := s.store.Load(); err == nil {
		s.meta.RescanDisk(wl)
	}
	go s.triggerRescanWebhook()
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) handleSonarrRenamePreview(w http.ResponseWriter, r *http.Request) {
	seriesID, _ := strconv.Atoi(r.URL.Query().Get("seriesId"))
	seasonFilter := -1
	if raw := r.URL.Query().Get("seasonNumber"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil {
			seasonFilter = v
		}
	}
	_, sr, ok := s.resolveSeriesByNumID(seriesID)
	if !ok {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	sm, _ := s.meta.Get(sr.ID)
	plan := s.buildRenamePlan(r.Context(), sr, sm)
	out := make([]map[string]any, 0, len(plan))
	for _, c := range plan {
		if seasonFilter >= 0 && c.Season != seasonFilter {
			continue
		}
		out = append(out, map[string]any{
			"seriesId":       seriesID,
			"seasonNumber":   c.Season,
			"episodeNumbers": []int{c.Episode},
			"episodeFileId":  s.episodeFileNumID(sr.ID, c.OldRelPath),
			"existingPath":   c.OldRelPath,
			"newPath":        c.NewRelPath,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSonarrCalendar(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	from := now.AddDate(0, 0, -7)
	to := now.AddDate(0, 0, 30)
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
	includeSeries := queryBoolDefault(r, "includeSeries", true)

	wl, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	metaMap, _, _ := s.meta.Snapshot()
	out := make([]map[string]any, 0)
	for _, sr := range wl.All() {
		if !unmon && !sr.Monitored {
			continue
		}
		sm := metaMap[sr.ID]
		if sm == nil {
			continue
		}
		for _, ep := range s.sonarrEpisodesForSeries(sr, sm, includeSeries) {
			airUTC, _ := ep["airDateUtc"].(string)
			t, err := parseArrDate(airUTC)
			if err != nil {
				continue
			}
			if t.Before(from) || t.After(to) {
				continue
			}
			if !unmon {
				if m, _ := ep["monitored"].(bool); !m {
					continue
				}
			}
			out = append(out, ep)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := out[i]["airDateUtc"].(string)
		b, _ := out[j]["airDateUtc"].(string)
		return a < b
	})
	writeJSON(w, http.StatusOK, out)
}

func parseArrDate(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, nil
	}
	return time.Parse("2006-01-02", raw)
}

func (s *Server) handleSonarrWantedMissing(w http.ResponseWriter, r *http.Request) {
	s.handleSonarrWanted(w, r, false)
}

func (s *Server) handleSonarrWantedCutoff(w http.ResponseWriter, r *http.Request) {
	s.handleSonarrWanted(w, r, true)
}

func (s *Server) handleSonarrWanted(w http.ResponseWriter, r *http.Request, cutoffOnly bool) {
	page, pageSize, sortKey, sortDir := arrPaginationParams(r)
	if sortKey == "" {
		sortKey = "airDateUtc"
	}
	includeSeries := queryBoolDefault(r, "includeSeries", true)
	wl, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	metaMap, _, _ := s.meta.Snapshot()
	var torrents []transmission.Torrent
	if s.tx != nil {
		tctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		torrents, _ = s.tx.List(tctx)
		cancel()
	}
	missing, cutoff := s.buildWanted(wl, metaMap, torrents)
	src := missing
	if cutoffOnly {
		src = cutoff
	}
	records := make([]map[string]any, 0, len(src))
	for _, it := range src {
		sr, ok := wl.FindByID(it.SeriesID)
		if !ok {
			continue
		}
		seriesID := s.seriesNumID(sr.ID)
		airUTC := it.AirTime
		if airUTC == "" && it.AirDate != "" {
			airUTC = it.AirDate + "T00:00:00Z"
		}
		rec := map[string]any{
			"id":            episodeNumID(seriesID, it.Season, it.Number),
			"seriesId":      seriesID,
			"seasonNumber":  it.Season,
			"episodeNumber": it.Number,
			"title":         it.Title,
			"airDate":       it.AirDate,
			"airDateUtc":    airUTC,
			"hasFile":       cutoffOnly,
			"monitored":     true,
		}
		if includeSeries {
			rec["series"] = s.sonarrSeriesObject(sr, metaMap[sr.ID])
		}
		records = append(records, rec)
	}
	writeJSON(w, http.StatusOK, arrPageResult(records, page, pageSize, sortKey, sortDir))
}

func (s *Server) sonarrQueueItems(ctx context.Context) []map[string]any {
	if s.tx == nil {
		return []map[string]any{}
	}
	torrents, err := s.tx.List(ctx)
	if err != nil {
		return []map[string]any{}
	}
	wl, _ := s.store.Load()
	metaMap, _, _ := s.meta.Snapshot()
	out := make([]map[string]any, 0)
	for _, t := range torrents {
		lowDir := strings.ToLower(filepath.ToSlash(t.DownloadDir))
		if strings.Contains(lowDir, "/movies/") {
			continue
		}
		var matchedSr *watchlist.Series
		for _, sr := range wl.All() {
			if strings.Contains(lowDir, "/"+strings.ToLower(sr.Folder)) || strings.Contains(strings.ToLower(t.Name), strings.ToLower(sr.Title)) {
				cp := sr
				matchedSr = &cp
				break
			}
		}
		st, tState, tStatus := arrTorrentStatus(t)
		src, qual, proper := scanner.ParseReleaseMeta(t.Name)
		sNum, eNum, _, _ := scanner.ParseEpisodeFilename(t.Name, 1)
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
		if matchedSr != nil {
			sid := s.seriesNumID(matchedSr.ID)
			rec["seriesId"] = sid
			rec["series"] = s.sonarrSeriesObject(*matchedSr, metaMap[matchedSr.ID])
			if eNum > 0 {
				rec["seasonNumber"] = sNum
				rec["episodeId"] = episodeNumID(sid, sNum, eNum)
				rec["episode"] = map[string]any{
					"id":            episodeNumID(sid, sNum, eNum),
					"seriesId":      sid,
					"seasonNumber":  sNum,
					"episodeNumber": eNum,
					"title":         fmt.Sprintf("Episode %d", eNum),
				}
			}
		}
		out = append(out, rec)
	}
	return out
}

func (s *Server) handleSonarrQueue(w http.ResponseWriter, r *http.Request) {
	page, pageSize, sortKey, sortDir := arrPaginationParams(r)
	if sortKey == "" {
		sortKey = "timeleft"
	}
	writeJSON(w, http.StatusOK, arrPageResult(s.sonarrQueueItems(r.Context()), page, pageSize, sortKey, sortDir))
}

func (s *Server) handleSonarrQueueStatus(w http.ResponseWriter, r *http.Request) {
	items := s.sonarrQueueItems(r.Context())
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

func (s *Server) handleSonarrQueueDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid queue id")
		return
	}
	removeFromClient := queryBoolDefault(r, "removeFromClient", true)
	blocklist := queryBoolDefault(r, "blocklist", false)
	if err := s.arrDeleteQueue(r.Context(), id, removeFromClient, blocklist); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) handleSonarrQueueBulkDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []int `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	removeFromClient := queryBoolDefault(r, "removeFromClient", true)
	blocklist := queryBoolDefault(r, "blocklist", false)
	for _, id := range req.IDs {
		_ = s.arrDeleteQueue(r.Context(), id, removeFromClient, blocklist)
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) sonarrHistoryItems(ctx context.Context, filterSeriesID int) []map[string]any {
	wl, _ := s.store.Load()
	metaMap, _, _ := s.meta.Snapshot()
	records := make([]map[string]any, 0)
	id := 1
	for _, sr := range wl.All() {
		sid := s.seriesNumID(sr.ID)
		if filterSeriesID > 0 && sid != filterSeriesID {
			continue
		}
		sm := metaMap[sr.ID]
		if sm == nil {
			continue
		}
		for _, f := range sm.Disk.Files {
			records = append(records, map[string]any{
				"id":          id,
				"seriesId":    sid,
				"episodeId":   episodeNumID(sid, f.Season, f.Episode),
				"sourceTitle": strings.TrimSuffix(f.Filename, filepath.Ext(f.Filename)),
				"quality":     arrQualityObject(f.Source, f.Quality, f.Proper),
				"languages":   []map[string]any{{"id": 1, "name": "English"}},
				"date":        f.ModTime.UTC().Format(time.RFC3339),
				"eventType":   "downloadFolderImported",
				"data":        map[string]any{"droppedPath": f.RelPath, "importedPath": f.RelPath},
				"series":      s.sonarrSeriesObject(sr, sm),
			})
			id++
		}
	}
	sort.Slice(records, func(i, j int) bool {
		return records[i]["date"].(string) > records[j]["date"].(string)
	})
	return records
}

func (s *Server) handleSonarrHistory(w http.ResponseWriter, r *http.Request) {
	page, pageSize, sortKey, sortDir := arrPaginationParams(r)
	if sortKey == "" {
		sortKey = "date"
	}
	seriesID, _ := strconv.Atoi(r.URL.Query().Get("seriesId"))
	writeJSON(w, http.StatusOK, arrPageResult(s.sonarrHistoryItems(r.Context(), seriesID), page, pageSize, sortKey, sortDir))
}

func (s *Server) handleSonarrHistorySeries(w http.ResponseWriter, r *http.Request) {
	seriesID, _ := strconv.Atoi(r.URL.Query().Get("seriesId"))
	writeJSON(w, http.StatusOK, s.sonarrHistoryItems(r.Context(), seriesID))
}

func (s *Server) handleSonarrBlocklist(w http.ResponseWriter, r *http.Request) {
	page, pageSize, sortKey, sortDir := arrPaginationParams(r)
	if sortKey == "" {
		sortKey = "date"
	}
	bl := s.stateStore.Snapshot().Blocklist
	recs := make([]map[string]any, 0, len(bl))
	for _, b := range bl {
		src, qual, proper := scanner.ParseReleaseMeta(b.Title)
		sid := 0
		if b.SeriesID != "" {
			sid = s.seriesNumID(b.SeriesID)
		}
		recs = append(recs, map[string]any{
			"id":          s.stateStore.CompatID("blocklist:" + b.Hash),
			"seriesId":    sid,
			"episodeIds":  []int{},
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

func (s *Server) handleSonarrBlocklistDelete(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	if hash, ok := s.stateStore.CompatKeyByID("blocklist:", id); ok {
		_ = s.stateStore.RemoveBlocklist(hash)
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) handleSonarrBlocklistBulkDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []int `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
		for _, id := range req.IDs {
			if hash, ok := s.stateStore.CompatKeyByID("blocklist:", id); ok {
				_ = s.stateStore.RemoveBlocklist(hash)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) handleSonarrSearchReleases(w http.ResponseWriter, r *http.Request) {
	epID, _ := strconv.Atoi(r.URL.Query().Get("episodeId"))
	seriesID, _ := strconv.Atoi(r.URL.Query().Get("seriesId"))
	seasonNum, _ := strconv.Atoi(r.URL.Query().Get("seasonNumber"))
	epNum := 0
	if epID > 0 {
		seriesID, seasonNum, epNum = decodeEpisodeNumID(epID)
	}
	_, sr, ok := s.resolveSeriesByNumID(seriesID)
	if !ok {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	sm, _ := s.meta.Get(sr.ID)
	imdb := sr.IMDbID
	if imdb == "" && sm != nil {
		imdb = sm.IMDbID
	}
	q := sr.Title
	if seasonNum > 0 && epNum > 0 {
		if sr.Kind == watchlist.KindAnime {
			q = fmt.Sprintf("%s %02d", sr.Title, epNum)
		} else {
			q = fmt.Sprintf("%s S%02dE%02d", sr.Title, seasonNum, epNum)
		}
	} else if seasonNum > 0 {
		q = fmt.Sprintf("%s S%02d", sr.Title, seasonNum)
	}

	stSnap := s.stateStore.Snapshot()
	start := time.Now()
	res := s.multiSearch(r.Context(), search.MultiSearchRequest{
		Query:          q,
		Kind:           string(sr.Kind),
		IMDbID:         imdb,
		Season:         seasonNum,
		Episode:        epNum,
		Enabled:        stSnap.Indexers,
		Scoring:        stSnap.Scoring,
		Profile:        s.resolveProfile(sr),
		MustContain:    sr.MustContain,
		MustNotContain: sr.MustNotContain,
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
			Series:  seriesID,
			Season:  seasonNum,
			Episode: epNum,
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
			"fullSeason":        epNum == 0,
			"seasonNumber":      seasonNum,
			"episodeNumbers":    []int{epNum},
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

func (s *Server) handleSonarrGrabRelease(w http.ResponseWriter, r *http.Request) {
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
	_, sr, found := s.resolveSeriesByNumID(ref.Series)
	if !found {
		writeErr(w, http.StatusNotFound, "series not found for release")
		return
	}
	res, _, status, err := s.doGrab(r.Context(), grabReq{
		URL:      ref.URL,
		SeriesID: sr.ID,
		Season:   ref.Season,
		Label:    ref.Title,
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

func (s *Server) handleSonarrCommand(w http.ResponseWriter, r *http.Request) {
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
	intField := func(k string) int {
		if v, ok := body[k].(float64); ok {
			return int(v)
		}
		return 0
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

	cmd := s.arrCmds.launch("sonarr", name, body, func(ctx context.Context) (string, error) {
		switch strings.ToLower(name) {
		case "rsssync":
			if s.fg != nil {
				_, err := s.fg.RunNow(ctx)
				return "RSS sync completed", err
			}
			return "RSS sync skipped (flexget not configured)", nil
		case "refreshseries", "rescanseries":
			sid := intField("seriesId")
			if sid > 0 {
				if _, sr, ok := s.resolveSeriesByNumID(sid); ok {
					_, err := s.meta.RefreshOne(ctx, sr)
					return "Refreshed " + sr.Title, err
				}
			}
			wl, err := s.store.Load()
			if err != nil {
				return "", err
			}
			if strings.EqualFold(name, "rescanseries") {
				s.meta.RescanDisk(wl)
				return "Disk rescan completed", nil
			}
			return "Refreshed all series", s.meta.RefreshAll(ctx, wl)
		case "episodesearch":
			ids := intSlice("episodeIds")
			grabbed := 0
			for _, id := range ids {
				sid, sn, en := decodeEpisodeNumID(id)
				if _, sr, ok := s.resolveSeriesByNumID(sid); ok {
					if g, _ := s.arrAutoGrabEpisode(ctx, sr, sn, en); g {
						grabbed++
					}
				}
			}
			return fmt.Sprintf("Searched %d episode(s), grabbed %d", len(ids), grabbed), nil
		case "seasonsearch":
			sid := intField("seriesId")
			sn := intField("seasonNumber")
			if _, sr, ok := s.resolveSeriesByNumID(sid); ok {
				return s.arrSearchMissingForSeriesSeason(ctx, sr, sn)
			}
			return "Series not found", nil
		case "seriessearch":
			sid := intField("seriesId")
			if _, sr, ok := s.resolveSeriesByNumID(sid); ok {
				return s.arrSearchMissingForSeries(ctx, sr)
			}
			return "Series not found", nil
		case "missingepisodesearch", "cutoffunmetepisodesearch":
			wl, err := s.store.Load()
			if err != nil {
				return "", err
			}
			metaMap, _, _ := s.meta.Snapshot()
			missing, cutoff := s.buildWanted(wl, metaMap, nil)
			list := missing
			if strings.EqualFold(name, "cutoffunmetepisodesearch") {
				list = cutoff
			}
			grabbed := 0
			limit := len(list)
			if limit > 10 {
				limit = 10
			}
			for _, it := range list[:limit] {
				if sr, ok := wl.FindByID(it.SeriesID); ok {
					if g, _ := s.arrAutoGrabEpisode(ctx, sr, it.Season, it.Number); g {
						grabbed++
					}
				}
			}
			return fmt.Sprintf("Checked %d episode(s), grabbed %d", limit, grabbed), nil
		case "renamefiles", "renameseries":
			sid := intField("seriesId")
			if sid > 0 {
				if _, sr, ok := s.resolveSeriesByNumID(sid); ok {
					ren, skipped, errs := s.organizeSeries(ctx, sr)
					if len(errs) > 0 {
						return fmt.Sprintf("Renamed %d, skipped %d", ren, skipped), fmt.Errorf("%s", strings.Join(errs, "; "))
					}
					return fmt.Sprintf("Renamed %d, skipped %d", ren, skipped), nil
				}
			}
			n := s.OrganizeCompleted(ctx)
			return fmt.Sprintf("Organized %d file(s)", n), nil
		case "refreshmonitoreddownloads":
			n := s.OrganizeCompleted(ctx)
			return fmt.Sprintf("Checked downloads, organized %d file(s)", n), nil
		case "backup":
			return "Backup ready at /api/backup", nil
		default:
			return "Completed " + name, nil
		}
	})
	writeJSON(w, http.StatusCreated, cmd)
}

func (s *Server) arrAutoGrabEpisode(ctx context.Context, sr watchlist.Series, season, episode int) (bool, error) {
	if s.tx == nil || episode <= 0 {
		return false, nil
	}
	sm, _ := s.meta.Get(sr.ID)
	imdb := sr.IMDbID
	if imdb == "" && sm != nil {
		imdb = sm.IMDbID
	}
	q := fmt.Sprintf("%s S%02dE%02d", sr.Title, season, episode)
	if sr.Kind == watchlist.KindAnime {
		q = fmt.Sprintf("%s %02d", sr.Title, episode)
	}
	stSnap := s.stateStore.Snapshot()
	res := s.multiSearch(ctx, search.MultiSearchRequest{
		Query:          q,
		Kind:           string(sr.Kind),
		IMDbID:         imdb,
		Season:         season,
		Episode:        episode,
		Enabled:        stSnap.Indexers,
		Scoring:        stSnap.Scoring,
		Profile:        s.resolveProfile(sr),
		MustContain:    sr.MustContain,
		MustNotContain: sr.MustNotContain,
		Blocked:        s.stateStore.BlockedHashes(),
	})
	for _, rel := range res.Releases {
		if rel.Rejected || rel.DownloadURL == "" {
			continue
		}
		_, _, _, err := s.doGrab(ctx, grabReq{
			URL:      rel.DownloadURL,
			SeriesID: sr.ID,
			Season:   season,
			Label:    rel.Title,
		})
		if err == nil {
			s.indexerStats.recordGrab(rel.Indexer)
			return true, nil
		}
		return false, err
	}
	return false, nil
}

func (s *Server) arrSearchMissingForSeries(ctx context.Context, sr watchlist.Series) (string, error) {
	return s.arrSearchMissingForSeriesSeason(ctx, sr, 0)
}

func (s *Server) arrSearchMissingForSeriesSeason(ctx context.Context, sr watchlist.Series, seasonFilter int) (string, error) {
	wl, err := s.store.Load()
	if err != nil {
		return "", err
	}
	metaMap, _, _ := s.meta.Snapshot()
	missing, _ := s.buildWanted(wl, metaMap, nil)
	checked, grabbed := 0, 0
	for _, it := range missing {
		if it.SeriesID != sr.ID {
			continue
		}
		if seasonFilter > 0 && it.Season != seasonFilter {
			continue
		}
		checked++
		if checked > 10 {
			break
		}
		if g, _ := s.arrAutoGrabEpisode(ctx, sr, it.Season, it.Number); g {
			grabbed++
		}
	}
	return fmt.Sprintf("Searched %d missing episode(s), grabbed %d", checked, grabbed), nil
}

// Keep unused import check satisfied if path is needed for future subpath helpers.
var _ = path.Base

func (s *Server) handleSonarrMediaCover(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	_, sr, ok := s.resolveSeriesByNumID(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if sm, ok := s.meta.Get(sr.ID); ok && sm != nil && sm.PosterURL != "" {
		http.Redirect(w, r, sm.PosterURL, http.StatusFound)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handleSonarrQueueDetails(w http.ResponseWriter, r *http.Request) {
	seriesID, _ := strconv.Atoi(r.URL.Query().Get("seriesId"))
	items := s.sonarrQueueItems(r.Context())
	if seriesID <= 0 {
		writeJSON(w, http.StatusOK, items)
		return
	}
	filtered := make([]map[string]any, 0)
	for _, it := range items {
		if sid, _ := it["seriesId"].(int); sid == seriesID {
			filtered = append(filtered, it)
		}
	}
	writeJSON(w, http.StatusOK, filtered)
}

func (s *Server) handleSonarrParse(w http.ResponseWriter, r *http.Request) {
	title := strings.TrimSpace(r.URL.Query().Get("title"))
	sn, ep, qual, _ := scanner.ParseEpisodeFilename(title, 1)
	src, parsedQ, proper := scanner.ParseReleaseMeta(title)
	if qual == "" {
		qual = parsedQ
	}
	resp := map[string]any{
		"title": title,
		"parsedEpisodeInfo": map[string]any{
			"releaseTitle":   title,
			"seasonNumber":   sn,
			"episodeNumbers": []int{ep},
			"fullSeason":     ep == 0,
			"quality":        arrQualityObject(src, qual, proper),
			"languages":      []map[string]any{{"id": 1, "name": "English"}},
		},
	}
	if wl, err := s.store.Load(); err == nil {
		norm := library.NormalizeTitle(title)
		metaMap, _, _ := s.meta.Snapshot()
		for _, sr := range wl.All() {
			if k := library.NormalizeTitle(sr.Title); k != "" && strings.Contains(norm, k) {
				resp["series"] = s.sonarrSeriesObject(sr, metaMap[sr.ID])
				break
			}
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSonarrSeasonPass(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Series []struct {
			ID        int   `json:"id"`
			Monitored *bool `json:"monitored"`
		} `json:"series"`
		MonitoringOptions struct {
			Monitor string `json:"monitor"`
		} `json:"monitoringOptions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	metaMap, _, _ := s.meta.Snapshot()
	preset := strings.ToLower(strings.TrimSpace(req.MonitoringOptions.Monitor))
	byID := map[int]*bool{}
	for _, it := range req.Series {
		byID[it.ID] = it.Monitored
	}
	_, err := s.store.Mutate(r.Context(), func(wl *watchlist.Watchlist) error {
		apply := func(list []watchlist.Series) {
			for i := range list {
				mon, ok := byID[s.seriesNumID(list[i].ID)]
				if !ok {
					continue
				}
				if mon != nil {
					list[i].Monitored = *mon
				}
				if preset != "" {
					if sm := metaMap[list[i].ID]; sm != nil {
						ks, refs := metaToMonitorRefs(sm)
						_ = list[i].ApplyMonitorPreset(preset, ks, refs, s.store.RouterMediaRoot())
					}
				}
			}
		}
		apply(wl.Anime)
		apply(wl.Shows)
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{})
}

func (s *Server) handleSonarrSeriesEditorUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SeriesIDs        []int  `json:"seriesIds"`
		Monitored        *bool  `json:"monitored"`
		QualityProfileID *int   `json:"qualityProfileId"`
		Tags             []int  `json:"tags"`
		ApplyTags        string `json:"applyTags"` // add | remove | replace
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	idSet := map[int]bool{}
	for _, id := range req.SeriesIDs {
		idSet[id] = true
	}
	var updated []watchlist.Series
	_, err := s.store.Mutate(r.Context(), func(wl *watchlist.Watchlist) error {
		apply := func(list []watchlist.Series) {
			for i := range list {
				if !idSet[s.seriesNumID(list[i].ID)] {
					continue
				}
				if req.Monitored != nil {
					list[i].Monitored = *req.Monitored
				}
				if req.QualityProfileID != nil && *req.QualityProfileID > 0 {
					if p := s.resolveProfileByNumID(*req.QualityProfileID); p != nil {
						list[i].ProfileID = p.ID
					}
				}
				if req.ApplyTags != "" {
					list[i].Tags = applyTagEdit(list[i].Tags, s.arrTagLabelsForIDs(req.Tags), req.ApplyTags)
				}
				updated = append(updated, list[i])
			}
		}
		apply(wl.Anime)
		apply(wl.Shows)
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	metaMap, _, _ := s.meta.Snapshot()
	out := make([]map[string]any, 0, len(updated))
	for _, sr := range updated {
		out = append(out, s.sonarrSeriesObject(sr, metaMap[sr.ID]))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSonarrSeriesEditorDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SeriesIDs   []int `json:"seriesIds"`
		DeleteFiles bool  `json:"deleteFiles"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	idSet := map[int]bool{}
	for _, id := range req.SeriesIDs {
		idSet[id] = true
	}
	wl, _ := s.store.Load()
	if req.DeleteFiles {
		for _, sr := range wl.All() {
			if idSet[s.seriesNumID(sr.ID)] {
				sub := "Anime"
				if sr.Kind == watchlist.KindShows {
					sub = "Shows"
				}
				_ = s.deleteMediaFolderViaDAV(r.Context(), sub, sr.Folder)
			}
		}
	}
	_, err := s.store.Mutate(r.Context(), func(wlist *watchlist.Watchlist) error {
		filter := func(list []watchlist.Series) []watchlist.Series {
			out := make([]watchlist.Series, 0, len(list))
			for _, sr := range list {
				if !idSet[s.seriesNumID(sr.ID)] {
					out = append(out, sr)
				}
			}
			return out
		}
		wlist.Anime = filter(wlist.Anime)
		wlist.Shows = filter(wlist.Shows)
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.DeleteFiles {
		go s.triggerRescanWebhook()
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func applyTagEdit(existing, incoming []string, mode string) []string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "replace":
		return incoming
	case "remove":
		rm := map[string]bool{}
		for _, t := range incoming {
			rm[strings.ToLower(t)] = true
		}
		out := make([]string, 0, len(existing))
		for _, t := range existing {
			if !rm[strings.ToLower(t)] {
				out = append(out, t)
			}
		}
		return out
	default: // add
		seen := map[string]bool{}
		out := make([]string, 0, len(existing)+len(incoming))
		for _, t := range existing {
			low := strings.ToLower(t)
			if !seen[low] {
				seen[low] = true
				out = append(out, t)
			}
		}
		for _, t := range incoming {
			low := strings.ToLower(t)
			if !seen[low] {
				seen[low] = true
				out = append(out, t)
			}
		}
		return out
	}
}
