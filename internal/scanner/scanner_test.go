package scanner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseEpisodeFilename(t *testing.T) {
	cases := []struct {
		name      string
		defSeason int
		wantS     int
		wantE     int
		wantQ     string
		wantOK    bool
	}{
		{"Black Clover - S02E10 - Slash of the Unchosen WEBDL-1080p.mkv", 2, 2, 10, "1080p", true},
		{"[FansubA] Sample Anime 2nd Season - 11 [1080p CR WEBRip HEVC AAC][F7342F48].mkv", 2, 2, 11, "1080p", true},
		{"[SubGroup] Hotel Inhumans S2 - 10 (1080p) [7B9C4C61].mkv", 2, 2, 10, "1080p", true},
		{"[SubGroup] Sample Show - 09 (1080p) [12345678].mkv", 1, 1, 9, "1080p", true},
		{"Dexter.Resurrection.S02E06.720p.WEB.H264-GROUP.mkv", 2, 2, 6, "720p", true},
		{"President Curtis - S01E10 - Timber WEBDL-1080p.mkv", 1, 1, 10, "1080p", true},
	}
	for _, tc := range cases {
		s, e, q, ok := ParseEpisodeFilename(tc.name, tc.defSeason)
		if ok != tc.wantOK || s != tc.wantS || e != tc.wantE || q != tc.wantQ {
			t.Errorf("%q => got (S%02dE%02d q=%q ok=%v), want (S%02dE%02d q=%q ok=%v)",
				tc.name, s, e, q, ok, tc.wantS, tc.wantE, tc.wantQ, tc.wantOK)
		}
	}
}

func TestIsMounted(t *testing.T) {
	cases := []struct {
		name string
		dirs []string
		want bool
	}{
		{"anime only", []string{"Anime"}, true},
		{"shows only", []string{"Shows"}, true},
		{"movies only", []string{"Movies"}, true},
		{"all libraries", []string{"Anime", "Shows", "Movies"}, true},
		{"empty dir", nil, false},
		{"unrelated subdir", []string{"Downloads"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for _, d := range tc.dirs {
				if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
					t.Fatalf("mkdir %s: %v", d, err)
				}
			}
			if got := IsMounted(root); got != tc.want {
				t.Fatalf("IsMounted(%q with %v) = %v, want %v", root, tc.dirs, got, tc.want)
			}
		})
	}

	t.Run("missing root", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "not-mounted")
		if IsMounted(missing) {
			t.Fatalf("IsMounted(%q) = true, want false", missing)
		}
	})

	t.Run("library name is a file", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "Anime"), []byte("not a dir"), 0o644); err != nil {
			t.Fatalf("write file: %v", err)
		}
		if IsMounted(root) {
			t.Fatalf("IsMounted(%q) = true, want false for a file named Anime", root)
		}
		if err := os.MkdirAll(filepath.Join(root, "Movies"), 0o755); err != nil {
			t.Fatalf("mkdir Movies: %v", err)
		}
		if !IsMounted(root) {
			t.Fatalf("IsMounted(%q) = false, want true when Movies is a directory", root)
		}
	})
}

func TestParseReleaseMeta(t *testing.T) {
	cases := []struct {
		name       string
		filename   string
		wantSource string
		wantQual   string
		wantProper bool
	}{
		{
			"Fansub web-dl with CR",
			"[FansubA] Sample Anime 2nd Season - 11 [1080p CR WEB-DL AVC AAC][MultiSub][D8044FE7].mkv",
			"WEBDL", "1080p", false,
		},
		{
			"SubGroup WEBDL",
			"[SubGroup] Dark Summoner - 11 (1080p) [0CCE8474].mkv",
			"WEBDL", "1080p", false,
		},
		{
			"WEBRip",
			"[Onalrie] Tokyo Revengers Santen Sensou Hen - S01E11 [1080p WEBRip AV1].mkv",
			"WEBRip", "1080p", false,
		},
		{
			"Bluray",
			"Fairy Tail - S01E01 - The Fairy Tail Bluray-1080p.mkv",
			"Bluray", "1080p", false,
		},
		{
			"HDTV Proper",
			"Show - S01E01 - Pilot HDTV-1080p Proper.mkv",
			"HDTV", "1080p", true,
		},
		{
			"bare WEB token",
			"[Ironclad] Dark Summoner - S01E10 [WEB.1080p.AV1].mkv",
			"WEBDL", "1080p", false,
		},
		{
			"no release metadata",
			"Episode 01.mkv",
			"", "", false,
		},
		{
			"BDRip 2160p REPACK",
			"Movie.Name.2024.2160p.BDRip.x265-REPACK.mkv",
			"Bluray", "2160p", true,
		},
		{
			"platform plus WEB",
			"[Group] Show - 01 (720p AMZN WEB H264).mkv",
			"WEBDL", "720p", false,
		},
		{
			"DVD",
			"Old.Show.S01E01.DVDRip.480p.avi",
			"DVD", "480p", false,
		},
		{
			"plain webdl lower",
			"Show S01E02 1080p webdl.mkv",
			"WEBDL", "1080p", false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source, quality, proper := ParseReleaseMeta(tc.filename)
			if source != tc.wantSource || quality != tc.wantQual || proper != tc.wantProper {
				t.Fatalf("ParseReleaseMeta(%q) = (%q, %q, %v), want (%q, %q, %v)",
					tc.filename, source, quality, proper, tc.wantSource, tc.wantQual, tc.wantProper)
			}
		})
	}
}

func TestFormatQualityTitle(t *testing.T) {
	cases := []struct {
		source  string
		quality string
		proper  bool
		want    string
	}{
		{"WEBDL", "1080p", false, "WEBDL-1080p"},
		{"Bluray", "1080p", false, "Bluray-1080p"},
		{"WEBRip", "1080p", false, "WEBRip-1080p"},
		{"HDTV", "1080p", true, "HDTV-1080p Proper"},
		{"DVD", "480p", false, "DVD"},
		{"DVD", "", false, "DVD"},
		{"DVD", "1080p", false, "DVD-1080p"},
		{"", "720p", false, "720p"},
		{"Bluray", "", true, "Bluray Proper"},
		{"", "", true, ""},
		{"", "", false, ""},
		{"WEBDL", "1080p", true, "WEBDL-1080p Proper"},
	}
	for _, tc := range cases {
		if got := FormatQualityTitle(tc.source, tc.quality, tc.proper); got != tc.want {
			t.Errorf("FormatQualityTitle(%q, %q, %v) = %q, want %q",
				tc.source, tc.quality, tc.proper, got, tc.want)
		}
	}
}

func TestReleaseTitleFormattingFromFilenames(t *testing.T) {
	cases := []struct {
		filename string
		want     string
	}{
		{
			"[FansubA] Sample Anime 2nd Season - 11 [1080p CR WEB-DL AVC AAC][MultiSub][D8044FE7].mkv",
			"WEBDL-1080p",
		},
		{
			"[SubGroup] Dark Summoner - 11 (1080p) [0CCE8474].mkv",
			"WEBDL-1080p",
		},
		{
			"[Onalrie] Tokyo Revengers Santen Sensou Hen - S01E11 [1080p WEBRip AV1].mkv",
			"WEBRip-1080p",
		},
		{
			"Fairy Tail - S01E01 - The Fairy Tail Bluray-1080p.mkv",
			"Bluray-1080p",
		},
		{
			"Show - S01E01 - Pilot HDTV-1080p Proper.mkv",
			"HDTV-1080p Proper",
		},
		{
			"[Ironclad] Dark Summoner - S01E10 [WEB.1080p.AV1].mkv",
			"WEBDL-1080p",
		},
		{
			"Episode 01.mkv",
			"",
		},
	}
	for _, tc := range cases {
		source, quality, proper := ParseReleaseMeta(tc.filename)
		if got := FormatQualityTitle(source, quality, proper); got != tc.want {
			t.Errorf("FormatQualityTitle from %q = %q, want %q", tc.filename, got, tc.want)
		}
	}
}

func TestScanSeriesPopulatesSourceAndProper(t *testing.T) {
	root := t.TempDir()
	seriesDir := filepath.Join(root, "Anime", "Test Show")
	if err := os.MkdirAll(seriesDir, 0o755); err != nil {
		t.Fatalf("mkdir series: %v", err)
	}
	files := []string{
		"Test Show - S01E01 - Pilot HDTV-1080p Proper.mkv",
		"Test Show - S01E02 - Next WEB-DL-1080p.mkv",
	}
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(seriesDir, name), []byte("video"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	info := ScanSeries(root, "Anime", "Test Show")
	if len(info.Files) != 2 {
		t.Fatalf("ScanSeries returned %d files, want 2", len(info.Files))
	}
	if info.Files[0].Source != "HDTV" || !info.Files[0].Proper {
		t.Errorf("episode 1 meta = (source=%q proper=%v), want (HDTV, true)",
			info.Files[0].Source, info.Files[0].Proper)
	}
	if info.Files[1].Source != "WEBDL" || info.Files[1].Proper {
		t.Errorf("episode 2 meta = (source=%q proper=%v), want (WEBDL, false)",
			info.Files[1].Source, info.Files[1].Proper)
	}

	raw, err := json.Marshal(info.Files[0])
	if err != nil {
		t.Fatalf("marshal EpisodeFile: %v", err)
	}
	for _, want := range []string{`"source":"HDTV"`, `"proper":true`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("EpisodeFile JSON %s missing %s", raw, want)
		}
	}
	raw, err = json.Marshal(info.Files[1])
	if err != nil {
		t.Fatalf("marshal EpisodeFile: %v", err)
	}
	if strings.Contains(string(raw), `"proper"`) {
		t.Errorf("EpisodeFile JSON %s should omit false proper", raw)
	}
}

func TestScanMoviesPopulatesReleaseMeta(t *testing.T) {
	root := t.TempDir()
	movieDir := filepath.Join(root, "Movies", "Blade Runner 2049 (2017)")
	if err := os.MkdirAll(movieDir, 0o755); err != nil {
		t.Fatalf("mkdir movie folder: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(movieDir, "Blade Runner 2049 (2017) Bluray-1080p Proper.mkv"),
		[]byte("video"),
		0o644,
	); err != nil {
		t.Fatalf("write movie file: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(root, "Movies", "Dune.2021.WEBDL-2160p.mkv"),
		[]byte("video-top"),
		0o644,
	); err != nil {
		t.Fatalf("write top-level movie file: %v", err)
	}

	movies := ScanMovies(root)
	if len(movies) != 2 {
		t.Fatalf("ScanMovies returned %d files, want 2: %+v", len(movies), movies)
	}

	byName := map[string]MovieFile{}
	for _, m := range movies {
		byName[m.Filename] = m
	}

	br := byName["Blade Runner 2049 (2017) Bluray-1080p Proper.mkv"]
	if br.Source != "Bluray" || br.Quality != "1080p" || !br.Proper {
		t.Errorf("folder movie meta = (source=%q quality=%q proper=%v), want (Bluray, 1080p, true)",
			br.Source, br.Quality, br.Proper)
	}
	if br.QualityTitle != "Bluray-1080p Proper" {
		t.Errorf("folder movie QualityTitle = %q, want %q", br.QualityTitle, "Bluray-1080p Proper")
	}

	dune := byName["Dune.2021.WEBDL-2160p.mkv"]
	if dune.Source != "WEBDL" || dune.Quality != "2160p" || dune.Proper {
		t.Errorf("top-level movie meta = (source=%q quality=%q proper=%v), want (WEBDL, 2160p, false)",
			dune.Source, dune.Quality, dune.Proper)
	}
	if dune.QualityTitle != "WEBDL-2160p" {
		t.Errorf("top-level movie QualityTitle = %q, want %q", dune.QualityTitle, "WEBDL-2160p")
	}

	raw, err := json.Marshal(br)
	if err != nil {
		t.Fatalf("marshal MovieFile: %v", err)
	}
	for _, want := range []string{`"source":"Bluray"`, `"proper":true`, `"quality_title":"Bluray-1080p Proper"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("MovieFile JSON %s missing %s", raw, want)
		}
	}

	raw, err = json.Marshal(dune)
	if err != nil {
		t.Fatalf("marshal MovieFile: %v", err)
	}
	if strings.Contains(string(raw), `"proper"`) {
		t.Errorf("MovieFile JSON %s should omit false proper", raw)
	}
}
