package scanner

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type DiskStats struct {
	Mounted    bool   `json:"mounted"`
	TotalBytes uint64 `json:"total_bytes"`
	FreeBytes  uint64 `json:"free_bytes"`
	UsedPct    int    `json:"used_pct"`
}

type EpisodeFile struct {
	Season    int       `json:"season"`
	Episode   int       `json:"episode"`
	Filename  string    `json:"filename"`
	RelPath   string    `json:"rel_path"`
	Size      int64     `json:"size"`
	Quality   string    `json:"quality,omitempty"`
	Source    string    `json:"source,omitempty"`
	Proper    bool      `json:"proper,omitempty"`
	Subtitles []string  `json:"subtitles,omitempty"`
	ModTime   time.Time `json:"mod_time"`
}

type SeriesDiskInfo struct {
	FolderExists  bool          `json:"folder_exists"`
	SeasonsOnDisk []int         `json:"seasons_on_disk"`
	Files         []EpisodeFile `json:"files"`
	TotalBytes    int64         `json:"total_bytes"`
}

type MovieFile struct {
	Title        string    `json:"title"`
	Filename     string    `json:"filename"`
	RelPath      string    `json:"rel_path"`
	Size         int64     `json:"size"`
	Quality      string    `json:"quality,omitempty"`
	Source       string    `json:"source,omitempty"`
	Proper       bool      `json:"proper,omitempty"`
	QualityTitle string    `json:"quality_title,omitempty"`
	ModTime      time.Time `json:"mod_time"`
}

var (
	videoExts = map[string]bool{
		".mkv": true, ".mp4": true, ".avi": true, ".webm": true, ".m4v": true, ".ts": true,
	}
	subExts = map[string]bool{
		".srt": true, ".vtt": true, ".ass": true, ".ssa": true, ".sub": true,
	}
	reSeasonDir    = regexp.MustCompile(`(?i)^Season\s+0?(\d+)$`)
	reSxxExx       = regexp.MustCompile(`(?i)\bS0?(\d{1,2})E0?(\d{1,3})\b`)
	reSeasonDashEp = regexp.MustCompile(`(?i)\b(?:Season|S)\s*0?(\d{1,2})\s*-\s*0?(\d{1,3})(?:v\d+)?\b`)
	reOrdSeasonEp  = regexp.MustCompile(`(?i)\b(\d+)(?:nd|rd|th)\s+Season\s*-\s*0?(\d{1,3})(?:v\d+)?\b`)
	reDashEp       = regexp.MustCompile(`\s-\s0?(\d{1,3})(?:v\d+)?(?:\s|\[|\(|$)`)
	reBracketHex   = regexp.MustCompile(`\[[0-9A-Fa-f]{8}\]`)
	reQuality      = regexp.MustCompile(`(?i)\b(2160p|1080p|720p|480p)\b`)
	reSourceBluray = regexp.MustCompile(`(?i)\b(blu[- .]?ray|bdrip|bdremux|brrip)\b`)
	reSourceWEBRip = regexp.MustCompile(`(?i)\bweb[- .]?rip\b`)
	reSourceWEBDL  = regexp.MustCompile(`(?i)\b(web[- .]?dl|webdl)\b`)
	reSourceSite   = regexp.MustCompile(`(?i)\b(CR|HIDIVE|DSNP|AMZN|NF|ATVP|HULU|B[- ]?Global|Bilibili)\s+WEB\b`)
	reAnimeWEBDL   = regexp.MustCompile(`(?i)^\[[^\[\]]{2,24}\]\s+.+\((?:480|720|1080|2160)p\)\s*\[[0-9A-Fa-f]{8}\]`)
	reSourceWEB    = regexp.MustCompile(`(?i)\bweb\b`)
	reSourceHDTV   = regexp.MustCompile(`(?i)\bhdtv\b`)
	reSourceDVD    = regexp.MustCompile(`(?i)\bdvd(?:rip)?\b`)
	reProper       = regexp.MustCompile(`(?i)\b(proper|repack)\b`)
)

// mediaTopDirs are the top-level libraries Flintarr manages; any one of them
// being present means the media volume is mounted.
var mediaTopDirs = []string{"Anime", "Shows", "Movies"}

// IsMounted reports whether mediaMountRoot exists and holds at least one of the
// Anime/Shows/Movies libraries, so installs without e.g. an Anime folder work.
func IsMounted(mediaMountRoot string) bool {
	if st, err := os.Stat(mediaMountRoot); err != nil || !st.IsDir() {
		return false
	}
	for _, name := range mediaTopDirs {
		if st, err := os.Stat(filepath.Join(mediaMountRoot, name)); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

// ParseReleaseMeta extracts Sonarr-style release source, resolution quality,
// and proper/repack flags from a release filename.
func ParseReleaseMeta(filename string) (source, quality string, proper bool) {
	if m := reQuality.FindStringSubmatch(filename); len(m) == 2 {
		quality = strings.ToLower(m[1])
	}
	switch {
	case reSourceBluray.MatchString(filename):
		source = "Bluray"
	case reSourceWEBRip.MatchString(filename):
		source = "WEBRip"
	case reSourceWEBDL.MatchString(filename) || reSourceSite.MatchString(filename) || reAnimeWEBDL.MatchString(filename):
		source = "WEBDL"
	case reSourceWEB.MatchString(filename):
		source = "WEBDL"
	case reSourceHDTV.MatchString(filename):
		source = "HDTV"
	case reSourceDVD.MatchString(filename):
		source = "DVD"
	}
	proper = reProper.MatchString(filename)
	return source, quality, proper
}

// FormatQualityTitle renders the classic Sonarr {Quality Title} token without
// square brackets, e.g. "WEBDL-1080p Proper" or "Bluray-1080p".
func FormatQualityTitle(source, quality string, proper bool) string {
	source = strings.TrimSpace(source)
	quality = strings.ToLower(strings.TrimSpace(quality))
	var base string
	switch {
	case source != "" && quality != "":
		if strings.EqualFold(source, "DVD") && quality == "480p" {
			base = "DVD"
		} else {
			base = source + "-" + quality
		}
	case quality != "":
		base = quality
	case source != "":
		base = source
	default:
		return ""
	}
	if proper {
		base += " Proper"
	}
	return base
}

func ParseEpisodeFilename(filename string, defaultSeason int) (season, episode int, quality string, ok bool) {
	if m := reQuality.FindStringSubmatch(filename); len(m) == 2 {
		quality = strings.ToLower(m[1])
	}
	cleaned := reBracketHex.ReplaceAllString(filename, "")
	cleaned = strings.TrimSuffix(cleaned, filepath.Ext(cleaned))

	if m := reSxxExx.FindStringSubmatch(cleaned); len(m) == 3 {
		s, _ := strconv.Atoi(m[1])
		e, _ := strconv.Atoi(m[2])
		return s, e, quality, true
	}
	if m := reSeasonDashEp.FindStringSubmatch(cleaned); len(m) == 3 {
		s, _ := strconv.Atoi(m[1])
		e, _ := strconv.Atoi(m[2])
		return s, e, quality, true
	}
	if m := reOrdSeasonEp.FindStringSubmatch(cleaned); len(m) == 3 {
		s, _ := strconv.Atoi(m[1])
		e, _ := strconv.Atoi(m[2])
		return s, e, quality, true
	}
	if m := reDashEp.FindStringSubmatch(cleaned); len(m) == 2 {
		e, _ := strconv.Atoi(m[1])
		if defaultSeason <= 0 {
			defaultSeason = 1
		}
		return defaultSeason, e, quality, true
	}
	return defaultSeason, 0, quality, false
}

func ScanSeries(mediaMountRoot, subDir, folder string) SeriesDiskInfo {
	info := SeriesDiskInfo{}
	base := filepath.Join(mediaMountRoot, subDir, folder)
	entries, err := os.ReadDir(base)
	if err != nil {
		return info
	}
	info.FolderExists = true
	seasonSet := map[int]bool{}

	attachSidecars := func(files []EpisodeFile, startIdx int, sidecars []string, relPrefix string) {
		if len(sidecars) == 0 {
			return
		}
		for i := startIdx; i < len(files); i++ {
			stem := strings.ToLower(strings.TrimSuffix(files[i].Filename, filepath.Ext(files[i].Filename)))
			if stem == "" {
				continue
			}
			for _, sc := range sidecars {
				low := strings.ToLower(sc)
				scStem := strings.TrimSuffix(low, filepath.Ext(low))
				if scStem == stem || strings.HasPrefix(scStem, stem+".") || strings.HasPrefix(scStem, stem+"_") || strings.HasPrefix(scStem, stem+"-") {
					files[i].Subtitles = append(files[i].Subtitles, filepath.Join(relPrefix, sc))
				}
			}
		}
	}

	scanDir := func(dir string, relPrefix string, defaultSeason int) {
		list, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		startIdx := len(info.Files)
		var sidecars []string
		for _, de := range list {
			if de.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(de.Name()))
			if subExts[ext] {
				sidecars = append(sidecars, de.Name())
				continue
			}
			if !videoExts[ext] {
				continue
			}
			fi, err := de.Info()
			if err != nil {
				continue
			}
			s, e, q, _ := ParseEpisodeFilename(de.Name(), defaultSeason)
			src, _, proper := ParseReleaseMeta(de.Name())
			if s > 0 {
				seasonSet[s] = true
			}
			info.TotalBytes += fi.Size()
			info.Files = append(info.Files, EpisodeFile{
				Season:   s,
				Episode:  e,
				Filename: de.Name(),
				RelPath:  filepath.Join(relPrefix, de.Name()),
				Size:     fi.Size(),
				Quality:  q,
				Source:   src,
				Proper:   proper,
				ModTime:  fi.ModTime(),
			})
		}
		attachSidecars(info.Files, startIdx, sidecars, relPrefix)
	}

	rootStart := len(info.Files)
	var rootSidecars []string
	for _, de := range entries {
		name := de.Name()
		if de.IsDir() {
			if m := reSeasonDir.FindStringSubmatch(name); len(m) == 2 {
				sn, _ := strconv.Atoi(m[1])
				seasonSet[sn] = true
				scanDir(filepath.Join(base, name), name, sn)
			} else if strings.EqualFold(name, "Specials") {
				seasonSet[0] = true
				scanDir(filepath.Join(base, name), name, 0)
			} else {
				scanDir(filepath.Join(base, name), name, 1)
			}
		} else {
			ext := strings.ToLower(filepath.Ext(name))
			if subExts[ext] {
				rootSidecars = append(rootSidecars, name)
				continue
			}
			if !videoExts[ext] {
				continue
			}
			fi, err := de.Info()
			if err != nil {
				continue
			}
			s, e, q, _ := ParseEpisodeFilename(name, 1)
			src, _, proper := ParseReleaseMeta(name)
			if s > 0 {
				seasonSet[s] = true
			}
			info.TotalBytes += fi.Size()
			info.Files = append(info.Files, EpisodeFile{
				Season:   s,
				Episode:  e,
				Filename: name,
				RelPath:  name,
				Size:     fi.Size(),
				Quality:  q,
				Source:   src,
				Proper:   proper,
				ModTime:  fi.ModTime(),
			})
		}
	}

	if len(rootSidecars) > 0 {
		for i := rootStart; i < len(info.Files); i++ {
			if info.Files[i].RelPath != info.Files[i].Filename {
				continue
			}
			stem := strings.ToLower(strings.TrimSuffix(info.Files[i].Filename, filepath.Ext(info.Files[i].Filename)))
			if stem == "" {
				continue
			}
			for _, sc := range rootSidecars {
				low := strings.ToLower(sc)
				scStem := strings.TrimSuffix(low, filepath.Ext(low))
				if scStem == stem || strings.HasPrefix(scStem, stem+".") || strings.HasPrefix(scStem, stem+"_") || strings.HasPrefix(scStem, stem+"-") {
					info.Files[i].Subtitles = append(info.Files[i].Subtitles, sc)
				}
			}
		}
	}

	for s := range seasonSet {
		info.SeasonsOnDisk = append(info.SeasonsOnDisk, s)
	}
	sort.Ints(info.SeasonsOnDisk)
	sort.Slice(info.Files, func(i, j int) bool {
		if info.Files[i].Season != info.Files[j].Season {
			return info.Files[i].Season < info.Files[j].Season
		}
		if info.Files[i].Episode != info.Files[j].Episode {
			return info.Files[i].Episode < info.Files[j].Episode
		}
		return info.Files[i].Filename < info.Files[j].Filename
	})
	return info
}

func ScanMovies(mediaMountRoot string) []MovieFile {
	base := filepath.Join(mediaMountRoot, "Movies")
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var out []MovieFile
	for _, de := range entries {
		if de.IsDir() {
			sub := filepath.Join(base, de.Name())
			files, err := os.ReadDir(sub)
			if err != nil {
				continue
			}
			var best os.FileInfo
			var bestName string
			var bestRel string
			var subdirs []string
			for _, f := range files {
				if f.IsDir() {
					low := strings.ToLower(strings.TrimSpace(f.Name()))
					if low != "sample" && low != "samples" && low != "extras" && low != "featurettes" {
						subdirs = append(subdirs, f.Name())
					}
					continue
				}
				if !videoExts[strings.ToLower(filepath.Ext(f.Name()))] {
					continue
				}
				fi, err := f.Info()
				if err != nil {
					continue
				}
				if best == nil || fi.Size() > best.Size() {
					best = fi
					bestName = f.Name()
					bestRel = filepath.Join(de.Name(), f.Name())
				}
			}
			// If no video sits directly in the movie root, descend 1 level into
			// nested multi-file torrent release folders.
			if best == nil {
				for _, sd := range subdirs {
					nested, err := os.ReadDir(filepath.Join(sub, sd))
					if err != nil {
						continue
					}
					for _, nf := range nested {
						if nf.IsDir() || !videoExts[strings.ToLower(filepath.Ext(nf.Name()))] {
							continue
						}
						fi, err := nf.Info()
						if err != nil {
							continue
						}
						if best == nil || fi.Size() > best.Size() {
							best = fi
							bestName = nf.Name()
							bestRel = filepath.Join(de.Name(), sd, nf.Name())
						}
					}
				}
			}
			if best != nil {
				src, parsedQ, proper := ParseReleaseMeta(bestName)
				_, _, q, _ := ParseEpisodeFilename(bestName, 0)
				if q == "" {
					q = parsedQ
				}
				out = append(out, MovieFile{
					Title:        de.Name(),
					Filename:     bestName,
					RelPath:      bestRel,
					Size:         best.Size(),
					Quality:      q,
					Source:       src,
					Proper:       proper,
					QualityTitle: FormatQualityTitle(src, q, proper),
					ModTime:      best.ModTime(),
				})
			}
		} else if videoExts[strings.ToLower(filepath.Ext(de.Name()))] {
			fi, err := de.Info()
			if err != nil {
				continue
			}
			src, parsedQ, proper := ParseReleaseMeta(de.Name())
			_, _, q, _ := ParseEpisodeFilename(de.Name(), 0)
			if q == "" {
				q = parsedQ
			}
			out = append(out, MovieFile{
				Title:        strings.TrimSuffix(de.Name(), filepath.Ext(de.Name())),
				Filename:     de.Name(),
				RelPath:      de.Name(),
				Size:         fi.Size(),
				Quality:      q,
				Source:       src,
				Proper:       proper,
				QualityTitle: FormatQualityTitle(src, q, proper),
				ModTime:      fi.ModTime(),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title) })
	return out
}
