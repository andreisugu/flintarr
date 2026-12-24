package scanner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

type releaseCorpusCase struct {
	Filename         string `json:"filename"`
	DefaultSeason    int    `json:"default_season"`
	WantSeason       int    `json:"want_season"`
	WantEpisode      int    `json:"want_episode"`
	WantQuality      string `json:"want_quality"`
	WantOK           bool   `json:"want_ok"`
	WantSource       string `json:"want_source"`
	WantMetaQuality  string `json:"want_meta_quality"`
	WantProper       bool   `json:"want_proper"`
	WantQualityTitle string `json:"want_quality_title"`
}

type releaseCorpusFile struct {
	Cases []releaseCorpusCase `json:"cases"`
}

func loadReleaseCorpus(t testing.TB) []releaseCorpusCase {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "release_corpus.json"))
	if err != nil {
		t.Fatalf("read release_corpus.json: %v", err)
	}
	var cf releaseCorpusFile
	if err := json.Unmarshal(raw, &cf); err != nil {
		t.Fatalf("parse release_corpus.json: %v", err)
	}
	if len(cf.Cases) == 0 {
		t.Fatal("release_corpus.json has no cases")
	}
	return cf.Cases
}

func TestReleaseCorpus(t *testing.T) {
	cases := loadReleaseCorpus(t)
	if len(cases) < 35 {
		t.Fatalf("release corpus has %d cases, want at least 35", len(cases))
	}

	seen := make(map[string]bool, len(cases))
	for _, tc := range cases {
		if tc.Filename == "" {
			t.Fatal("corpus case has empty filename")
		}
		if seen[tc.Filename] {
			t.Errorf("duplicate corpus filename %q", tc.Filename)
		}
		seen[tc.Filename] = true
	}

	for _, tc := range cases {
		t.Run(tc.Filename, func(t *testing.T) {
			season, episode, quality, ok := ParseEpisodeFilename(tc.Filename, tc.DefaultSeason)
			if season != tc.WantSeason || episode != tc.WantEpisode || quality != tc.WantQuality || ok != tc.WantOK {
				t.Errorf("ParseEpisodeFilename(%q, %d) = (%d, %d, %q, %v), want (%d, %d, %q, %v)",
					tc.Filename, tc.DefaultSeason, season, episode, quality, ok,
					tc.WantSeason, tc.WantEpisode, tc.WantQuality, tc.WantOK)
			}

			source, metaQuality, proper := ParseReleaseMeta(tc.Filename)
			if source != tc.WantSource || metaQuality != tc.WantMetaQuality || proper != tc.WantProper {
				t.Errorf("ParseReleaseMeta(%q) = (%q, %q, %v), want (%q, %q, %v)",
					tc.Filename, source, metaQuality, proper,
					tc.WantSource, tc.WantMetaQuality, tc.WantProper)
			}

			title := FormatQualityTitle(source, metaQuality, proper)
			if title != tc.WantQualityTitle {
				t.Errorf("FormatQualityTitle(%q, %q, %v) = %q, want %q",
					source, metaQuality, proper, title, tc.WantQualityTitle)
			}
		})
	}
}

func FuzzParseEpisodeFilename(f *testing.F) {
	for _, tc := range loadReleaseCorpus(f) {
		f.Add(tc.Filename, tc.DefaultSeason)
	}
	f.Add("", 0)
	f.Add("[]", -1)
	f.Add("S01E01.mkv", 1)
	f.Fuzz(func(t *testing.T, filename string, defaultSeason int) {
		_, _, _, _ = ParseEpisodeFilename(filename, defaultSeason)
	})
}

func FuzzParseReleaseMeta(f *testing.F) {
	for _, tc := range loadReleaseCorpus(f) {
		f.Add(tc.Filename)
	}
	f.Add("")
	f.Add("[")
	f.Add("Show.S01E01.1080p.WEB-DL.mkv")
	f.Fuzz(func(t *testing.T, filename string) {
		source, quality, proper := ParseReleaseMeta(filename)
		_ = FormatQualityTitle(source, quality, proper)
	})
}
