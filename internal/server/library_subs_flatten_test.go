package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/andreisugu/flintarr/internal/library"
	"github.com/andreisugu/flintarr/internal/state"
	"github.com/andreisugu/flintarr/internal/storage"
	"github.com/andreisugu/flintarr/internal/transmission"
	"github.com/andreisugu/flintarr/internal/watchlist"
)

func newLocalFSSubsTestServer(t *testing.T, tx *fakeDownloader) (*Server, string, library.TypeSpec) {
	t.Helper()
	dir := t.TempDir()
	mediaRoot := filepath.Join(dir, "media")
	if err := os.MkdirAll(filepath.Join(mediaRoot, "Movies"), 0o755); err != nil {
		t.Fatalf("mkdir Movies: %v", err)
	}
	wlPath := filepath.Join(dir, "watchlist.yml")
	_ = os.WriteFile(wlPath, []byte("anime_feeds: []\nshow_feeds: []\nanime: []\nshows: []\n"), 0o600)
	st := state.NewStore(filepath.Join(dir, "state.json"))
	deps := Dependencies{
		Store:          watchlist.NewStore(wlPath, mediaRoot, nil, nil),
		StateStore:     st,
		MediaMountRoot: mediaRoot,
		Storage:        storage.NewLocalFS(mediaRoot, true),
	}
	if tx != nil {
		deps.Downloader = tx
	}
	spec, ok := library.GetSpec(library.TypeMovie)
	if !ok {
		t.Fatalf("movie spec missing")
	}
	return New(deps), mediaRoot, spec
}

type fakeDownloader struct {
	torrents []transmission.Torrent
}

func (f *fakeDownloader) Name() string                         { return "fake" }
func (f *fakeDownloader) Ping(context.Context) (string, error) { return "1.0", nil }
func (f *fakeDownloader) GetSpeedState(context.Context) (transmission.SpeedState, error) {
	return transmission.SpeedState{}, nil
}
func (f *fakeDownloader) SetAltSpeed(context.Context, bool) error { return nil }
func (f *fakeDownloader) List(context.Context) ([]transmission.Torrent, error) {
	return f.torrents, nil
}
func (f *fakeDownloader) Get(context.Context, int) (*transmission.Torrent, error) { return nil, nil }
func (f *fakeDownloader) Add(context.Context, string, string, bool) (transmission.AddResult, error) {
	return transmission.AddResult{}, nil
}
func (f *fakeDownloader) AddTorrentBytes(context.Context, string, []byte, string, bool) (transmission.AddResult, error) {
	return transmission.AddResult{}, nil
}
func (f *fakeDownloader) Action(context.Context, int, string) error { return nil }

func TestMovieFlattenPreservesNestedSubsDirAndPrunesJunk(t *testing.T) {
	srv, mediaRoot, spec := newLocalFSSubsTestServer(t, nil)

	movieDir := filepath.Join(mediaRoot, "Movies", "Captain America - Civil War (2016)")
	relDir := filepath.Join(movieDir, "Captain America Civil War (2016) [1080p] [WEBRip] [5.1]")
	subsDir := filepath.Join(relDir, "Subs")
	if err := os.MkdirAll(subsDir, 0o755); err != nil {
		t.Fatalf("mkdir subs: %v", err)
	}
	writeFile := func(p, content string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	writeFile(filepath.Join(relDir, "Captain.America.Civil.War.2016.1080p.WEBRip.mp4"), "video")
	writeFile(filepath.Join(relDir, "Captain.America.Civil.War.2016.1080p.WEBRip.en.srt"), "root-en")
	writeFile(filepath.Join(relDir, "README.txt"), "junk")
	writeFile(filepath.Join(relDir, "cover.jpg"), "junk-img")
	writeFile(filepath.Join(subsDir, "English.eng.srt"), "en")
	writeFile(filepath.Join(subsDir, "English [SDH].eng.srt"), "en-sdh")
	writeFile(filepath.Join(subsDir, "Spanish.spa.srt"), "es")

	item := library.MediaItem{
		ID:     "movie-captain-america-civil-war-2016",
		Type:   library.TypeMovie,
		Title:  "Captain America - Civil War",
		Year:   2016,
		Folder: "Captain America - Civil War (2016)",
	}
	plan := srv.buildLibraryRenamePlan(context.Background(), spec, item)
	renamed, skipped, errs := srv.executeLibraryRenamePlan(context.Background(), spec, plan)
	if len(errs) > 0 || skipped != 0 || renamed < 3 {
		t.Fatalf("unexpected execute result: renamed=%d skipped=%d errs=%v plan=%+v", renamed, skipped, errs, plan)
	}

	// Verify movie, root sidecar, and ALL 3 Subs/*.srt files are preserved at the top level.
	for _, want := range []string{
		filepath.Join(movieDir, "Captain America - Civil War (2016) WEBRip-1080p.mp4"),
		filepath.Join(movieDir, "Captain America - Civil War (2016) WEBRip-1080p.en.srt"),
		filepath.Join(movieDir, "Subs", "English.eng.srt"),
		filepath.Join(movieDir, "Subs", "English [SDH].eng.srt"),
		filepath.Join(movieDir, "Subs", "Spanish.spa.srt"),
	} {
		if _, err := os.Stat(want); err != nil {
			t.Fatalf("expected preserved file %s: %v", want, err)
		}
	}

	// Verify leftover junk release folder was cleaned up.
	if _, err := os.Stat(relDir); !os.IsNotExist(err) {
		t.Fatalf("expected leftover junk release folder to be pruned, stat err=%v", err)
	}
}

func TestMovieFlattenLiftsLeftoverSubsAfterVideoAlreadyMoved(t *testing.T) {
	srv, mediaRoot, spec := newLocalFSSubsTestServer(t, nil)

	movieDir := filepath.Join(mediaRoot, "Movies", "Arrival (2016)")
	relDir := filepath.Join(movieDir, "Arrival.2016.1080p.WEBRip")
	subsDir := filepath.Join(relDir, "Subtitles")
	if err := os.MkdirAll(subsDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// Video already flattened in movieDir; leftover Subtitles/ + junk remain in relDir.
	_ = os.WriteFile(filepath.Join(movieDir, "Arrival (2016) WEBRip-1080p.mkv"), []byte("vid"), 0o644)
	_ = os.WriteFile(filepath.Join(subsDir, "French.fre.srt"), []byte("fr"), 0o644)
	_ = os.WriteFile(filepath.Join(subsDir, "German.ger.ass"), []byte("de"), 0o644)
	_ = os.WriteFile(filepath.Join(relDir, "notes.txt"), []byte("junk"), 0o644)

	item := library.MediaItem{
		ID:     "movie-arrival-2016",
		Type:   library.TypeMovie,
		Title:  "Arrival",
		Year:   2016,
		Folder: "Arrival (2016)",
	}
	plan := srv.buildLibraryRenamePlan(context.Background(), spec, item)
	renamed, _, errs := srv.executeLibraryRenamePlan(context.Background(), spec, plan)
	if len(errs) > 0 || renamed != 1 {
		t.Fatalf("expected 1 directory move, got renamed=%d errs=%v plan=%+v", renamed, errs, plan)
	}
	for _, want := range []string{
		filepath.Join(movieDir, "Subs", "French.fre.srt"),
		filepath.Join(movieDir, "Subs", "German.ger.ass"),
	} {
		if _, err := os.Stat(want); err != nil {
			t.Fatalf("expected lifted subtitle %s: %v", want, err)
		}
	}
	if _, err := os.Stat(relDir); !os.IsNotExist(err) {
		t.Fatalf("expected leftover release folder pruned, stat err=%v", err)
	}
}

func TestMovieFlattenMergesIntoExistingSubsDir(t *testing.T) {
	srv, mediaRoot, spec := newLocalFSSubsTestServer(t, nil)

	movieDir := filepath.Join(mediaRoot, "Movies", "Dune (2021)")
	relDir := filepath.Join(movieDir, "Dune.2021.1080p.WEBRip")
	if err := os.MkdirAll(filepath.Join(movieDir, "Subs"), 0o755); err != nil {
		t.Fatalf("mkdir existing Subs: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(relDir, "Subs"), 0o755); err != nil {
		t.Fatalf("mkdir nested Subs: %v", err)
	}
	_ = os.WriteFile(filepath.Join(movieDir, "Dune (2021) WEBRip-1080p.mkv"), []byte("vid"), 0o644)
	_ = os.WriteFile(filepath.Join(movieDir, "Subs", "English.eng.srt"), []byte("existing"), 0o644)
	_ = os.WriteFile(filepath.Join(relDir, "Subs", "Romanian.ron.srt"), []byte("ro"), 0o644)

	item := library.MediaItem{
		ID:     "movie-dune-2021",
		Type:   library.TypeMovie,
		Title:  "Dune",
		Year:   2021,
		Folder: "Dune (2021)",
	}
	plan := srv.buildLibraryRenamePlan(context.Background(), spec, item)
	renamed, _, errs := srv.executeLibraryRenamePlan(context.Background(), spec, plan)
	if len(errs) > 0 || renamed != 1 {
		t.Fatalf("expected 1 merged subtitle move, got renamed=%d errs=%v", renamed, errs)
	}
	if _, err := os.Stat(filepath.Join(movieDir, "Subs", "Romanian.ron.srt")); err != nil {
		t.Fatalf("expected merged Romanian.ron.srt: %v", err)
	}
	if raw, _ := os.ReadFile(filepath.Join(movieDir, "Subs", "English.eng.srt")); string(raw) != "existing" {
		t.Fatalf("existing English.eng.srt should not be overwritten, got %q", string(raw))
	}
}

func TestMovieFlattenNeverPrunesSeedingReleaseSubs(t *testing.T) {
	tx := &fakeDownloader{
		torrents: []transmission.Torrent{
			{ID: 1, Name: "Seeding.Movie.2024.1080p", Status: 6, DownloadDir: "/media/Movies/Seeding Movie (2024)"},
		},
	}
	srv, mediaRoot, spec := newLocalFSSubsTestServer(t, tx)
	movieDir := filepath.Join(mediaRoot, "Movies", "Seeding Movie (2024)")
	relDir := filepath.Join(movieDir, "Seeding.Movie.2024.1080p")
	if err := os.MkdirAll(filepath.Join(relDir, "Subs"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	_ = os.WriteFile(filepath.Join(relDir, "Seeding.Movie.2024.1080p.mkv"), []byte("vid"), 0o644)
	_ = os.WriteFile(filepath.Join(relDir, "Subs", "English.eng.srt"), []byte("en"), 0o644)

	item := library.MediaItem{
		ID:     "movie-seeding-movie-2024",
		Type:   library.TypeMovie,
		Title:  "Seeding Movie",
		Year:   2024,
		Folder: "Seeding Movie (2024)",
	}
	plan := srv.buildLibraryRenamePlan(context.Background(), spec, item)
	_, _, errs := srv.executeLibraryRenamePlan(context.Background(), spec, plan)
	if len(errs) > 0 {
		t.Fatalf("unexpected errs: %v", errs)
	}
	// Original seeding Subs file MUST remain intact!
	if _, err := os.Stat(filepath.Join(relDir, "Subs", "English.eng.srt")); err != nil {
		t.Fatalf("seeding release Subs file was unexpectedly removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(movieDir, "Subs", "English.eng.srt")); err != nil {
		t.Fatalf("expected hardlinked Subs file in movieDir/Subs: %v", err)
	}
}
