package lists

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	defaultAniListEndpoint = "https://graphql.anilist.co"
	maxRSSBytes            = 4 << 20
	maxEntries             = 200
)

// ImportListConfig describes a single keyless watchlist import source.
type ImportListConfig struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Type         string    `json:"type"` // "anilist" | "rss_movies" | "rss_shows"
	Username     string    `json:"username,omitempty"`
	Status       string    `json:"status,omitempty"`     // "PLANNING" | "CURRENT" | "" (both)
	URL          string    `json:"url,omitempty"`        // for "rss_movies" | "rss_shows"
	MediaType    string    `json:"media_type,omitempty"` // "anime" | "movie" | "shows"
	Quality      string    `json:"quality,omitempty"`    // e.g. "1080p"
	AutoMonitor  bool      `json:"auto_monitor"`
	Enabled      bool      `json:"enabled"`
	LastSyncedAt time.Time `json:"last_synced_at,omitempty"`
}

// ImportedEntry is a normalised watchlist entry produced by a Client fetch.
type ImportedEntry struct {
	Title       string            `json:"title"`
	Year        int               `json:"year,omitempty"`
	MediaType   string            `json:"media_type"` // "anime" | "movie" | "shows"
	ExternalIDs map[string]string `json:"external_ids,omitempty"`
	PosterURL   string            `json:"poster_url,omitempty"`
	Overview    string            `json:"overview,omitempty"`
	Rating      float64           `json:"rating,omitempty"`
}

// Client fetches watchlists from keyless remote sources.
type Client struct {
	// anilistEndpoint is overridable in tests; empty means the public AniList endpoint.
	anilistEndpoint string
	httpClient      *http.Client
}

// New returns a Client with a 10-second request timeout.
func New() *Client {
	return &Client{
		anilistEndpoint: defaultAniListEndpoint,
		httpClient:      &http.Client{Timeout: 10 * time.Second},
	}
}

func (c *Client) endpoint() string {
	if c != nil && strings.TrimSpace(c.anilistEndpoint) != "" {
		return c.anilistEndpoint
	}
	return defaultAniListEndpoint
}

func (c *Client) client() *http.Client {
	if c != nil && c.httpClient != nil {
		return c.httpClient
	}
	return &http.Client{Timeout: 10 * time.Second}
}

// Fetch retrieves and normalises entries for cfg.
func (c *Client) Fetch(ctx context.Context, cfg ImportListConfig) ([]ImportedEntry, error) {
	switch cfg.Type {
	case "anilist":
		return c.fetchAniList(ctx, cfg)
	case "rss_movies":
		return c.fetchFeed(ctx, cfg, "movie")
	case "rss_shows":
		return c.fetchFeed(ctx, cfg, "shows")
	default:
		return nil, fmt.Errorf("lists: unsupported import list type %q", cfg.Type)
	}
}

const anilistFields = `
		lists {
			entries {
				media {
					id
					title { romaji english }
					seasonYear
					description(asHtml: false)
					averageScore
					coverImage { large }
				}
			}
		}`

func anilistQuery(withStatus bool) string {
	args := `userName: $user, type: ANIME`
	header := `query ($user: String!)`
	if withStatus {
		args += `, status: $status`
		header = `query ($user: String!, $status: MediaListStatus)`
	}
	return header + ` { MediaListCollection(` + args + `) {` + anilistFields + ` } }`
}

type anilistResponse struct {
	Data struct {
		MediaListCollection struct {
			Lists []struct {
				Entries []struct {
					Media struct {
						ID    int `json:"id"`
						Title struct {
							Romaji  string `json:"romaji"`
							English string `json:"english"`
						} `json:"title"`
						SeasonYear   int    `json:"seasonYear"`
						Description  string `json:"description"`
						AverageScore int    `json:"averageScore"`
						CoverImage   struct {
							Large string `json:"large"`
						} `json:"coverImage"`
					} `json:"media"`
				} `json:"entries"`
			} `json:"lists"`
		} `json:"MediaListCollection"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

func (c *Client) fetchAniList(ctx context.Context, cfg ImportListConfig) ([]ImportedEntry, error) {
	user := strings.TrimSpace(cfg.Username)
	if user == "" {
		return nil, fmt.Errorf("lists: anilist import requires a username")
	}
	status := strings.ToUpper(strings.TrimSpace(cfg.Status))
	withStatus := status != ""
	if withStatus && status != "PLANNING" && status != "CURRENT" {
		return nil, fmt.Errorf("lists: unsupported anilist status %q", cfg.Status)
	}

	variables := map[string]any{"user": user}
	if withStatus {
		variables["status"] = status
	}
	payload, err := json.Marshal(map[string]any{
		"query":     anilistQuery(withStatus),
		"variables": variables,
	})
	if err != nil {
		return nil, fmt.Errorf("lists: encode anilist request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint(), bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("lists: build anilist request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("lists: anilist request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("lists: read anilist response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("lists: anilist returned HTTP %d", resp.StatusCode)
	}

	var parsed anilistResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("lists: decode anilist response: %w", err)
	}
	if len(parsed.Errors) > 0 {
		return nil, fmt.Errorf("lists: anilist error: %s", parsed.Errors[0].Message)
	}

	seen := make(map[int]struct{})
	entries := make([]ImportedEntry, 0)
	for _, list := range parsed.Data.MediaListCollection.Lists {
		for _, item := range list.Entries {
			m := item.Media
			if m.ID <= 0 {
				continue
			}
			if _, dup := seen[m.ID]; dup {
				continue
			}
			seen[m.ID] = struct{}{}

			title := strings.TrimSpace(m.Title.English)
			if title == "" {
				title = strings.TrimSpace(m.Title.Romaji)
			}
			entries = append(entries, ImportedEntry{
				Title:       title,
				Year:        m.SeasonYear,
				MediaType:   "anime",
				ExternalIDs: map[string]string{"anilist": strconv.Itoa(m.ID)},
				PosterURL:   m.CoverImage.Large,
				Overview:    cleanDescription(m.Description),
				Rating:      float64(m.AverageScore) / 10.0,
			})
			if len(entries) >= maxEntries {
				return entries, nil
			}
		}
	}
	return entries, nil
}

func cleanDescription(s string) string {
	s = html.UnescapeString(s)
	s = strings.TrimSpace(htmlTagRE.ReplaceAllString(s, " "))
	s = strings.TrimSpace(s)
	return s
}

type feedDoc struct {
	Channel struct {
		Items []feedItem `xml:"item"`
	} `xml:"channel"`
	Entries []feedItem `xml:"entry"`
}

type feedLink struct {
	Href string `xml:"href,attr"`
	Text string `xml:",chardata"`
}

// feedText collects all character data inside an element, including nested
// markup such as Atom HTML summaries (<summary><p>...</p></summary>).
type feedText string

func (t *feedText) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	var sb strings.Builder
	depth := 1
	for depth > 0 {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch v := tok.(type) {
		case xml.CharData:
			sb.Write(v)
		case xml.StartElement:
			depth++
			sb.WriteByte(' ')
		case xml.EndElement:
			depth--
			if depth > 0 {
				sb.WriteByte(' ')
			}
		}
	}
	*t = feedText(sb.String())
	return nil
}

type feedItem struct {
	Title       feedText   `xml:"title"`
	Links       []feedLink `xml:"link"`
	GUID        feedText   `xml:"guid"`
	ID          feedText   `xml:"id"`
	Description feedText   `xml:"description"`
	Summary     feedText   `xml:"summary"`
	Encoded     feedText   `xml:"encoded"`
	Content     feedText   `xml:"content"`
}

var (
	imdbIDRE     = regexp.MustCompile(`tt\d{7,9}`)
	htmlTagRE    = regexp.MustCompile(`<[^>]+>`)
	yearParenRE  = regexp.MustCompile(`(?s)^(.*?)\s*\(((?:19|20)\d{2})\)\s*$`)
	yearCommaRE  = regexp.MustCompile(`(?s)^(.*?),\s*((?:19|20)\d{2})\s*$`)
	titleTrimRE  = regexp.MustCompile(`^[\s\-–—:;,.]+|[\s\-–—:;,]+$`)
	whitespaceRE = regexp.MustCompile(`\s+`)
)

func (c *Client) fetchFeed(ctx context.Context, cfg ImportListConfig, mediaType string) ([]ImportedEntry, error) {
	rawURL := strings.TrimSpace(cfg.URL)
	if rawURL == "" {
		return nil, fmt.Errorf("lists: %s import requires a URL", cfg.Type)
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("lists: invalid feed URL %q", cfg.URL)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("lists: build feed request: %w", err)
	}
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml, text/xml, */*")

	resp, err := c.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("lists: feed request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("lists: feed returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRSSBytes+1))
	if err != nil {
		return nil, fmt.Errorf("lists: read feed: %w", err)
	}
	if len(body) > maxRSSBytes {
		return nil, fmt.Errorf("lists: feed exceeds %d bytes", maxRSSBytes)
	}

	var doc feedDoc
	dec := xml.NewDecoder(bytes.NewReader(body))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("lists: decode feed XML: %w", err)
	}

	items := doc.Channel.Items
	if len(items) == 0 {
		items = doc.Entries
	}

	seen := make(map[string]struct{})
	entries := make([]ImportedEntry, 0, len(items))
	for _, item := range items {
		link := ""
		for _, l := range item.Links {
			if href := strings.TrimSpace(l.Href); href != "" {
				link = href
				break
			}
			if text := strings.TrimSpace(l.Text); text != "" {
				link = text
				break
			}
		}
		rawTitle := strings.TrimSpace(html.UnescapeString(string(item.Title)))
		title, year := splitTitleYear(rawTitle)
		title = cleanTitle(title)
		if title == "" {
			continue
		}

		key := dedupeKey(title, year)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}

		entry := ImportedEntry{
			Title:     title,
			Year:      year,
			MediaType: mediaType,
		}
		// Search for an IMDb ID in link, guid, description and the other
		// descriptive fields, in that priority order.
		searchFields := []string{
			link,
			string(item.GUID),
			string(item.Description),
			string(item.ID),
			string(item.Summary),
			string(item.Encoded),
			string(item.Content),
		}
		for _, field := range searchFields {
			if id := imdbIDRE.FindString(field); id != "" {
				entry.ExternalIDs = map[string]string{"imdb": id}
				break
			}
		}
		overview := strings.TrimSpace(string(item.Description))
		if overview == "" {
			overview = strings.TrimSpace(string(item.Summary))
		}
		if overview == "" {
			overview = strings.TrimSpace(string(item.Content))
		}
		entry.Overview = cleanDescription(overview)

		entries = append(entries, entry)
		if len(entries) >= maxEntries {
			break
		}
	}
	return entries, nil
}

// splitTitleYear extracts a trailing "(YYYY)" or ", YYYY" year from title.
func splitTitleYear(title string) (string, int) {
	for _, re := range []*regexp.Regexp{yearParenRE, yearCommaRE} {
		if m := re.FindStringSubmatch(title); m != nil {
			y, err := strconv.Atoi(m[2])
			if err == nil {
				return m[1], y
			}
		}
	}
	return title, 0
}

func cleanTitle(title string) string {
	title = html.UnescapeString(title)
	title = htmlTagRE.ReplaceAllString(title, " ")
	title = whitespaceRE.ReplaceAllString(title, " ")
	title = strings.TrimSpace(title)
	title = titleTrimRE.ReplaceAllString(title, "")
	return strings.TrimSpace(title)
}

func dedupeKey(title string, year int) string {
	norm := strings.ToLower(whitespaceRE.ReplaceAllString(strings.TrimSpace(title), " "))
	if year > 0 {
		return norm + "|" + strconv.Itoa(year)
	}
	return norm
}
