package search

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// TorznabIndexer describes a user-supplied Torznab-compatible indexer, such as
// a direct Newznab/Torznab endpoint or a Prowlarr/Jackett proxy URL.
type TorznabIndexer struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	URL        string   `json:"url"`
	APIKey     string   `json:"api_key,omitempty"`
	Categories []string `json:"categories,omitempty"`
	Enabled    bool     `json:"enabled"`
}

type torznabRSS struct {
	Channel struct {
		Items []torznabItem `xml:"item"`
	} `xml:"channel"`
}

type torznabItem struct {
	Title     string        `xml:"title"`
	Link      string        `xml:"link"`
	GUID      string        `xml:"guid"`
	Comments  string        `xml:"comments"`
	PubDate   string        `xml:"pubDate"`
	Size      string        `xml:"size"`
	Enclosure torznabEnclos `xml:"enclosure"`
	Attrs     []torznabAttr `xml:"attr"`
}

type torznabEnclos struct {
	URL    string `xml:"url,attr"`
	Length string `xml:"length,attr"`
}

type torznabAttr struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

// ParseTorznabXML parses a Torznab RSS response into releases. It tolerates
// common feed quirks by using a lenient XML decoder with HTML entities enabled.
func ParseTorznabXML(raw []byte, indexerName string) ([]Release, error) {
	var feed torznabRSS
	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	if err := dec.Decode(&feed); err != nil {
		return nil, err
	}

	out := make([]Release, 0, len(feed.Channel.Items))
	for _, it := range feed.Channel.Items {
		attrs := make(map[string]string, len(it.Attrs))
		for _, a := range it.Attrs {
			name := strings.ToLower(strings.TrimSpace(a.Name))
			if name == "" {
				continue
			}
			attrs[name] = strings.TrimSpace(a.Value)
		}

		dl := strings.TrimSpace(attrs["magneturl"])
		if dl == "" {
			dl = strings.TrimSpace(it.Enclosure.URL)
		}
		if dl == "" {
			dl = strings.TrimSpace(it.Link)
		}
		if dl == "" {
			continue
		}

		hash := strings.ToLower(strings.TrimSpace(attrs["infohash"]))
		if hash == "" {
			hash = strings.ToLower(ExtractHash(dl))
		}

		var sizeBytes int64
		if v := attrs["size"]; v != "" {
			sizeBytes = parseTorznabSize(v)
		}
		if sizeBytes == 0 {
			sizeBytes = parseTorznabSize(it.Size)
		}
		if sizeBytes == 0 {
			sizeBytes = parseTorznabSize(it.Enclosure.Length)
		}

		seeders := parseTorznabInt(attrs["seeders"])
		peers := parseTorznabInt(attrs["peers"])
		leechers := peers - seeders
		if leechers < 0 {
			leechers = 0
		}

		title := strings.TrimSpace(it.Title)
		infoURL := strings.TrimSpace(it.GUID)
		if infoURL == "" {
			infoURL = strings.TrimSpace(it.Comments)
		}

		out = append(out, Release{
			Title:       title,
			Indexer:     indexerName,
			DownloadURL: dl,
			InfoHash:    hash,
			InfoURL:     infoURL,
			SizeBytes:   sizeBytes,
			SizeHuman:   FormatBytes(sizeBytes),
			Seeders:     seeders,
			Leechers:    leechers,
			Quality:     extractQuality(title),
			Group:       extractGroup(title),
			PubDate:     strings.TrimSpace(it.PubDate),
		})
	}
	return out, nil
}

func parseTorznabSize(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n < 0 {
			return 0
		}
		return n
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		if f < 0 {
			return 0
		}
		return int64(f)
	}
	return ParseHumanSize(s)
}

func parseTorznabInt(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func torznabSearchType(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "movie":
		return "movie"
	case "shows":
		return "tvsearch"
	default:
		return "search"
	}
}

func normalizeIMDBID(imdbID string) string {
	s := strings.TrimSpace(imdbID)
	if len(s) >= 2 && strings.EqualFold(s[:2], "tt") {
		s = s[2:]
	}
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// TorznabCaps holds parsed capability metadata returned by ?t=caps.
type TorznabCaps struct {
	SearchAvailable   bool              `json:"search_available"`
	TVSearchAvailable bool              `json:"tv_search_available"`
	MovieAvailable    bool              `json:"movie_available"`
	Categories        []TorznabCategory `json:"categories,omitempty"`
}

// TorznabCategory is a single category entry advertised by a Torznab endpoint.
type TorznabCategory struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type torznabCapsXML struct {
	Searching struct {
		Search *struct {
			Available string `xml:"available,attr"`
		} `xml:"search"`
		TVSearch *struct {
			Available string `xml:"available,attr"`
		} `xml:"tv-search"`
		MovieSearch *struct {
			Available string `xml:"available,attr"`
		} `xml:"movie-search"`
	} `xml:"searching"`
	Categories struct {
		List []struct {
			ID     string `xml:"id,attr"`
			Name   string `xml:"name,attr"`
			Subcat []struct {
				ID   string `xml:"id,attr"`
				Name string `xml:"name,attr"`
			} `xml:"subcat"`
		} `xml:"category"`
	} `xml:"categories"`
}

// ParseTorznabCaps parses a Torznab ?t=caps XML response.
func ParseTorznabCaps(raw []byte) (TorznabCaps, error) {
	if !bytes.Contains(bytes.ToLower(raw), []byte("<caps")) {
		return TorznabCaps{}, fmt.Errorf("torznab caps response missing <caps> element")
	}
	var doc torznabCapsXML
	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	if err := dec.Decode(&doc); err != nil {
		return TorznabCaps{}, err
	}
	isYes := func(v string) bool {
		return strings.EqualFold(strings.TrimSpace(v), "yes") || strings.EqualFold(strings.TrimSpace(v), "true") || strings.TrimSpace(v) == "1"
	}
	caps := TorznabCaps{}
	if doc.Searching.Search != nil {
		caps.SearchAvailable = isYes(doc.Searching.Search.Available)
	}
	if doc.Searching.TVSearch != nil {
		caps.TVSearchAvailable = isYes(doc.Searching.TVSearch.Available)
	}
	if doc.Searching.MovieSearch != nil {
		caps.MovieAvailable = isYes(doc.Searching.MovieSearch.Available)
	}
	for _, cat := range doc.Categories.List {
		if id := strings.TrimSpace(cat.ID); id != "" {
			caps.Categories = append(caps.Categories, TorznabCategory{ID: id, Name: strings.TrimSpace(cat.Name)})
		}
		for _, sub := range cat.Subcat {
			if id := strings.TrimSpace(sub.ID); id != "" {
				caps.Categories = append(caps.Categories, TorznabCategory{ID: id, Name: strings.TrimSpace(sub.Name)})
			}
		}
	}
	return caps, nil
}

// matchesKind reports whether idx should be queried for a given search kind
// ("anime", "shows", "movie"). Empty categories or numeric-only Torznab
// category IDs match all kinds (unless logical kind names are also specified).
func (idx TorznabIndexer) matchesKind(kind string) bool {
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

// numericCategories returns any numeric Torznab category IDs (e.g. "2000", "5070")
// configured on the indexer so SearchTorznab can forward them via ?cat=...
func (idx TorznabIndexer) numericCategories() []string {
	var nums []string
	for _, raw := range idx.Categories {
		c := strings.TrimSpace(raw)
		if c == "" {
			continue
		}
		allDigits := true
		for _, r := range c {
			if r < '0' || r > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			nums = append(nums, c)
		}
	}
	return nums
}

// SearchTorznab queries a user-supplied Torznab indexer while preserving any
// query parameters already present on the configured URL.
func (c *Client) SearchTorznab(ctx context.Context, idx TorznabIndexer, query, kind, imdbID string, season, ep int) ([]Release, error) {
	parsed, err := url.Parse(strings.TrimSpace(idx.URL))
	if err != nil {
		return nil, err
	}
	params := parsed.Query()
	if idx.APIKey != "" {
		params.Set("apikey", idx.APIKey)
	}
	params.Set("t", torznabSearchType(kind))
	params.Set("q", strings.TrimSpace(query))
	if cats := idx.numericCategories(); len(cats) > 0 && params.Get("cat") == "" {
		params.Set("cat", strings.Join(cats, ","))
	}
	if id := normalizeIMDBID(imdbID); id != "" {
		params.Set("imdbid", id)
	}
	if season > 0 {
		params.Set("season", strconv.Itoa(season))
	}
	if ep > 0 {
		params.Set("ep", strconv.Itoa(ep))
	}
	parsed.RawQuery = params.Encode()

	raw, err := c.getBytes(ctx, parsed.String())
	if err != nil {
		return nil, err
	}
	return ParseTorznabXML(raw, idx.Name)
}

// FetchTorznabCaps queries ?t=caps on a Torznab indexer and returns parsed
// capabilities and advertised categories.
func (c *Client) FetchTorznabCaps(ctx context.Context, idx TorznabIndexer) (TorznabCaps, error) {
	parsed, err := url.Parse(strings.TrimSpace(idx.URL))
	if err != nil {
		return TorznabCaps{}, err
	}
	params := parsed.Query()
	params.Set("t", "caps")
	if idx.APIKey != "" {
		params.Set("apikey", idx.APIKey)
	}
	parsed.RawQuery = params.Encode()

	raw, err := c.getBytes(ctx, parsed.String())
	if err != nil {
		return TorznabCaps{}, err
	}
	caps, err := ParseTorznabCaps(raw)
	if err != nil {
		return TorznabCaps{}, fmt.Errorf("torznab caps from %q: %w", idx.Name, err)
	}
	return caps, nil
}

// TestTorznab performs a Torznab capabilities request to validate an indexer.
func (c *Client) TestTorznab(ctx context.Context, idx TorznabIndexer) error {
	_, err := c.FetchTorznabCaps(ctx, idx)
	return err
}
