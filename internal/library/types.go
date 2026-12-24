package library

import (
	"fmt"
	"path/filepath"

	"github.com/andreisugu/flintarr/internal/scanner"
)

func formatMovieFolder(title string, year int) string {
	if year > 0 {
		return fmt.Sprintf("%s (%d)", SanitizeName(title), year)
	}
	return SanitizeName(title)
}

func movieSpec() TypeSpec {
	return TypeSpec{
		Type:              TypeMovie,
		Label:             "Movies",
		Singular:          "Movie",
		SubDir:            "Movies",
		Extensions:        []string{".mkv", ".mp4", ".avi", ".webm", ".m4v", ".ts"},
		SidecarExtensions: []string{".srt", ".vtt", ".ass", ".ssa", ".nfo"},
		SupportsSubtitles: true,
		SupportsCalendar:  true,
		SupportsUpgrades:  true,
		DefaultProfileID:  "movie-1080p",
		DefaultQuality:    "1080p",
		FormatFolder:      formatMovieFolder,
		FormatFilename: func(item MediaItem, f DiskFile) string {
			ext := filepath.Ext(f.Filename)
			base := formatMovieFolder(item.Title, item.Year)
			qt := f.QualityTitle
			if qt == "" {
				qt = scanner.FormatQualityTitle(f.Source, f.Quality, f.Proper)
			}
			if qt != "" {
				return base + " " + qt + ext
			}
			return base + ext
		},
		FormatSearchQuery: func(item MediaItem) string {
			if item.Year > 0 {
				return fmt.Sprintf("%s %d", item.Title, item.Year)
			}
			return item.Title
		},
	}
}

func init() {
	Register(movieSpec())
}
