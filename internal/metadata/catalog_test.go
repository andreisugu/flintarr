package metadata

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSearchBooksMetaWithHTTPTestServer(t *testing.T) {
	const body = `{
		"docs": [
			{
				"key": "/works/OL893415W",
				"title": "Dune",
				"author_name": ["Frank Herbert", "Brian Herbert", "Kevin J. Anderson"],
				"first_publish_year": 1965,
				"isbn": ["9780441172719", "0441172717"],
				"cover_i": 11326,
				"ratings_average": 4.25
			},
			{
				"key": "/works/OL000001W",
				"title": "  ",
				"author_name": ["Ignored"]
			},
			{
				"key": "/works/OL000002W",
				"title": "Minimal Book",
				"author_name": ["Solo Author"]
			}
		]
	}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("OpenLibrary method = %s, want GET", r.Method)
		}
		if r.URL.Path != "/search.json" {
			t.Errorf("OpenLibrary path = %q, want /search.json", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("q") != "Dune Messiah" {
			t.Errorf("OpenLibrary q = %q, want trimmed query", q.Get("q"))
		}
		if q.Get("limit") != "12" {
			t.Errorf("OpenLibrary limit = %q, want 12", q.Get("limit"))
		}
		if !strings.Contains(q.Get("fields"), "ratings_average") {
			t.Errorf("OpenLibrary fields = %q, want ratings_average", q.Get("fields"))
		}
		if got := r.Header.Get("User-Agent"); got != catalogUserAgent {
			t.Errorf("OpenLibrary User-Agent = %q, want %q", got, catalogUserAgent)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	results, err := searchBooksMeta(context.Background(), srv.Client(), "  Dune   Messiah ", srv.URL+"/search.json")
	if err != nil {
		t.Fatalf("searchBooksMeta: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2: %#v", len(results), results)
	}
	dune := results[0]
	if dune.Type != "book" || dune.Title != "Dune" || dune.Subtitle != "Frank Herbert, Brian Herbert" {
		t.Errorf("unexpected book identity: %#v", dune)
	}
	if dune.Year != 1965 || dune.Rating != 8.5 {
		t.Errorf("unexpected book metadata: %#v", dune)
	}
	if dune.PosterURL != "https://covers.openlibrary.org/b/id/11326-M.jpg" {
		t.Errorf("poster = %q", dune.PosterURL)
	}
	if dune.ExternalIDs["openlibrary"] != "/works/OL893415W" || dune.ExternalIDs["isbn"] != "9780441172719" {
		t.Errorf("external IDs = %#v", dune.ExternalIDs)
	}
	minimal := results[1]
	if minimal.Title != "Minimal Book" || minimal.PosterURL != "" || minimal.Rating != 0 {
		t.Errorf("unexpected minimal result: %#v", minimal)
	}
	if minimal.ExternalIDs["openlibrary"] != "/works/OL000002W" {
		t.Errorf("minimal external IDs = %#v", minimal.ExternalIDs)
	}
	if _, ok := minimal.ExternalIDs["isbn"]; ok {
		t.Errorf("minimal should not have isbn: %#v", minimal.ExternalIDs)
	}
}

func TestSearchBooksMetaDeduplicatesAndCaps(t *testing.T) {
	docs := make([]map[string]any, 0, 15)
	for i := 0; i < 15; i++ {
		title := fmt.Sprintf("Book %02d", i)
		if i == 1 {
			title = "Book 00"
		}
		docs = append(docs, map[string]any{
			"key":     fmt.Sprintf("/works/OL%dW", i),
			"title":   title,
			"isbn":    []string{fmt.Sprintf("isbn-%d", i)},
			"cover_i": 0,
		})
	}
	payload, err := json.Marshal(map[string]any{"docs": docs})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	results, err := searchBooksMeta(context.Background(), srv.Client(), "Book", srv.URL)
	if err != nil {
		t.Fatalf("searchBooksMeta: %v", err)
	}
	if len(results) != maxCatalogResults {
		t.Fatalf("got %d results, want cap %d", len(results), maxCatalogResults)
	}
	if results[0].Title != "Book 00" || len(results) != 12 {
		t.Fatalf("unexpected deduped results: %#v", results)
	}
}

func TestSearchBooksMetaErrorsAndEmptyQuery(t *testing.T) {
	t.Run("http 500", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "down", http.StatusInternalServerError)
		}))
		defer srv.Close()
		if _, err := searchBooksMeta(context.Background(), srv.Client(), "Dune", srv.URL); err == nil {
			t.Fatal("expected error for HTTP 500")
		}
	})
	t.Run("malformed json", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"docs": [`))
		}))
		defer srv.Close()
		if _, err := searchBooksMeta(context.Background(), srv.Client(), "Dune", srv.URL); err == nil {
			t.Fatal("expected error for malformed JSON")
		}
	})
	t.Run("empty query no request", func(t *testing.T) {
		called := false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			called = true
			http.Error(w, "should not be called", http.StatusInternalServerError)
		}))
		defer srv.Close()
		results, err := searchBooksMeta(context.Background(), srv.Client(), "   ", srv.URL)
		if err != nil || results != nil {
			t.Fatalf("empty query => (%#v, %v), want (nil, nil)", results, err)
		}
		if called {
			t.Fatal("empty query made an HTTP request")
		}
	})
}

func TestSearchComicsMetaWithHTTPTestServer(t *testing.T) {
	longDescription := "<p>" + strings.Repeat("A", 400) + "</p>"
	body := fmt.Sprintf(`{
		"data": {
			"Page": {
				"media": [
					{
						"id": 30002,
						"title": {"english": "Berserk", "romaji": "Berserk"},
						"startDate": {"year": 1989},
						"averageScore": 91,
						"status": "RELEASING",
						"chapters": 377,
						"volumes": 42,
						"coverImage": {"large": "https://s4.anilist.co/file/berserk.jpg"},
						"description": %q
					},
					{
						"id": 30003,
						"title": {"english": "", "romaji": "Monster"},
						"startDate": {"year": 1994},
						"averageScore": 88,
						"status": "FINISHED",
						"chapters": 0,
						"volumes": 0,
						"coverImage": {"large": "https://s4.anilist.co/file/monster.jpg"},
						"description": "<p>Doctor Tenma.</p>"
					},
					{
						"id": 30004,
						"title": {"english": "", "romaji": ""}
					}
				]
			}
		}
	}`, longDescription)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("AniList method = %s, want POST", r.Method)
		}
		if got := r.Header.Get("User-Agent"); got != catalogUserAgent {
			t.Errorf("AniList User-Agent = %q, want %q", got, catalogUserAgent)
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
		if req.Variables["q"] != "Berserk" {
			t.Errorf("AniList query var = %#v, want Berserk", req.Variables["q"])
		}
		if !strings.Contains(req.Query, "type: MANGA") || !strings.Contains(req.Query, "perPage: 12") {
			t.Errorf("AniList query missing MANGA/perPage: %s", req.Query)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	results, err := searchComicsMeta(context.Background(), srv.Client(), "  Berserk ", srv.URL)
	if err != nil {
		t.Fatalf("searchComicsMeta: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2: %#v", len(results), results)
	}
	berserk := results[0]
	if berserk.Type != "comic" || berserk.Title != "Berserk" {
		t.Errorf("unexpected comic identity: %#v", berserk)
	}
	if berserk.Subtitle != "42 vols · 377 ch" {
		t.Errorf("subtitle = %q, want 42 vols · 377 ch", berserk.Subtitle)
	}
	if berserk.Year != 1989 || berserk.Rating != 9.1 || berserk.Status != "releasing" {
		t.Errorf("unexpected comic metadata: %#v", berserk)
	}
	if berserk.PosterURL != "https://s4.anilist.co/file/berserk.jpg" {
		t.Errorf("poster = %q", berserk.PosterURL)
	}
	if len([]rune(berserk.Overview)) > 360 {
		t.Errorf("overview length = %d, want <= 360", len([]rune(berserk.Overview)))
	}
	if berserk.ExternalIDs["anilist"] != "30002" {
		t.Errorf("external IDs = %#v", berserk.ExternalIDs)
	}
	monster := results[1]
	if monster.Title != "Monster" || monster.Subtitle != "" || monster.ExternalIDs["anilist"] != "30003" {
		t.Errorf("romaji fallback failed: %#v", monster)
	}
	if monster.Overview != "Doctor Tenma." {
		t.Errorf("overview = %q, want HTML stripped", monster.Overview)
	}
}

func TestSearchComicsMetaErrorsAndEmptyQuery(t *testing.T) {
	t.Run("http 500", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "down", http.StatusInternalServerError)
		}))
		defer srv.Close()
		if _, err := searchComicsMeta(context.Background(), srv.Client(), "Berserk", srv.URL); err == nil {
			t.Fatal("expected error for HTTP 500")
		}
	})
	t.Run("malformed json", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data": {`))
		}))
		defer srv.Close()
		if _, err := searchComicsMeta(context.Background(), srv.Client(), "Berserk", srv.URL); err == nil {
			t.Fatal("expected error for malformed JSON")
		}
	})
	t.Run("graphql error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"Page":{"media":[]}},"errors":[{"message":"rate limited"}]}`))
		}))
		defer srv.Close()
		_, err := searchComicsMeta(context.Background(), srv.Client(), "Berserk", srv.URL)
		if err == nil || !strings.Contains(err.Error(), "rate limited") {
			t.Fatalf("got err = %v, want GraphQL error", err)
		}
	})
	t.Run("empty query no request", func(t *testing.T) {
		called := false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			called = true
			http.Error(w, "should not be called", http.StatusInternalServerError)
		}))
		defer srv.Close()
		results, err := searchComicsMeta(context.Background(), srv.Client(), "\t\n ", srv.URL)
		if err != nil || results != nil {
			t.Fatalf("empty query => (%#v, %v), want (nil, nil)", results, err)
		}
		if called {
			t.Fatal("empty query made an HTTP request")
		}
	})
}

func TestSearchMusicMetaWithHTTPTestServer(t *testing.T) {
	const body = `{
		"release-groups": [
			{
				"id": "b1392450-e666-3926-a536-22c65f834433",
				"title": "The Dark Side of the Moon",
				"first-release-date": "1973-03-01",
				"primary-type": "Album",
				"artist-credit": [
					{"name": "Pink Floyd"},
					{"name": "Extra Credit"}
				]
			},
			{
				"id": "00000000-0000-0000-0000-000000000000",
				"title": "Untitled Release",
				"first-release-date": "",
				"primary-type": "",
				"artist-credit": []
			},
			{
				"id": "ignored",
				"title": "   "
			}
		]
	}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("MusicBrainz method = %s, want GET", r.Method)
		}
		if r.URL.Path != "/ws/2/release-group" {
			t.Errorf("MusicBrainz path = %q, want /ws/2/release-group", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("query") != "Dark Side of the Moon" {
			t.Errorf("MusicBrainz query = %q", q.Get("query"))
		}
		if q.Get("fmt") != "json" {
			t.Errorf("MusicBrainz fmt = %q, want json", q.Get("fmt"))
		}
		if q.Get("limit") != "12" {
			t.Errorf("MusicBrainz limit = %q, want 12", q.Get("limit"))
		}
		if got := r.Header.Get("User-Agent"); got != catalogUserAgent {
			t.Errorf("MusicBrainz User-Agent = %q, want %q", got, catalogUserAgent)
		}
		if got := r.Header.Get("Accept"); got != "application/json" {
			t.Errorf("MusicBrainz Accept = %q, want application/json", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	results, err := searchMusicMeta(context.Background(), srv.Client(), "  Dark   Side of the Moon ", srv.URL+"/ws/2/release-group")
	if err != nil {
		t.Fatalf("searchMusicMeta: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2: %#v", len(results), results)
	}
	album := results[0]
	if album.Type != "music" || album.Title != "The Dark Side of the Moon" {
		t.Errorf("unexpected music identity: %#v", album)
	}
	if album.Subtitle != "Pink Floyd, Extra Credit · Album" {
		t.Errorf("subtitle = %q", album.Subtitle)
	}
	if album.Year != 1973 || album.Status != "Album" {
		t.Errorf("unexpected music metadata: %#v", album)
	}
	wantPoster := "https://coverartarchive.org/release-group/b1392450-e666-3926-a536-22c65f834433/front-250"
	if album.PosterURL != wantPoster {
		t.Errorf("poster = %q, want %q", album.PosterURL, wantPoster)
	}
	if album.ExternalIDs["mbid"] != "b1392450-e666-3926-a536-22c65f834433" {
		t.Errorf("external IDs = %#v", album.ExternalIDs)
	}
	untitled := results[1]
	if untitled.Title != "Untitled Release" || untitled.Subtitle != "" || untitled.Year != 0 || untitled.Status != "" {
		t.Errorf("unexpected second result: %#v", untitled)
	}
	if untitled.PosterURL == "" || untitled.ExternalIDs["mbid"] == "" {
		t.Errorf("expected poster/mbid for non-empty id: %#v", untitled)
	}
}

func TestSearchMusicMetaErrorsAndEmptyQuery(t *testing.T) {
	t.Run("http 500", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "down", http.StatusInternalServerError)
		}))
		defer srv.Close()
		if _, err := searchMusicMeta(context.Background(), srv.Client(), "Pink Floyd", srv.URL); err == nil {
			t.Fatal("expected error for HTTP 500")
		}
	})
	t.Run("malformed json", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`not json`))
		}))
		defer srv.Close()
		if _, err := searchMusicMeta(context.Background(), srv.Client(), "Pink Floyd", srv.URL); err == nil {
			t.Fatal("expected error for malformed JSON")
		}
	})
	t.Run("empty query no request", func(t *testing.T) {
		called := false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			called = true
			http.Error(w, "should not be called", http.StatusInternalServerError)
		}))
		defer srv.Close()
		results, err := searchMusicMeta(context.Background(), srv.Client(), "  ", srv.URL)
		if err != nil || results != nil {
			t.Fatalf("empty query => (%#v, %v), want (nil, nil)", results, err)
		}
		if called {
			t.Fatal("empty query made an HTTP request")
		}
	})
}

func TestDedupeCatalogResultsDeduplicatesAndCaps(t *testing.T) {
	items := []CatalogDiscoverResult{
		{Type: "book", Title: "Dune", Year: 1965, ExternalIDs: map[string]string{"openlibrary": "/works/OL1W"}},
		{Type: "book", Title: "  dune  ", Year: 1965, Subtitle: "Frank Herbert", PosterURL: "poster", Rating: 8.5},
		{Type: "book", Title: "   ", Year: 1965},
	}
	for i := 0; i < 15; i++ {
		items = append(items, CatalogDiscoverResult{
			Type:  "music",
			Title: fmt.Sprintf("Album %02d", i),
			Year:  2000 + i,
		})
	}
	results := dedupeCatalogResults(items)
	if len(results) != maxCatalogResults {
		t.Fatalf("got %d results, want cap %d", len(results), maxCatalogResults)
	}
	first := results[0]
	if first.Title != "Dune" || first.Subtitle != "Frank Herbert" || first.PosterURL != "poster" || first.Rating != 8.5 {
		t.Errorf("duplicate not merged: %#v", first)
	}
	if first.ExternalIDs["openlibrary"] != "/works/OL1W" {
		t.Errorf("external IDs lost during merge: %#v", first.ExternalIDs)
	}
	for _, r := range results {
		if strings.TrimSpace(r.Title) == "" {
			t.Errorf("empty title survived dedupe: %#v", r)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func jsonResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestSearchLibraryMetaDispatch(t *testing.T) {
	client := &http.Client{
		Timeout: time.Second,
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch {
			case r.URL.Host == "openlibrary.org" && r.URL.Path == "/search.json":
				return jsonResponse(`{"docs":[{"key":"/works/OL1W","title":"Dune","author_name":["Frank Herbert"],"first_publish_year":1965}]}`), nil
			case r.URL.Host == "graphql.anilist.co":
				return jsonResponse(`{"data":{"Page":{"media":[{"id":1,"title":{"english":"Monster","romaji":"Monster"},"startDate":{"year":1994},"averageScore":88,"status":"FINISHED","chapters":162,"volumes":18,"coverImage":{"large":"poster"}}]}}}`), nil
			case r.URL.Host == "musicbrainz.org" && r.URL.Path == "/ws/2/release-group":
				return jsonResponse(`{"release-groups":[{"id":"mbid-1","title":"Wish You Were Here","first-release-date":"1975-09-12","primary-type":"Album","artist-credit":[{"name":"Pink Floyd"}]}]}`), nil
			default:
				return nil, fmt.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
			}
		}),
	}
	m := &Manager{http: client}
	ctx := context.Background()

	books, err := m.SearchLibraryMeta(ctx, "books", "Dune")
	if err != nil || len(books) != 1 || books[0].Type != "book" || books[0].Title != "Dune" {
		t.Fatalf("books dispatch => (%#v, %v)", books, err)
	}
	comics, err := m.SearchLibraryMeta(ctx, "manga", "Monster")
	if err != nil || len(comics) != 1 || comics[0].Type != "comic" || comics[0].Title != "Monster" {
		t.Fatalf("manga dispatch => (%#v, %v)", comics, err)
	}
	music, err := m.SearchLibraryMeta(ctx, "music", "Pink Floyd")
	if err != nil || len(music) != 1 || music[0].Type != "music" || music[0].Title != "Wish You Were Here" {
		t.Fatalf("music dispatch => (%#v, %v)", music, err)
	}
	if _, err := m.SearchLibraryMeta(ctx, "podcast", "History"); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("unsupported type err = %v, want clear unsupported error", err)
	}
}

func TestCatalogMethodsNilManagerAndEmptyQuery(t *testing.T) {
	var nilMgr *Manager
	ctx := context.Background()
	if res, err := nilMgr.SearchBooksMeta(ctx, "  "); err != nil || res != nil {
		t.Fatalf("nil manager books empty => (%#v, %v)", res, err)
	}
	if res, err := nilMgr.SearchComicsMeta(ctx, ""); err != nil || res != nil {
		t.Fatalf("nil manager comics empty => (%#v, %v)", res, err)
	}
	if res, err := nilMgr.SearchMusicMeta(ctx, "\t"); err != nil || res != nil {
		t.Fatalf("nil manager music empty => (%#v, %v)", res, err)
	}
	if res, err := nilMgr.SearchLibraryMeta(ctx, "book", ""); err != nil || res != nil {
		t.Fatalf("nil manager library empty => (%#v, %v)", res, err)
	}

	m := &Manager{}
	if res, err := m.SearchLibraryMeta(ctx, "music", "   "); err != nil || res != nil {
		t.Fatalf("empty query => (%#v, %v), want (nil, nil)", res, err)
	}
}
