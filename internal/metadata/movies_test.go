package metadata

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParseIMDbSuggestions(t *testing.T) {
	raw := []byte(`{
		"d": [
			{
				"id": "tt0110357",
				"l": "The Lion King",
				"qid": "movie",
				"q": "feature",
				"y": 1994,
				"s": "Animation, Adventure",
				"i": {"imageUrl": "https://m.media-amazon.com/images/M/abc._V1_.jpg"}
			},
			{"id": "tt9999999", "l": "Some Series", "qid": "tvSeries", "q": "tvSeries", "y": 2020},
			{
				"id": "tt0245429",
				"l": "Spirited Away",
				"qid": "movie",
				"q": "feature",
				"y": 2001,
				"s": "Animation, Adventure",
				"i": {"imageUrl": "https://m.media-amazon.com/images/M/xyz._V1_.jpg"}
			},
			{"id": "tt0000001", "l": "   ", "qid": "movie", "q": "feature", "y": 2000},
			{"id": "tt0000002", "l": "TV Movie Example", "qid": "tvMovie", "q": "TV movie", "y": 2010}
		]
	}`)
	results, err := parseIMDbSuggestions(raw)
	if err != nil {
		t.Fatalf("parseIMDbSuggestions: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("got %d results, want 3: %#v", len(results), results)
	}
	lion := results[0]
	if lion.Title != "The Lion King" || lion.Year != 1994 || lion.IMDbID != "tt0110357" {
		t.Errorf("unexpected first result: %#v", lion)
	}
	if lion.Subtitle != "Animation, Adventure" {
		t.Errorf("subtitle = %q, want cast/subtitle preserved", lion.Subtitle)
	}
	if lion.PosterURL != "https://m.media-amazon.com/images/M/abc._V1_UX320_.jpg" {
		t.Errorf("poster = %q, want downscaled Amazon URL", lion.PosterURL)
	}
	if results[1].Title != "Spirited Away" || results[2].Title != "TV Movie Example" {
		t.Errorf("unexpected filtered results: %#v", results)
	}
}

func TestParseIMDbSuggestionsRejectsBadJSON(t *testing.T) {
	if _, err := parseIMDbSuggestions([]byte(`not json`)); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestParseAniListMovies(t *testing.T) {
	raw := []byte(`{
		"data": {
			"Page": {
				"media": [
					{
						"id": 199,
						"title": {"english": "Spirited Away", "romaji": "Sen to Chihiro no Kamikakushi"},
						"seasonYear": 2001,
						"averageScore": 88,
						"status": "FINISHED",
						"coverImage": {"large": "https://s4.anilist.co/file/1.jpg"},
						"description": "<p>Chihiro wanders into a world of spirits.</p>"
					},
					{
						"id": 164,
						"title": {"english": "", "romaji": "Mononoke Hime"},
						"seasonYear": 1997,
						"averageScore": 85,
						"status": "FINISHED",
						"coverImage": {"large": "https://s4.anilist.co/file/2.jpg"},
						"description": "Princess Mononoke"
					},
					{
						"id": 0,
						"title": {"english": "", "romaji": ""},
						"seasonYear": 2024
					}
				]
			}
		}
	}`)
	results, err := parseAniListMovies(raw)
	if err != nil {
		t.Fatalf("parseAniListMovies: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2: %#v", len(results), results)
	}
	spirited := results[0]
	if spirited.Title != "Spirited Away" || spirited.Subtitle != "Sen to Chihiro no Kamikakushi" {
		t.Errorf("unexpected titles: %#v", spirited)
	}
	if spirited.AniListID != 199 || spirited.Year != 2001 || spirited.Rating != 8.8 {
		t.Errorf("unexpected metadata: %#v", spirited)
	}
	if spirited.Status != "finished" {
		t.Errorf("status = %q, want finished", spirited.Status)
	}
	if spirited.Overview != "Chihiro wanders into a world of spirits." {
		t.Errorf("overview = %q, want HTML stripped", spirited.Overview)
	}
	mononoke := results[1]
	if mononoke.Title != "Mononoke Hime" || mononoke.Subtitle != "" {
		t.Errorf("romaji fallback failed: %#v", mononoke)
	}
}

func TestParseAniListMoviesGraphQLError(t *testing.T) {
	raw := []byte(`{"data":{"Page":{"media":[]}},"errors":[{"message":"rate limited"}]}`)
	if _, err := parseAniListMovies(raw); err == nil || !strings.Contains(err.Error(), "rate limited") {
		t.Fatalf("got err = %v, want GraphQL error", err)
	}
}

func TestCombineMovieResultsDeduplicatesAndMerges(t *testing.T) {
	imdb := []MovieDiscoverResult{
		{
			Title:     "Spirited Away",
			Year:      2001,
			IMDbID:    "tt0245429",
			PosterURL: "https://m.media-amazon.com/images/M/xyz._V1_UX320_.jpg",
		},
		{Title: "Empty Year", Year: 0},
	}
	ani := []MovieDiscoverResult{
		{
			Title:     "  spirited   away ",
			Year:      2001,
			AniListID: 199,
			PosterURL: "https://s4.anilist.co/file/1.jpg",
			Overview:  "Chihiro wanders into a world of spirits.",
			Rating:    8.8,
			Status:    "finished",
		},
		{
			Title:     "Mononoke Hime",
			Year:      1997,
			AniListID: 164,
			PosterURL: "https://s4.anilist.co/file/2.jpg",
		},
		{Title: "Spirited Away", Year: 2001, AniListID: 199},
	}
	results := combineMovieResults(imdb, ani)
	if len(results) != 3 {
		t.Fatalf("got %d results, want 3: %#v", len(results), results)
	}
	spirited := results[0]
	if spirited.Title != "Spirited Away" || spirited.IMDbID != "tt0245429" || spirited.AniListID != 199 {
		t.Errorf("duplicate not merged with both IDs: %#v", spirited)
	}
	if spirited.PosterURL != "https://m.media-amazon.com/images/M/xyz._V1_UX320_.jpg" {
		t.Errorf("poster = %q, want IMDb poster preferred", spirited.PosterURL)
	}
	if spirited.Overview == "" || spirited.Rating != 8.8 || spirited.Status != "finished" {
		t.Errorf("missing merged AniList metadata: %#v", spirited)
	}
}

func TestCombineMovieResultsPrefersMoreCompleteDuplicate(t *testing.T) {
	ani := []MovieDiscoverResult{{Title: "Akira", Year: 1988, AniListID: 47}}
	imdb := []MovieDiscoverResult{{Title: "Akira", Year: 1988, IMDbID: "tt0094625", PosterURL: "poster"}}
	results := combineMovieResults(imdb, ani)
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1", len(results))
	}
	r := results[0]
	if r.Title != "Akira" || r.IMDbID != "tt0094625" || r.AniListID != 47 || r.PosterURL != "poster" {
		t.Fatalf("unexpected merged result: %#v", r)
	}
}

func TestCombineMovieResultsCapsAtTwelve(t *testing.T) {
	imdb := make([]MovieDiscoverResult, 0, 20)
	for i := 0; i < 20; i++ {
		imdb = append(imdb, MovieDiscoverResult{Title: "Movie", Year: 2000 + i})
	}
	results := combineMovieResults(imdb, nil)
	if len(results) != maxMovieResults {
		t.Fatalf("got %d results, want %d", len(results), maxMovieResults)
	}
}

func TestSearchMoviesMetaWithHTTPTestServers(t *testing.T) {
	const imdbBody = `{
		"d": [
			{
				"id": "tt0245429",
				"l": "Spirited Away",
				"qid": "movie",
				"q": "feature",
				"y": 2001,
				"i": {"imageUrl": "https://m.media-amazon.com/images/M/xyz._V1_.jpg"}
			}
		]
	}`
	imdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("IMDb method = %s, want GET", r.Method)
		}
		if !strings.HasPrefix(r.URL.Path, "/suggestion/s/") || !strings.HasSuffix(r.URL.Path, "Spirited Away.json") {
			t.Errorf("IMDb path = %q, want lowercase first letter and escaped query", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(imdbBody))
	}))
	defer imdbSrv.Close()

	const aniBody = `{
		"data": {
			"Page": {
				"media": [
					{
						"id": 199,
						"title": {"english": "Spirited Away", "romaji": "Sen to Chihiro no Kamikakushi"},
						"seasonYear": 2001,
						"averageScore": 88,
						"status": "FINISHED",
						"coverImage": {"large": "https://s4.anilist.co/file/1.jpg"},
						"description": "Chihiro wanders into a world of spirits."
					},
					{
						"id": 164,
						"title": {"english": "", "romaji": "Mononoke Hime"},
						"seasonYear": 1997,
						"averageScore": 85,
						"status": "FINISHED",
						"coverImage": {"large": "https://s4.anilist.co/file/2.jpg"},
						"description": "Princess Mononoke"
					}
				]
			}
		}
	}`
	aniSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("AniList method = %s, want POST", r.Method)
		}
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode AniList request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if req.Variables["q"] != "Spirited Away" {
			t.Errorf("AniList query var = %#v, want Spirited Away", req.Variables["q"])
		}
		if !strings.Contains(req.Query, "format: MOVIE") {
			t.Errorf("AniList query missing MOVIE format: %s", req.Query)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(aniBody))
	}))
	defer aniSrv.Close()

	client := &http.Client{Timeout: 2 * time.Second}
	results, err := searchMoviesMeta(
		context.Background(),
		client,
		"  Spirited   Away ",
		imdbSrv.URL+"/suggestion",
		aniSrv.URL,
	)
	if err != nil {
		t.Fatalf("searchMoviesMeta: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2: %#v", len(results), results)
	}
	spirited := results[0]
	if spirited.IMDbID != "tt0245429" || spirited.AniListID != 199 {
		t.Errorf("merged IDs missing: %#v", spirited)
	}
	if spirited.PosterURL != "https://m.media-amazon.com/images/M/xyz._V1_UX320_.jpg" {
		t.Errorf("poster = %q, want IMDb downscaled poster", spirited.PosterURL)
	}
	if spirited.Overview == "" || spirited.Rating != 8.8 {
		t.Errorf("AniList metadata missing after merge: %#v", spirited)
	}
	if results[1].Title != "Mononoke Hime" || results[1].AniListID != 164 {
		t.Errorf("unexpected second result: %#v", results[1])
	}
}

func TestSearchMoviesMetaPartialFailure(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusInternalServerError)
	}))
	defer bad.Close()

	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"Page":{"media":[{"id":47,"title":{"english":"Akira","romaji":"Akira"},"seasonYear":1988,"averageScore":80,"status":"FINISHED","coverImage":{"large":"poster"}}]}}}`))
	}))
	defer good.Close()

	results, err := searchMoviesMeta(context.Background(), bad.Client(), "Akira", bad.URL, good.URL)
	if err != nil {
		t.Fatalf("searchMoviesMeta partial failure returned error: %v", err)
	}
	if len(results) != 1 || results[0].Title != "Akira" || results[0].AniListID != 47 {
		t.Fatalf("unexpected results: %#v", results)
	}

	if _, err := searchMoviesMeta(context.Background(), bad.Client(), "Akira", bad.URL, bad.URL); err == nil {
		t.Fatal("expected error when both sources fail")
	}
}

func TestSearchMoviesMetaEmptyQueryMakesNoRequest(t *testing.T) {
	client := &http.Client{Timeout: time.Second}
	results, err := searchMoviesMeta(context.Background(), client, "   ", "http://127.0.0.1:1", "http://127.0.0.1:1")
	if err != nil || results != nil {
		t.Fatalf("empty query => (%#v, %v), want (nil, nil)", results, err)
	}
}
