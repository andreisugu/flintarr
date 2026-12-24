package naming

import (
	"testing"

	"github.com/andreisugu/flintarr/internal/state"
)

func TestDefaultEpisodeNamingMatchesHistoricalFormat(t *testing.T) {
	cfg := state.DefaultNamingConfig()

	got := FormatEpisodePath(cfg, EpisodeInput{
		SeriesTitle:  "Frieren",
		Season:       1,
		Episode:      4,
		EpisodeTitle: "The Land Where Souls Rest",
		QualityTitle: "WEBDL-1080p",
		Ext:          ".mkv",
	})
	want := "Season 01/Frieren - S01E04 - The Land Where Souls Rest WEBDL-1080p.mkv"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	// Missing episode title collapses cleanly without dangling " - ".
	gotNoTitle := FormatEpisodePath(cfg, EpisodeInput{
		SeriesTitle:  "Frieren",
		Season:       1,
		Episode:      4,
		QualityTitle: "WEBDL-1080p",
		Ext:          ".mkv",
	})
	wantNoTitle := "Season 01/Frieren - S01E04 WEBDL-1080p.mkv"
	if gotNoTitle != wantNoTitle {
		t.Fatalf("no-title got %q, want %q", gotNoTitle, wantNoTitle)
	}
}

func TestCustomNamingTokensAndToggles(t *testing.T) {
	cfg := state.NamingConfig{
		UseSeasonFolders:    false,
		EpisodeFormat:       "{Series Title} S{Season:00}E{Episode:00} [{Quality Title}]",
		IncludeEpisodeTitle: false,
		IncludeQualityTitle: false,
		MovieFolderFormat:   "{Movie Title} ({Year})",
		MovieFileFormat:     "{Movie Title} ({Year}) [{Quality Title}]",
	}
	gotEp := FormatEpisodePath(cfg, EpisodeInput{
		SeriesTitle:  "My: Show?",
		Season:       2,
		Episode:      9,
		EpisodeTitle: "Ignored",
		QualityTitle: "Bluray-1080p",
		Ext:          ".mkv",
	})
	if gotEp != "My Show S02E09.mkv" {
		t.Fatalf("got %q, want %q", gotEp, "My Show S02E09.mkv")
	}

	gotMov := FormatMovieFilename(cfg, MovieInput{
		Title:        "Dune: Part Two",
		Year:         2024,
		QualityTitle: "WEBDL-2160p",
		Ext:          ".mkv",
	})
	if gotMov != "Dune Part Two (2024).mkv" {
		t.Fatalf("got %q, want %q", gotMov, "Dune Part Two (2024).mkv")
	}

	gotNoYear := FormatMovieFolder(cfg, "Spirited Away", 0)
	if gotNoYear != "Spirited Away" {
		t.Fatalf("got %q, want %q", gotNoYear, "Spirited Away")
	}
}

func TestPreview(t *testing.T) {
	p := Preview(state.DefaultNamingConfig())
	if p.EpisodePath == "" || p.MovieFolder == "" || p.MovieFile == "" {
		t.Fatalf("unexpected empty preview: %+v", p)
	}
}
