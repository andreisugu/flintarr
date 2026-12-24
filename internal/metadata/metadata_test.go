package metadata

import (
	"strings"
	"testing"
	"time"

	"github.com/andreisugu/flintarr/internal/watchlist"
)

func TestCollectAliasesFiltersNonLatinAndDuplicates(t *testing.T) {
	got := collectAliases(
		"Frieren: Beyond Journey's End",
		"Sousou no Frieren",
		"Frieren: Beyond Journey's End",
		[]string{"葬送のフリーレン", "Frieren", "sousou no frieren"},
	)
	if len(got) != 2 || got[0] != "Sousou no Frieren" || got[1] != "Frieren" {
		t.Fatalf("unexpected aliases: %#v", got)
	}
}

func TestBuildICSIncludesMonitoredEpisodesInWindow(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	wl := watchlist.Watchlist{
		Anime: []watchlist.Series{
			{ID: "anime-black-clover", Title: "Black Clover", Kind: watchlist.KindAnime, Monitored: true},
			{ID: "anime-wind-breaker", Title: "WIND BREAKER", Kind: watchlist.KindAnime, Monitored: false},
		},
	}
	meta := map[string]*SeriesMeta{
		"anime-black-clover": {
			Episodes: []Episode{
				{Season: 2, Number: 11, Title: "Next Battle", AirTime: "2026-12-13T09:00:00Z", Runtime: 24},
				{Season: 1, Number: 1, Title: "Too Old", AirTime: "2020-01-01T09:00:00Z", Runtime: 24},
			},
		},
		"anime-wind-breaker": {
			Episodes: []Episode{
				{Season: 1, Number: 1, Title: "Paused", AirTime: "2026-12-10T09:00:00Z", Runtime: 24},
			},
		},
	}
	ics := BuildICS(wl, meta, now)
	if !strings.Contains(ics, "SUMMARY:Black Clover S02E11 - Next Battle") {
		t.Fatalf("missing expected event in ICS:\n%s", ics)
	}
	if strings.Contains(ics, "Too Old") || strings.Contains(ics, "Paused") {
		t.Fatalf("ICS leaked out-of-window or unmonitored event:\n%s", ics)
	}
}
