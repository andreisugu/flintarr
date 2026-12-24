package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/andreisugu/flintarr/internal/library"
	"github.com/andreisugu/flintarr/internal/state"
	"github.com/andreisugu/flintarr/internal/watchlist"
)

// Options configures a Sonarr v3 and/or Radarr v3 migration run.
type Options struct {
	SonarrURL       string
	SonarrAPIKey    string
	RadarrURL       string
	RadarrAPIKey    string
	WatchlistPath   string
	StatePath       string
	RouterMediaRoot string
	DryRun          bool
	HTTPClient      *http.Client
}

// Summary reports the outcome of an import run.
type Summary struct {
	SeriesFetched int      `json:"series_fetched"`
	SeriesAdded   int      `json:"series_added"`
	SeriesSkipped int      `json:"series_skipped"`
	MoviesFetched int      `json:"movies_fetched"`
	MoviesAdded   int      `json:"movies_added"`
	MoviesSkipped int      `json:"movies_skipped"`
	Warnings      []string `json:"warnings,omitempty"`
}

type sonarrSeries struct {
	Title           string `json:"title"`
	Path            string `json:"path"`
	Monitored       bool   `json:"monitored"`
	SeriesType      string `json:"seriesType"`
	Status          string `json:"status"`
	IMDbID          string `json:"imdbId"`
	TVDBID          int    `json:"tvdbId"`
	AlternateTitles []struct {
		Title string `json:"title"`
	} `json:"alternateTitles"`
}

type radarrRatings struct {
	TMDB struct {
		Value float64 `json:"value"`
	} `json:"tmdb"`
	IMDb struct {
		Value float64 `json:"value"`
	} `json:"imdb"`
	Value float64 `json:"value"`
}

type radarrImage struct {
	CoverType string `json:"coverType"`
	RemoteURL string `json:"remoteUrl"`
	URL       string `json:"url"`
}

type radarrMovie struct {
	Title               string        `json:"title"`
	Year                int           `json:"year"`
	Path                string        `json:"path"`
	FolderName          string        `json:"folderName"`
	Monitored           bool          `json:"monitored"`
	MinimumAvailability string        `json:"minimumAvailability"`
	IMDbID              string        `json:"imdbId"`
	TMDBID              int           `json:"tmdbId"`
	Overview            string        `json:"overview"`
	Ratings             radarrRatings `json:"ratings"`
	Images              []radarrImage `json:"images"`
}

// Run migrates Sonarr v3 series into the watchlist and Radarr v3 movies into
// the library state file. DryRun performs all validation and duplicate checks
// without creating or modifying files on disk.
func Run(ctx context.Context, opts Options) (Summary, error) {
	hasSonarr := strings.TrimSpace(opts.SonarrURL) != ""
	hasRadarr := strings.TrimSpace(opts.RadarrURL) != ""
	if !hasSonarr && !hasRadarr {
		return Summary{}, errors.New("importer: at least one of SonarrURL or RadarrURL is required")
	}
	if hasSonarr && strings.TrimSpace(opts.WatchlistPath) == "" {
		return Summary{}, errors.New("importer: WatchlistPath is required when SonarrURL is set")
	}
	if hasRadarr && strings.TrimSpace(opts.StatePath) == "" {
		return Summary{}, errors.New("importer: StatePath is required when RadarrURL is set")
	}

	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}

	var summary Summary
	if hasSonarr {
		if err := importSonarr(ctx, opts, client, &summary); err != nil {
			return summary, err
		}
	}
	if hasRadarr {
		if err := importRadarr(ctx, opts, client, &summary); err != nil {
			return summary, err
		}
	}
	return summary, nil
}

func fetchJSON(ctx context.Context, client *http.Client, baseURL, path, apiKey, label string, out any) error {
	endpoint := strings.TrimRight(strings.TrimSpace(baseURL), "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("%s: build request: %w", label, err)
	}
	if apiKey != "" {
		req.Header.Set("X-Api-Key", apiKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%s: request failed: %w", label, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: GET %s returned HTTP %d", label, path, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("%s: decode response: %w", label, err)
	}
	return nil
}

func importSonarr(ctx context.Context, opts Options, client *http.Client, summary *Summary) error {
	var items []sonarrSeries
	if err := fetchJSON(ctx, client, opts.SonarrURL, "/api/v3/series", opts.SonarrAPIKey, "sonarr", &items); err != nil {
		return err
	}
	summary.SeriesFetched = len(items)

	store := watchlist.NewStore(opts.WatchlistPath, opts.RouterMediaRoot, nil, nil)
	wl, err := store.Load()
	exists := true
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("sonarr: load watchlist: %w", err)
		}
		exists = false
		wl = watchlist.Watchlist{}
	}

	existingTitles := make(map[string]bool)
	existingFolders := make(map[string]bool)
	for _, sr := range wl.All() {
		if t := strings.ToLower(strings.TrimSpace(sr.Title)); t != "" {
			existingTitles[t] = true
		}
		if f := strings.ToLower(strings.TrimSpace(sr.Folder)); f != "" {
			existingFolders[f] = true
		}
	}

	var pending []watchlist.Series
	for _, s := range items {
		title := strings.TrimSpace(s.Title)
		if title == "" {
			summary.SeriesSkipped++
			summary.Warnings = append(summary.Warnings, "sonarr: skipped series with empty title")
			continue
		}
		kind := watchlist.KindShows
		if strings.EqualFold(strings.TrimSpace(s.SeriesType), "anime") {
			kind = watchlist.KindAnime
		}
		folder := seriesFolder(s.Path, title)
		titleKey := strings.ToLower(title)
		folderKey := strings.ToLower(folder)
		if existingTitles[titleKey] || (folderKey != "" && existingFolders[folderKey]) {
			summary.SeriesSkipped++
			continue
		}

		var altNames []string
		for _, alt := range s.AlternateTitles {
			if t := strings.TrimSpace(alt.Title); t != "" {
				altNames = append(altNames, t)
			}
		}
		sr := watchlist.Series{
			ID:                watchlist.Slug(kind, title),
			Title:             title,
			Kind:              kind,
			Monitored:         s.Monitored,
			MonitorNewSeasons: true,
			Status:            strings.TrimSpace(s.Status),
			AlternateNames:    altNames,
			IMDbID:            strings.TrimSpace(s.IMDbID),
			Folder:            folder,
			ActiveSeason:      1,
		}
		pending = append(pending, sr)
		existingTitles[titleKey] = true
		if folderKey != "" {
			existingFolders[folderKey] = true
		}
		summary.SeriesAdded++
	}

	if !opts.DryRun && summary.SeriesAdded > 0 {
		if !exists {
			if err := seedEmptyWatchlist(opts.WatchlistPath, opts.RouterMediaRoot); err != nil {
				return fmt.Errorf("sonarr: %w", err)
			}
		}
		_, err := store.Mutate(ctx, func(w *watchlist.Watchlist) error {
			for _, sr := range pending {
				if sr.Kind == watchlist.KindAnime {
					w.Anime = append(w.Anime, sr)
				} else {
					w.Shows = append(w.Shows, sr)
				}
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("sonarr: save watchlist: %w", err)
		}
	}
	return nil
}

func seriesFolder(path, title string) string {
	p := strings.TrimSpace(path)
	if p != "" {
		base := strings.TrimSpace(filepath.Base(p))
		if base != "" && base != "." && base != "/" && base != string(filepath.Separator) {
			return base
		}
	}
	return watchlist.SanitizeFolderName(title)
}

func seedEmptyWatchlist(path, routerMediaRoot string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("create watchlist directory: %w", err)
	}
	raw, err := watchlist.MarshalYAML(watchlist.Watchlist{}, routerMediaRoot)
	if err != nil {
		return fmt.Errorf("marshal empty watchlist: %w", err)
	}
	if err := os.WriteFile(path, raw, 0o640); err != nil {
		return fmt.Errorf("write empty watchlist: %w", err)
	}
	return nil
}

func importRadarr(ctx context.Context, opts Options, client *http.Client, summary *Summary) error {
	var movies []radarrMovie
	if err := fetchJSON(ctx, client, opts.RadarrURL, "/api/v3/movie", opts.RadarrAPIKey, "radarr", &movies); err != nil {
		return err
	}
	summary.MoviesFetched = len(movies)

	var stStore *state.Store
	var existingMovies []library.MediaItem
	if opts.DryRun {
		var err error
		existingMovies, err = readMoviesForDryRun(opts.StatePath)
		if err != nil {
			return fmt.Errorf("radarr: %w", err)
		}
	} else {
		stStore = state.NewStore(opts.StatePath)
		existingMovies = stStore.MediaItemsByType(library.TypeMovie)
	}

	existingIDs := make(map[string]bool)
	existingIMDb := make(map[string]bool)
	existingTitleYears := make(map[string]bool)
	for _, cur := range existingMovies {
		if cur.ID != "" {
			existingIDs[cur.ID] = true
		}
		if imdb := strings.ToLower(strings.TrimSpace(cur.ExternalIDs["imdb"])); imdb != "" {
			existingIMDb[imdb] = true
		}
		existingTitleYears[movieTitleYearKey(cur.Title, cur.Year)] = true
	}

	for _, m := range movies {
		title := strings.TrimSpace(m.Title)
		if title == "" {
			summary.MoviesSkipped++
			summary.Warnings = append(summary.Warnings, "radarr: skipped movie with empty title")
			continue
		}
		imdbID := strings.TrimSpace(m.IMDbID)
		item := library.MediaItem{
			ID:              library.Slug(library.TypeMovie, title, m.Year),
			Type:            library.TypeMovie,
			Title:           title,
			Year:            m.Year,
			Folder:          movieFolder(m.Path, m.FolderName, title, m.Year),
			Monitored:       m.Monitored,
			MinAvailability: normalizeMinAvailability(m.MinimumAvailability),
			Quality:         "1080p",
			PosterURL:       moviePosterURL(m.Images),
			Overview:        strings.TrimSpace(m.Overview),
			Rating:          movieRating(m.Ratings),
		}
		if imdbID != "" || m.TMDBID > 0 {
			item.ExternalIDs = make(map[string]string)
			if imdbID != "" {
				item.ExternalIDs["imdb"] = imdbID
			}
			if m.TMDBID > 0 {
				item.ExternalIDs["tmdb"] = strconv.Itoa(m.TMDBID)
			}
		}

		imdbKey := strings.ToLower(imdbID)
		titleYearKey := movieTitleYearKey(title, m.Year)
		if existingIDs[item.ID] ||
			(imdbKey != "" && existingIMDb[imdbKey]) ||
			existingTitleYears[titleYearKey] {
			summary.MoviesSkipped++
			continue
		}
		existingIDs[item.ID] = true
		if imdbKey != "" {
			existingIMDb[imdbKey] = true
		}
		existingTitleYears[titleYearKey] = true
		summary.MoviesAdded++

		if !opts.DryRun {
			if _, err := stStore.AddMediaItem(item); err != nil {
				return fmt.Errorf("radarr: add movie %q: %w", title, err)
			}
		}
	}
	return nil
}

// readMoviesForDryRun reads existing movies from state.json purely read-only
// without ever writing or creating files on disk.
func readMoviesForDryRun(path string) ([]library.MediaItem, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read state: %w", err)
	}
	var data state.Data
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("parse state: %w", err)
	}
	var out []library.MediaItem
	for _, it := range data.MediaItems {
		if it.Type == library.TypeMovie {
			out = append(out, it)
		}
	}
	return out, nil
}

func movieFolder(path, folderName, title string, year int) string {
	for _, candidate := range []string{path, folderName} {
		c := strings.TrimSpace(candidate)
		if c == "" {
			continue
		}
		base := strings.TrimSpace(filepath.Base(c))
		if base != "" && base != "." && base != "/" && base != string(filepath.Separator) {
			return base
		}
	}
	if year > 0 {
		return library.SanitizeName(fmt.Sprintf("%s (%d)", title, year))
	}
	return library.SanitizeName(title)
}

func normalizeMinAvailability(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "announced":
		return "announced"
	case "incinemas", "in_cinemas":
		return "in_cinemas"
	default:
		return "released"
	}
}

func movieRating(r radarrRatings) float64 {
	if r.TMDB.Value > 0 {
		return r.TMDB.Value
	}
	if r.IMDb.Value > 0 {
		return r.IMDb.Value
	}
	if r.Value > 0 {
		return r.Value
	}
	return 0
}

func moviePosterURL(images []radarrImage) string {
	for _, img := range images {
		if !strings.EqualFold(strings.TrimSpace(img.CoverType), "poster") {
			continue
		}
		if u := strings.TrimSpace(img.RemoteURL); u != "" {
			return u
		}
		if u := strings.TrimSpace(img.URL); u != "" {
			return u
		}
	}
	return ""
}

func movieTitleYearKey(title string, year int) string {
	return library.NormalizeTitle(title) + "\x00" + strconv.Itoa(year)
}
