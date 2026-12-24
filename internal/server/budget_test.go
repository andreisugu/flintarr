package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"testing"
	"time"

	"github.com/andreisugu/flintarr/internal/library"
	"github.com/andreisugu/flintarr/internal/metadata"
	"github.com/andreisugu/flintarr/internal/state"
	"github.com/andreisugu/flintarr/internal/watchlist"
)

const (
	budgetAnimeCount  = 250
	budgetShowCount   = 250
	budgetSeriesCount = budgetAnimeCount + budgetShowCount
	budgetMovieCount  = 2000

	budgetHeapCeiling     = uint64(25 << 20)
	budgetRaceHeapCeiling = uint64(96 << 20)
	budgetEndpointLatency = 2 * time.Second
)

func raceDetectorEnabled() bool {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return false
	}
	for _, setting := range info.Settings {
		if setting.Key == "-race" && setting.Value == "true" {
			return true
		}
	}
	return false
}

func syntheticSeries(kind watchlist.Kind, index int) watchlist.Series {
	prefix := "Anime"
	if kind == watchlist.KindShows {
		prefix = "Show"
	}
	qualities := []string{"1080p", "720p", "2160p"}
	title := fmt.Sprintf("Synthetic %s %03d", prefix, index+1)
	folder := fmt.Sprintf("%s Folder %03d", prefix, index+1)
	profileID := "anime-1080p"
	if kind == watchlist.KindShows {
		profileID = "tv-1080p"
	}
	return watchlist.Series{
		ID:                watchlist.Slug(kind, title),
		Title:             title,
		Kind:              kind,
		Monitored:         true,
		MonitorNewSeasons: true,
		Begin:             fmt.Sprintf("S%02dE%02d", 1+(index%3), 1+(index%12)),
		Quality:           qualities[index%len(qualities)],
		ProfileID:         profileID,
		Folder:            folder,
		ActiveSeason:      1 + (index % 4),
	}
}

func buildSyntheticLibrary(t *testing.T, dir, mediaRoot string) (string, string) {
	t.Helper()

	wlPath := filepath.Join(dir, "watchlist.yml")
	statePath := filepath.Join(dir, "state.json")
	const routerMediaRoot = "/mnt/Media"

	anime := make([]watchlist.Series, 0, budgetAnimeCount)
	for i := 0; i < budgetAnimeCount; i++ {
		anime = append(anime, syntheticSeries(watchlist.KindAnime, i))
	}
	shows := make([]watchlist.Series, 0, budgetShowCount)
	for i := 0; i < budgetShowCount; i++ {
		shows = append(shows, syntheticSeries(watchlist.KindShows, i))
	}
	wl := watchlist.Watchlist{
		AnimeFeeds: []string{},
		ShowFeeds:  []string{},
		Anime:      anime,
		Shows:      shows,
	}
	rawWL, err := watchlist.MarshalYAML(wl, routerMediaRoot)
	if err != nil {
		t.Fatalf("marshal synthetic watchlist: %v", err)
	}
	if err := os.WriteFile(wlPath, rawWL, 0o640); err != nil {
		t.Fatalf("write synthetic watchlist: %v", err)
	}

	seeder := state.NewStore(statePath)
	qualities := []string{"1080p", "720p", "2160p"}
	baseAdded := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	_, err = seeder.Mutate(func(d *state.Data) error {
		items := make([]library.MediaItem, 0, budgetMovieCount)
		compatIDs := make(map[string]int, budgetSeriesCount+budgetMovieCount+8)
		nextCompatID := 1
		assignCompatID := func(key string) {
			if _, exists := compatIDs[key]; exists {
				return
			}
			compatIDs[key] = nextCompatID
			nextCompatID++
		}
		for _, sr := range wl.All() {
			assignCompatID("series:" + sr.ID)
			assignCompatID("profile:" + sr.ProfileID)
		}
		assignCompatID("profile:movie-1080p")
		assignCompatID("tag:synthetic")
		assignCompatID("tag:budget")

		for i := 0; i < budgetMovieCount; i++ {
			title := fmt.Sprintf("Synthetic Movie %04d", i+1)
			year := 1980 + (i % 45)
			id := library.Slug(library.TypeMovie, title, year)
			item := library.MediaItem{
				ID:              id,
				Type:            library.TypeMovie,
				Title:           title,
				Year:            year,
				Folder:          fmt.Sprintf("%s (%d)", title, year),
				Monitored:       true,
				MinAvailability: "released",
				Quality:         qualities[i%len(qualities)],
				ProfileID:       "movie-1080p",
				Tags:            []string{"synthetic", "budget"},
				ExternalIDs: map[string]string{
					"imdb": fmt.Sprintf("tt%07d", 1000000+i),
					"tmdb": strconv.Itoa(100000 + i),
				},
				AddedAt: baseAdded.Add(time.Duration(i) * time.Minute),
			}
			items = append(items, item)
			assignCompatID("movie:" + item.ID)
		}
		d.MediaItems = items
		d.CompatIDs = compatIDs
		d.NextCompatID = nextCompatID
		return nil
	})
	if err != nil {
		t.Fatalf("seed synthetic state: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(mediaRoot, "Anime"), 0o755); err != nil {
		t.Fatalf("mkdir Anime: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(mediaRoot, "Shows"), 0o755); err != nil {
		t.Fatalf("mkdir Shows: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(mediaRoot, "Movies"), 0o755); err != nil {
		t.Fatalf("mkdir Movies: %v", err)
	}

	return wlPath, statePath
}

func getBudgetEndpoint(t *testing.T, h http.Handler, path, apiKey string, verify func([]byte) error) time.Duration {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if apiKey != "" {
		req.Header.Set("X-Api-Key", apiKey)
	}
	rec := httptest.NewRecorder()
	start := time.Now()
	h.ServeHTTP(rec, req)
	elapsed := time.Since(start)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s status=%d body=%s", path, rec.Code, rec.Body.String())
	}
	if err := verify(rec.Body.Bytes()); err != nil {
		t.Fatalf("GET %s verification failed: %v", path, err)
	}
	return elapsed
}

func verifyHealthResponse(body []byte) error {
	var health struct {
		OK           bool `json:"ok"`
		MediaMounted bool `json:"media_mounted"`
		TotalSeries  int  `json:"total_series"`
	}
	if err := json.Unmarshal(body, &health); err != nil {
		return err
	}
	if !health.OK {
		return fmt.Errorf("ok=false")
	}
	if !health.MediaMounted {
		return fmt.Errorf("media_mounted=false")
	}
	if health.TotalSeries != budgetSeriesCount {
		return fmt.Errorf("total_series=%d, want %d", health.TotalSeries, budgetSeriesCount)
	}
	return nil
}

func verifySeriesListResponse(body []byte) error {
	var resp struct {
		MediaMounted bool       `json:"media_mounted"`
		Series       []struct{} `json:"series"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return err
	}
	if !resp.MediaMounted {
		return fmt.Errorf("media_mounted=false")
	}
	if len(resp.Series) != budgetSeriesCount {
		return fmt.Errorf("series count=%d, want %d", len(resp.Series), budgetSeriesCount)
	}
	return nil
}

func verifyLibraryMoviesResponse(body []byte) error {
	var resp struct {
		MediaMounted bool       `json:"media_mounted"`
		Items        []struct{} `json:"items"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return err
	}
	if !resp.MediaMounted {
		return fmt.Errorf("media_mounted=false")
	}
	if len(resp.Items) != budgetMovieCount {
		return fmt.Errorf("movie count=%d, want %d", len(resp.Items), budgetMovieCount)
	}
	return nil
}

func verifyWantedResponse(body []byte) error {
	var resp struct {
		Missing      []struct{} `json:"missing"`
		CutoffUnmet  []struct{} `json:"cutoff_unmet"`
		MissingItems []struct{} `json:"missing_items"`
		CutoffItems  []struct{} `json:"cutoff_items"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return err
	}
	if len(resp.Missing) != 0 || len(resp.CutoffUnmet) != 0 {
		return fmt.Errorf("series wanted missing=%d cutoff=%d, want 0/0", len(resp.Missing), len(resp.CutoffUnmet))
	}
	if len(resp.MissingItems) != budgetMovieCount {
		return fmt.Errorf("missing movies=%d, want %d", len(resp.MissingItems), budgetMovieCount)
	}
	if len(resp.CutoffItems) != 0 {
		return fmt.Errorf("cutoff movies=%d, want 0", len(resp.CutoffItems))
	}
	return nil
}

func verifySonarrSeriesResponse(body []byte) error {
	var series []struct{}
	if err := json.Unmarshal(body, &series); err != nil {
		return err
	}
	if len(series) != budgetSeriesCount {
		return fmt.Errorf("series count=%d, want %d", len(series), budgetSeriesCount)
	}
	return nil
}

func verifyRadarrMoviesResponse(body []byte) error {
	var movies []struct{}
	if err := json.Unmarshal(body, &movies); err != nil {
		return err
	}
	if len(movies) != budgetMovieCount {
		return fmt.Errorf("movie count=%d, want %d", len(movies), budgetMovieCount)
	}
	return nil
}

func TestSyntheticLibraryFootprintBudget(t *testing.T) {
	dir := t.TempDir()
	mediaRoot := filepath.Join(dir, "media")
	wlPath, statePath := buildSyntheticLibrary(t, dir, mediaRoot)
	cachePath := filepath.Join(dir, "cache.json")

	store := watchlist.NewStore(wlPath, "/mnt/Media", func(ctx context.Context, p string) error { return nil }, nil)
	stateStore := state.NewStore(statePath)
	meta := metadata.NewManager(cachePath, mediaRoot)
	apiKey := stateStore.APIKey()
	srv := New(Dependencies{
		Store:          store,
		StateStore:     stateStore,
		Meta:           meta,
		MediaMountRoot: mediaRoot,
		Version:        "budget-test",
	})
	h := srv.Handler()

	// enforceLatency gates the strict 2s latency budget; all endpoints are
	// logged, while the hot user-facing endpoints must stay under 2s even on
	// slow CI runners.
	endpoints := []struct {
		name           string
		path           string
		apiKey         string
		verify         func([]byte) error
		enforceLatency bool
	}{
		{"health", "/api/health", "", verifyHealthResponse, false},
		{"series", "/api/series", "", verifySeriesListResponse, true},
		{"library_movie", "/api/library/movie", "", verifyLibraryMoviesResponse, true},
		{"wanted", "/api/wanted", "", verifyWantedResponse, true},
		{"sonarr_series", "/sonarr/api/v3/series", apiKey, verifySonarrSeriesResponse, false},
		{"radarr_movie", "/radarr/api/v3/movie", apiKey, verifyRadarrMoviesResponse, false},
	}

	for _, tc := range endpoints {
		elapsed := getBudgetEndpoint(t, h, tc.path, tc.apiKey, tc.verify)
		t.Logf("endpoint %-16s latency=%s", tc.name, elapsed.Round(time.Microsecond))
		if tc.enforceLatency && elapsed >= budgetEndpointLatency {
			t.Fatalf("endpoint %s latency=%s exceeds %s budget", tc.name, elapsed, budgetEndpointLatency)
		}
	}

	runtime.GC()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	raceEnabled := raceDetectorEnabled()
	ceiling := budgetHeapCeiling
	if raceEnabled {
		ceiling = budgetRaceHeapCeiling
	}
	heapMiB := float64(mem.HeapAlloc) / (1 << 20)
	ceilingMiB := float64(ceiling) / (1 << 20)
	t.Logf("synthetic library HeapAlloc=%.2f MiB race=%v ceiling=%.2f MiB", heapMiB, raceEnabled, ceilingMiB)
	if mem.HeapAlloc >= ceiling {
		t.Fatalf("synthetic library HeapAlloc=%d bytes (%.2f MiB) exceeds ceiling %d bytes (%.2f MiB); race=%v",
			mem.HeapAlloc, heapMiB, ceiling, ceilingMiB, raceEnabled)
	}
}
