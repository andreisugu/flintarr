package watchlist

import (
	"strings"
	"testing"
)

func TestSonarrSeasonAndEpisodeMonitoring(t *testing.T) {
	sr := Series{
		Title:             "Dexter: Resurrection",
		Kind:              KindShows,
		Monitored:         true,
		MonitorNewSeasons: true,
		Begin:             "S02E06",
		Folder:            "Dexter - Resurrection",
		ActiveSeason:      1,
	}

	// Unmonitor Season 1
	sr.SetSeasonMonitored(1, false, "/mnt/media")
	if sr.IsSeasonMonitored(1) {
		t.Fatalf("expected season 1 unmonitored")
	}
	if !sr.IsSeasonMonitored(2) {
		t.Fatalf("expected season 2 monitored")
	}
	if !sr.IsEpisodeMonitored(2, 6) {
		t.Fatalf("expected S02E06 monitored")
	}
	if sr.IsEpisodeMonitored(2, 5) {
		t.Fatalf("expected S02E05 unmonitored while begin=S02E06")
	}

	// Monitoring a single episode inside unmonitored Season 1 turns Season 1 ON and unmonitors siblings
	sr.SetEpisodeMonitored(1, 3, true, []int{1, 2, 3, 4}, "/mnt/media")
	if !sr.IsSeasonMonitored(1) {
		t.Fatalf("expected season 1 monitored after enabling S01E03")
	}
	if sr.Begin != "" {
		t.Fatalf("expected conflicting begin watermark S02E06 to be cleared, got %q", sr.Begin)
	}
	if !sr.IsEpisodeMonitored(1, 3) || sr.IsEpisodeMonitored(1, 1) || sr.IsEpisodeMonitored(1, 4) {
		t.Fatalf("expected only S01E03 monitored in season 1, got unmon=%v", sr.UnmonitoredEpisodes)
	}

	// Unmonitoring the last monitored episode collapses Season 1 back to unmonitored
	sr.SetEpisodeMonitored(1, 3, false, []int{1, 2, 3, 4}, "/mnt/media")
	if sr.IsSeasonMonitored(1) {
		t.Fatalf("expected season 1 to collapse to unmonitored when all episodes unmonitored")
	}
	if len(sr.UnmonitoredEpisodes) != 0 {
		t.Fatalf("expected season 1 episode overrides cleaned up on collapse, got %v", sr.UnmonitoredEpisodes)
	}
}

func TestMonitorPresetsAndYAMLRoundTrip(t *testing.T) {
	eps := []EpisodeRef{
		{Season: 1, Number: 1, Aired: true, OnDisk: true},
		{Season: 1, Number: 2, Aired: true, OnDisk: true},
		{Season: 2, Number: 1, Aired: true, OnDisk: true},
		{Season: 2, Number: 2, Aired: true, OnDisk: false},
		{Season: 2, Number: 3, Aired: false, OnDisk: false},
	}

	sr := Series{Title: "Dexter: Resurrection", Kind: KindShows, Monitored: true, MonitorNewSeasons: true, Folder: "Dexter - Resurrection"}
	if err := sr.ApplyMonitorPreset("latest", []int{1, 2}, eps, "/mnt/media"); err != nil {
		t.Fatal(err)
	}
	if sr.IsSeasonMonitored(1) || !sr.IsSeasonMonitored(2) || !sr.IsSeasonMonitored(3) {
		t.Fatalf("latest preset failed: unmon=%v monNew=%v", sr.UnmonitoredSeasons, sr.MonitorNewSeasons)
	}

	if err := sr.ApplyMonitorPreset("future", []int{1, 2}, eps, "/mnt/media"); err != nil {
		t.Fatal(err)
	}
	if sr.IsSeasonMonitored(1) || sr.IsEpisodeMonitored(2, 1) || sr.IsEpisodeMonitored(2, 2) || !sr.IsEpisodeMonitored(2, 3) {
		t.Fatalf("future preset failed: unmonS=%v unmonE=%v", sr.UnmonitoredSeasons, sr.UnmonitoredEpisodes)
	}

	if err := sr.ApplyMonitorPreset("missing", []int{1, 2}, eps, "/mnt/media"); err != nil {
		t.Fatal(err)
	}
	if sr.IsSeasonMonitored(1) || sr.IsEpisodeMonitored(2, 1) || !sr.IsEpisodeMonitored(2, 2) || !sr.IsEpisodeMonitored(2, 3) {
		t.Fatalf("missing preset failed: unmonS=%v unmonE=%v", sr.UnmonitoredSeasons, sr.UnmonitoredEpisodes)
	}

	if err := sr.ApplyMonitorPreset("none", []int{1, 2}, eps, "/mnt/media"); err != nil {
		t.Fatal(err)
	}
	if sr.IsSeasonMonitored(1) || sr.IsSeasonMonitored(2) || sr.IsSeasonMonitored(3) {
		t.Fatalf("none preset should unmonitor existing and future seasons")
	}

	// Marshal and reload YAML
	raw, err := MarshalYAML(Watchlist{Shows: []Series{sr}}, "/mnt/media")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "monitor_new_seasons: false") || !strings.Contains(string(raw), "unmonitored_seasons:") {
		t.Fatalf("unexpected YAML:\n%s", string(raw))
	}
	parsed, err := ParseYAML(raw, "/mnt/media")
	if err != nil {
		t.Fatal(err)
	}
	got := parsed.Shows[0]
	if got.MonitorNewSeasons || got.IsSeasonMonitored(2) || got.IsSeasonMonitored(3) {
		t.Fatalf("round-trip lost monitoring state: %+v", got)
	}
}
