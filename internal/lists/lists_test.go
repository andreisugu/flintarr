package lists

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const anilistFixture = `{
  "data": {
    "MediaListCollection": {
      "lists": [
        {
          "entries": [
            {
              "media": {
                "id": 1,
                "title": {"romaji": "Cowboy Bebop", "english": "Cowboy Bebop"},
                "seasonYear": 1998,
                "description": "<p>Space bounty hunters.</p><br>Classic.",
                "averageScore": 86,
                "coverImage": {"large": "https://img.example/1.jpg"}
              }
            },
            {
              "media": {
                "id": 2,
                "title": {"romaji": "Shingeki no Kyojin", "english": ""},
                "seasonYear": 2013,
                "description": "Titans.",
                "averageScore": 84,
                "coverImage": {"large": "https://img.example/2.jpg"}
              }
            }
          ]
        },
        {
          "entries": [
            {
              "media": {
                "id": 1,
                "title": {"romaji": "Cowboy Bebop", "english": "Cowboy Bebop"},
                "seasonYear": 1998,
                "description": "Duplicate entry.",
                "averageScore": 86,
                "coverImage": {"large": "https://img.example/1.jpg"}
              }
            }
          ]
        }
      ]
    }
  }
}`

func newAniListServer(t *testing.T, check func(reqBody map[string]any, query string)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		var body struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if !strings.Contains(body.Query, "MediaListCollection") {
			t.Errorf("query missing MediaListCollection: %s", body.Query)
		}
		if check != nil {
			check(body.Variables, body.Query)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(anilistFixture))
	}))
}

func TestFetchAniListWithStatus(t *testing.T) {
	srv := newAniListServer(t, func(vars map[string]any, query string) {
		if vars["user"] != "alice" {
			t.Errorf("user variable = %v, want alice", vars["user"])
		}
		if vars["status"] != "PLANNING" {
			t.Errorf("status variable = %v, want PLANNING", vars["status"])
		}
		if !strings.Contains(query, "status: $status") {
			t.Errorf("query should include status filter: %s", query)
		}
	})
	defer srv.Close()

	c := New()
	c.anilistEndpoint = srv.URL
	entries, err := c.Fetch(context.Background(), ImportListConfig{
		ID:       "al",
		Type:     "anilist",
		Username: "alice",
		Status:   "PLANNING",
	})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 deduped entries, got %d: %+v", len(entries), entries)
	}
	first := entries[0]
	if first.Title != "Cowboy Bebop" || first.Year != 1998 || first.MediaType != "anime" {
		t.Errorf("unexpected first entry: %+v", first)
	}
	if first.ExternalIDs["anilist"] != "1" {
		t.Errorf("anilist id = %q, want 1", first.ExternalIDs["anilist"])
	}
	if first.PosterURL != "https://img.example/1.jpg" {
		t.Errorf("poster = %q", first.PosterURL)
	}
	if first.Rating != 8.6 {
		t.Errorf("rating = %v, want 8.6", first.Rating)
	}
	if strings.Contains(first.Overview, "<") || !strings.Contains(first.Overview, "Space bounty hunters") {
		t.Errorf("overview not cleaned: %q", first.Overview)
	}
	second := entries[1]
	if second.Title != "Shingeki no Kyojin" {
		t.Errorf("expected romaji fallback title, got %q", second.Title)
	}
	if second.ExternalIDs["anilist"] != "2" {
		t.Errorf("anilist id = %q, want 2", second.ExternalIDs["anilist"])
	}
}

func TestFetchAniListWithoutStatus(t *testing.T) {
	srv := newAniListServer(t, func(vars map[string]any, query string) {
		if _, hasStatus := vars["status"]; hasStatus {
			t.Errorf("status variable should be absent when cfg.Status is empty: %v", vars)
		}
		if strings.Contains(query, "$status") {
			t.Errorf("query should not declare status variable when cfg.Status is empty: %s", query)
		}
	})
	defer srv.Close()

	c := New()
	c.anilistEndpoint = srv.URL
	entries, err := c.Fetch(context.Background(), ImportListConfig{
		Type:     "anilist",
		Username: "alice",
	})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
}

func TestFetchAniListEmptyUsername(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	c := New()
	c.anilistEndpoint = srv.URL
	if _, err := c.Fetch(context.Background(), ImportListConfig{Type: "anilist"}); err == nil {
		t.Fatal("expected error for empty username")
	}
	if called {
		t.Error("server should not be contacted when username is empty")
	}
}

func TestFetchRSSMovies(t *testing.T) {
	const feed = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0">
  <channel>
    <title>Watchlist</title>
    <item>
      <title>Dune, 2021</title>
      <link>https://letterboxd.com/film/dune-2021/</link>
      <guid isPermaLink="true">https://www.imdb.com/title/tt1160419/</guid>
      <description><![CDATA[<p>Desert planet.</p>]]></description>
      <pubDate>Mon, 01 Jan 2024 00:00:00 +0000</pubDate>
    </item>
    <item>
      <title>Arrival (2016)</title>
      <link>https://www.imdb.com/title/tt2543164/</link>
      <guid>https://letterboxd.com/film/arrival/</guid>
      <description>First contact.</description>
    </item>
    <item>
      <title>Dune (2021)</title>
      <link>https://example.com/dune</link>
      <description>Duplicate with a different year style.</description>
    </item>
    <item>
      <title>No Year Film</title>
      <link>https://example.com/no-year</link>
      <description>No identifiers here.</description>
    </item>
  </channel>
</rss>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("expected GET, got %s", r.Method)
		}
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(feed))
	}))
	defer srv.Close()

	c := New()
	entries, err := c.Fetch(context.Background(), ImportListConfig{
		ID:   "movies",
		Type: "rss_movies",
		URL:  srv.URL + "/watchlist.rss",
	})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d: %+v", len(entries), entries)
	}

	dune := entries[0]
	if dune.Title != "Dune" || dune.Year != 2021 || dune.MediaType != "movie" {
		t.Errorf("unexpected Dune entry: %+v", dune)
	}
	if dune.ExternalIDs["imdb"] != "tt1160419" {
		t.Errorf("Dune IMDb ID = %q, want tt1160419", dune.ExternalIDs["imdb"])
	}
	if dune.Overview != "Desert planet." {
		t.Errorf("Dune overview = %q", dune.Overview)
	}

	arrival := entries[1]
	if arrival.Title != "Arrival" || arrival.Year != 2016 || arrival.MediaType != "movie" {
		t.Errorf("unexpected Arrival entry: %+v", arrival)
	}
	if arrival.ExternalIDs["imdb"] != "tt2543164" {
		t.Errorf("Arrival IMDb ID = %q, want tt2543164", arrival.ExternalIDs["imdb"])
	}

	noYear := entries[2]
	if noYear.Title != "No Year Film" || noYear.Year != 0 {
		t.Errorf("unexpected no-year entry: %+v", noYear)
	}
	if len(noYear.ExternalIDs) != 0 {
		t.Errorf("expected no external IDs, got %v", noYear.ExternalIDs)
	}
}

func TestFetchAtomShows(t *testing.T) {
	const feed = `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Show Watchlist</title>
  <entry>
    <title>Severance (2022)</title>
    <link rel="alternate" href="https://www.imdb.com/title/tt11280740/"/>
    <id>tag:example.com,2024:show-1</id>
    <summary><p>Workers with severed memories.</p></summary>
  </entry>
  <entry>
    <title>Dark, 2017</title>
    <link rel="alternate" href="https://example.com/dark"/>
    <id>tt5753856</id>
    <summary>A missing child.</summary>
  </entry>
  <entry>
    <title>Severance, 2022</title>
    <link href="https://example.com/dup"/>
    <id>tag:example.com,2024:show-1-dup</id>
  </entry>
</feed>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/atom+xml")
		_, _ = w.Write([]byte(feed))
	}))
	defer srv.Close()

	c := New()
	entries, err := c.Fetch(context.Background(), ImportListConfig{
		Type: "rss_shows",
		URL:  srv.URL + "/shows.atom",
	})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 deduped entries, got %d: %+v", len(entries), entries)
	}
	sev := entries[0]
	if sev.Title != "Severance" || sev.Year != 2022 || sev.MediaType != "shows" {
		t.Errorf("unexpected Severance entry: %+v", sev)
	}
	if sev.ExternalIDs["imdb"] != "tt11280740" {
		t.Errorf("Severance IMDb ID = %q, want tt11280740", sev.ExternalIDs["imdb"])
	}
	if strings.Contains(sev.Overview, "<") || !strings.Contains(sev.Overview, "severed memories") {
		t.Errorf("Severance overview not cleaned: %q", sev.Overview)
	}
	dark := entries[1]
	if dark.Title != "Dark" || dark.Year != 2017 || dark.MediaType != "shows" {
		t.Errorf("unexpected Dark entry: %+v", dark)
	}
	if dark.ExternalIDs["imdb"] != "tt5753856" {
		t.Errorf("Dark IMDb ID = %q, want tt5753856", dark.ExternalIDs["imdb"])
	}
}

func TestFetchValidationErrors(t *testing.T) {
	c := New()
	ctx := context.Background()

	cases := []struct {
		name string
		cfg  ImportListConfig
	}{
		{"unknown type", ImportListConfig{Type: "plex"}},
		{"empty type", ImportListConfig{}},
		{"missing rss url", ImportListConfig{Type: "rss_movies"}},
		{"non-http url", ImportListConfig{Type: "rss_movies", URL: "ftp://example.com/feed.xml"}},
		{"scheme-less url", ImportListConfig{Type: "rss_shows", URL: "example.com/feed.xml"}},
		{"invalid url", ImportListConfig{Type: "rss_shows", URL: "://bad url"}},
		{"bad anilist status", ImportListConfig{Type: "anilist", Username: "alice", Status: "COMPLETED"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := c.Fetch(ctx, tc.cfg); err == nil {
				t.Fatalf("expected error for %+v", tc.cfg)
			}
		})
	}
}

func TestFetchFeedHTTPErrorAndCap(t *testing.T) {
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer errSrv.Close()
	c := New()
	if _, err := c.Fetch(context.Background(), ImportListConfig{Type: "rss_movies", URL: errSrv.URL}); err == nil {
		t.Fatal("expected error for HTTP 500 feed")
	}

	var b strings.Builder
	b.WriteString(`<rss version="2.0"><channel>`)
	for i := 0; i < maxEntries+25; i++ {
		b.WriteString(`<item><title>Film `)
		b.WriteString(strings.Repeat("x", 1))
		b.WriteString(` `)
		// unique numeric suffix
		b.WriteString(itoa(i))
		b.WriteString(` (2020)</title></item>`)
	}
	b.WriteString(`</channel></rss>`)
	bigSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(b.String()))
	}))
	defer bigSrv.Close()

	entries, err := c.Fetch(context.Background(), ImportListConfig{Type: "rss_movies", URL: bigSrv.URL})
	if err != nil {
		t.Fatalf("Fetch capped feed: %v", err)
	}
	if len(entries) != maxEntries {
		t.Errorf("expected cap of %d entries, got %d", maxEntries, len(entries))
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
