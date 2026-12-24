package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/andreisugu/flintarr/internal/library"
	"github.com/andreisugu/flintarr/internal/scanner"
	"github.com/andreisugu/flintarr/internal/state"
	"github.com/andreisugu/flintarr/internal/webdav"
)

func TestFlattenNestedMovieReleaseAndCleanupJunk(t *testing.T) {
	dir := t.TempDir()
	mediaRoot := filepath.Join(dir, "media")
	relDirName := "The.Avengers.2012.1080p.BluRay.DDP5.1.x265.10bit-GRP"
	nestedDir := filepath.Join(mediaRoot, "Movies", "The Avengers (2012)", relDirName)
	sampleDir := filepath.Join(nestedDir, "Sample")
	if err := os.MkdirAll(sampleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	videoFile := "The.Avengers.2012.1080p.BluRay.DDP5.1.x265.10bit-GRP.mkv"
	if err := os.WriteFile(filepath.Join(nestedDir, videoFile), []byte("real-movie-payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sampleDir, "sample.mkv"), []byte("tiny"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, junk := range []string{"README.txt", "release-notes.txt", "source.txt"} {
		if err := os.WriteFile(filepath.Join(nestedDir, junk), []byte("junk"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Verify scanner.ScanMovies descends 1 level and skips Sample/
	scanned := scanner.ScanMovies(mediaRoot)
	if len(scanned) != 1 || scanned[0].Filename != videoFile {
		t.Fatalf("ScanMovies = %+v, want single %s", scanned, videoFile)
	}

	var mu sync.Mutex
	var calls []string
	davSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path+" -> "+r.Header.Get("Destination"))
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer davSrv.Close()

	st := state.NewStore(filepath.Join(dir, "state.json"))
	item, err := st.AddMediaItem(library.MediaItem{
		ID:        "movie-the-avengers-2012",
		Type:      library.TypeMovie,
		Title:     "The Avengers",
		Year:      2012,
		Folder:    "The Avengers (2012)",
		Monitored: true,
		Quality:   "1080p",
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Dependencies{
		StateStore:     st,
		WebDAV:         webdav.New(davSrv.URL, "", "", "/media/"),
		MediaMountRoot: mediaRoot,
	})

	spec, _ := library.GetSpec(library.TypeMovie)
	plan := srv.buildLibraryRenamePlan(context.Background(), spec, item)
	if len(plan) != 1 {
		t.Fatalf("expected 1 rename candidate (skipping Sample/), got %+v", plan)
	}
	if plan[0].NewRelPath != "The Avengers (2012)/The Avengers (2012) Bluray-1080p.mkv" {
		t.Fatalf("unexpected flattened target: %q", plan[0].NewRelPath)
	}

	renamed, skipped, errs := srv.executeLibraryRenamePlan(context.Background(), spec, plan)
	if renamed != 1 || skipped != 0 || len(errs) != 0 {
		t.Fatalf("executeLibraryRenamePlan => renamed=%d skipped=%d errs=%v", renamed, skipped, errs)
	}

	mu.Lock()
	joined := strings.Join(calls, "\n")
	mu.Unlock()
	if !strings.Contains(joined, "MOVE /media/Movies/The Avengers (2012)/"+relDirName+"/"+videoFile) {
		t.Fatalf("expected WebDAV MOVE of nested video, got:\n%s", joined)
	}
	if !strings.Contains(joined, "DELETE /media/Movies/The Avengers (2012)/"+relDirName) {
		t.Fatalf("expected WebDAV DELETE of leftover junk release folder, got:\n%s", joined)
	}
}

func TestFlattenKeepsSubdirWhenUnmovedSubtitleRemains(t *testing.T) {
	dir := t.TempDir()
	mediaRoot := filepath.Join(dir, "media")
	relDirName := "Movie.2020.1080p.WEB-DL-GRP"
	nestedDir := filepath.Join(mediaRoot, "Movies", "Movie (2020)", relDirName)
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nestedDir, "Movie.2020.1080p.WEB-DL-GRP.mkv"), []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Loose subtitle file whose move fails -> must prevent folder pruning so it is never lost.
	if err := os.WriteFile(filepath.Join(nestedDir, "English.srt"), []byte("1\n00:00:01,000 --> 00:00:02,000\nHi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var deleted bool
	davSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			mu.Lock()
			deleted = true
			mu.Unlock()
		}
		if r.Method == "MOVE" && strings.HasSuffix(r.URL.Path, "/English.srt") {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer davSrv.Close()

	st := state.NewStore(filepath.Join(dir, "state.json"))
	item, _ := st.AddMediaItem(library.MediaItem{
		ID:        "movie-movie-2020",
		Type:      library.TypeMovie,
		Title:     "Movie",
		Year:      2020,
		Folder:    "Movie (2020)",
		Monitored: true,
	})
	srv := New(Dependencies{
		StateStore:     st,
		WebDAV:         webdav.New(davSrv.URL, "", "", "/media/"),
		MediaMountRoot: mediaRoot,
	})
	spec, _ := library.GetSpec(library.TypeMovie)
	plan := srv.buildLibraryRenamePlan(context.Background(), spec, item)
	renamed, _, errs := srv.executeLibraryRenamePlan(context.Background(), spec, plan)
	if renamed != 1 || len(errs) != 1 {
		t.Fatalf("unexpected rename result: renamed=%d errs=%v", renamed, errs)
	}
	mu.Lock()
	wasDeleted := deleted
	mu.Unlock()
	if wasDeleted {
		t.Fatalf("expected release subfolder NOT to be deleted while unmoved English.srt remains")
	}
}
