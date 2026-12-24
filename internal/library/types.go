package library

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/andreisugu/flintarr/internal/scanner"
)

func formatMovieFolder(title string, year int) string {
	if year > 0 {
		return fmt.Sprintf("%s (%d)", SanitizeName(title), year)
	}
	return SanitizeName(title)
}

func formatTitleYearFolder(title string, year int) string {
	return formatMovieFolder(title, year)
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

func bookSpec() TypeSpec {
	return TypeSpec{
		Type:              TypeBook,
		Label:             "Books",
		Singular:          "Book",
		SubDir:            "Books",
		Extensions:        []string{".epub", ".pdf", ".mobi", ".azw3", ".cbz", ".cbr", ".m4b"},
		SidecarExtensions: []string{".opf", ".jpg", ".jpeg", ".png", ".nfo"},
		SupportsSubtitles: false,
		SupportsCalendar:  false,
		SupportsUpgrades:  false,
		DefaultProfileID:  "",
		DefaultQuality:    "",
		FormatFolder:      formatTitleYearFolder,
		FormatFilename: func(item MediaItem, f DiskFile) string {
			ext := filepath.Ext(f.Filename)
			return formatTitleYearFolder(item.Title, item.Year) + ext
		},
		FormatSearchQuery: func(item MediaItem) string {
			if item.Year > 0 {
				return fmt.Sprintf("%s %d", item.Title, item.Year)
			}
			return item.Title
		},
	}
}

func comicSpec() TypeSpec {
	return TypeSpec{
		Type:              TypeComic,
		Label:             "Comics",
		Singular:          "Comic",
		SubDir:            "Comics",
		Extensions:        []string{".cbz", ".cbr", ".cb7", ".pdf", ".epub"},
		SidecarExtensions: []string{".xml", ".nfo", ".jpg", ".png"},
		SupportsSubtitles: false,
		SupportsCalendar:  false,
		SupportsUpgrades:  false,
		FormatFolder:      formatTitleYearFolder,
		FormatFilename: func(item MediaItem, f DiskFile) string {
			ext := filepath.Ext(f.Filename)
			stem := strings.TrimSuffix(f.Filename, ext)
			return SanitizeName(stem) + ext
		},
		FormatSearchQuery: func(item MediaItem) string {
			return item.Title
		},
	}
}

func musicSpec() TypeSpec {
	return TypeSpec{
		Type:              TypeMusic,
		Label:             "Music",
		Singular:          "Album",
		SubDir:            "Music",
		Extensions:        []string{".flac", ".mp3", ".m4a", ".opus", ".ogg", ".wav", ".alac"},
		SidecarExtensions: []string{".lrc", ".jpg", ".jpeg", ".png", ".cue", ".nfo"},
		SupportsSubtitles: false,
		SupportsCalendar:  false,
		SupportsUpgrades:  true,
		DefaultQuality:    "flac",
		FormatFolder:      formatTitleYearFolder,
		FormatFilename: func(item MediaItem, f DiskFile) string {
			ext := filepath.Ext(f.Filename)
			stem := strings.TrimSuffix(f.Filename, ext)
			return SanitizeName(stem) + ext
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
	Register(bookSpec())
	Register(comicSpec())
	Register(musicSpec())
}
