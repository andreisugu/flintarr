package metadata

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// CatalogDiscoverResult is a lightweight, keyless metadata search result for
// books, comics/manga, and music used by the add-media UI.
type CatalogDiscoverResult struct {
	Type        string            `json:"type"` // "book" | "comic" | "music"
	Title       string            `json:"title"`
	Subtitle    string            `json:"subtitle,omitempty"`
	Year        int               `json:"year,omitempty"`
	PosterURL   string            `json:"poster_url,omitempty"`
	Overview    string            `json:"overview,omitempty"`
	Rating      float64           `json:"rating,omitempty"`
	Status      string            `json:"status,omitempty"`
	ExternalIDs map[string]string `json:"external_ids,omitempty"`
}

const (
	catalogMetaTimeout             = 8 * time.Second
	maxCatalogResults              = 12
	catalogUserAgent               = "Flintarr/1.3 (https://github.com/andreisugu/flintarr)"
	openLibrarySearchBaseURL       = "https://openlibrary.org/search.json"
	openLibrarySearchFields        = "key,title,author_name,first_publish_year,isbn,cover_i,ratings_average"
	musicBrainzReleaseGroupBaseURL = "https://musicbrainz.org/ws/2/release-group"
)

const aniListMangaQuery = `
query ($q: String) {
  Page(perPage: 12) {
    media(search: $q, type: MANGA) {
      id
      title { english romaji }
      startDate { year }
      averageScore
      status
      chapters
      volumes
      coverImage { large }
      description(asHtml: false)
    }
  }
}`

type openLibrarySearchResponse struct {
	Docs []struct {
		Key              string   `json:"key"`
		Title            string   `json:"title"`
		AuthorName       []string `json:"author_name"`
		FirstPublishYear int      `json:"first_publish_year"`
		ISBN             []string `json:"isbn"`
		CoverID          int      `json:"cover_i"`
		RatingsAverage   float64  `json:"ratings_average"`
	} `json:"docs"`
}

type aniListMangaResponse struct {
	Data struct {
		Page struct {
			Media []struct {
				ID    int `json:"id"`
				Title struct {
					English string `json:"english"`
					Romaji  string `json:"romaji"`
				} `json:"title"`
				StartDate struct {
					Year int `json:"year"`
				} `json:"startDate"`
				AverageScore int    `json:"averageScore"`
				Status       string `json:"status"`
				Chapters     int    `json:"chapters"`
				Volumes      int    `json:"volumes"`
				CoverImage   struct {
					Large string `json:"large"`
				} `json:"coverImage"`
				Description string `json:"description"`
			} `json:"media"`
		} `json:"Page"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

type musicBrainzReleaseGroupResponse struct {
	ReleaseGroups []struct {
		ID               string `json:"id"`
		Title            string `json:"title"`
		FirstReleaseDate string `json:"first-release-date"`
		PrimaryType      string `json:"primary-type"`
		ArtistCredit     []struct {
			Name string `json:"name"`
		} `json:"artist-credit"`
	} `json:"release-groups"`
}

func catalogHTTPClient(m *Manager) *http.Client {
	if m != nil && m.http != nil {
		return m.http
	}
	return &http.Client{Timeout: catalogMetaTimeout}
}

// SearchBooksMeta searches OpenLibrary for books without any API key.
func (m *Manager) SearchBooksMeta(ctx context.Context, query string) ([]CatalogDiscoverResult, error) {
	return searchBooksMeta(ctx, catalogHTTPClient(m), query, openLibrarySearchBaseURL)
}

// SearchComicsMeta searches AniList for manga/comics without any API key.
func (m *Manager) SearchComicsMeta(ctx context.Context, query string) ([]CatalogDiscoverResult, error) {
	return searchComicsMeta(ctx, catalogHTTPClient(m), query, aniListGraphQLEndpoint)
}

// SearchMusicMeta searches MusicBrainz release groups without any API key.
func (m *Manager) SearchMusicMeta(ctx context.Context, query string) ([]CatalogDiscoverResult, error) {
	return searchMusicMeta(ctx, catalogHTTPClient(m), query, musicBrainzReleaseGroupBaseURL)
}

// SearchLibraryMeta dispatches a library catalog search by media type.
func (m *Manager) SearchLibraryMeta(ctx context.Context, mediaType, query string) ([]CatalogDiscoverResult, error) {
	if cleanCatalogQuery(query) == "" {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "book", "books":
		return m.SearchBooksMeta(ctx, query)
	case "comic", "comics", "manga":
		return m.SearchComicsMeta(ctx, query)
	case "music":
		return m.SearchMusicMeta(ctx, query)
	default:
		return nil, fmt.Errorf("unsupported library media type %q", mediaType)
	}
}

func cleanCatalogQuery(query string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(query)), " ")
}

func searchBooksMeta(ctx context.Context, client *http.Client, query, baseURL string) ([]CatalogDiscoverResult, error) {
	q := cleanCatalogQuery(query)
	if q == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, catalogMetaTimeout)
	defer cancel()

	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil {
		return nil, err
	}
	qs := u.Query()
	qs.Set("q", q)
	qs.Set("limit", strconv.Itoa(maxCatalogResults))
	qs.Set("fields", openLibrarySearchFields)
	u.RawQuery = qs.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", catalogUserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer drainAndClose(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("openlibrary search HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	results, err := parseOpenLibraryBooks(raw)
	if err != nil {
		return nil, err
	}
	return dedupeCatalogResults(results), nil
}

func parseOpenLibraryBooks(raw []byte) ([]CatalogDiscoverResult, error) {
	var out openLibrarySearchResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	results := make([]CatalogDiscoverResult, 0, len(out.Docs))
	for _, doc := range out.Docs {
		title := strings.TrimSpace(doc.Title)
		if title == "" {
			continue
		}
		authors := make([]string, 0, 2)
		for _, author := range doc.AuthorName {
			author = strings.TrimSpace(author)
			if author == "" {
				continue
			}
			authors = append(authors, author)
			if len(authors) == 2 {
				break
			}
		}
		poster := ""
		if doc.CoverID > 0 {
			poster = fmt.Sprintf("https://covers.openlibrary.org/b/id/%d-M.jpg", doc.CoverID)
		}
		rating := 0.0
		if doc.RatingsAverage > 0 {
			rating = math.Round(doc.RatingsAverage*2*10) / 10
		}
		external := map[string]string{}
		if key := strings.TrimSpace(doc.Key); key != "" {
			external["openlibrary"] = key
		}
		if len(doc.ISBN) > 0 {
			if isbn := strings.TrimSpace(doc.ISBN[0]); isbn != "" {
				external["isbn"] = isbn
			}
		}
		if len(external) == 0 {
			external = nil
		}
		results = append(results, CatalogDiscoverResult{
			Type:        "book",
			Title:       title,
			Subtitle:    strings.Join(authors, ", "),
			Year:        doc.FirstPublishYear,
			PosterURL:   poster,
			Rating:      rating,
			ExternalIDs: external,
		})
	}
	return results, nil
}

func searchComicsMeta(ctx context.Context, client *http.Client, query, baseURL string) ([]CatalogDiscoverResult, error) {
	q := cleanCatalogQuery(query)
	if q == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, catalogMetaTimeout)
	defer cancel()

	payload, err := json.Marshal(map[string]any{
		"query":     aniListMangaQuery,
		"variables": map[string]any{"q": q},
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", catalogUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer drainAndClose(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("anilist manga search HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	results, err := parseAniListManga(raw)
	if err != nil {
		return nil, err
	}
	return dedupeCatalogResults(results), nil
}

func parseAniListManga(raw []byte) ([]CatalogDiscoverResult, error) {
	var out aniListMangaResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	media := out.Data.Page.Media
	if len(media) == 0 && len(out.Errors) > 0 {
		return nil, fmt.Errorf("anilist manga search: %s", out.Errors[0].Message)
	}
	results := make([]CatalogDiscoverResult, 0, len(media))
	for _, nd := range media {
		title := strings.TrimSpace(nd.Title.English)
		romaji := strings.TrimSpace(nd.Title.Romaji)
		if title == "" {
			title = romaji
			romaji = ""
		} else if strings.EqualFold(title, romaji) {
			romaji = ""
		}
		if title == "" {
			continue
		}
		var parts []string
		if nd.Volumes > 0 {
			parts = append(parts, fmt.Sprintf("%d vols", nd.Volumes))
		}
		if nd.Chapters > 0 {
			parts = append(parts, fmt.Sprintf("%d ch", nd.Chapters))
		}
		subtitle := strings.Join(parts, " · ")
		if subtitle == "" {
			subtitle = romaji
		}
		rating := 0.0
		if nd.AverageScore > 0 {
			rating = float64(nd.AverageScore) / 10
		}
		var external map[string]string
		if nd.ID > 0 {
			external = map[string]string{"anilist": strconv.Itoa(nd.ID)}
		}
		results = append(results, CatalogDiscoverResult{
			Type:        "comic",
			Title:       title,
			Subtitle:    subtitle,
			Year:        nd.StartDate.Year,
			PosterURL:   strings.TrimSpace(nd.CoverImage.Large),
			Overview:    truncate(cleanHTML(nd.Description), 360),
			Rating:      rating,
			Status:      strings.ToLower(strings.TrimSpace(nd.Status)),
			ExternalIDs: external,
		})
	}
	return results, nil
}

func searchMusicMeta(ctx context.Context, client *http.Client, query, baseURL string) ([]CatalogDiscoverResult, error) {
	q := cleanCatalogQuery(query)
	if q == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, catalogMetaTimeout)
	defer cancel()

	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil {
		return nil, err
	}
	qs := u.Query()
	qs.Set("query", q)
	qs.Set("fmt", "json")
	qs.Set("limit", strconv.Itoa(maxCatalogResults))
	u.RawQuery = qs.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", catalogUserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer drainAndClose(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("musicbrainz search HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	results, err := parseMusicBrainzReleaseGroups(raw)
	if err != nil {
		return nil, err
	}
	return dedupeCatalogResults(results), nil
}

func parseMusicBrainzReleaseGroups(raw []byte) ([]CatalogDiscoverResult, error) {
	var out musicBrainzReleaseGroupResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	results := make([]CatalogDiscoverResult, 0, len(out.ReleaseGroups))
	for _, rg := range out.ReleaseGroups {
		title := strings.TrimSpace(rg.Title)
		if title == "" {
			continue
		}
		id := strings.TrimSpace(rg.ID)
		var artists []string
		for _, credit := range rg.ArtistCredit {
			if name := strings.TrimSpace(credit.Name); name != "" {
				artists = append(artists, name)
			}
		}
		subtitle := strings.Join(artists, ", ")
		primaryType := strings.TrimSpace(rg.PrimaryType)
		if primaryType != "" {
			if subtitle != "" {
				subtitle += " · " + primaryType
			} else {
				subtitle = primaryType
			}
		}
		year := 0
		if date := strings.TrimSpace(rg.FirstReleaseDate); len(date) >= 4 {
			if y, err := strconv.Atoi(date[:4]); err == nil {
				year = y
			}
		}
		poster := ""
		var external map[string]string
		if id != "" {
			poster = "https://coverartarchive.org/release-group/" + id + "/front-250"
			external = map[string]string{"mbid": id}
		}
		results = append(results, CatalogDiscoverResult{
			Type:        "music",
			Title:       title,
			Subtitle:    subtitle,
			Year:        year,
			PosterURL:   poster,
			Status:      primaryType,
			ExternalIDs: external,
		})
	}
	return results, nil
}

func dedupeCatalogResults(results []CatalogDiscoverResult) []CatalogDiscoverResult {
	out := make([]CatalogDiscoverResult, 0, minInt(maxCatalogResults, len(results)))
	index := make(map[string]int, len(results))
	for _, item := range results {
		item.Title = strings.TrimSpace(item.Title)
		if item.Title == "" {
			continue
		}
		key := item.Type + "|" + normalizeCatalogTitle(item.Title) + "|" + strconv.Itoa(item.Year)
		if pos, ok := index[key]; ok {
			out[pos] = mergeCatalogResult(out[pos], item)
			continue
		}
		if len(out) >= maxCatalogResults {
			continue
		}
		index[key] = len(out)
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeCatalogTitle(title string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(title)), " "))
}

func mergeCatalogResult(a, b CatalogDiscoverResult) CatalogDiscoverResult {
	if a.Type == "" {
		a.Type = b.Type
	}
	if a.Subtitle == "" {
		a.Subtitle = b.Subtitle
	}
	if a.Year == 0 {
		a.Year = b.Year
	}
	if a.PosterURL == "" {
		a.PosterURL = b.PosterURL
	}
	if a.Overview == "" {
		a.Overview = b.Overview
	}
	if a.Rating == 0 {
		a.Rating = b.Rating
	}
	if a.Status == "" {
		a.Status = b.Status
	}
	if len(a.ExternalIDs) == 0 {
		a.ExternalIDs = b.ExternalIDs
	} else if len(b.ExternalIDs) > 0 {
		merged := make(map[string]string, len(a.ExternalIDs)+len(b.ExternalIDs))
		for k, v := range a.ExternalIDs {
			merged[k] = v
		}
		for k, v := range b.ExternalIDs {
			if _, ok := merged[k]; !ok {
				merged[k] = v
			}
		}
		a.ExternalIDs = merged
	}
	return a
}
