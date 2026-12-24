package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/andreisugu/flintarr/internal/library"
	"github.com/andreisugu/flintarr/internal/metadata"
	"github.com/andreisugu/flintarr/internal/state"
	"github.com/andreisugu/flintarr/internal/storage"
	"github.com/andreisugu/flintarr/internal/transmission"
	"github.com/andreisugu/flintarr/internal/watchlist"
)

func TestLocalFS_HardlinkOrganizeWhileSeedingAndCleanupAfterStop(t *testing.T) {
	tmp := t.TempDir()
	mediaRoot := filepath.Join(tmp, "media")
	movieDir := filepath.Join(mediaRoot, "Movies", "Dune (2021)")
	releaseDir := filepath.Join(movieDir, "Dune.2021.1080p.BluRay.x265-GRP")
	if err := os.MkdirAll(releaseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	srcVideo := filepath.Join(releaseDir, "Dune.2021.1080p.BluRay.x265-GRP.mkv")
	if err := os.WriteFile(srcVideo, []byte("dune-video-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(releaseDir, "README.txt"), []byte("nfo"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Fake Transmission RPC server that reports the torrent seeding first, then stopped.
	var seedingFlag atomic.Int32
	seedingFlag.Store(6) // 6 = seeding
	txSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status := int(seedingFlag.Load())
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"result": "success",
			"arguments": map[string]any{
				"torrents": []map[string]any{
					{
						"id":          1,
						"name":        "Dune.2021.1080p.BluRay.x265-GRP",
						"status":      status,
						"percentDone": 1.0,
						"downloadDir": "/downloads/Movies/Dune (2021)",
					},
				},
			},
		})
	}))
	defer txSrv.Close()

	// Extract host & port from txSrv.URL (http://127.0.0.1:PORT)
	var txHost string
	var txPort int
	if _, err := os.Stat(srcVideo); err != nil {
		t.Fatal(err)
	}
	u := txSrv.Listener.Addr().String()
	host, portStr, _ := splitHostPortSafe(u)
	txHost = host
	txPort = portStr

	wlPath := filepath.Join(tmp, "watchlist.yml")
	_ = os.WriteFile(wlPath, []byte("anime: []\nshows: []\n"), 0o644)
	wlStore := watchlist.NewStore(wlPath, "/downloads", nil, nil)
	stStore := state.NewStore(filepath.Join(tmp, "state.json"))
	_, _ = stStore.Mutate(func(d *state.Data) error {
		d.AutoOrganizeCompleted = true
		return nil
	})
	item, err := stStore.AddMediaItem(library.MediaItem{
		ID:        library.Slug(library.TypeMovie, "Dune", 2021),
		Type:      library.TypeMovie,
		Title:     "Dune",
		Year:      2021,
		Folder:    "Dune (2021)",
		Monitored: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	pm := storage.ParsePathMap("/downloads=" + mediaRoot)
	localFS := storage.NewLocalFSWithSources(mediaRoot, true, pm.LocalRoots()...)
	srv := New(Dependencies{
		Store:          wlStore,
		StateStore:     stStore,
		Meta:           metadata.NewManager(filepath.Join(tmp, "cache.json"), mediaRoot),
		Storage:        localFS,
		PathMapper:     pm,
		Transmission:   transmission.New(txHost, txPort, "", ""),
		MediaMountRoot: mediaRoot,
		APIKey:         "test-api-key",
	})

	ctx := context.Background()
	spec, _ := library.GetSpec(library.TypeMovie)

	// Phase 1: Torrent is actively seeding — should hardlink into clean path,
	// leave srcVideo + releaseDir untouched (no cleanup of active torrent dir).
	plan1 := srv.buildLibraryRenamePlan(ctx, spec, item)
	if len(plan1) != 1 || !plan1[0].Seeding {
		t.Fatalf("expected 1 seeding rename candidate, got %+v", plan1)
	}
	renamed, skipped, errs := srv.executeLibraryRenamePlan(ctx, spec, plan1)
	if renamed != 1 || skipped != 0 || len(errs) != 0 {
		t.Fatalf("phase 1 execute = renamed:%d skipped:%d errs:%v", renamed, skipped, errs)
	}
	dstVideo := filepath.Join(movieDir, "Dune (2021) Bluray-1080p.mkv")
	srcInfo, err := os.Stat(srcVideo)
	if err != nil {
		t.Fatalf("seeding source missing after hardlink organize: %v", err)
	}
	dstInfo, err := os.Stat(dstVideo)
	if err != nil {
		t.Fatalf("organized hardlink missing: %v", err)
	}
	if !os.SameFile(srcInfo, dstInfo) {
		t.Fatalf("expected hardlink (same inode) between seeding source and organized target")
	}
	if _, err := os.Stat(releaseDir); err != nil {
		t.Fatalf("active seeding releaseDir was wrongly pruned: %v", err)
	}

	// Phase 2: Re-running while still seeding must be idempotent (0 candidates, 0 errors).
	plan2 := srv.buildLibraryRenamePlan(ctx, spec, item)
	if len(plan2) != 0 {
		t.Fatalf("expected idempotent 0 candidates while already hardlinked & seeding, got %+v", plan2)
	}

	// Phase 3: Torrent stops seeding — organize should finalize the hardlink
	// (remove redundant source link) and prune the now-empty junk release folder.
	seedingFlag.Store(0) // 0 = stopped
	plan3 := srv.buildLibraryRenamePlan(ctx, spec, item)
	if len(plan3) != 1 || plan3[0].Seeding {
		t.Fatalf("expected 1 non-seeding candidate after stop, got %+v", plan3)
	}
	renamed, skipped, errs = srv.executeLibraryRenamePlan(ctx, spec, plan3)
	if renamed != 1 || skipped != 0 || len(errs) != 0 {
		t.Fatalf("phase 3 execute = renamed:%d skipped:%d errs:%v", renamed, skipped, errs)
	}
	if _, err := os.Stat(dstVideo); err != nil {
		t.Fatalf("final destination missing after stop: %v", err)
	}
	if _, err := os.Stat(releaseDir); !os.IsNotExist(err) {
		t.Fatalf("expected leftover releaseDir to be pruned after seeding stopped, got %v", err)
	}
}

func TestLocalFS_DeleteFilesUnlinksLibraryCopyLeavesDownloadSeedIntact(t *testing.T) {
	tmp := t.TempDir()
	downloadsDir := filepath.Join(tmp, "downloads")
	mediaRoot := filepath.Join(tmp, "media")
	if err := os.MkdirAll(downloadsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	seedFile := filepath.Join(downloadsDir, "Arrival.2016.1080p.mkv")
	if err := os.WriteFile(seedFile, []byte("arrival-seed-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	localFS := storage.NewLocalFSWithSources(mediaRoot, true, downloadsDir)
	if err := localFS.LinkOrMove(context.Background(), seedFile, "/Movies/Arrival (2016)/Arrival (2016) Bluray-1080p.mkv"); err != nil {
		t.Fatalf("LinkOrMove: %v", err)
	}

	wlPath := filepath.Join(tmp, "watchlist.yml")
	_ = os.WriteFile(wlPath, []byte("anime: []\nshows: []\n"), 0o644)
	stStore := state.NewStore(filepath.Join(tmp, "state.json"))
	item, err := stStore.AddMediaItem(library.MediaItem{
		ID:        library.Slug(library.TypeMovie, "Arrival", 2016),
		Type:      library.TypeMovie,
		Title:     "Arrival",
		Year:      2016,
		Folder:    "Arrival (2016)",
		Monitored: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Dependencies{
		Store:          watchlist.NewStore(wlPath, mediaRoot, nil, nil),
		StateStore:     stStore,
		Meta:           metadata.NewManager(filepath.Join(tmp, "cache.json"), mediaRoot),
		Storage:        localFS,
		MediaMountRoot: mediaRoot,
		APIKey:         "test-key",
	})

	if err := srv.deleteMediaFolderViaDAV(context.Background(), "Movies", item.Folder); err != nil {
		t.Fatalf("deleteMediaFolderViaDAV: %v", err)
	}
	// Media library folder is gone...
	if _, err := os.Stat(filepath.Join(mediaRoot, "Movies", "Arrival (2016)")); !os.IsNotExist(err) {
		t.Fatalf("expected library folder deleted, got %v", err)
	}
	// ...but the hardlinked torrent seed in downloads/ is completely intact!
	got, err := os.ReadFile(seedFile)
	if err != nil || string(got) != "arrival-seed-bytes" {
		t.Fatalf("download seed corrupted or deleted: %q, %v", got, err)
	}
}

func splitHostPortSafe(addr string) (string, int, error) {
	for i := len(addr) - 1; i >= 0; i-- {
		if addr[i] == ':' {
			port := 0
			for _, c := range addr[i+1:] {
				if c >= '0' && c <= '9' {
					port = port*10 + int(c-'0')
				}
			}
			return addr[:i], port, nil
		}
	}
	return addr, 0, nil
}
