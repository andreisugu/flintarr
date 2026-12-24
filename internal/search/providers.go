package search

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// IndexerConfig defines a user-configured indexer using one of Flintarr's
// generic protocol adapters: "torznab", "newznab", "rss", or "json".
// No indexer URLs are hardcoded in Flintarr; users supply their own via
// --indexers / FLINTARR_INDEXERS (YAML) or Settings -> Indexers (UI).
type IndexerConfig struct {
	ID              string       `yaml:"id" json:"id"`
	Name            string       `yaml:"name" json:"name"`
	Type            string       `yaml:"type" json:"type"` // "torznab" | "newznab" | "rss" | "json"
	URL             string       `yaml:"url" json:"url"`
	MirrorURLs      []string     `yaml:"mirror_urls,omitempty" json:"mirror_urls,omitempty"`
	TrendingURL     string       `yaml:"trending_url,omitempty" json:"trending_url,omitempty"`
	TrendingMirrors []string     `yaml:"trending_mirrors,omitempty" json:"trending_mirrors,omitempty"`
	Method          string       `yaml:"method,omitempty" json:"method,omitempty"` // "GET" | "POST"
	Body            string       `yaml:"body,omitempty" json:"body,omitempty"`
	APIKey          string       `yaml:"api_key,omitempty" json:"api_key,omitempty"`
	Categories      []string     `yaml:"categories,omitempty" json:"categories,omitempty"`
	Trackers        []string     `yaml:"trackers,omitempty" json:"trackers,omitempty"`
	Enabled         bool         `yaml:"enabled" json:"enabled"`
	TestQuery       string       `yaml:"test_query,omitempty" json:"test_query,omitempty"`
	TestIMDb        string       `yaml:"test_imdb,omitempty" json:"test_imdb,omitempty"`
	RequireIMDb     bool         `yaml:"require_imdb,omitempty" json:"require_imdb,omitempty"`
	Source          string       `yaml:"-" json:"source,omitempty"` // "file" | "ui"
	JSON            *JSONMapping `yaml:"json,omitempty" json:"json,omitempty"`
}

// JSONMapping describes declarative field extraction for generic "json"
// protocol indexers. All paths support dot-separated nested keys.
type JSONMapping struct {
	ItemsPath        string `yaml:"items_path,omitempty" json:"items_path,omitempty"` // dot path, "" for root array, or "object_values"
	Title            string `yaml:"title,omitempty" json:"title,omitempty"`
	DownloadURL      string `yaml:"download_url,omitempty" json:"download_url,omitempty"`
	DownloadFallback string `yaml:"download_fallback,omitempty" json:"download_fallback,omitempty"`
	InfoHash         string `yaml:"info_hash,omitempty" json:"info_hash,omitempty"`
	InfoURL          string `yaml:"info_url,omitempty" json:"info_url,omitempty"`
	InfoURLPrefix    string `yaml:"info_url_prefix,omitempty" json:"info_url_prefix,omitempty"`
	Size             string `yaml:"size,omitempty" json:"size,omitempty"`
	Seeders          string `yaml:"seeders,omitempty" json:"seeders,omitempty"`
	Leechers         string `yaml:"leechers,omitempty" json:"leechers,omitempty"`
	PubDate          string `yaml:"pub_date,omitempty" json:"pub_date,omitempty"`
	Season           string `yaml:"season,omitempty" json:"season,omitempty"`
	Episode          string `yaml:"episode,omitempty" json:"episode,omitempty"`
	EpisodeLabel     string `yaml:"episode_label,omitempty" json:"episode_label,omitempty"`
	SkipIfZeroHash   bool   `yaml:"skip_if_zero_hash,omitempty" json:"skip_if_zero_hash,omitempty"`
	NestedItems      string `yaml:"nested_items,omitempty" json:"nested_items,omitempty"`
	NestedQuality    string `yaml:"nested_quality,omitempty" json:"nested_quality,omitempty"`
	NestedType       string `yaml:"nested_type,omitempty" json:"nested_type,omitempty"`
	NestedDownload   string `yaml:"nested_download,omitempty" json:"nested_download,omitempty"`
	NestedHash       string `yaml:"nested_hash,omitempty" json:"nested_hash,omitempty"`
	NestedSize       string `yaml:"nested_size,omitempty" json:"nested_size,omitempty"`
	NestedSeeders    string `yaml:"nested_seeders,omitempty" json:"nested_seeders,omitempty"`
	NestedLeechers   string `yaml:"nested_leechers,omitempty" json:"nested_leechers,omitempty"`
	NestedPubDate    string `yaml:"nested_pub_date,omitempty" json:"nested_pub_date,omitempty"`
	NestedYear       string `yaml:"nested_year,omitempty" json:"nested_year,omitempty"`
	NestedIMDb       string `yaml:"nested_imdb,omitempty" json:"nested_imdb,omitempty"`
	NestedRating     string `yaml:"nested_rating,omitempty" json:"nested_rating,omitempty"`
	NestedPoster     string `yaml:"nested_poster,omitempty" json:"nested_poster,omitempty"`
	NestedSummary    string `yaml:"nested_summary,omitempty" json:"nested_summary,omitempty"`
	NestedRuntime    string `yaml:"nested_runtime,omitempty" json:"nested_runtime,omitempty"`
	NestedID         string `yaml:"nested_id,omitempty" json:"nested_id,omitempty"`
	NestedURL        string `yaml:"nested_url,omitempty" json:"nested_url,omitempty"`
}

// CatalogMovie represents a structured movie entry returned by a catalog-capable
// JSON movie indexer (with multiple quality/torrent variants attached).
type CatalogMovie struct {
	ID        int       `json:"id"`
	Title     string    `json:"title"`
	Year      int       `json:"year"`
	IMDbID    string    `json:"imdb_id"`
	Rating    float64   `json:"rating"`
	Runtime   int       `json:"runtime"`
	PosterURL string    `json:"poster_url"`
	Summary   string    `json:"summary"`
	Torrents  []Release `json:"torrents"`
}

type rawIndexerConfig struct {
	ID              string       `yaml:"id"`
	Name            string       `yaml:"name"`
	Type            string       `yaml:"type"`
	URL             string       `yaml:"url"`
	MirrorURLs      []string     `yaml:"mirror_urls"`
	TrendingURL     string       `yaml:"trending_url"`
	TrendingMirrors []string     `yaml:"trending_mirrors"`
	Method          string       `yaml:"method"`
	Body            string       `yaml:"body"`
	APIKey          string       `yaml:"api_key"`
	Categories      []string     `yaml:"categories"`
	Trackers        []string     `yaml:"trackers"`
	Enabled         *bool        `yaml:"enabled"`
	TestQuery       string       `yaml:"test_query"`
	TestIMDb        string       `yaml:"test_imdb"`
	RequireIMDb     bool         `yaml:"require_imdb"`
	JSON            *JSONMapping `yaml:"json"`
}

type rawIndexersDoc struct {
	Indexers []rawIndexerConfig `yaml:"indexers"`
}

// LoadIndexersFile parses a user-supplied YAML indexer configuration file.
// An empty path returns an empty slice without error.
func LoadIndexersFile(path string) ([]IndexerConfig, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read indexers file %s: %w", path, err)
	}
	list, err := LoadIndexersBytes(raw)
	if err != nil {
		return nil, fmt.Errorf("parse indexers file %s: %w", path, err)
	}
	return list, nil
}

// LoadIndexersBytes parses a user-supplied YAML indexer list from raw bytes.
func LoadIndexersBytes(raw []byte) ([]IndexerConfig, error) {
	var doc rawIndexersDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil || len(doc.Indexers) == 0 {
		var list []rawIndexerConfig
		if lerr := yaml.Unmarshal(raw, &list); lerr == nil && len(list) > 0 {
			doc.Indexers = list
		} else if err != nil {
			return nil, err
		}
	}
	out := make([]IndexerConfig, 0, len(doc.Indexers))
	seen := map[string]bool{}
	for i, r := range doc.Indexers {
		u := strings.TrimSpace(r.URL)
		if u == "" {
			continue
		}
		name := strings.TrimSpace(r.Name)
		if name == "" {
			name = fmt.Sprintf("Indexer %d", i+1)
		}
		id := strings.TrimSpace(r.ID)
		if id == "" {
			id = slugifyIndexer(name)
		}
		if seen[id] {
			id = fmt.Sprintf("%s-%d", id, i+1)
		}
		seen[id] = true

		typ := strings.ToLower(strings.TrimSpace(r.Type))
		if typ == "" {
			typ = "torznab"
		}
		method := strings.ToUpper(strings.TrimSpace(r.Method))
		if method == "" {
			method = http.MethodGet
		}
		enabled := true
		if r.Enabled != nil {
			enabled = *r.Enabled
		}
		out = append(out, IndexerConfig{
			ID:              id,
			Name:            name,
			Type:            typ,
			URL:             u,
			MirrorURLs:      r.MirrorURLs,
			TrendingURL:     strings.TrimSpace(r.TrendingURL),
			TrendingMirrors: r.TrendingMirrors,
			Method:          method,
			Body:            r.Body,
			APIKey:          strings.TrimSpace(r.APIKey),
			Categories:      r.Categories,
			Trackers:        r.Trackers,
			Enabled:         enabled,
			TestQuery:       strings.TrimSpace(r.TestQuery),
			TestIMDb:        strings.TrimSpace(r.TestIMDb),
			RequireIMDb:     r.RequireIMDb,
			Source:          "file",
			JSON:            r.JSON,
		})
	}
	return out, nil
}

func slugifyIndexer(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 && b.String()[b.Len()-1] != '-' {
			b.WriteByte('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "indexer"
	}
	return res
}

// MatchesKind reports whether idx should participate in a search for kind
// ("anime", "shows", "movie"). Empty categories or numeric-only Torznab
// category IDs match all kinds.
func (idx IndexerConfig) MatchesKind(kind string) bool {
	if len(idx.Categories) == 0 {
		return true
	}
	want := strings.ToLower(strings.TrimSpace(kind))
	hasLogical := false
	for _, raw := range idx.Categories {
		c := strings.ToLower(strings.TrimSpace(raw))
		switch c {
		case "anime", "shows", "movie", "movies", "tv":
			hasLogical = true
			if c == want || (c == "movies" && want == "movie") || (c == "tv" && want == "shows") {
				return true
			}
		}
	}
	return !hasLogical
}

// Meta converts an IndexerConfig to its public IndexerMeta summary.
func (idx IndexerConfig) Meta() IndexerMeta {
	cats := append([]string(nil), idx.Categories...)
	if len(cats) == 0 {
		cats = []string{"anime", "shows", "movie"}
	}
	typ := strings.ToLower(strings.TrimSpace(idx.Type))
	if typ == "" {
		typ = "torznab"
	}
	return IndexerMeta{
		ID:         idx.ID,
		Name:       idx.Name,
		Type:       typ,
		Categories: cats,
		Source:     idx.Source,
	}
}

// ToTorznab converts an IndexerConfig to a TorznabIndexer descriptor.
func (idx IndexerConfig) ToTorznab() TorznabIndexer {
	return TorznabIndexer{
		ID:         idx.ID,
		Name:       idx.Name,
		URL:        idx.URL,
		APIKey:     idx.APIKey,
		Categories: idx.Categories,
		Enabled:    idx.Enabled,
	}
}

// --- Generic Torrent RSS 2.0 Adapter ---

// ParseGenericRSS parses a standard or namespaced Torrent RSS 2.0 feed into
// Release items. It supports standard <enclosure>, <link>, <guid>, <description>
// magnet/size extraction, and namespace-agnostic <seeders>, <leechers>, <size>,
// <trusted>, and <infoHash> child elements.
func ParseGenericRSS(raw []byte, indexerName string, trackers []string) ([]Release, error) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity

	var out []Release
	inItem := false
	var (
		title, link, guid, pubDate, desc, enclosureURL, enclosureLen string
		seeders, leechers                                            int
		sizeStr, infoHash                                            string
		trusted                                                      bool
	)

	flush := func() {
		dl := strings.TrimSpace(enclosureURL)
		if dl == "" {
			dl = strings.TrimSpace(link)
		}
		if dl == "" || (!strings.HasPrefix(dl, "magnet:") && !strings.HasPrefix(dl, "http://") && !strings.HasPrefix(dl, "https://")) {
			if m := reDescMagnet.FindStringSubmatch(desc); len(m) == 2 {
				dl = m[1]
			}
		}
		hash := strings.ToLower(strings.TrimSpace(infoHash))
		if hash == "" {
			hash = strings.ToLower(ExtractHash(dl))
		}
		if hash == "" {
			if m := reDescMagnet.FindStringSubmatch(desc); len(m) == 2 {
				hash = strings.ToLower(ExtractHash(m[1]))
			}
		}
		if dl == "" && hash != "" {
			dl = BuildMagnet(hash, strings.TrimSpace(title), trackers...)
		}
		if strings.TrimSpace(title) == "" || dl == "" {
			return
		}
		sz := parseTorznabSize(sizeStr)
		if sz == 0 {
			sz = parseTorznabSize(enclosureLen)
		}
		if sz == 0 {
			if m := reDescSize.FindStringSubmatch(desc); len(m) == 2 {
				sz = ParseHumanSize(m[1])
			}
		}
		szHuman := strings.TrimSpace(sizeStr)
		if szHuman == "" || parseTorznabSize(szHuman) == sz && sz > 0 && !reSize.MatchString(szHuman) {
			szHuman = FormatBytes(sz)
		}
		t := strings.TrimSpace(title)
		out = append(out, Release{
			Title:       t,
			Indexer:     indexerName,
			DownloadURL: dl,
			InfoHash:    hash,
			InfoURL:     strings.TrimSpace(guid),
			SizeBytes:   sz,
			SizeHuman:   szHuman,
			Seeders:     seeders,
			Leechers:    leechers,
			Trusted:     trusted,
			Quality:     extractQuality(t),
			Group:       extractGroup(t),
			PubDate:     strings.TrimSpace(pubDate),
		})
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			if len(out) > 0 {
				return out, nil
			}
			return nil, err
		}
		switch el := tok.(type) {
		case xml.StartElement:
			local := strings.ToLower(el.Name.Local)
			if local == "item" {
				inItem = true
				title, link, guid, pubDate, desc, enclosureURL, enclosureLen = "", "", "", "", "", "", ""
				seeders, leechers = 0, 0
				sizeStr, infoHash = "", ""
				trusted = false
				continue
			}
			if !inItem {
				continue
			}
			if local == "enclosure" {
				for _, a := range el.Attr {
					switch strings.ToLower(a.Name.Local) {
					case "url":
						enclosureURL = a.Value
					case "length":
						enclosureLen = a.Value
					}
				}
				continue
			}
			var val string
			if err := dec.DecodeElement(&val, &el); err != nil {
				continue
			}
			val = strings.TrimSpace(val)
			switch local {
			case "title":
				if title == "" {
					title = val
				}
			case "link":
				if link == "" {
					link = val
				}
			case "guid":
				if guid == "" {
					guid = val
				}
			case "pubdate":
				pubDate = val
			case "description":
				desc = val
			case "seeders":
				seeders = parseTorznabInt(val)
			case "leechers":
				leechers = parseTorznabInt(val)
			case "size":
				if sizeStr == "" {
					sizeStr = val
				}
			case "infohash":
				if infoHash == "" {
					infoHash = val
				}
			case "trusted":
				trusted = strings.EqualFold(val, "yes") || strings.EqualFold(val, "true") || val == "1"
			}
		case xml.EndElement:
			if strings.EqualFold(el.Name.Local, "item") && inItem {
				flush()
				inItem = false
			}
		}
	}
	return out, nil
}

// --- Generic Declarative JSON REST Adapter ---

func renderTemplate(tmpl, query, imdbID string, season, ep int, forURL bool) string {
	imdbDigits := normalizeIMDBID(imdbID)
	qVal := strings.TrimSpace(query)
	qEsc := qVal
	if forURL {
		qEsc = url.QueryEscape(qVal)
	}
	qJSON, _ := json.Marshal(qVal)

	r := strings.NewReplacer(
		"{query}", qEsc,
		"{query_raw}", qVal,
		"{query_json}", string(qJSON),
		"{imdb}", url.QueryEscape(strings.TrimSpace(imdbID)),
		"{imdb_digits}", url.QueryEscape(imdbDigits),
		"{season}", strconv.Itoa(season),
		"{episode}", strconv.Itoa(ep),
	)
	return r.Replace(tmpl)
}

func jsonLookup(root any, path string) (any, bool) {
	path = strings.TrimSpace(path)
	if path == "" {
		return root, true
	}
	cur := root
	for _, seg := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		next, ok := m[seg]
		if !ok {
			return nil, false
		}
		cur = next
	}
	return cur, true
}

func jsonStr(m map[string]any, path string) string {
	if path == "" {
		return ""
	}
	v, ok := jsonLookup(m, path)
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		return ""
	}
}

func jsonInt64(m map[string]any, path string) int64 {
	if path == "" {
		return 0
	}
	v, ok := jsonLookup(m, path)
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case float64:
		return int64(x)
	case string:
		return parseTorznabSize(x)
	default:
		return 0
	}
}

func jsonFloat(m map[string]any, path string) float64 {
	if path == "" {
		return 0
	}
	v, ok := jsonLookup(m, path)
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case float64:
		return x
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	default:
		return 0
	}
}

// ParseGenericJSON extracts Releases (and optional CatalogMovies when nested
// movie items are configured) from a JSON API response using idx.JSON mapping.
func ParseGenericJSON(raw []byte, idx IndexerConfig, season, episode int) ([]CatalogMovie, []Release, error) {
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, nil, err
	}
	jm := idx.JSON
	if jm == nil {
		jm = &JSONMapping{}
	}

	var rows []map[string]any
	switch strings.TrimSpace(jm.ItemsPath) {
	case "object_values":
		if m, ok := parsed.(map[string]any); ok {
			for _, v := range m {
				if row, ok := v.(map[string]any); ok {
					rows = append(rows, row)
				}
			}
		}
	default:
		target, ok := jsonLookup(parsed, jm.ItemsPath)
		if !ok {
			return nil, nil, nil
		}
		if arr, ok := target.([]any); ok {
			for _, elem := range arr {
				if row, ok := elem.(map[string]any); ok {
					rows = append(rows, row)
				}
			}
		}
	}

	titleKey := jm.Title
	if titleKey == "" {
		titleKey = "title"
	}

	var movies []CatalogMovie
	var rels []Release

	for _, row := range rows {
		title := jsonStr(row, titleKey)
		if title == "" {
			continue
		}
		if jm.EpisodeLabel != "" {
			if epLbl := jsonStr(row, jm.EpisodeLabel); epLbl != "" {
				title = fmt.Sprintf("%s - %s", title, epLbl)
			}
		}

		// Optional season/episode filter for TV JSON endpoints.
		rowSeason := int(jsonInt64(row, jm.Season))
		rowEp := int(jsonInt64(row, jm.Episode))
		if season > 0 && jm.Season != "" && rowSeason > 0 && rowSeason != season {
			continue
		}
		if episode > 0 && jm.Episode != "" && rowEp > 0 && rowEp != episode {
			continue
		}

		if jm.NestedItems != "" {
			nestedRaw, ok := jsonLookup(row, jm.NestedItems)
			if !ok {
				continue
			}
			nestedArr, ok := nestedRaw.([]any)
			if !ok {
				continue
			}
			year := int(jsonInt64(row, jm.NestedYear))
			cm := CatalogMovie{
				ID:        int(jsonInt64(row, jm.NestedID)),
				Title:     title,
				Year:      year,
				IMDbID:    jsonStr(row, jm.NestedIMDb),
				Rating:    jsonFloat(row, jm.NestedRating),
				Runtime:   int(jsonInt64(row, jm.NestedRuntime)),
				PosterURL: jsonStr(row, jm.NestedPoster),
				Summary:   jsonStr(row, jm.NestedSummary),
			}
			parentInfoURL := jsonStr(row, jm.NestedURL)
			if parentInfoURL == "" {
				parentInfoURL = jsonStr(row, jm.InfoURL)
			}
			if parentInfoURL != "" && jm.InfoURLPrefix != "" && !strings.HasPrefix(parentInfoURL, "http") {
				parentInfoURL = jm.InfoURLPrefix + parentInfoURL
			}

			for _, ne := range nestedArr {
				nm, ok := ne.(map[string]any)
				if !ok {
					continue
				}
				qual := jsonStr(nm, jm.NestedQuality)
				if qual != "" && !strings.HasSuffix(strings.ToLower(qual), "p") && isDigits(qual) {
					qual += "p"
				}
				ntype := jsonStr(nm, jm.NestedType)
				relTitle := title
				if year > 0 && !strings.Contains(relTitle, strconv.Itoa(year)) {
					relTitle = fmt.Sprintf("%s (%d)", relTitle, year)
				}
				if qual != "" {
					relTitle += " [" + qual
					if ntype != "" {
						relTitle += " " + ntype
					}
					relTitle += "]"
				}
				hash := strings.ToLower(jsonStr(nm, jm.NestedHash))
				dl := jsonStr(nm, jm.NestedDownload)
				if hash == "" && dl != "" {
					hash = strings.ToLower(ExtractHash(dl))
				}
				if dl == "" && hash != "" {
					dl = BuildMagnet(hash, relTitle, idx.Trackers...)
				}
				if dl == "" {
					continue
				}
				sz := jsonInt64(nm, jm.NestedSize)
				seeds := int(jsonInt64(nm, jm.NestedSeeders))
				leeches := int(jsonInt64(nm, jm.NestedLeechers))
				rel := Release{
					Title:       relTitle,
					Indexer:     idx.Name,
					DownloadURL: dl,
					InfoHash:    hash,
					InfoURL:     parentInfoURL,
					SizeBytes:   sz,
					SizeHuman:   FormatBytes(sz),
					Seeders:     seeds,
					Leechers:    leeches,
					Quality:     strings.ToLower(qual),
					Group:       extractGroup(relTitle),
					PubDate:     jsonStr(nm, jm.NestedPubDate),
				}
				if rel.Quality == "" {
					rel.Quality = extractQuality(relTitle)
				}
				cm.Torrents = append(cm.Torrents, rel)
				rels = append(rels, rel)
			}
			if jm.NestedYear != "" || jm.NestedPoster != "" {
				movies = append(movies, cm)
			}
			continue
		}

		hash := strings.ToLower(jsonStr(row, jm.InfoHash))
		if jm.SkipIfZeroHash && (hash == "" || strings.Trim(hash, "0") == "") {
			continue
		}
		dl := jsonStr(row, jm.DownloadURL)
		if dl == "" && jm.DownloadFallback != "" {
			dl = jsonStr(row, jm.DownloadFallback)
		}
		if hash == "" && dl != "" {
			hash = strings.ToLower(ExtractHash(dl))
		}
		if dl == "" && hash != "" {
			dl = BuildMagnet(hash, title, idx.Trackers...)
		}
		if dl == "" {
			continue
		}
		infoURL := jsonStr(row, jm.InfoURL)
		if infoURL != "" && jm.InfoURLPrefix != "" && !strings.HasPrefix(infoURL, "http") {
			infoURL = jm.InfoURLPrefix + infoURL
		}
		sz := jsonInt64(row, jm.Size)
		rels = append(rels, Release{
			Title:       title,
			Indexer:     idx.Name,
			DownloadURL: dl,
			InfoHash:    hash,
			InfoURL:     infoURL,
			SizeBytes:   sz,
			SizeHuman:   FormatBytes(sz),
			Seeders:     int(jsonInt64(row, jm.Seeders)),
			Leechers:    int(jsonInt64(row, jm.Leechers)),
			Quality:     extractQuality(title),
			Group:       extractGroup(title),
			Season:      rowSeason,
			Episode:     rowEp,
			PubDate:     jsonStr(row, jm.PubDate),
		})
	}
	return movies, rels, nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (c *Client) fetchURLWithMirrors(ctx context.Context, method, primary string, mirrors []string, body []byte) ([]byte, error) {
	urls := make([]string, 0, 1+len(mirrors))
	if primary != "" {
		urls = append(urls, primary)
	}
	for _, m := range mirrors {
		if m = strings.TrimSpace(m); m != "" {
			urls = append(urls, m)
		}
	}
	var lastErr error
	for _, u := range urls {
		var raw []byte
		var err error
		if strings.EqualFold(method, http.MethodPost) {
			raw, err = c.postJSONBytes(ctx, u, body)
		} else {
			raw, err = c.getBytes(ctx, u)
		}
		if err == nil {
			return raw, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		return nil, fmt.Errorf("indexer has no configured URL")
	}
	return nil, lastErr
}

func (c *Client) postJSONBytes(ctx context.Context, u string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Flintarr/1.0")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request %s: %s", RedactURLSecrets(u), strings.ReplaceAll(err.Error(), u, RedactURLSecrets(u)))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, RedactURLSecrets(u))
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

// SearchIndexer executes a search against a single configured indexer using
// its declared protocol ("torznab", "newznab", "rss", or "json").
func (c *Client) SearchIndexer(ctx context.Context, idx IndexerConfig, query, kind, imdbID string, season, ep int) ([]Release, error) {
	if idx.RequireIMDb && normalizeIMDBID(imdbID) == "" {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSpace(idx.Type)) {
	case "", "torznab", "newznab":
		return c.SearchTorznab(ctx, idx.ToTorznab(), query, kind, imdbID, season, ep)
	case "rss":
		primary := renderTemplate(idx.URL, query, imdbID, season, ep, true)
		mirrors := make([]string, len(idx.MirrorURLs))
		for i, m := range idx.MirrorURLs {
			mirrors[i] = renderTemplate(m, query, imdbID, season, ep, true)
		}
		raw, err := c.fetchURLWithMirrors(ctx, http.MethodGet, primary, mirrors, nil)
		if err != nil {
			return nil, err
		}
		return ParseGenericRSS(raw, idx.Name, idx.Trackers)
	case "json":
		primary := renderTemplate(idx.URL, query, imdbID, season, ep, true)
		mirrors := make([]string, len(idx.MirrorURLs))
		for i, m := range idx.MirrorURLs {
			mirrors[i] = renderTemplate(m, query, imdbID, season, ep, true)
		}
		var body []byte
		if strings.EqualFold(idx.Method, http.MethodPost) {
			body = []byte(renderTemplate(idx.Body, query, imdbID, season, ep, false))
		}
		raw, err := c.fetchURLWithMirrors(ctx, idx.Method, primary, mirrors, body)
		if err != nil {
			return nil, err
		}
		_, rels, err := ParseGenericJSON(raw, idx, season, ep)
		return rels, err
	default:
		return nil, fmt.Errorf("unsupported indexer type %q", idx.Type)
	}
}

// TestIndexer probes a single configured indexer for connectivity.
func (c *Client) TestIndexer(ctx context.Context, idx IndexerConfig) error {
	switch strings.ToLower(strings.TrimSpace(idx.Type)) {
	case "", "torznab", "newznab":
		return c.TestTorznab(ctx, idx.ToTorznab())
	default:
		q := idx.TestQuery
		if q == "" {
			q = "test"
		}
		imdb := idx.TestIMDb
		if imdb == "" && idx.RequireIMDb {
			imdb = "tt0133093"
		}
		_, err := c.SearchIndexer(ctx, idx, q, "shows", imdb, 0, 0)
		return err
	}
}

// SearchMovieCatalog queries any enabled catalog-capable JSON movie indexers
// (those declaring json.nested_items) for structured movie cards with torrents.
func (c *Client) SearchMovieCatalog(ctx context.Context, indexers []IndexerConfig, query string) ([]CatalogMovie, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil
	}
	var all []CatalogMovie
	var lastErr error
	for _, idx := range indexers {
		if !idx.Enabled || strings.ToLower(idx.Type) != "json" || idx.JSON == nil || idx.JSON.NestedItems == "" || !idx.MatchesKind("movie") {
			continue
		}
		primary := renderTemplate(idx.URL, q, "", 0, 0, true)
		mirrors := make([]string, len(idx.MirrorURLs))
		for i, m := range idx.MirrorURLs {
			mirrors[i] = renderTemplate(m, q, "", 0, 0, true)
		}
		raw, err := c.fetchURLWithMirrors(ctx, idx.Method, primary, mirrors, nil)
		if err != nil {
			lastErr = err
			continue
		}
		ms, _, err := ParseGenericJSON(raw, idx, 0, 0)
		if err != nil {
			lastErr = err
			continue
		}
		all = append(all, ms...)
	}
	if len(all) == 0 && lastErr != nil {
		return nil, lastErr
	}
	return all, nil
}

// TrendingMovies queries any enabled catalog-capable JSON movie indexer that
// defines a trending_url. Returns an empty slice when none are configured.
func (c *Client) TrendingMovies(ctx context.Context, indexers []IndexerConfig) ([]CatalogMovie, error) {
	var all []CatalogMovie
	var lastErr error
	for _, idx := range indexers {
		if !idx.Enabled || strings.ToLower(idx.Type) != "json" || idx.JSON == nil || idx.TrendingURL == "" {
			continue
		}
		raw, err := c.fetchURLWithMirrors(ctx, http.MethodGet, idx.TrendingURL, idx.TrendingMirrors, nil)
		if err != nil {
			lastErr = err
			continue
		}
		ms, _, err := ParseGenericJSON(raw, idx, 0, 0)
		if err != nil {
			lastErr = err
			continue
		}
		all = append(all, ms...)
	}
	if len(all) == 0 && lastErr != nil {
		return nil, lastErr
	}
	return all, nil
}
