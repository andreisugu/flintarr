package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andreisugu/flintarr/internal/library"
)

func TestStoreBlocklistAndPersistence(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	st := NewStore(p)

	if err := st.AddBlocklist(BlocklistEntry{Hash: "ABCDEF1234", Title: "Bad Release", Reason: "stalled"}); err != nil {
		t.Fatal(err)
	}
	if !st.BlockedHashes()["abcdef1234"] {
		t.Fatal("expected lowercase hash in BlockedHashes")
	}

	// Reload from disk to verify persistence
	st2 := NewStore(p)
	if !st2.BlockedHashes()["abcdef1234"] {
		t.Fatal("blocklist did not persist across reload")
	}
	if err := st2.RemoveBlocklist("abcdef1234"); err != nil {
		t.Fatal(err)
	}
	if st2.BlockedHashes()["abcdef1234"] {
		t.Fatal("expected hash removed from blocklist")
	}
}

func TestNotifySecretRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	st := NewStore(p)
	if _, err := st.Mutate(func(d *Data) error {
		d.Notify.Type = "webhook"
		d.Notify.URL = "https://hooks.example.example/flintarr"
		d.Notify.Secret = "s3cr3t"
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Reload from disk: Secret must persist with the rest of NotifySettings.
	st2 := NewStore(p)
	got := st2.Snapshot().Notify
	if got.Secret != "s3cr3t" {
		t.Errorf("Secret = %q after reload, want %q", got.Secret, "s3cr3t")
	}
	if got.Type != "webhook" || got.URL != "https://hooks.example.example/flintarr" {
		t.Errorf("Notify settings did not round-trip: %+v", got)
	}

	// omitempty: an empty secret must not appear in the stored JSON.
	raw, err := json.Marshal(NotifySettings{Type: "ntfy", URL: "https://ntfy.example.example"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "secret") {
		t.Errorf("empty Secret should be omitted from JSON, got %s", raw)
	}
	raw, err = json.Marshal(NotifySettings{Secret: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"secret":"x"`) {
		t.Errorf("non-empty Secret missing from JSON: %s", raw)
	}
}

func TestWantedMovieMonitoredBackwardsCompatibility(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	legacy := `{"wanted_movies":[{"id":"movie-legacy","title":"Legacy","added_at":"2025-01-02T03:04:05Z"},{"id":"movie-paused","title":"Paused","monitored":false,"added_at":"2025-01-02T03:04:05Z"}]}`
	if err := os.WriteFile(p, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	st := NewStore(p)
	got := st.Snapshot().WantedMovies
	if len(got) != 2 {
		t.Fatalf("wanted movies = %d, want 2", len(got))
	}
	if !got[0].Monitored {
		t.Errorf("legacy entry without monitored field should default to true, got false")
	}
	if got[1].Monitored {
		t.Errorf("explicit monitored:false must be preserved across load")
	}
}

func TestWantedMovieFieldsRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	st := NewStore(p)
	stamp := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	m := WantedMovie{
		ID:            "movie-inception-2010",
		Title:         "Inception",
		Year:          2010,
		IMDbID:        "tt1375666",
		Monitored:     true,
		Quality:       "2160p",
		ProfileID:     "uhd-4k",
		AniListID:     123,
		Overview:      "Dreams within dreams",
		LastGrabbedAt: stamp,
		AddedAt:       stamp,
	}
	if _, err := st.Mutate(func(d *Data) error {
		d.WantedMovies = []WantedMovie{m}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	st2 := NewStore(p)
	got := st2.Snapshot().WantedMovies
	if len(got) != 1 {
		t.Fatalf("wanted movies = %d, want 1", len(got))
	}
	g := got[0]
	if !g.Monitored || g.Quality != "2160p" || g.ProfileID != "uhd-4k" || g.AniListID != 123 || g.Overview != "Dreams within dreams" {
		t.Errorf("extended WantedMovie fields did not persist: %+v", g)
	}
	if !g.LastGrabbedAt.Equal(stamp) {
		t.Errorf("LastGrabbedAt = %v, want %v", g.LastGrabbedAt, stamp)
	}
}

func TestWantedMoviesMigrateToMediaItems(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	legacy := `{"wanted_movies":[` +
		`{"id":"movie-inception-2010","title":"Inception","year":2010,"imdb_id":"tt1375666","poster_url":"https://img.example/inception.jpg","rating":8.8,"notes":"favorite","monitored":true,"quality":"2160p","profile_id":"uhd-4k","overview":"Dreams within dreams","added_at":"2025-01-02T03:04:05Z","last_grabbed_at":"2025-02-03T04:05:06Z"},` +
		`{"id":"anime-film-2020","title":"Anime Film","year":2020,"anilist_id":42,"monitored":false,"added_at":"2025-01-02T03:04:05Z"}` +
		`]}`
	if err := os.WriteFile(p, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}

	st := NewStore(p)
	items := st.MediaItemsByType(library.TypeMovie)
	if len(items) != 2 {
		t.Fatalf("migrated media items = %d, want 2", len(items))
	}
	got, ok := st.FindMediaItem(library.TypeMovie, "movie-inception-2010")
	if !ok {
		t.Fatal("legacy wanted movie was not migrated")
	}
	if got.Type != library.TypeMovie || got.Title != "Inception" || got.Year != 2010 {
		t.Errorf("unexpected migrated identity fields: %+v", got)
	}
	if !got.Monitored {
		t.Errorf("Monitored should be preserved as true, got %+v", got)
	}
	if got.Quality != "2160p" || got.ProfileID != "uhd-4k" || got.MinAvailability != "released" {
		t.Errorf("migrated metadata mismatch: %+v", got)
	}
	if got.ExternalIDs["imdb"] != "tt1375666" {
		t.Errorf("ExternalIDs[imdb] = %q, want tt1375666", got.ExternalIDs["imdb"])
	}
	if got.PosterURL != "https://img.example/inception.jpg" || got.Overview != "Dreams within dreams" || got.Rating != 8.8 || got.Notes != "favorite" {
		t.Errorf("migrated descriptive fields mismatch: %+v", got)
	}
	if got.LastGrabbedAt.IsZero() || got.AddedAt.IsZero() {
		t.Errorf("timestamps should be preserved: %+v", got)
	}

	anime, ok := st.FindMediaItem(library.TypeMovie, "anime-film-2020")
	if !ok {
		t.Fatal("second legacy wanted movie was not migrated")
	}
	if anime.Monitored {
		t.Errorf("explicit monitored:false should be preserved, got %+v", anime)
	}
	if anime.ExternalIDs["anilist"] != "42" {
		t.Errorf("ExternalIDs[anilist] = %q, want 42", anime.ExternalIDs["anilist"])
	}

	// Reload and verify migration is idempotent (no duplicates), including
	// after a save that persisted both fields.
	st2 := NewStore(p)
	if got := st2.MediaItemsByType(library.TypeMovie); len(got) != 2 {
		t.Fatalf("after first reload media items = %d, want 2", len(got))
	}
	if _, err := st2.UpdateMediaItem(library.TypeMovie, "movie-inception-2010", func(item *library.MediaItem) error {
		item.Notes = "updated"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	st3 := NewStore(p)
	if got := st3.MediaItemsByType(library.TypeMovie); len(got) != 2 {
		t.Fatalf("after persisted reload media items = %d, want 2", len(got))
	}
	if item, _ := st3.FindMediaItem(library.TypeMovie, "movie-inception-2010"); item.Notes != "updated" {
		t.Errorf("updated notes did not persist: %+v", item)
	}
}

func TestMediaItemCRUDAndMultipleTypes(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	st := NewStore(p)
	bookType := library.MediaType("book")

	movie, err := st.AddMediaItem(library.MediaItem{
		ID:        "movie-1",
		Type:      library.TypeMovie,
		Title:     "The Matrix",
		Year:      1999,
		Monitored: true,
		Tags:      []string{"scifi"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if movie.AddedAt.IsZero() {
		t.Error("AddMediaItem should default AddedAt")
	}
	if movie.MinAvailability != "released" {
		t.Errorf("MinAvailability = %q, want released", movie.MinAvailability)
	}
	if movie.Folder == "" {
		t.Error("AddMediaItem should default Folder")
	}

	book, err := st.AddMediaItem(library.MediaItem{
		ID:        "movie-1",
		Type:      bookType,
		Title:     "Same ID, Different Type",
		Monitored: true,
	})
	if err != nil {
		t.Fatalf("same ID under another media type should be allowed: %v", err)
	}
	if book.Type != bookType {
		t.Errorf("book type = %q, want %q", book.Type, bookType)
	}

	if _, err := st.AddMediaItem(library.MediaItem{ID: "movie-1", Type: library.TypeMovie, Title: "Dup"}); err == nil {
		t.Error("duplicate ID for same type should be rejected")
	}

	movies := st.MediaItemsByType(library.TypeMovie)
	if len(movies) != 1 || movies[0].Title != "The Matrix" {
		t.Fatalf("movies = %+v, want only The Matrix", movies)
	}
	books := st.MediaItemsByType(bookType)
	if len(books) != 1 || books[0].ID != "movie-1" {
		t.Fatalf("books = %+v, want one book", books)
	}

	updated, err := st.UpdateMediaItem(library.TypeMovie, "movie-1", func(item *library.MediaItem) error {
		item.Monitored = false
		item.ExternalIDs = map[string]string{"imdb": "tt0133093"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Monitored || updated.ExternalIDs["imdb"] != "tt0133093" {
		t.Errorf("UpdateMediaItem result mismatch: %+v", updated)
	}
	// The other type's item with the same ID must be untouched.
	if got, ok := st.FindMediaItem(bookType, "movie-1"); !ok || !got.Monitored {
		t.Errorf("book item should be unaffected by movie update: %+v (exists=%v)", got, ok)
	}

	// Snapshot must deep-copy nested slices/maps.
	snap := st.Snapshot()
	for i := range snap.MediaItems {
		if snap.MediaItems[i].Type == library.TypeMovie {
			snap.MediaItems[i].ExternalIDs["imdb"] = "mutated"
		}
	}
	after, _ := st.FindMediaItem(library.TypeMovie, "movie-1")
	if after.ExternalIDs["imdb"] != "tt0133093" {
		t.Errorf("Snapshot mutation leaked into store: %q", after.ExternalIDs["imdb"])
	}

	if err := st.DeleteMediaItem(library.TypeMovie, "movie-1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.FindMediaItem(library.TypeMovie, "movie-1"); ok {
		t.Error("movie should be deleted")
	}
	if _, ok := st.FindMediaItem(bookType, "movie-1"); !ok {
		t.Error("book with same ID should survive movie deletion")
	}
	if _, err := st.UpdateMediaItem(library.TypeMovie, "movie-1", func(*library.MediaItem) error { return nil }); err == nil {
		t.Error("updating a missing item should fail")
	}
	if err := st.DeleteMediaItem(library.TypeMovie, "movie-1"); err == nil {
		t.Error("deleting a missing item should fail")
	}
}

func TestMediaServersAndRootFoldersPersistence(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	st := NewStore(p)

	// DefaultData must initialize both collections as non-nil empty slices.
	initial := st.Snapshot()
	if initial.MediaServers == nil {
		t.Fatal("MediaServers should be non-nil by default")
	}
	if initial.RootFolders == nil {
		t.Fatal("RootFolders should be non-nil by default")
	}

	if _, err := st.Mutate(func(d *Data) error {
		d.MediaServers = []MediaServerConfig{{
			ID:         "srv-1",
			Name:       "Home Jellyfin",
			Type:       "jellyfin",
			URL:        "https://jellyfin.example.example",
			APIKey:     "secret-token",
			SectionIDs: []string{"sec-movies", "sec-shows"},
			Enabled:    true,
		}}
		d.RootFolders = []RootFolder{{
			ID:        "rf-1",
			Path:      "/mnt/media/Books",
			Label:     "Books",
			MediaType: "book",
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Snapshot must deep-copy SectionIDs and RootFolders.
	snap := st.Snapshot()
	if len(snap.MediaServers) != 1 || len(snap.MediaServers[0].SectionIDs) != 2 {
		t.Fatalf("unexpected snapshot media servers: %+v", snap.MediaServers)
	}
	snap.MediaServers[0].SectionIDs[0] = "mutated"
	snap.RootFolders[0].Path = "/mutated"
	after := st.Snapshot()
	if after.MediaServers[0].SectionIDs[0] != "sec-movies" {
		t.Errorf("Snapshot leaked MediaServers.SectionIDs slice: %q", after.MediaServers[0].SectionIDs[0])
	}
	if after.RootFolders[0].Path != "/mnt/media/Books" {
		t.Errorf("Snapshot leaked RootFolders slice: %q", after.RootFolders[0].Path)
	}

	// Reload from disk to verify round-trip persistence.
	st2 := NewStore(p)
	got := st2.Snapshot()
	if len(got.MediaServers) != 1 {
		t.Fatalf("media servers after reload = %d, want 1", len(got.MediaServers))
	}
	srv := got.MediaServers[0]
	if srv.ID != "srv-1" || srv.Name != "Home Jellyfin" || srv.Type != "jellyfin" ||
		srv.URL != "https://jellyfin.example.example" || srv.APIKey != "secret-token" || !srv.Enabled {
		t.Errorf("MediaServerConfig did not round-trip: %+v", srv)
	}
	if len(srv.SectionIDs) != 2 || srv.SectionIDs[0] != "sec-movies" || srv.SectionIDs[1] != "sec-shows" {
		t.Errorf("SectionIDs did not round-trip: %+v", srv.SectionIDs)
	}
	if len(got.RootFolders) != 1 {
		t.Fatalf("root folders after reload = %d, want 1", len(got.RootFolders))
	}
	rf := got.RootFolders[0]
	if rf.ID != "rf-1" || rf.Path != "/mnt/media/Books" || rf.Label != "Books" || rf.MediaType != "book" {
		t.Errorf("RootFolder did not round-trip: %+v", rf)
	}

	// Loading legacy state without these fields should still yield non-nil slices.
	legacyPath := filepath.Join(t.TempDir(), "legacy.json")
	if err := os.WriteFile(legacyPath, []byte(`{"wanted_movies":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st3 := NewStore(legacyPath)
	legacySnap := st3.Snapshot()
	if legacySnap.MediaServers == nil || legacySnap.RootFolders == nil {
		t.Errorf("legacy load should initialize MediaServers/RootFolders as non-nil")
	}
}

func TestDefaultProfilesIncludeMovie1080p(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	st := NewStore(p)
	profile := st.FindProfile("movie-1080p")
	if profile == nil {
		t.Fatal("default movie-1080p profile missing")
	}
	if profile.Name != "Movies 1080p (BluRay / WEB-DL)" || profile.TargetQuality != "1080p" || profile.MinSeeders != 1 || profile.MinScore != 0 {
		t.Errorf("unexpected movie-1080p profile: %+v", profile)
	}

	// Existing custom profiles must not be overwritten on load.
	custom := `{"profiles":[{"id":"custom","name":"Custom","target_quality":"720p","min_seeders":2,"min_score":1}]}`
	if err := os.WriteFile(p, []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}
	st2 := NewStore(p)
	if got := st2.Snapshot().Profiles; len(got) != 1 || got[0].ID != "custom" {
		t.Errorf("existing profiles should be kept intact, got %+v", got)
	}
}

func TestCustomIndexersAndRollingBackups(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "state.json")
	st := NewStore(p)

	for i := 1; i <= 7; i++ {
		_, err := st.Mutate(func(d *Data) error {
			d.CustomIndexers = []CustomIndexer{{
				ID:         "priv-1",
				Name:       fmt.Sprintf("Private Tracker v%d", i),
				URL:        "https://tracker.example/api",
				APIKey:     "secret-key-xyz",
				Categories: []string{"movie", "2000"},
				Enabled:    true,
			}}
			return nil
		})
		if err != nil {
			t.Fatalf("mutate %d: %v", i, err)
		}
	}

	snap := st.Snapshot()
	if len(snap.CustomIndexers) != 1 || snap.CustomIndexers[0].APIKey != "secret-key-xyz" {
		t.Fatalf("unexpected custom indexers: %+v", snap.CustomIndexers)
	}
	snap.CustomIndexers[0].Categories[0] = "mutated"
	if st.Snapshot().CustomIndexers[0].Categories[0] != "movie" {
		t.Fatal("Snapshot leaked CustomIndexers.Categories slice")
	}

	st2 := NewStore(p)
	if got := st2.Snapshot().CustomIndexers; len(got) != 1 || got[0].Name != "Private Tracker v7" {
		t.Fatalf("reload custom indexers = %+v", got)
	}

	for i := 1; i <= 5; i++ {
		bak := fmt.Sprintf("%s.bak.%d", p, i)
		if info, err := os.Stat(bak); err != nil || info.Size() == 0 {
			t.Fatalf("expected rolling backup %s, err=%v", bak, err)
		}
	}
	if _, err := os.Stat(fmt.Sprintf("%s.bak.6", p)); !os.IsNotExist(err) {
		t.Fatalf("unexpected 6th backup file: %v", err)
	}
}
