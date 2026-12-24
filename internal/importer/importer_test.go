package importer

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/andreisugu/flintarr/internal/library"
	"github.com/andreisugu/flintarr/internal/state"
	"github.com/andreisugu/flintarr/internal/watchlist"
)

type fakeArr struct {
	srv          *httptest.Server
	expectedPath string
	wantKey      string

	mu      sync.Mutex
	keys    []string
	status  int
	payload string
}

func newFakeArr(t *testing.T, expectedPath, payload, wantKey string) *fakeArr {
	t.Helper()
	f := &fakeArr{
		expectedPath: expectedPath,
		wantKey:      wantKey,
		status:       http.StatusOK,
		payload:      payload,
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != f.expectedPath {
			http.NotFound(w, r)
			return
		}
		f.mu.Lock()
		f.keys = append(f.keys, r.Header.Get("X-Api-Key"))
		status := f.status
		payload := f.payload
		f.mu.Unlock()
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":"unavailable"}`))
			return
		}
		if r.Header.Get("X-Api-Key") != f.wantKey {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(payload))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeArr) snapshotKeys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.keys...)
}

func (f *fakeArr) setStatus(code int) {
	f.mu.Lock()
	f.status = code
	f.mu.Unlock()
}

const testSonarrPayload = `[
  {
    "title": "Example Anime",
    "path": "/tv/Example Anime Folder",
    "monitored": true,
    "seriesType": "anime",
    "status": "continuing",
    "imdbId": "tt0000001",
    "tvdbId": 1001,
    "alternateTitles": [
      {"title": "Alternate Example"},
      {"title": "  "}
    ]
  },
  {
    "title": "Example Show",
    "path": "/tv/Example Show",
    "monitored": false,
    "seriesType": "standard",
    "status": "ended",
    "imdbId": "tt0000002",
    "tvdbId": 1002,
    "alternateTitles": []
  }
]`

const testRadarrPayload = `[
  {
    "title": "Example Movie",
    "year": 2020,
    "path": "/movies/Example Movie (2020)",
    "folderName": "Example Movie (2020)",
    "monitored": true,
    "minimumAvailability": "inCinemas",
    "imdbId": "tt1000001",
    "tmdbId": 1001,
    "overview": "A generic example movie.",
    "ratings": {
      "tmdb": {"value": 7.5},
      "imdb": {"value": 7.1},
      "value": 6.9
    },
    "images": [
      {"coverType": "fanart", "remoteUrl": "https://images.example.com/fanart.jpg"},
      {"coverType": "poster", "remoteUrl": "https://images.example.com/poster-example-movie.jpg"}
    ]
  },
  {
    "title": "Example Announced Film",
    "year": 2023,
    "path": "/movies/Example Announced Film (2023)",
    "folderName": "Example Announced Film (2023)",
    "monitored": false,
    "minimumAvailability": "announced",
    "imdbId": "tt1000002",
    "tmdbId": 1002,
    "overview": "Another generic example.",
    "ratings": {"value": 6.2},
    "images": [
      {"coverType": "poster", "remoteUrl": "https://images.example.com/poster-announced.jpg"}
    ]
  },
  {
    "title": "Example Released Film",
    "year": 2021,
    "path": "",
    "folderName": "Example Released Film (2021)",
    "monitored": true,
    "minimumAvailability": "",
    "imdbId": "",
    "tmdbId": 1003,
    "overview": "A third generic example.",
    "ratings": {"imdb": {"value": 8.0}},
    "images": []
  }
]`

func TestRunCombinedSonarrRadarrImportAndRerun(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	mediaRoot := filepath.Join(dir, "Media")
	wlPath := filepath.Join(dir, "watchlist.yml")
	statePath := filepath.Join(dir, "state.json")

	const sonarrKey = "sonarr-example-key"
	const radarrKey = "radarr-example-key"
	sonarr := newFakeArr(t, "/api/v3/series", testSonarrPayload, sonarrKey)
	radarr := newFakeArr(t, "/api/v3/movie", testRadarrPayload, radarrKey)

	opts := Options{
		SonarrURL:       sonarr.srv.URL,
		SonarrAPIKey:    sonarrKey,
		RadarrURL:       radarr.srv.URL,
		RadarrAPIKey:    radarrKey,
		WatchlistPath:   wlPath,
		StatePath:       statePath,
		RouterMediaRoot: mediaRoot,
	}

	summary, err := Run(ctx, opts)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if summary.SeriesFetched != 2 || summary.SeriesAdded != 2 || summary.SeriesSkipped != 0 {
		t.Fatalf("unexpected series summary: %+v", summary)
	}
	if summary.MoviesFetched != 3 || summary.MoviesAdded != 3 || summary.MoviesSkipped != 0 {
		t.Fatalf("unexpected movies summary: %+v", summary)
	}

	sonarrKeys := sonarr.snapshotKeys()
	if len(sonarrKeys) != 1 || sonarrKeys[0] != sonarrKey {
		t.Fatalf("sonarr X-Api-Key headers = %v", sonarrKeys)
	}
	radarrKeys := radarr.snapshotKeys()
	if len(radarrKeys) != 1 || radarrKeys[0] != radarrKey {
		t.Fatalf("radarr X-Api-Key headers = %v", radarrKeys)
	}

	wlStore := watchlist.NewStore(wlPath, mediaRoot, nil, nil)
	wl, err := wlStore.Load()
	if err != nil {
		t.Fatalf("load persisted watchlist: %v", err)
	}
	if len(wl.Anime) != 1 || len(wl.Shows) != 1 {
		t.Fatalf("persisted watchlist counts: anime=%d shows=%d", len(wl.Anime), len(wl.Shows))
	}
	anime := wl.Anime[0]
	if anime.Title != "Example Anime" || anime.Kind != watchlist.KindAnime ||
		anime.ID != watchlist.Slug(watchlist.KindAnime, "Example Anime") ||
		!anime.Monitored || anime.Folder != "Example Anime Folder" ||
		anime.IMDbID != "tt0000001" || anime.ActiveSeason != 1 ||
		anime.Status != "continuing" {
		t.Fatalf("unexpected anime entry: %+v", anime)
	}
	if len(anime.AlternateNames) != 1 || anime.AlternateNames[0] != "Alternate Example" {
		t.Fatalf("unexpected anime alternate names: %v", anime.AlternateNames)
	}
	show := wl.Shows[0]
	if show.Title != "Example Show" || show.Kind != watchlist.KindShows ||
		show.ID != watchlist.Slug(watchlist.KindShows, "Example Show") ||
		show.Monitored || show.Folder != "Example Show" ||
		show.IMDbID != "tt0000002" || show.ActiveSeason != 1 ||
		show.Status != "ended" {
		t.Fatalf("unexpected show entry: %+v", show)
	}

	stSession := state.NewStore(statePath)
	movies := stSession.MediaItemsByType(library.TypeMovie)
	if len(movies) != 3 {
		t.Fatalf("persisted movie count = %d, want 3", len(movies))
	}

	movie, ok := stSession.FindMediaItem(library.TypeMovie, library.Slug(library.TypeMovie, "Example Movie", 2020))
	if !ok {
		t.Fatal("Example Movie not found in state")
	}
	if movie.Title != "Example Movie" || movie.Year != 2020 ||
		movie.Folder != "Example Movie (2020)" || !movie.Monitored ||
		movie.MinAvailability != "in_cinemas" || movie.Quality != "1080p" ||
		movie.PosterURL != "https://images.example.com/poster-example-movie.jpg" ||
		movie.Overview != "A generic example movie." || movie.Rating != 7.5 {
		t.Fatalf("unexpected movie item: %+v", movie)
	}
	if movie.ExternalIDs["imdb"] != "tt1000001" || movie.ExternalIDs["tmdb"] != "1001" {
		t.Fatalf("unexpected movie external IDs: %v", movie.ExternalIDs)
	}

	announced, ok := stSession.FindMediaItem(library.TypeMovie, library.Slug(library.TypeMovie, "Example Announced Film", 2023))
	if !ok {
		t.Fatal("Example Announced Film not found in state")
	}
	if announced.MinAvailability != "announced" || announced.Monitored ||
		announced.PosterURL != "https://images.example.com/poster-announced.jpg" ||
		announced.Rating != 6.2 {
		t.Fatalf("unexpected announced movie: %+v", announced)
	}

	released, ok := stSession.FindMediaItem(library.TypeMovie, library.Slug(library.TypeMovie, "Example Released Film", 2021))
	if !ok {
		t.Fatal("Example Released Film not found in state")
	}
	if released.MinAvailability != "released" || released.Folder != "Example Released Film (2021)" ||
		released.Rating != 8.0 || released.ExternalIDs["tmdb"] != "1003" {
		t.Fatalf("unexpected released movie: %+v", released)
	}
	if _, hasIMDb := released.ExternalIDs["imdb"]; hasIMDb {
		t.Fatalf("empty imdb ID should not be persisted: %v", released.ExternalIDs)
	}

	// Re-running must skip every previously imported item without duplicating.
	summary2, err := Run(ctx, opts)
	if err != nil {
		t.Fatalf("second Run error: %v", err)
	}
	if summary2.SeriesFetched != 2 || summary2.SeriesAdded != 0 || summary2.SeriesSkipped != 2 {
		t.Fatalf("unexpected rerun series summary: %+v", summary2)
	}
	if summary2.MoviesFetched != 3 || summary2.MoviesAdded != 0 || summary2.MoviesSkipped != 3 {
		t.Fatalf("unexpected rerun movies summary: %+v", summary2)
	}

	wl2, err := wlStore.Load()
	if err != nil {
		t.Fatalf("reload watchlist: %v", err)
	}
	if len(wl2.Anime) != 1 || len(wl2.Shows) != 1 {
		t.Fatalf("rerun duplicated watchlist entries: anime=%d shows=%d", len(wl2.Anime), len(wl2.Shows))
	}
	if got := len(state.NewStore(statePath).MediaItemsByType(library.TypeMovie)); got != 3 {
		t.Fatalf("rerun duplicated movie entries: %d", got)
	}
	if got := sonarr.snapshotKeys(); len(got) != 2 || got[0] != sonarrKey || got[1] != sonarrKey {
		t.Fatalf("unexpected sonarr keys after rerun: %v", got)
	}
	if got := radarr.snapshotKeys(); len(got) != 2 || got[0] != radarrKey || got[1] != radarrKey {
		t.Fatalf("unexpected radarr keys after rerun: %v", got)
	}
}

func TestRunDryRunDoesNotTouchDisk(t *testing.T) {
	ctx := context.Background()

	t.Run("missing files stay missing", func(t *testing.T) {
		dir := t.TempDir()
		wlPath := filepath.Join(dir, "watchlist.yml")
		statePath := filepath.Join(dir, "state.json")
		sonarr := newFakeArr(t, "/api/v3/series", testSonarrPayload, "sonarr-key")
		radarr := newFakeArr(t, "/api/v3/movie", testRadarrPayload, "radarr-key")

		summary, err := Run(ctx, Options{
			SonarrURL:       sonarr.srv.URL,
			SonarrAPIKey:    "sonarr-key",
			RadarrURL:       radarr.srv.URL,
			RadarrAPIKey:    "radarr-key",
			WatchlistPath:   wlPath,
			StatePath:       statePath,
			RouterMediaRoot: filepath.Join(dir, "Media"),
			DryRun:          true,
		})
		if err != nil {
			t.Fatalf("DryRun error: %v", err)
		}
		if summary.SeriesAdded != 2 || summary.MoviesAdded != 3 {
			t.Fatalf("DryRun summary did not report additions: %+v", summary)
		}
		for _, p := range []string{wlPath, statePath} {
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Fatalf("DryRun created %s (stat err=%v)", p, err)
			}
		}
	})

	t.Run("existing files remain byte-identical", func(t *testing.T) {
		dir := t.TempDir()
		mediaRoot := filepath.Join(dir, "Media")
		wlPath := filepath.Join(dir, "watchlist.yml")
		statePath := filepath.Join(dir, "state.json")
		if err := os.WriteFile(wlPath, []byte("anime_feeds: []\nshow_feeds: []\nanime: []\nshows:\n  - Existing Show\n"), 0o640); err != nil {
			t.Fatal(err)
		}
		existingState := state.NewStore(statePath)
		if _, err := existingState.AddMediaItem(library.MediaItem{
			ID:          library.Slug(library.TypeMovie, "Existing Movie", 2019),
			Type:        library.TypeMovie,
			Title:       "Existing Movie",
			Year:        2019,
			Folder:      "Existing Movie (2019)",
			Monitored:   true,
			ExternalIDs: map[string]string{"imdb": "tt2000001"},
		}); err != nil {
			t.Fatalf("seed state: %v", err)
		}
		wlBefore, err := os.ReadFile(wlPath)
		if err != nil {
			t.Fatal(err)
		}
		stateBefore, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatal(err)
		}

		sonarrPayload := `[
			{"title": "Existing Show", "path": "/tv/Existing Show", "monitored": true, "seriesType": "standard"},
			{"title": "Fresh Show", "path": "/tv/Fresh Show", "monitored": true, "seriesType": "standard"}
		]`
		radarrPayload := `[
			{"title": "existing movie", "year": 2019, "path": "/movies/Existing Movie (2019)", "monitored": true, "minimumAvailability": "released"},
			{"title": "Fresh Movie", "year": 2022, "path": "/movies/Fresh Movie (2022)", "monitored": true, "minimumAvailability": "released"}
		]`
		sonarr := newFakeArr(t, "/api/v3/series", sonarrPayload, "sonarr-key")
		radarr := newFakeArr(t, "/api/v3/movie", radarrPayload, "radarr-key")

		summary, err := Run(ctx, Options{
			SonarrURL:       sonarr.srv.URL,
			SonarrAPIKey:    "sonarr-key",
			RadarrURL:       radarr.srv.URL,
			RadarrAPIKey:    "radarr-key",
			WatchlistPath:   wlPath,
			StatePath:       statePath,
			RouterMediaRoot: mediaRoot,
			DryRun:          true,
		})
		if err != nil {
			t.Fatalf("DryRun error: %v", err)
		}
		if summary.SeriesAdded != 1 || summary.SeriesSkipped != 1 {
			t.Fatalf("unexpected dry-run series summary: %+v", summary)
		}
		if summary.MoviesAdded != 1 || summary.MoviesSkipped != 1 {
			t.Fatalf("unexpected dry-run movie summary: %+v", summary)
		}
		wlAfter, err := os.ReadFile(wlPath)
		if err != nil {
			t.Fatal(err)
		}
		stateAfter, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(wlBefore, wlAfter) {
			t.Fatalf("DryRun modified watchlist.yml:\nbefore=%q\nafter=%q", wlBefore, wlAfter)
		}
		if !bytes.Equal(stateBefore, stateAfter) {
			t.Fatalf("DryRun modified state.json")
		}
	})
}

func TestRunHTTPErrorDoesNotLeakAPIKey(t *testing.T) {
	ctx := context.Background()
	const secret = "super-secret-api-key-98765"

	tests := []struct {
		name     string
		service  string
		urlPath  string
		status   int
		wantText string
	}{
		{name: "sonarr", service: "sonarr", urlPath: "/api/v3/series", status: http.StatusInternalServerError, wantText: "sonarr"},
		{name: "radarr", service: "radarr", urlPath: "/api/v3/movie", status: http.StatusUnauthorized, wantText: "radarr"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			fake := newFakeArr(t, tc.urlPath, `[]`, secret)
			fake.setStatus(tc.status)
			opts := Options{
				WatchlistPath: filepath.Join(dir, "watchlist.yml"),
				StatePath:     filepath.Join(dir, "state.json"),
			}
			if tc.service == "sonarr" {
				opts.SonarrURL = fake.srv.URL
				opts.SonarrAPIKey = secret
			} else {
				opts.RadarrURL = fake.srv.URL
				opts.RadarrAPIKey = secret
			}
			_, err := Run(ctx, opts)
			if err == nil {
				t.Fatalf("expected error for HTTP %d", tc.status)
			}
			msg := err.Error()
			if strings.Contains(msg, secret) {
				t.Fatalf("error leaked API key: %q", msg)
			}
			if !strings.Contains(msg, tc.wantText) {
				t.Fatalf("error %q missing service name %q", msg, tc.wantText)
			}
			if !strings.Contains(msg, strconv.Itoa(tc.status)) {
				t.Fatalf("error %q missing HTTP status %d", msg, tc.status)
			}
			if tc.service == "sonarr" {
				for _, p := range []string{opts.WatchlistPath, opts.StatePath} {
					if _, statErr := os.Stat(p); !os.IsNotExist(statErr) {
						t.Fatalf("failed import created %s", p)
					}
				}
			}
		})
	}
}

func TestRunValidation(t *testing.T) {
	ctx := context.Background()
	if _, err := Run(ctx, Options{}); err == nil || !strings.Contains(err.Error(), "at least one") {
		t.Fatalf("expected missing URL error, got %v", err)
	}
	if _, err := Run(ctx, Options{SonarrURL: "https://sonarr.example.com"}); err == nil || !strings.Contains(err.Error(), "WatchlistPath") {
		t.Fatalf("expected WatchlistPath error, got %v", err)
	}
	if _, err := Run(ctx, Options{RadarrURL: "https://radarr.example.com"}); err == nil || !strings.Contains(err.Error(), "StatePath") {
		t.Fatalf("expected StatePath error, got %v", err)
	}
}
