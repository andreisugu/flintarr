// Package naming renders user-configurable Sonarr/Radarr-style file and
// folder naming templates with strict path sanitization.
package naming

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/andreisugu/flintarr/internal/state"
)

var (
	reUnsafeChars  = regexp.MustCompile(`[\\/:*?"<>|]`)
	reMultiSpace   = regexp.MustCompile(`\s{2,}`)
	reEmptyParens  = regexp.MustCompile(`\(\s*\)`)
	reEmptyBrack   = regexp.MustCompile(`\[\s*\]`)
	reDanglingDash = regexp.MustCompile(`(?:\s*-\s*){2,}`)
)

// Sanitize strips filesystem-unsafe characters and collapses whitespace.
func Sanitize(s string) string {
	s = reUnsafeChars.ReplaceAllString(strings.TrimSpace(s), "")
	s = reMultiSpace.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// EpisodeInput holds values substituted into episode naming templates.
type EpisodeInput struct {
	SeriesTitle  string
	Season       int
	Episode      int
	EpisodeTitle string
	QualityTitle string
	Ext          string
}

// MovieInput holds values substituted into movie naming templates.
type MovieInput struct {
	Title        string
	Year         int
	QualityTitle string
	Ext          string
}

// PreviewResult shows live rendered examples for the Settings UI.
type PreviewResult struct {
	EpisodePath string `json:"episode_path"`
	MovieFolder string `json:"movie_folder"`
	MovieFile   string `json:"movie_file"`
}

// FormatEpisodePath renders the relative episode path (e.g.
// "Season 01/Frieren - S01E01 - The Journey's End WEBDL-1080p.mkv").
func FormatEpisodePath(cfg state.NamingConfig, in EpisodeInput) string {
	def := state.DefaultNamingConfig()
	epTmpl := strings.TrimSpace(cfg.EpisodeFormat)
	if epTmpl == "" {
		epTmpl = def.EpisodeFormat
	}
	epTitle := ""
	if cfg.IncludeEpisodeTitle {
		epTitle = Sanitize(in.EpisodeTitle)
		if len(epTitle) > 80 {
			epTitle = strings.TrimSpace(epTitle[:80])
		}
	}
	qTitle := ""
	if cfg.IncludeQualityTitle {
		qTitle = Sanitize(in.QualityTitle)
	}
	series := Sanitize(in.SeriesTitle)
	if series == "" {
		series = "Series"
	}

	if epTitle == "" {
		epTmpl = strings.ReplaceAll(epTmpl, " - {Episode Title}", "")
	}
	repl := strings.NewReplacer(
		"{Series Title}", series,
		"{Season:00}", fmt.Sprintf("%02d", in.Season),
		"{Season}", fmt.Sprintf("%d", in.Season),
		"{Episode:00}", fmt.Sprintf("%02d", in.Episode),
		"{Episode}", fmt.Sprintf("%d", in.Episode),
		"{Episode Title}", epTitle,
		"{Quality Title}", qTitle,
	)
	stem := cleanRenderedStem(repl.Replace(epTmpl))
	if stem == "" {
		stem = fmt.Sprintf("%s - S%02dE%02d", series, in.Season, in.Episode)
	}
	ext := strings.TrimSpace(in.Ext)
	filename := stem + ext

	if !cfg.UseSeasonFolders {
		return filename
	}
	seasonTmpl := strings.TrimSpace(cfg.SeasonFolderFormat)
	if seasonTmpl == "" {
		seasonTmpl = def.SeasonFolderFormat
	}
	sRepl := strings.NewReplacer(
		"{Season:00}", fmt.Sprintf("%02d", in.Season),
		"{Season}", fmt.Sprintf("%d", in.Season),
	)
	seasonDir := cleanRenderedStem(sRepl.Replace(seasonTmpl))
	if seasonDir == "" {
		seasonDir = fmt.Sprintf("Season %02d", in.Season)
	}
	return filepath.ToSlash(filepath.Join(seasonDir, filename))
}

// FormatMovieFolder renders a movie directory name.
func FormatMovieFolder(cfg state.NamingConfig, title string, year int) string {
	def := state.DefaultNamingConfig()
	tmpl := strings.TrimSpace(cfg.MovieFolderFormat)
	if tmpl == "" {
		tmpl = def.MovieFolderFormat
	}
	yearStr := ""
	if year > 0 {
		yearStr = fmt.Sprintf("%d", year)
	}
	cleanTitle := Sanitize(title)
	if cleanTitle == "" {
		cleanTitle = "Movie"
	}
	repl := strings.NewReplacer(
		"{Movie Title}", cleanTitle,
		"{Title}", cleanTitle,
		"{Year}", yearStr,
	)
	out := cleanRenderedStem(repl.Replace(tmpl))
	if out == "" {
		return cleanTitle
	}
	return out
}

// FormatMovieFilename renders a movie filename including extension.
func FormatMovieFilename(cfg state.NamingConfig, in MovieInput) string {
	def := state.DefaultNamingConfig()
	tmpl := strings.TrimSpace(cfg.MovieFileFormat)
	if tmpl == "" {
		tmpl = def.MovieFileFormat
	}
	yearStr := ""
	if in.Year > 0 {
		yearStr = fmt.Sprintf("%d", in.Year)
	}
	qTitle := ""
	if cfg.IncludeQualityTitle {
		qTitle = Sanitize(in.QualityTitle)
	}
	cleanTitle := Sanitize(in.Title)
	if cleanTitle == "" {
		cleanTitle = "Movie"
	}
	repl := strings.NewReplacer(
		"{Movie Title}", cleanTitle,
		"{Title}", cleanTitle,
		"{Year}", yearStr,
		"{Quality Title}", qTitle,
	)
	stem := cleanRenderedStem(repl.Replace(tmpl))
	if stem == "" {
		stem = cleanTitle
	}
	return stem + strings.TrimSpace(in.Ext)
}

// Preview generates live rendered sample filenames for the Settings UI.
func Preview(cfg state.NamingConfig) PreviewResult {
	return PreviewResult{
		EpisodePath: FormatEpisodePath(cfg, EpisodeInput{
			SeriesTitle:  "Frieren Beyond Journey's End",
			Season:       1,
			Episode:      1,
			EpisodeTitle: "The Journey's End",
			QualityTitle: "WEBDL-1080p",
			Ext:          ".mkv",
		}),
		MovieFolder: FormatMovieFolder(cfg, "Arrival", 2016),
		MovieFile: FormatMovieFilename(cfg, MovieInput{
			Title:        "Arrival",
			Year:         2016,
			QualityTitle: "Bluray-1080p",
			Ext:          ".mkv",
		}),
	}
}

func cleanRenderedStem(s string) string {
	s = reUnsafeChars.ReplaceAllString(s, "")
	s = reEmptyParens.ReplaceAllString(s, "")
	s = reEmptyBrack.ReplaceAllString(s, "")
	s = reDanglingDash.ReplaceAllString(s, " - ")
	s = reMultiSpace.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)
	s = strings.TrimRight(s, "- ")
	s = strings.TrimLeft(s, "- ")
	return strings.TrimSpace(s)
}
