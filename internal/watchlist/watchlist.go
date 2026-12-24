package watchlist

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

type Kind string

const (
	KindAnime Kind = "anime"
	KindShows Kind = "shows"
)

type Series struct {
	ID                  string   `json:"id"`
	Title               string   `json:"title"`
	Kind                Kind     `json:"kind"`
	Monitored           bool     `json:"monitored"`
	MonitorNewSeasons   bool     `json:"monitor_new_seasons"`
	MonitorMode         string   `json:"monitor_mode,omitempty"` // legacy fallback before explicit presets
	Status              string   `json:"status,omitempty"`
	AlternateNames      []string `json:"alternate_names,omitempty"`
	Begin               string   `json:"begin,omitempty"`
	Quality             string   `json:"quality,omitempty"`
	FromGroup           string   `json:"from_group,omitempty"`
	ProfileID           string   `json:"profile_id,omitempty"`
	Tags                []string `json:"tags,omitempty"`
	MustContain         []string `json:"must_contain,omitempty"`
	MustNotContain      []string `json:"must_not_contain,omitempty"`
	MonitoredSeasons    []int    `json:"monitored_seasons,omitempty"`
	UnmonitoredSeasons  []int    `json:"unmonitored_seasons,omitempty"`
	UnmonitoredEpisodes []string `json:"unmonitored_episodes,omitempty"`
	PathTemplate        string   `json:"path_template,omitempty"`
	Folder              string   `json:"folder"`
	ActiveSeason        int      `json:"active_season"`
	SeasonOffset        int      `json:"season_offset,omitempty"`
	EpisodeOffset       int      `json:"episode_offset,omitempty"`
	AniListID           int      `json:"anilist_id,omitempty"`
	TVMazeID            int      `json:"tvmaze_id,omitempty"`
	IMDbID              string   `json:"imdb_id,omitempty"`
}

// EpisodeRef is a minimal episode descriptor used when applying Sonarr-style
// monitoring presets (All, Latest, Future, Missing, None).
type EpisodeRef struct {
	Season int
	Number int
	Aired  bool
	OnDisk bool
}

type Watchlist struct {
	AnimeFeeds []string `json:"anime_feeds"`
	ShowFeeds  []string `json:"show_feeds"`
	Anime      []Series `json:"anime"`
	Shows      []Series `json:"shows"`
}

type Validator func(ctx context.Context, candidatePath string) error
type PostSave func(ctx context.Context) error

type Store struct {
	writeMu         sync.Mutex
	path            string
	routerMediaRoot string
	validate        Validator
	postSave        PostSave
}

var (
	reSlug         = regexp.MustCompile(`[^a-z0-9]+`)
	reFolderAnime  = regexp.MustCompile(`/Media/Anime/([^/{]+)`)
	reFolderShows  = regexp.MustCompile(`/Media/Shows/([^/{]+)`)
	reElseSeason   = regexp.MustCompile(`else\s*%\}\s*Season\s+0?(\d+)`)
	reUnsafeFolder = regexp.MustCompile(`[\\/:*?"<>|]`)
	reBeginEp      = regexp.MustCompile(`(?i)^S0?(\d{1,2})E0?(\d{1,3})$`)
)

func NewStore(path, routerMediaRoot string, validate Validator, postSave PostSave) *Store {
	return &Store{
		path:            path,
		routerMediaRoot: strings.TrimRight(routerMediaRoot, "/"),
		validate:        validate,
		postSave:        postSave,
	}
}

func (s *Store) RouterMediaRoot() string {
	return s.routerMediaRoot
}

func Slug(kind Kind, title string) string {
	s := strings.ToLower(strings.TrimSpace(title))
	s = reSlug.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" {
		s = "series"
	}
	return string(kind) + "-" + s
}

func ParseBeginWatermark(begin string) (season, episode int, ok bool) {
	if m := reBeginEp.FindStringSubmatch(strings.TrimSpace(begin)); len(m) == 3 {
		s, _ := strconv.Atoi(m[1])
		e, _ := strconv.Atoi(m[2])
		return s, e, true
	}
	return 0, 0, false
}

// ApplySceneOffset maps a canonical (season, episode) pair to the scene/release
// numbering used when searching indexers for this series. Positive or negative
// offsets are supported; positive input values are clamped to >= 1.
func (s Series) ApplySceneOffset(season, episode int) (sceneSeason, sceneEpisode int) {
	sceneSeason, sceneEpisode = season, episode
	if season > 0 && s.SeasonOffset != 0 {
		sceneSeason = season + s.SeasonOffset
		if sceneSeason < 1 {
			sceneSeason = 1
		}
	}
	if episode > 0 && s.EpisodeOffset != 0 {
		sceneEpisode = episode + s.EpisodeOffset
		if sceneEpisode < 1 {
			sceneEpisode = 1
		}
	}
	return sceneSeason, sceneEpisode
}

func IsBeforeBegin(begin string, season, episode int) bool {
	bs, be, ok := ParseBeginWatermark(begin)
	if !ok {
		return false
	}
	if season < bs {
		return true
	}
	return season == bs && episode < be
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func uniqueSortedInts(list []int) []int {
	if len(list) == 0 {
		return nil
	}
	seen := map[int]bool{}
	out := make([]int, 0, len(list))
	for _, v := range list {
		if v < 0 || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Ints(out)
	return out
}

func uniqueSortedCodes(list []string) []string {
	if len(list) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(list))
	for _, raw := range list {
		c := strings.ToUpper(strings.TrimSpace(raw))
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

func FormatEpCode(season, episode int) string {
	return fmt.Sprintf("S%02dE%02d", season, episode)
}

func ParseEpCode(code string) (season, episode int, ok bool) {
	return ParseBeginWatermark(code)
}

func (sr Series) HasExplicitMonitoring() bool {
	return !sr.MonitorNewSeasons || len(sr.MonitoredSeasons) > 0 || len(sr.UnmonitoredSeasons) > 0 || len(sr.UnmonitoredEpisodes) > 0
}

// IsSeasonMonitored returns the Sonarr-style season-level monitored state
// (independent of the top-level Series.Monitored pause switch).
func (sr Series) IsSeasonMonitored(season int) bool {
	if !sr.MonitorNewSeasons {
		return containsInt(sr.MonitoredSeasons, season)
	}
	return !containsInt(sr.UnmonitoredSeasons, season)
}

// IsEpisodeExplicitlyUnmonitored checks only explicit per-episode unmonitor flags
// (ignoring FlexGet `begin:` watermarks, which should not suppress quality upgrades on existing files).
func (sr Series) IsEpisodeExplicitlyUnmonitored(season, episode int) bool {
	code := FormatEpCode(season, episode)
	for _, e := range sr.UnmonitoredEpisodes {
		if strings.EqualFold(strings.TrimSpace(e), code) {
			return true
		}
	}
	return false
}

// IsEpisodeMonitored returns whether a specific episode is monitored at the
// season + episode + watermark level.
func (sr Series) IsEpisodeMonitored(season, episode int) bool {
	if !sr.IsSeasonMonitored(season) {
		return false
	}
	if IsBeforeBegin(sr.Begin, season, episode) {
		return false
	}
	return !sr.IsEpisodeExplicitlyUnmonitored(season, episode)
}

func (sr Series) IsSeasonIgnored(season int) bool {
	return !sr.IsSeasonMonitored(season)
}

func (sr Series) IsEpisodeIgnored(season, episode int) bool {
	return !sr.IsEpisodeMonitored(season, episode)
}

func (sr *Series) dropSeasonEpisodeOverrides(season int) {
	if len(sr.UnmonitoredEpisodes) == 0 {
		return
	}
	next := make([]string, 0, len(sr.UnmonitoredEpisodes))
	for _, c := range sr.UnmonitoredEpisodes {
		if sn, _, ok := ParseEpCode(c); ok && sn == season {
			continue
		}
		next = append(next, c)
	}
	sr.UnmonitoredEpisodes = uniqueSortedCodes(next)
}

// SetSeasonMonitored mirrors Sonarr's season bookmark toggle:
// turning a season on/off applies to all episodes in that season.
func (sr *Series) SetSeasonMonitored(season int, monitored bool, routerMediaRoot string) {
	sr.dropSeasonEpisodeOverrides(season)
	sr.MonitorMode = ""

	if sr.MonitorNewSeasons {
		var next []int
		for _, s := range sr.UnmonitoredSeasons {
			if s != season {
				next = append(next, s)
			}
		}
		if !monitored {
			next = append(next, season)
		}
		sr.UnmonitoredSeasons = uniqueSortedInts(next)
		sr.MonitoredSeasons = nil
	} else {
		var nextMon, nextUnmon []int
		for _, s := range sr.MonitoredSeasons {
			if s != season {
				nextMon = append(nextMon, s)
			}
		}
		for _, s := range sr.UnmonitoredSeasons {
			if s != season {
				nextUnmon = append(nextUnmon, s)
			}
		}
		if monitored {
			nextMon = append(nextMon, season)
		} else {
			nextUnmon = append(nextUnmon, season)
		}
		sr.MonitoredSeasons = uniqueSortedInts(nextMon)
		sr.UnmonitoredSeasons = uniqueSortedInts(nextUnmon)
	}

	if monitored {
		// If a FlexGet begin watermark is blocking this season, clear it so FlexGet accepts this season.
		if bs, _, ok := ParseBeginWatermark(sr.Begin); ok && bs > season {
			sr.Begin = ""
		}
		// Keep sequence-numbered anime fallback folder aligned with the highest monitored season.
		if sr.Kind == KindAnime && season > sr.ActiveSeason {
			sr.ActiveSeason = season
			if routerMediaRoot != "" {
				sr.PathTemplate = BuildPathTemplate(routerMediaRoot, sr.Kind, sr.Folder, sr.ActiveSeason)
			}
		}
	}
}

// SetEpisodeMonitored mirrors Sonarr's per-episode toggle:
// - Monitoring an episode inside an unmonitored season turns that season ON and leaves sibling episodes unmonitored.
// - Unmonitoring the last monitored episode in a season collapses that season to unmonitored.
func (sr *Series) SetEpisodeMonitored(season, episode int, monitored bool, seasonEpisodes []int, routerMediaRoot string) {
	code := FormatEpCode(season, episode)
	sr.MonitorMode = ""

	if monitored {
		// If begin watermark was hiding episodes in this season, materialize them explicitly before clearing begin.
		if bs, be, ok := ParseBeginWatermark(sr.Begin); ok && (bs > season || (bs == season && be > episode)) {
			if bs == season {
				for _, epNum := range seasonEpisodes {
					if epNum < be && epNum != episode {
						sr.UnmonitoredEpisodes = append(sr.UnmonitoredEpisodes, FormatEpCode(season, epNum))
					}
				}
			}
			sr.Begin = ""
		}

		if !sr.IsSeasonMonitored(season) {
			sr.SetSeasonMonitored(season, true, routerMediaRoot)
			for _, epNum := range seasonEpisodes {
				if epNum != episode {
					sr.UnmonitoredEpisodes = append(sr.UnmonitoredEpisodes, FormatEpCode(season, epNum))
				}
			}
			sr.UnmonitoredEpisodes = uniqueSortedCodes(sr.UnmonitoredEpisodes)
			return
		}
		var next []string
		for _, c := range sr.UnmonitoredEpisodes {
			if !strings.EqualFold(c, code) {
				next = append(next, c)
			}
		}
		sr.UnmonitoredEpisodes = uniqueSortedCodes(next)
		return
	}

	// Unmonitoring a single episode
	if !sr.IsSeasonMonitored(season) {
		return
	}
	sr.UnmonitoredEpisodes = uniqueSortedCodes(append(sr.UnmonitoredEpisodes, code))

	// Collapse to whole-season unmonitored if every known episode in this season is now unmonitored.
	if len(seasonEpisodes) > 0 {
		anyMon := false
		for _, epNum := range seasonEpisodes {
			if sr.IsEpisodeMonitored(season, epNum) {
				anyMon = true
				break
			}
		}
		if !anyMon {
			sr.SetSeasonMonitored(season, false, routerMediaRoot)
		}
	}
}

// ApplyMonitorPreset mirrors Sonarr's EpisodeMonitoredService one-time presets:
// "all" | "latest" | "future" | "missing" | "none"
func (sr *Series) ApplyMonitorPreset(preset string, knownSeasons []int, episodes []EpisodeRef, routerMediaRoot string) error {
	seasons := uniqueSortedInts(knownSeasons)
	maxSeason := 0
	for _, s := range seasons {
		if s > maxSeason {
			maxSeason = s
		}
	}
	bySeason := map[int][]EpisodeRef{}
	for _, ep := range episodes {
		if ep.Season > maxSeason {
			maxSeason = ep.Season
		}
		bySeason[ep.Season] = append(bySeason[ep.Season], ep)
		if !containsInt(seasons, ep.Season) {
			seasons = append(seasons, ep.Season)
		}
	}
	seasons = uniqueSortedInts(seasons)

	syncAnimeFallback := func(target int) {
		if sr.Kind == KindAnime && target >= 1 && target != sr.ActiveSeason {
			sr.ActiveSeason = target
			if routerMediaRoot != "" {
				sr.PathTemplate = BuildPathTemplate(routerMediaRoot, sr.Kind, sr.Folder, sr.ActiveSeason)
			}
		}
	}

	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "all":
		sr.Monitored = true
		sr.MonitorNewSeasons = true
		sr.MonitorMode = ""
		sr.MonitoredSeasons = nil
		sr.UnmonitoredSeasons = nil
		sr.UnmonitoredEpisodes = nil
		sr.Begin = ""
		if maxSeason > 0 {
			syncAnimeFallback(maxSeason)
		}
	case "latest":
		sr.Monitored = true
		sr.MonitorNewSeasons = true
		sr.MonitorMode = ""
		sr.MonitoredSeasons = nil
		sr.UnmonitoredEpisodes = nil
		sr.Begin = ""
		var unmon []int
		for _, s := range seasons {
			if s < maxSeason {
				unmon = append(unmon, s)
			}
		}
		sr.UnmonitoredSeasons = uniqueSortedInts(unmon)
		if maxSeason > 0 {
			syncAnimeFallback(maxSeason)
		}
	case "future":
		sr.Monitored = true
		sr.MonitorNewSeasons = true
		sr.MonitorMode = ""
		sr.MonitoredSeasons = nil
		sr.Begin = ""
		var unmonS []int
		var unmonE []string
		for _, s := range seasons {
			eps := bySeason[s]
			if len(eps) == 0 {
				if s < maxSeason {
					unmonS = append(unmonS, s)
				}
				continue
			}
			hasUnaired := false
			for _, ep := range eps {
				if !ep.Aired {
					hasUnaired = true
					break
				}
			}
			if !hasUnaired {
				unmonS = append(unmonS, s)
			} else {
				for _, ep := range eps {
					if ep.Aired {
						unmonE = append(unmonE, FormatEpCode(ep.Season, ep.Number))
					}
				}
			}
		}
		sr.UnmonitoredSeasons = uniqueSortedInts(unmonS)
		sr.UnmonitoredEpisodes = uniqueSortedCodes(unmonE)
		if maxSeason > 0 {
			syncAnimeFallback(maxSeason)
		}
	case "missing":
		sr.Monitored = true
		sr.MonitorNewSeasons = true
		sr.MonitorMode = ""
		sr.MonitoredSeasons = nil
		sr.Begin = ""
		var unmonS []int
		var unmonE []string
		for _, s := range seasons {
			eps := bySeason[s]
			if len(eps) == 0 {
				continue
			}
			allOnDisk := true
			for _, ep := range eps {
				if !ep.OnDisk {
					allOnDisk = false
					break
				}
			}
			if allOnDisk {
				unmonS = append(unmonS, s)
			} else {
				for _, ep := range eps {
					if ep.OnDisk {
						unmonE = append(unmonE, FormatEpCode(ep.Season, ep.Number))
					}
				}
			}
		}
		sr.UnmonitoredSeasons = uniqueSortedInts(unmonS)
		sr.UnmonitoredEpisodes = uniqueSortedCodes(unmonE)
		if maxSeason > 0 {
			syncAnimeFallback(maxSeason)
		}
	case "none":
		sr.MonitorNewSeasons = false
		sr.MonitorMode = ""
		sr.MonitoredSeasons = nil
		sr.UnmonitoredSeasons = seasons
		sr.UnmonitoredEpisodes = nil
		sr.Begin = ""
	default:
		return fmt.Errorf("unknown monitor preset %q", preset)
	}
	return nil
}

func SanitizeFolderName(name string) string {
	clean := strings.TrimSpace(name)
	clean = strings.ReplaceAll(clean, ":", " -")
	clean = reUnsafeFolder.ReplaceAllString(clean, "")
	clean = strings.ReplaceAll(clean, "..", "")
	clean = strings.Join(strings.Fields(clean), " ")
	if clean == "" {
		return "Unknown"
	}
	return clean
}

func BuildPathTemplate(routerMediaRoot string, kind Kind, folder string, activeSeason int) string {
	root := strings.TrimRight(routerMediaRoot, "/")
	if activeSeason < 1 {
		activeSeason = 1
	}
	safeFolder := SanitizeFolderName(folder)
	if kind == KindAnime {
		return fmt.Sprintf("%s/Anime/%s/{%% if series_id_type == 'ep' %%}Season {{ series_season|pad(2) }}{%% else %%}Season %02d{%% endif %%}", root, safeFolder, activeSeason)
	}
	return fmt.Sprintf("%s/Shows/%s/Season {{ series_season|pad(2) }}", root, safeFolder)
}

func (s *Store) DownloadDir(series Series, season int) (string, error) {
	if season < 0 {
		season = series.ActiveSeason
	}
	if season < 1 {
		season = 1
	}
	sub := "Anime"
	if series.Kind == KindShows {
		sub = "Shows"
	}
	folder := SanitizeFolderName(series.Folder)
	if folder == "" || folder == "Unknown" {
		folder = SanitizeFolderName(series.Title)
	}
	dir := fmt.Sprintf("%s/%s/%s/Season %02d", s.routerMediaRoot, sub, folder, season)
	if !strings.HasPrefix(dir, s.routerMediaRoot+"/") {
		return "", errors.New("resolved download directory escapes media root")
	}
	return dir, nil
}

func (s *Store) MovieDownloadDir(title string) (string, error) {
	folder := SanitizeFolderName(title)
	if folder == "" || folder == "Unknown" {
		return "", errors.New("invalid movie folder name")
	}
	return fmt.Sprintf("%s/Movies/%s", s.routerMediaRoot, folder), nil
}

func (s *Store) ValidateTargetDir(dir string) (string, error) {
	cleaned := filepath.Clean(strings.TrimSpace(dir))
	prefix := s.routerMediaRoot + "/"
	if !strings.HasPrefix(cleaned, prefix) || strings.Contains(cleaned, "..") {
		return "", fmt.Errorf("target path must be inside %s", prefix)
	}
	return cleaned, nil
}

// Load reads watchlist.yml lock-free; Mutate commits via atomic POSIX rename,
// so concurrent readers never block while flexget-ctl check-file runs.
func (s *Store) Load() (Watchlist, error) {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return Watchlist{}, fmt.Errorf("read watchlist: %w", err)
	}
	return ParseYAML(raw, s.routerMediaRoot)
}

type rawWatchlist struct {
	AnimeFeeds []string `yaml:"anime_feeds"`
	ShowFeeds  []string `yaml:"show_feeds"`
	Anime      []any    `yaml:"anime"`
	Shows      []any    `yaml:"shows"`
}

func ParseYAML(raw []byte, routerMediaRoot string) (Watchlist, error) {
	var rw rawWatchlist
	if err := yaml.Unmarshal(raw, &rw); err != nil {
		return Watchlist{}, fmt.Errorf("parse watchlist yaml: %w", err)
	}
	return Watchlist{
		AnimeFeeds: rw.AnimeFeeds,
		ShowFeeds:  rw.ShowFeeds,
		Anime:      parseSeriesSlice(rw.Anime, KindAnime, routerMediaRoot),
		Shows:      parseSeriesSlice(rw.Shows, KindShows, routerMediaRoot),
	}, nil
}

func parseStringList(v any) []string {
	switch x := v.(type) {
	case []any:
		var out []string
		for _, a := range x {
			if s, ok := a.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if strings.TrimSpace(x) != "" {
			return []string{x}
		}
	}
	return nil
}

func parseIntList(v any) []int {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []int
	for _, a := range arr {
		if n, ok := toInt(a); ok {
			out = append(out, n)
		}
	}
	return out
}

func parseSeriesSlice(items []any, kind Kind, routerMediaRoot string) []Series {
	out := make([]Series, 0, len(items))
	for _, raw := range items {
		switch v := raw.(type) {
		case string:
			title := strings.TrimSpace(v)
			if title == "" {
				continue
			}
			out = append(out, Series{
				ID:                Slug(kind, title),
				Title:             title,
				Kind:              kind,
				Monitored:         true,
				MonitorNewSeasons: true,
				Folder:            SanitizeFolderName(title),
				ActiveSeason:      1,
			})
		case map[string]any:
			for title, optAny := range v {
				sr := Series{
					ID:                Slug(kind, title),
					Title:             title,
					Kind:              kind,
					Monitored:         true,
					MonitorNewSeasons: true,
					Folder:            SanitizeFolderName(title),
					ActiveSeason:      1,
				}
				if opts, ok := optAny.(map[string]any); ok {
					if m, ok := opts["monitored"].(bool); ok {
						sr.Monitored = m
					}
					if mns, ok := opts["monitor_new_seasons"].(bool); ok {
						sr.MonitorNewSeasons = mns
					}
					if mm, ok := opts["monitor_mode"].(string); ok {
						sr.MonitorMode = mm
					}
					if st, ok := opts["status"].(string); ok {
						sr.Status = st
					}
					if b, ok := opts["begin"].(string); ok {
						sr.Begin = b
					}
					if q, ok := opts["quality"].(string); ok {
						sr.Quality = q
					}
					if fg, ok := opts["from_group"].(string); ok {
						sr.FromGroup = fg
					}
					if pid, ok := opts["profile_id"].(string); ok {
						sr.ProfileID = pid
					}
					sr.Tags = parseStringList(opts["tags"])
					sr.MustContain = parseStringList(opts["must_contain"])
					sr.MustNotContain = parseStringList(opts["must_not_contain"])
					sr.MonitoredSeasons = uniqueSortedInts(parseIntList(opts["monitored_seasons"]))
					unmonS := parseIntList(opts["unmonitored_seasons"])
					if len(unmonS) == 0 {
						unmonS = parseIntList(opts["ignored_seasons"])
					}
					sr.UnmonitoredSeasons = uniqueSortedInts(unmonS)
					unmonE := parseStringList(opts["unmonitored_episodes"])
					if len(unmonE) == 0 {
						unmonE = parseStringList(opts["ignored_episodes"])
					}
					sr.UnmonitoredEpisodes = uniqueSortedCodes(unmonE)
					sr.AlternateNames = parseStringList(opts["alternate_name"])
					if aid, ok := toInt(opts["anilist_id"]); ok {
						sr.AniListID = aid
					}
					if tid, ok := toInt(opts["tvmaze_id"]); ok {
						sr.TVMazeID = tid
					}
					if imdb, ok := opts["imdb_id"].(string); ok {
						sr.IMDbID = imdb
					}
					if as, ok := toInt(opts["active_season"]); ok && as >= 1 {
						sr.ActiveSeason = as
					}
					if so, ok := toInt(opts["season_offset"]); ok {
						sr.SeasonOffset = so
					}
					if eo, ok := toInt(opts["episode_offset"]); ok {
						sr.EpisodeOffset = eo
					}
					if pt, ok := opts["path"].(string); ok && pt != "" {
						sr.PathTemplate = pt
						if folder := extractFolderFromPath(pt, kind); folder != "" {
							sr.Folder = folder
						}
						if m := reElseSeason.FindStringSubmatch(pt); len(m) == 2 {
							if n, err := strconv.Atoi(m[1]); err == nil && n >= 1 {
								sr.ActiveSeason = n
							}
						}
					}
				}
				out = append(out, sr)
				break
			}
		}
	}
	return out
}

func extractFolderFromPath(pt string, kind Kind) string {
	re := reFolderAnime
	if kind == KindShows {
		re = reFolderShows
	}
	if m := re.FindStringSubmatch(pt); len(m) == 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func toInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	default:
		return 0, false
	}
}

func MarshalYAML(wl Watchlist, routerMediaRoot string) ([]byte, error) {
	doc := yaml.Node{Kind: yaml.MappingNode}
	addStringList := func(key string, vals []string) {
		doc.Content = append(doc.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: key},
			stringSeqNode(vals),
		)
	}
	addStringList("anime_feeds", wl.AnimeFeeds)
	addStringList("show_feeds", wl.ShowFeeds)
	doc.Content = append(doc.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Value: "anime"},
		seriesSeqNode(wl.Anime, routerMediaRoot),
		&yaml.Node{Kind: yaml.ScalarNode, Value: "shows"},
		seriesSeqNode(wl.Shows, routerMediaRoot),
	)
	var buf strings.Builder
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	return []byte(buf.String()), nil
}

func stringSeqNode(vals []string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode}
	for _, v := range vals {
		n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: v})
	}
	return n
}

func intSeqNode(vals []int) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode}
	for _, v := range vals {
		n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(v)})
	}
	return n
}

func seriesSeqNode(list []Series, routerMediaRoot string) *yaml.Node {
	seq := &yaml.Node{Kind: yaml.SequenceNode}
	for _, sr := range list {
		opts := &yaml.Node{Kind: yaml.MappingNode}
		addKV := func(k string, v *yaml.Node) {
			opts.Content = append(opts.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: k}, v)
		}
		if !sr.Monitored {
			addKV("monitored", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "false"})
		}
		if !sr.MonitorNewSeasons {
			addKV("monitor_new_seasons", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "false"})
		}
		if sr.MonitorMode != "" {
			addKV("monitor_mode", &yaml.Node{Kind: yaml.ScalarNode, Value: sr.MonitorMode})
		}
		if sr.Status != "" {
			addKV("status", &yaml.Node{Kind: yaml.ScalarNode, Value: sr.Status})
		}
		if len(sr.AlternateNames) > 0 {
			addKV("alternate_name", stringSeqNode(sr.AlternateNames))
		}
		if sr.Begin != "" {
			addKV("begin", &yaml.Node{Kind: yaml.ScalarNode, Value: sr.Begin})
		}
		if sr.Quality != "" {
			addKV("quality", &yaml.Node{Kind: yaml.ScalarNode, Value: sr.Quality})
		}
		if sr.FromGroup != "" {
			addKV("from_group", &yaml.Node{Kind: yaml.ScalarNode, Value: sr.FromGroup})
		}
		if sr.ProfileID != "" {
			addKV("profile_id", &yaml.Node{Kind: yaml.ScalarNode, Value: sr.ProfileID})
		}
		if len(sr.Tags) > 0 {
			addKV("tags", stringSeqNode(sr.Tags))
		}
		if len(sr.MustContain) > 0 {
			addKV("must_contain", stringSeqNode(sr.MustContain))
		}
		if len(sr.MustNotContain) > 0 {
			addKV("must_not_contain", stringSeqNode(sr.MustNotContain))
		}
		if !sr.MonitorNewSeasons && len(sr.MonitoredSeasons) > 0 {
			addKV("monitored_seasons", intSeqNode(uniqueSortedInts(sr.MonitoredSeasons)))
		}
		if len(sr.UnmonitoredSeasons) > 0 {
			addKV("unmonitored_seasons", intSeqNode(uniqueSortedInts(sr.UnmonitoredSeasons)))
		}
		if len(sr.UnmonitoredEpisodes) > 0 {
			addKV("unmonitored_episodes", stringSeqNode(uniqueSortedCodes(sr.UnmonitoredEpisodes)))
		}
		if sr.AniListID > 0 {
			addKV("anilist_id", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(sr.AniListID)})
		}
		if sr.TVMazeID > 0 {
			addKV("tvmaze_id", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(sr.TVMazeID)})
		}
		if sr.IMDbID != "" {
			addKV("imdb_id", &yaml.Node{Kind: yaml.ScalarNode, Value: sr.IMDbID})
		}
		if sr.SeasonOffset != 0 {
			addKV("season_offset", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(sr.SeasonOffset)})
		}
		if sr.EpisodeOffset != 0 {
			addKV("episode_offset", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(sr.EpisodeOffset)})
		}
		pt := sr.PathTemplate
		if pt == "" && (sr.Folder != "" && sr.Folder != sr.Title || (sr.Kind == KindAnime && sr.ActiveSeason > 1)) {
			pt = BuildPathTemplate(routerMediaRoot, sr.Kind, sr.Folder, sr.ActiveSeason)
		}
		if pt != "" {
			addKV("path", &yaml.Node{Kind: yaml.ScalarNode, Value: pt})
		}
		if len(opts.Content) == 0 {
			seq.Content = append(seq.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: sr.Title})
		} else {
			entry := &yaml.Node{
				Kind: yaml.MappingNode,
				Content: []*yaml.Node{
					{Kind: yaml.ScalarNode, Value: sr.Title},
					opts,
				},
			}
			seq.Content = append(seq.Content, entry)
		}
	}
	return seq
}

func (s *Store) Mutate(ctx context.Context, fn func(*Watchlist) error) (Watchlist, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	wl, err := s.Load()
	if err != nil {
		return Watchlist{}, err
	}
	if err := fn(&wl); err != nil {
		return Watchlist{}, err
	}
	out, err := MarshalYAML(wl, s.routerMediaRoot)
	if err != nil {
		return Watchlist{}, fmt.Errorf("marshal watchlist: %w", err)
	}

	dir := filepath.Dir(s.path)
	tmp, err := os.CreateTemp(dir, ".watchlist-*.yml")
	if err != nil {
		return Watchlist{}, fmt.Errorf("create temp watchlist: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(out); err != nil {
		_ = tmp.Close()
		return Watchlist{}, fmt.Errorf("write temp watchlist: %w", err)
	}
	if err := tmp.Chmod(0o640); err != nil {
		_ = tmp.Close()
		return Watchlist{}, err
	}
	if err := tmp.Close(); err != nil {
		return Watchlist{}, err
	}

	if s.validate != nil {
		if err := s.validate(ctx, tmpPath); err != nil {
			return Watchlist{}, err
		}
	}

	if err := os.Rename(tmpPath, s.path); err != nil {
		return Watchlist{}, fmt.Errorf("commit watchlist: %w", err)
	}
	cleanup = false

	if s.postSave != nil {
		_ = s.postSave(ctx)
	}
	return s.Load()
}

func (wl Watchlist) All() []Series {
	out := make([]Series, 0, len(wl.Anime)+len(wl.Shows))
	out = append(out, wl.Anime...)
	out = append(out, wl.Shows...)
	return out
}

func (wl Watchlist) FindByID(id string) (Series, bool) {
	for _, s := range wl.Anime {
		if s.ID == id {
			return s, true
		}
	}
	for _, s := range wl.Shows {
		if s.ID == id {
			return s, true
		}
	}
	return Series{}, false
}
