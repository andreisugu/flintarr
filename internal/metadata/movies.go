package metadata

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// MovieDiscoverResult is a lightweight, keyless movie search result used by
// the add-movie UI.
type MovieDiscoverResult struct {
	Title     string  `json:"title"`
	Subtitle  string  `json:"subtitle,omitempty"`
	Year      int     `json:"year,omitempty"`
	IMDbID    string  `json:"imdb_id,omitempty"`
	AniListID int     `json:"anilist_id,omitempty"`
	PosterURL string  `json:"poster_url,omitempty"`
	Overview  string  `json:"overview,omitempty"`
	Rating    float64 `json:"rating,omitempty"`
	Status    string  `json:"status,omitempty"`
}

const (
	imdbSuggestionBaseURL  = "https://v3.sg.media-imdb.com/suggestion"
	aniListGraphQLEndpoint = "https://graphql.anilist.co"
	movieMetaTimeout       = 8 * time.Second
	maxMovieResults        = 12
)

const aniListMovieQuery = `
query ($q: String) {
  Page(perPage: 6) {
    media(search: $q, type: ANIME, format: MOVIE) {
      id
      title { english romaji }
      seasonYear
      averageScore
      status
      coverImage { large }
      description(asHtml: false)
    }
  }
}`

type imdbSuggestionResponse struct {
	D []struct {
		ID  string `json:"id"`
		L   string `json:"l"`
		Q   string `json:"q"`
		QID string `json:"qid"`
		S   string `json:"s"`
		Y   int    `json:"y"`
		I   *struct {
			ImageURL string `json:"imageUrl"`
		} `json:"i"`
	} `json:"d"`
}

type aniListMovieResponse struct {
	Data struct {
		Page struct {
			Media []struct {
				ID    int `json:"id"`
				Title struct {
					English string `json:"english"`
					Romaji  string `json:"romaji"`
				} `json:"title"`
				SeasonYear   int    `json:"seasonYear"`
				AverageScore int    `json:"averageScore"`
				Status       string `json:"status"`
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

// SearchMoviesMeta searches IMDb suggestions and AniList anime movies in
// parallel without any API keys, merging and deduplicating the results.
func (m *Manager) SearchMoviesMeta(ctx context.Context, query string) ([]MovieDiscoverResult, error) {
	client := &http.Client{Timeout: movieMetaTimeout}
	if m != nil && m.http != nil {
		client = m.http
	}
	return searchMoviesMeta(ctx, client, query, imdbSuggestionBaseURL, aniListGraphQLEndpoint)
}

func searchMoviesMeta(ctx context.Context, client *http.Client, query, imdbBaseURL, aniListEndpoint string) ([]MovieDiscoverResult, error) {
	q := cleanMovieQuery(query)
	if q == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, movieMetaTimeout)
	defer cancel()

	var (
		wg      sync.WaitGroup
		imdbRes []MovieDiscoverResult
		imdbErr error
		aniRes  []MovieDiscoverResult
		aniErr  error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		imdbRes, imdbErr = fetchIMDbMovieSuggestions(ctx, client, imdbBaseURL, q)
	}()
	go func() {
		defer wg.Done()
		aniRes, aniErr = fetchAniListMovies(ctx, client, aniListEndpoint, q)
	}()
	wg.Wait()

	if imdbErr != nil && aniErr != nil {
		return nil, fmt.Errorf("movie search failed: imdb: %v; anilist: %v", imdbErr, aniErr)
	}
	results := combineMovieResults(imdbRes, aniRes)
	return results, nil
}

func cleanMovieQuery(query string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(query)), " ")
}

func imdbSuggestionURL(baseURL, query string) string {
	first := "#"
	if query != "" {
		r, _ := utf8.DecodeRuneInString(strings.ToLower(query))
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			first = string(r)
		}
	}
	return strings.TrimRight(baseURL, "/") + "/" + url.PathEscape(strings.ToLower(first)) + "/" + url.PathEscape(query) + ".json"
}

func fetchIMDbMovieSuggestions(ctx context.Context, client *http.Client, baseURL, query string) ([]MovieDiscoverResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imdbSuggestionURL(baseURL, query), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Flintarr/1.0")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer drainAndClose(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("imdb suggestions HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	return parseIMDbSuggestions(raw)
}

func parseIMDbSuggestions(raw []byte) ([]MovieDiscoverResult, error) {
	var out imdbSuggestionResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	results := make([]MovieDiscoverResult, 0, len(out.D))
	for _, d := range out.D {
		if !strings.EqualFold(d.QID, "movie") &&
			!strings.EqualFold(d.Q, "feature") &&
			!strings.EqualFold(d.Q, "TV movie") {
			continue
		}
		title := strings.TrimSpace(d.L)
		if title == "" {
			continue
		}
		poster := ""
		if d.I != nil {
			poster = downsizeIMDbPoster(strings.TrimSpace(d.I.ImageURL))
		}
		results = append(results, MovieDiscoverResult{
			Title:     title,
			Subtitle:  strings.TrimSpace(d.S),
			Year:      d.Y,
			IMDbID:    strings.TrimSpace(d.ID),
			PosterURL: poster,
		})
	}
	return results, nil
}

func downsizeIMDbPoster(posterURL string) string {
	if posterURL == "" {
		return ""
	}
	return strings.ReplaceAll(posterURL, "_V1_.jpg", "_V1_UX320_.jpg")
}

func fetchAniListMovies(ctx context.Context, client *http.Client, endpoint, query string) ([]MovieDiscoverResult, error) {
	payload, err := json.Marshal(map[string]any{
		"query":     aniListMovieQuery,
		"variables": map[string]any{"q": query},
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Flintarr/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer drainAndClose(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("anilist movie search HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	return parseAniListMovies(raw)
}

func parseAniListMovies(raw []byte) ([]MovieDiscoverResult, error) {
	var out aniListMovieResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	media := out.Data.Page.Media
	if len(media) == 0 && len(out.Errors) > 0 {
		return nil, fmt.Errorf("anilist movie search: %s", out.Errors[0].Message)
	}
	results := make([]MovieDiscoverResult, 0, len(media))
	for _, nd := range media {
		title := strings.TrimSpace(nd.Title.English)
		subtitle := strings.TrimSpace(nd.Title.Romaji)
		if title == "" {
			title = subtitle
			subtitle = ""
		} else if strings.EqualFold(title, subtitle) {
			subtitle = ""
		}
		if title == "" {
			continue
		}
		rating := 0.0
		if nd.AverageScore > 0 {
			rating = float64(nd.AverageScore) / 10
		}
		results = append(results, MovieDiscoverResult{
			Title:     title,
			Subtitle:  subtitle,
			Year:      nd.SeasonYear,
			AniListID: nd.ID,
			PosterURL: strings.TrimSpace(nd.CoverImage.Large),
			Overview:  truncate(cleanHTML(nd.Description), 220),
			Rating:    rating,
			Status:    strings.ToLower(strings.TrimSpace(nd.Status)),
		})
	}
	return results, nil
}

func combineMovieResults(imdb, ani []MovieDiscoverResult) []MovieDiscoverResult {
	out := make([]MovieDiscoverResult, 0, minInt(maxMovieResults, len(imdb)+len(ani)))
	index := make(map[string]int)
	add := func(item MovieDiscoverResult) {
		item.Title = strings.TrimSpace(item.Title)
		if item.Title == "" {
			return
		}
		key := movieResultKey(item)
		if pos, ok := index[key]; ok {
			out[pos] = mergeMovieResult(out[pos], item)
			return
		}
		if len(out) >= maxMovieResults {
			return
		}
		index[key] = len(out)
		out = append(out, item)
	}
	for i := 0; i < len(imdb) || i < len(ani); i++ {
		if i < len(imdb) {
			add(imdb[i])
		}
		if i < len(ani) {
			add(ani[i])
		}
	}
	return out
}

func movieResultKey(r MovieDiscoverResult) string {
	return normalizeMovieTitle(r.Title) + "|" + fmt.Sprintf("%d", r.Year)
}

func normalizeMovieTitle(title string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(title)), " "))
}

func movieResultScore(r MovieDiscoverResult) int {
	score := 0
	if r.IMDbID != "" && r.PosterURL != "" {
		score += 100
	}
	if r.IMDbID != "" {
		score += 10
	}
	if r.PosterURL != "" {
		score += 4
	}
	if r.AniListID != 0 {
		score += 2
	}
	if r.Overview != "" {
		score++
	}
	if r.Rating > 0 {
		score++
	}
	if r.Subtitle != "" {
		score++
	}
	if r.Status != "" {
		score++
	}
	return score
}

func mergeMovieResult(a, b MovieDiscoverResult) MovieDiscoverResult {
	if movieResultScore(b) > movieResultScore(a) {
		a, b = b, a
	}
	if a.Title == "" {
		a.Title = b.Title
	}
	if a.Subtitle == "" {
		a.Subtitle = b.Subtitle
	}
	if a.Year == 0 {
		a.Year = b.Year
	}
	if a.IMDbID == "" {
		a.IMDbID = b.IMDbID
	}
	if a.AniListID == 0 {
		a.AniListID = b.AniListID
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
	return a
}

func drainAndClose(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 1<<20))
	_ = body.Close()
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
