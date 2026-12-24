package watchlist

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleYAML = `anime_feeds:
  - https://feeds.example.com/anime.rss
show_feeds:
  - https://feeds.example.com/shows.rss
anime:
  - Black Clover:
      begin: S02E11
      path: "/mnt/media/Anime/Black Clover/{% if series_id_type == 'ep' %}Season {{ series_season|pad(2) }}{% else %}Season 02{% endif %}"
  - Sakamoto Days
  - WIND BREAKER:
      monitored: false
      status: ended
shows:
  - "Dexter: Resurrection":
      alternate_name:
        - Dexter Resurrection
      begin: S02E06
      path: "/mnt/media/Shows/Dexter - Resurrection/Season {{ series_season|pad(2) }}"
`

func TestParseAndRoundTrip(t *testing.T) {
	wl, err := ParseYAML([]byte(sampleYAML), "/mnt/media")
	if err != nil {
		t.Fatalf("ParseYAML error: %v", err)
	}
	if len(wl.Anime) != 3 || len(wl.Shows) != 1 {
		t.Fatalf("unexpected counts: anime=%d shows=%d", len(wl.Anime), len(wl.Shows))
	}
	bc := wl.Anime[0]
	if bc.Folder != "Black Clover" || bc.ActiveSeason != 2 || bc.Begin != "S02E11" || !bc.Monitored {
		t.Fatalf("unexpected Black Clover parsed: %+v", bc)
	}
	wb := wl.Anime[2]
	if wb.Monitored || wb.Status != "ended" {
		t.Fatalf("expected WIND BREAKER unmonitored ended: %+v", wb)
	}
	dx := wl.Shows[0]
	if dx.Folder != "Dexter - Resurrection" || len(dx.AlternateNames) != 1 {
		t.Fatalf("unexpected Dexter parsed: %+v", dx)
	}

	out, err := MarshalYAML(wl, "/mnt/media")
	if err != nil {
		t.Fatalf("MarshalYAML error: %v", err)
	}
	wl2, err := ParseYAML(out, "/mnt/media")
	if err != nil {
		t.Fatalf("re-parse failed: %v", err)
	}
	if wl2.Anime[0].ActiveSeason != 2 || wl2.Anime[2].Monitored || wl2.Shows[0].Folder != "Dexter - Resurrection" {
		t.Fatalf("round-trip mismatch: %+v", wl2)
	}
}

func TestMutateRollsBackOnValidationFailure(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "watchlist.yml")
	if err := os.WriteFile(p, []byte(sampleYAML), 0o640); err != nil {
		t.Fatal(err)
	}
	store := NewStore(p, "/mnt/media", func(ctx context.Context, cand string) error {
		return errors.New("bad flexget config")
	}, nil)

	_, err := store.Mutate(context.Background(), func(wl *Watchlist) error {
		wl.Anime = append(wl.Anime, Series{Title: "Broken Show", Kind: KindAnime, Monitored: true})
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "bad flexget config") {
		t.Fatalf("expected validation error, got %v", err)
	}
	wlAfter, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(wlAfter.Anime) != 3 {
		t.Fatalf("expected rollback to keep 3 anime, got %d", len(wlAfter.Anime))
	}
}

func TestValidateTargetDirBlocksEscape(t *testing.T) {
	store := NewStore("/tmp/w.yml", "/mnt/media", nil, nil)
	if _, err := store.ValidateTargetDir("/mnt/media/Anime/Test/Season 01"); err != nil {
		t.Fatalf("valid path rejected: %v", err)
	}
	if _, err := store.ValidateTargetDir("/etc/passwd"); err == nil {
		t.Fatal("expected /etc/passwd to be rejected")
	}
	if _, err := store.ValidateTargetDir("/mnt/media/../../root"); err == nil {
		t.Fatal("expected traversal to be rejected")
	}
}

func TestSeriesSceneOffsetsRoundTrip(t *testing.T) {
	wl := Watchlist{
		Anime: []Series{{
			ID:                "anime-cour-test",
			Title:             "Cour Anime",
			Kind:              KindAnime,
			Monitored:         true,
			MonitorNewSeasons: true,
			Folder:            "Cour Anime",
			ActiveSeason:      2,
			SeasonOffset:      -1,
			EpisodeOffset:     12,
		}},
	}
	raw, err := MarshalYAML(wl, "/mnt/media")
	if err != nil {
		t.Fatalf("MarshalYAML: %v", err)
	}
	parsed, err := ParseYAML(raw, "/mnt/media")
	if err != nil {
		t.Fatalf("ParseYAML: %v", err)
	}
	if len(parsed.Anime) != 1 {
		t.Fatalf("expected 1 anime, got %d", len(parsed.Anime))
	}
	sr := parsed.Anime[0]
	if sr.SeasonOffset != -1 || sr.EpisodeOffset != 12 {
		t.Fatalf("offsets lost on round-trip: season=%d ep=%d", sr.SeasonOffset, sr.EpisodeOffset)
	}
	ss, se := sr.ApplySceneOffset(2, 3)
	if ss != 1 || se != 15 {
		t.Fatalf("ApplySceneOffset(2, 3) = (%d, %d), want (1, 15)", ss, se)
	}
	ss, se = sr.ApplySceneOffset(1, 1)
	if ss != 1 || se != 13 {
		t.Fatalf("ApplySceneOffset(1, 1) = (%d, %d), want (1, 13)", ss, se)
	}
}
