package library

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"
)

func writeTestFile(t *testing.T, path string, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestDefaultRegistryAndCustomType(t *testing.T) {
	movie, ok := GetSpec(TypeMovie)
	if !ok {
		t.Fatal("GetSpec(movie) returned not found")
	}
	if movie.Label != "Movies" || movie.SubDir != "Movies" || movie.DefaultQuality != "1080p" {
		t.Fatalf("unexpected movie spec: %+v", movie)
	}
	if movie.FormatFolder == nil || movie.FormatFilename == nil || movie.FormatSearchQuery == nil {
		t.Fatal("movie spec formatters must be non-nil")
	}
	if got := DefaultRegistry(); got == nil {
		t.Fatal("DefaultRegistry() returned nil")
	}

	bookType := MediaType("book")
	bookSpec := TypeSpec{
		Type:              bookType,
		Label:             "Books",
		Singular:          "Book",
		SubDir:            "Books",
		Extensions:        []string{".epub", ".pdf"},
		SidecarExtensions: []string{".nfo"},
		SupportsSubtitles: false,
		DefaultProfileID:  "book-any",
		DefaultQuality:    "720p",
		FormatFolder: func(title string, year int) string {
			if year > 0 {
				return SanitizeName(title) + " (" + Slug(bookType, title, year) + ")"
			}
			return SanitizeName(title)
		},
		FormatFilename: func(item MediaItem, f DiskFile) string {
			return SanitizeName(item.Title) + " - " + f.QualityTitle + filepath.Ext(f.Filename)
		},
		FormatSearchQuery: func(item MediaItem) string {
			return "book:" + item.Title
		},
	}
	Register(bookSpec)

	got, ok := GetSpec(bookType)
	if !ok || got.Label != "Books" || !reflect.DeepEqual(got.Extensions, []string{".epub", ".pdf"}) {
		t.Fatalf("GetSpec(book) = (%+v, %v), want registered book spec", got, ok)
	}
	if got.FormatSearchQuery(MediaItem{Title: "Dune"}) != "book:Dune" {
		t.Fatalf("custom FormatSearchQuery failed")
	}

	all := AllSpecs()
	var types []string
	for _, s := range all {
		types = append(types, string(s.Type))
	}
	if !sort.StringsAreSorted(types) {
		t.Fatalf("AllSpecs not sorted: %v", types)
	}
	var foundBook, foundMovie bool
	for _, s := range all {
		if s.Type == bookType {
			foundBook = true
		}
		if s.Type == TypeMovie {
			foundMovie = true
		}
	}
	if !foundBook || !foundMovie {
		t.Fatalf("AllSpecs missing registered types: %v", types)
	}

	root := t.TempDir()
	bookPath := filepath.Join(root, "Books", "Dune (1965)", "Dune - 720p.epub")
	writeTestFile(t, bookPath, "epub")
	index := ScanTypeDir(root, bookSpec)
	files := index[NormalizeTitle("Dune (1965)")]
	if len(files) != 1 || files[0].Filename != "Dune - 720p.epub" {
		t.Fatalf("custom type ScanTypeDir = %+v", index)
	}
	item := MediaItem{Type: bookType, Title: "Dune", Year: 1965, Folder: "Dune (1965)"}
	filenames := bookSpec.FormatFilename(item, DiskFile{Filename: "Dune - 720p.epub", QualityTitle: "720p"})
	if filenames != "Dune - 720p.epub" {
		t.Fatalf("custom FormatFilename = %q", filenames)
	}

	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	if !IsAvailable(MediaItem{Type: bookType, MinAvailability: "released", ReleaseDate: "2020-01-01"}, now) {
		t.Fatal("book released item should be available")
	}
	if !IsCutoffUnmet("1080p", []DiskFile{{Quality: "720p"}}) {
		t.Fatal("book 720p file should report cutoff unmet for 1080p target")
	}
}

func TestSanitizeName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"  Blade Runner 2049: The Final Cut  ", "Blade Runner 2049 - The Final Cut"},
		{`Bad/Name\With*?"<>|Chars`, "BadNameWithChars"},
		{"../etc/passwd", "etcpasswd"},
		{"   ", "Unknown"},
		{"", "Unknown"},
		{"Multiple   Spaces", "Multiple Spaces"},
	}
	for _, tc := range cases {
		if got := SanitizeName(tc.in); got != tc.want {
			t.Errorf("SanitizeName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseFolderTitleYear(t *testing.T) {
	cases := []struct {
		in        string
		wantTitle string
		wantYear  int
	}{
		{"Blade Runner 2049 (2017)", "Blade Runner 2049", 2017},
		{"Dune", "Dune", 0},
		{"Dune (2021)", "Dune", 2021},
		{"  Heat (1995)  ", "Heat", 1995},
		{"2001: A Space Odyssey (1968)", "2001: A Space Odyssey", 1968},
		{"No Country for Old Men", "No Country for Old Men", 0},
	}
	for _, tc := range cases {
		title, year := ParseFolderTitleYear(tc.in)
		if title != tc.wantTitle || year != tc.wantYear {
			t.Errorf("ParseFolderTitleYear(%q) = (%q, %d), want (%q, %d)",
				tc.in, title, year, tc.wantTitle, tc.wantYear)
		}
	}
}

func TestNormalizeTitle(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"Blade Runner 2049 (2017)", "bladerunner2049"},
		{"Blade Runner 2049", "bladerunner2049"},
		{"Dune (2021)", "dune"},
		{"dune", "dune"},
		{"The Matrix: Reloaded!", "thematrixreloaded"},
		{"Amélie", "amélie"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := NormalizeTitle(tc.in); got != tc.want {
			t.Errorf("NormalizeTitle(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if NormalizeTitle("Dune (2021)") != NormalizeTitle("Dune") {
		t.Fatal("NormalizeTitle should strip trailing (YYYY)")
	}
}

func TestSlug(t *testing.T) {
	cases := []struct {
		typ   MediaType
		title string
		year  int
		want  string
	}{
		{TypeMovie, "Blade Runner 2049", 2017, "movie-blade-runner-2049-2017"},
		{TypeMovie, "Dune", 2021, "movie-dune-2021"},
		{TypeMovie, "Dune", 0, "movie-dune"},
		{TypeMovie, "  Wall·E  ", 2008, "movie-wall-e-2008"},
		{TypeMovie, "!!!", 0, "movie-untitled"},
		{MediaType("book"), "The Left Hand of Darkness", 1969, "book-the-left-hand-of-darkness-1969"},
	}
	for _, tc := range cases {
		if got := Slug(tc.typ, tc.title, tc.year); got != tc.want {
			t.Errorf("Slug(%q, %q, %d) = %q, want %q", tc.typ, tc.title, tc.year, got, tc.want)
		}
	}
}

func TestMovieFormatFilename(t *testing.T) {
	spec, ok := GetSpec(TypeMovie)
	if !ok {
		t.Fatal("movie spec not registered")
	}
	cases := []struct {
		name string
		item MediaItem
		file DiskFile
		want string
	}{
		{
			"source and resolution",
			MediaItem{Title: "Blade Runner 2049", Year: 2017},
			DiskFile{Filename: "Blade.Runner.2049.2017.1080p.Bluray.x264.mkv", Source: "Bluray", Quality: "1080p"},
			"Blade Runner 2049 (2017) Bluray-1080p.mkv",
		},
		{
			"proper release",
			MediaItem{Title: "Dune", Year: 2021},
			DiskFile{Filename: "Dune.2021.2160p.WEBDL.Proper.mkv", Source: "WEBDL", Quality: "2160p", Proper: true},
			"Dune (2021) WEBDL-2160p Proper.mkv",
		},
		{
			"precomputed quality title",
			MediaItem{Title: "Dune", Year: 2021},
			DiskFile{Filename: "Dune.2021.1080p.WEBRip.mkv", QualityTitle: "WEBRip-1080p"},
			"Dune (2021) WEBRip-1080p.mkv",
		},
		{
			"no quality metadata",
			MediaItem{Title: "Dune", Year: 2021},
			DiskFile{Filename: "Dune.mkv"},
			"Dune (2021).mkv",
		},
		{
			"no year",
			MediaItem{Title: "Untitled Film"},
			DiskFile{Filename: "Untitled.Film.mkv", Source: "WEBDL", Quality: "720p"},
			"Untitled Film WEBDL-720p.mkv",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := spec.FormatFilename(tc.item, tc.file); got != tc.want {
				t.Fatalf("FormatFilename() = %q, want %q", got, tc.want)
			}
		})
	}
	if got := spec.FormatSearchQuery(MediaItem{Title: "Dune", Year: 2021}); got != "Dune 2021" {
		t.Errorf("FormatSearchQuery with year = %q, want %q", got, "Dune 2021")
	}
	if got := spec.FormatSearchQuery(MediaItem{Title: "Dune"}); got != "Dune" {
		t.Errorf("FormatSearchQuery without year = %q, want %q", got, "Dune")
	}
}

func TestIsAvailable(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		item MediaItem
		want bool
	}{
		{
			"announced future",
			MediaItem{MinAvailability: "announced", ReleaseDate: "2099-01-01"},
			true,
		},
		{
			"in cinemas before window",
			MediaItem{MinAvailability: "in_cinemas", ReleaseDate: "2026-07-01"},
			false,
		},
		{
			"in cinemas within 14 days",
			MediaItem{MinAvailability: "in_cinemas", ReleaseDate: "2026-06-25"},
			true,
		},
		{
			"in cinemas no date",
			MediaItem{MinAvailability: "in_cinemas"},
			true,
		},
		{
			"released past date",
			MediaItem{MinAvailability: "released", ReleaseDate: "2026-06-01"},
			true,
		},
		{
			"released on date",
			MediaItem{MinAvailability: "released", ReleaseDate: "2026-06-15"},
			true,
		},
		{
			"released future date",
			MediaItem{MinAvailability: "released", ReleaseDate: "2026-07-01", Year: 2026},
			false,
		},
		{
			"default empty treated as released future",
			MediaItem{ReleaseDate: "2026-07-01", Year: 2026},
			false,
		},
		{
			"released past year fallback",
			MediaItem{MinAvailability: "released", ReleaseDate: "2026-07-01", Year: 2020},
			true,
		},
		{
			"released empty date",
			MediaItem{MinAvailability: "released"},
			true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsAvailable(tc.item, now); got != tc.want {
				t.Fatalf("IsAvailable(%+v, now) = %v, want %v", tc.item, got, tc.want)
			}
		})
	}
}

func TestQualityRank(t *testing.T) {
	cases := map[string]int{
		"2160p": 4,
		"4K":    4,
		"1080p": 3,
		"720p":  2,
		"480p":  1,
		"":      0,
		"other": 0,
	}
	for q, want := range cases {
		if got := QualityRank(q); got != want {
			t.Errorf("QualityRank(%q) = %d, want %d", q, got, want)
		}
	}
}

func TestIsCutoffUnmet(t *testing.T) {
	cases := []struct {
		name   string
		target string
		files  []DiskFile
		want   bool
	}{
		{"720p below 1080p", "1080p", []DiskFile{{Quality: "720p"}}, true},
		{"1080p meets 1080p", "1080p", []DiskFile{{Quality: "1080p"}}, false},
		{"2160p exceeds 1080p", "1080p", []DiskFile{{Quality: "2160p"}}, false},
		{"unlabeled file", "1080p", []DiskFile{{}}, false},
		{"no files", "1080p", nil, false},
		{"unknown target", "unknown", []DiskFile{{Quality: "720p"}}, false},
		{"mixed includes target", "1080p", []DiskFile{{Quality: "720p"}, {Quality: "1080p"}}, false},
		{"mixed unknown and low", "1080p", []DiskFile{{}, {Quality: "720p"}}, true},
		{"480p below 720p", "720p", []DiskFile{{Quality: "480p"}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsCutoffUnmet(tc.target, tc.files); got != tc.want {
				t.Fatalf("IsCutoffUnmet(%q, %+v) = %v, want %v", tc.target, tc.files, got, tc.want)
			}
		})
	}
}

func TestScanTypeDirFolderAndSidecars(t *testing.T) {
	root := t.TempDir()
	spec, ok := GetSpec(TypeMovie)
	if !ok {
		t.Fatal("movie spec not registered")
	}

	movieDir := filepath.Join(root, "Movies", "Blade Runner 2049 (2017)")
	mediaRel := "Blade Runner 2049 (2017)/Blade Runner 2049 (2017) Bluray-1080p.mkv"
	mediaPath := filepath.Join(movieDir, "Blade Runner 2049 (2017) Bluray-1080p.mkv")
	writeTestFile(t, mediaPath, "video-bytes")
	writeTestFile(t, filepath.Join(movieDir, "Blade Runner 2049 (2017) Bluray-1080p.en.srt"), "subs")
	writeTestFile(t, filepath.Join(movieDir, "Blade Runner 2049 (2017) Bluray-1080p.nfo"), "nfo")
	writeTestFile(t, filepath.Join(movieDir, "Blade Runner 2049 (2017) Bluray-1080p2.srt"), "not-a-sidecar")
	writeTestFile(t, filepath.Join(movieDir, "Unrelated.srt"), "unrelated")

	writeTestFile(t, filepath.Join(root, "Movies", "Dune.mkv"), "dune-video")

	index := ScanTypeDir(root, spec)
	files := index[NormalizeTitle("Blade Runner 2049 (2017)")]
	if len(files) != 1 {
		t.Fatalf("Blade Runner files = %+v, want 1", files)
	}
	f := files[0]
	if f.Filename != "Blade Runner 2049 (2017) Bluray-1080p.mkv" {
		t.Errorf("Filename = %q", f.Filename)
	}
	if f.RelPath != mediaRel {
		t.Errorf("RelPath = %q, want %q", f.RelPath, mediaRel)
	}
	if f.Size != int64(len("video-bytes")) {
		t.Errorf("Size = %d, want %d", f.Size, len("video-bytes"))
	}
	if f.Source != "Bluray" || f.Quality != "1080p" || f.Proper {
		t.Errorf("metadata = (source=%q quality=%q proper=%v)", f.Source, f.Quality, f.Proper)
	}
	if f.QualityTitle != "Bluray-1080p" {
		t.Errorf("QualityTitle = %q, want %q", f.QualityTitle, "Bluray-1080p")
	}
	wantSidecars := []string{
		"Blade Runner 2049 (2017)/Blade Runner 2049 (2017) Bluray-1080p.en.srt",
		"Blade Runner 2049 (2017)/Blade Runner 2049 (2017) Bluray-1080p.nfo",
	}
	if !reflect.DeepEqual(f.Sidecars, wantSidecars) {
		t.Errorf("Sidecars = %v, want %v", f.Sidecars, wantSidecars)
	}

	top := index["dune"]
	if len(top) != 1 {
		t.Fatalf("top-level Dune files = %+v, want 1", top)
	}
	if top[0].RelPath != "Dune.mkv" || top[0].QualityTitle != "" {
		t.Errorf("top-level Dune = %+v", top[0])
	}
}

func TestScanItemFilesFolderFirstAndFallback(t *testing.T) {
	root := t.TempDir()
	spec, ok := GetSpec(TypeMovie)
	if !ok {
		t.Fatal("movie spec not registered")
	}

	writeTestFile(t, filepath.Join(root, "Movies", "Custom Folder", "Custom.mkv"), "custom")
	writeTestFile(t, filepath.Join(root, "Movies", "Dune (2021)", "Dune (2021) WEBDL-2160p Proper.mkv"), "dune")

	byFolder := ScanItemFiles(root, spec, MediaItem{
		Type:   TypeMovie,
		Title:  "Unrelated Title",
		Folder: "Custom Folder",
	})
	if len(byFolder) != 1 || byFolder[0].RelPath != "Custom Folder/Custom.mkv" {
		t.Fatalf("ScanItemFiles exact folder = %+v", byFolder)
	}

	byTitle := ScanItemFiles(root, spec, MediaItem{
		Type:  TypeMovie,
		Title: "Dune",
		Year:  2021,
	})
	if len(byTitle) != 1 {
		t.Fatalf("ScanItemFiles normalized fallback = %+v", byTitle)
	}
	if byTitle[0].Source != "WEBDL" || byTitle[0].Quality != "2160p" || !byTitle[0].Proper {
		t.Errorf("Dune metadata = %+v", byTitle[0])
	}
	if byTitle[0].QualityTitle != "WEBDL-2160p Proper" {
		t.Errorf("Dune QualityTitle = %q", byTitle[0].QualityTitle)
	}

	if got := ScanItemFiles(root, spec, MediaItem{
		Type:   TypeMovie,
		Title:  "Nope",
		Folder: "../escape",
	}); len(got) != 0 {
		t.Fatalf("ScanItemFiles traversal = %+v, want empty", got)
	}
}
