package subtitles

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

type Subtitle struct {
	ID       string `json:"id"`
	Lang     string `json:"lang"`
	URL      string `json:"url"`
	Encoding string `json:"encoding,omitempty"`
}

type Client struct {
	http  *http.Client
	langs []string
}

// DefaultLang is the preferred subtitle language used when none is configured.
const DefaultLang = "eng"

// langAliases maps common ISO 639-1/639-2 variants onto one canonical tag so
// configured preferences match whatever the provider happens to return.
var langAliases = map[string]string{
	"en": "en", "eng": "en",
	"ro": "ro", "rum": "ro", "ron": "ro",
	"es": "es", "spa": "es",
	"fr": "fr", "fre": "fr", "fra": "fr",
	"de": "de", "ger": "de", "deu": "de",
	"pt": "pt", "por": "pt",
	"it": "it", "ita": "it",
	"ja": "ja", "jpn": "ja",
}

// NormalizeLang folds a language tag to its canonical form, dropping any region
// or encoding suffix ("en-US" -> "en"). Unknown tags are returned lowercased.
func NormalizeLang(lang string) string {
	l := strings.ToLower(strings.TrimSpace(lang))
	if i := strings.IndexAny(l, "-_."); i > 0 {
		l = l[:i]
	}
	if canon, ok := langAliases[l]; ok {
		return canon
	}
	return l
}

// New builds a subtitle client that ranks results by the configured preferred
// languages, which may be passed as separate arguments or as comma-separated lists.
func New(preferredLangs ...string) *Client {
	langs := make([]string, 0, len(preferredLangs))
	seen := map[string]bool{}
	for _, raw := range preferredLangs {
		for _, part := range strings.Split(raw, ",") {
			canon := NormalizeLang(part)
			if canon == "" || seen[canon] {
				continue
			}
			seen[canon] = true
			langs = append(langs, canon)
		}
	}
	if len(langs) == 0 {
		langs = []string{NormalizeLang(DefaultLang)}
	}
	return &Client{http: &http.Client{Timeout: 12 * time.Second}, langs: langs}
}

// Langs returns a copy of the configured preferred canonical language codes (e.g. ["en", "ro"]).
func (c *Client) Langs() []string {
	if c == nil || len(c.langs) == 0 {
		return []string{NormalizeLang(DefaultLang)}
	}
	return append([]string(nil), c.langs...)
}

// langRank returns the position of a language in the configured preference list,
// with unlisted languages sorted last.
func (c *Client) langRank(lang string) int {
	want := NormalizeLang(lang)
	for i, pref := range c.langs {
		if pref == want {
			return i
		}
	}
	return len(c.langs)
}

// Search queries OpenSubtitles v3 Stremio keyless JSON API by IMDb ID.
func (c *Client) Search(ctx context.Context, imdbID string, season, episode int) ([]Subtitle, error) {
	id := strings.TrimSpace(imdbID)
	if id == "" {
		return nil, fmt.Errorf("imdb_id is required for subtitle search")
	}
	if !strings.HasPrefix(id, "tt") {
		id = "tt" + id
	}
	var endpoint string
	if season > 0 && episode > 0 {
		endpoint = fmt.Sprintf("https://opensubtitles-v3.strem.io/subtitles/series/%s:%d:%d.json", url.PathEscape(id), season, episode)
	} else {
		endpoint = fmt.Sprintf("https://opensubtitles-v3.strem.io/subtitles/movie/%s.json", url.PathEscape(id))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Flintarr/3.0")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("opensubtitles HTTP %d", resp.StatusCode)
	}
	var out struct {
		Subtitles []struct {
			ID          string `json:"id"`
			Lang        string `json:"lang"`
			URL         string `json:"url"`
			SubEncoding string `json:"SubEncoding"`
		} `json:"subtitles"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	list := make([]Subtitle, 0, len(out.Subtitles))
	for _, s := range out.Subtitles {
		if s.URL == "" {
			continue
		}
		list = append(list, Subtitle{
			ID:       s.ID,
			Lang:     s.Lang,
			URL:      s.URL,
			Encoding: s.SubEncoding,
		})
	}
	// Rank by the configured preferred languages; ties keep provider order.
	sort.SliceStable(list, func(i, j int) bool {
		return c.langRank(list[i].Lang) < c.langRank(list[j].Lang)
	})
	if len(list) > 30 {
		list = list[:30]
	}
	return list, nil
}

func (c *Client) Download(ctx context.Context, subURL string) ([]byte, error) {
	u, err := url.Parse(strings.TrimSpace(subURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || !strings.HasSuffix(u.Hostname(), "strem.io") {
		return nil, fmt.Errorf("subtitle URL host must be *.strem.io")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, subURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Flintarr/3.0")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("subtitle download HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 2<<20))
}
