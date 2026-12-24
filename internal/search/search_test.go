package search

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleGenericRSS = `<?xml version="1.0" encoding="UTF-8"?>
<rss xmlns:feed="https://feeds.example.com/xmlns/feed" version="2.0">
  <channel>
    <item>
      <title>[SubGroup] Sample Anime S2 - 10 [1080p WEB-DL HEVC AAC].mkv</title>
      <link>https://feeds.example.com/download/2194042.torrent</link>
      <guid>https://feeds.example.com/view/2194042</guid>
      <pubDate>Sun, 14 Jun 2026 12:00:00 +0000</pubDate>
      <feed:seeders>142</feed:seeders>
      <feed:leechers>9</feed:leechers>
      <feed:size>731.0 MiB</feed:size>
      <feed:trusted>Yes</feed:trusted>
      <feed:infoHash>aabbccddeeff00112233445566778899aabbccdd</feed:infoHash>
    </item>
  </channel>
</rss>`

func TestParseGenericRSS(t *testing.T) {
	rels, err := ParseGenericRSS([]byte(sampleGenericRSS), "ExampleRSS", nil)
	if err != nil {
		t.Fatalf("ParseGenericRSS error: %v", err)
	}
	if len(rels) != 1 || rels[0].Seeders != 142 || !rels[0].Trusted || rels[0].Quality != "1080p" || rels[0].Group != "SubGroup" || rels[0].InfoHash != "aabbccddeeff00112233445566778899aabbccdd" {
		t.Fatalf("unexpected RSS parse: %+v", rels)
	}
}

func TestParseGenericJSONArrayAndSeasonFilter(t *testing.T) {
	raw := `{"torrents":[
		{"title":"Show S02E06 1080p WEB-DL","magnet_url":"magnet:?xt=urn:btih:1111111111111111111111111111111111111111","hash":"1111111111111111111111111111111111111111","season":"2","episode":"6","size_bytes":"500000000","seeds":33,"peers":4},
		{"title":"Show S01E01 1080p","magnet_url":"magnet:?xt=urn:btih:2222222222222222222222222222222222222222","season":"1","episode":"1","size_bytes":"400000000","seeds":10,"peers":1}
	]}`
	idx := IndexerConfig{
		ID:   "tv-json",
		Name: "TV JSON",
		Type: "json",
		JSON: &JSONMapping{
			ItemsPath:   "torrents",
			Title:       "title",
			DownloadURL: "magnet_url",
			InfoHash:    "hash",
			Size:        "size_bytes",
			Seeders:     "seeds",
			Leechers:    "peers",
			Season:      "season",
			Episode:     "episode",
		},
	}
	_, rels, err := ParseGenericJSON([]byte(raw), idx, 2, 6)
	if err != nil || len(rels) != 1 || rels[0].Seeders != 33 || rels[0].Season != 2 || rels[0].Episode != 6 {
		t.Fatalf("unexpected TV JSON parse: err=%v rels=%+v", err, rels)
	}
}

func TestParseGenericJSONCatalogAndNestedTorrents(t *testing.T) {
	raw := `{"data":{"movies":[{"id":1,"title":"Example Movie","year":2024,"imdb_code":"tt1234567","rating":8.1,"runtime":128,"medium_cover_image":"https://img.example.com/m.jpg","torrents":[{"hash":"deadbeefdeadbeefdeadbeefdeadbeefdeadbeef","quality":"1080p","type":"bluray","seeds":80,"peers":10,"size_bytes":2000000000}]}]}}`
	idx := IndexerConfig{
		ID:       "movie-catalog",
		Name:     "Movie Catalog",
		Type:     "json",
		Trackers: []string{"udp://tracker.example.org:1337/announce"},
		JSON: &JSONMapping{
			ItemsPath:      "data.movies",
			Title:          "title",
			NestedItems:    "torrents",
			NestedID:       "id",
			NestedYear:     "year",
			NestedIMDb:     "imdb_code",
			NestedRating:   "rating",
			NestedRuntime:  "runtime",
			NestedPoster:   "medium_cover_image",
			NestedHash:     "hash",
			NestedQuality:  "quality",
			NestedType:     "type",
			NestedSeeders:  "seeds",
			NestedLeechers: "peers",
			NestedSize:     "size_bytes",
		},
	}
	ms, rels, err := ParseGenericJSON([]byte(raw), idx, 0, 0)
	if err != nil || len(ms) != 1 || len(rels) != 1 || ms[0].IMDbID != "tt1234567" || !strings.Contains(rels[0].DownloadURL, "tracker.example.org") {
		t.Fatalf("unexpected catalog parse: err=%v ms=%+v rels=%+v", err, ms, rels)
	}
}

func TestLoadIndexersFileAndSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rss":
			_, _ = w.Write([]byte(sampleGenericRSS))
		case "/json":
			_, _ = w.Write([]byte(`{"hits":[{"title":"Sample Show S01E01 1080p WEB-DL","magnetUrl":"magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","bytes":700000000,"seeders":50,"peers":5}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfgPath := filepath.Join(t.TempDir(), "indexers.yml")
	yml := `indexers:
  - id: rss-feed
    name: Example RSS
    type: rss
    url: "` + srv.URL + `/rss?q={query}"
    categories: [anime]
  - id: json-api
    name: Example JSON
    type: json
    method: POST
    url: "` + srv.URL + `/json"
    body: '{"query": {query_json}}'
    categories: [shows, anime]
    json:
      items_path: hits
      title: title
      download_url: magnetUrl
      size: bytes
      seeders: seeders
      leechers: peers
`
	if err := os.WriteFile(cfgPath, []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := LoadIndexersFile(cfgPath)
	if err != nil || len(list) != 2 {
		t.Fatalf("LoadIndexersFile = (%d, %v), want 2", len(list), err)
	}

	c := New()
	c.SetFileIndexers(list)
	resp := c.MultiSearch(context.Background(), MultiSearchRequest{
		Query: "Sample",
		Kind:  "anime",
	})
	if len(resp.Releases) != 2 {
		t.Fatalf("expected 2 merged releases from YAML indexers, got %+v (sources=%+v)", resp.Releases, resp.Sources)
	}
}

func TestCheckReleaseRelevance(t *testing.T) {
	cases := []struct {
		name       string
		title      string
		req        MultiSearchRequest
		wantReject bool
		wantDelta  int
	}{
		{
			name:       "exact movie year accepted with zero penalty",
			title:      "The.Avengers.2012.1080p.BluRay.x265-GRP",
			req:        MultiSearchRequest{Query: "The Avengers 2012", Kind: "movie", Year: 2012},
			wantReject: false,
			wantDelta:  0,
		},
		{
			name:       "later year re-release encore allowed with small penalty",
			title:      "Example.Movie.2022.Encore.1080p.WEB-DL.x265",
			req:        MultiSearchRequest{Query: "Example Movie 2015", Kind: "movie", Year: 2015},
			wantReject: false,
			wantDelta:  -15,
		},
		{
			name:       "later year remastered edition allowed with small penalty",
			title:      "Classic.Film.2020.Remastered.1080p.BluRay.x264",
			req:        MultiSearchRequest{Query: "Classic Film 1995", Kind: "movie", Year: 1995},
			wantReject: false,
			wantDelta:  -15,
		},
		{
			name:       "unrelated movie with different year still rejected",
			title:      "Totally.Different.Movie.2023.1080p.WEB-DL",
			req:        MultiSearchRequest{Query: "The Avengers 2012", Kind: "movie", Year: 2012},
			wantReject: true,
		},
		{
			name:       "single episode rejects hyphen batch pack in parens",
			title:      "[SubGroup] Show Name (01-12) [1080p HEVC]",
			req:        MultiSearchRequest{Query: "Show Name 05", Kind: "anime", Season: 1, Episode: 5},
			wantReject: true,
		},
		{
			name:       "single episode rejects E01-E12 range",
			title:      "Show.Name.S01.E01-E12.1080p.WEB-DL",
			req:        MultiSearchRequest{Query: "Show Name S01E05", Kind: "shows", Season: 1, Episode: 5},
			wantReject: true,
		},
		{
			name:       "single episode accepts matching S01E05",
			title:      "Show.Name.S01E05.1080p.WEB-DL.x265",
			req:        MultiSearchRequest{Query: "Show Name S01E05", Kind: "shows", Season: 1, Episode: 5},
			wantReject: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reason, delta := checkReleaseRelevance(tc.title, tc.req)
			gotReject := reason != ""
			if gotReject != tc.wantReject {
				t.Fatalf("reject = %v (reason=%q), want %v", gotReject, reason, tc.wantReject)
			}
			if delta != tc.wantDelta {
				t.Fatalf("delta = %d, want %d", delta, tc.wantDelta)
			}
		})
	}
}

func TestEpisodeSizeScoreDelta(t *testing.T) {
	if d, _ := episodeSizeScoreDelta(450<<20, "shows"); d != 45 {
		t.Fatalf("450 MiB episode delta = %d, want +45", d)
	}
	if d, _ := episodeSizeScoreDelta(950<<20, "anime"); d != 45 {
		t.Fatalf("950 MiB anime delta = %d, want +45", d)
	}
	if d, _ := episodeSizeScoreDelta(1200<<20, "shows"); d != 0 {
		t.Fatalf("1.2 GiB episode delta = %d, want 0", d)
	}
	if d, _ := episodeSizeScoreDelta(1800<<20, "shows"); d != -45 {
		t.Fatalf("1.8 GiB episode delta = %d, want -45", d)
	}
	if d, _ := episodeSizeScoreDelta(3200<<20, "shows"); d != -80 {
		t.Fatalf("3.2 GiB episode delta = %d, want -80", d)
	}
	if d, _ := episodeSizeScoreDelta(4500<<20, "movie"); d != 0 {
		t.Fatalf("movie size delta = %d, want 0", d)
	}
}
