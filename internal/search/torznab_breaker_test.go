package search

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const sampleTorznabFeed = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel>
    <title>Sample Torznab Feed</title>
    <item>
      <title>[SubGroup] Show &amp; Tell &nbsp; - 05 (1080p) [DEADBEEF]</title>
      <link>https://indexer.test/dl/1</link>
      <guid>https://indexer.test/details/1</guid>
      <comments>https://indexer.test/comments/1</comments>
      <pubDate>Mon, 01 Jan 2024 12:00:00 +0000</pubDate>
      <size>1073741824</size>
      <enclosure url="https://indexer.test/dl/1.torrent" length="999" type="application/x-bittorrent"/>
      <torznab:attr name="seeders" value="42"/>
      <torznab:attr name="peers" value="60"/>
      <torznab:attr name="magneturl" value="magnet:?xt=urn:btih:1111111111111111111111111111111111111111&amp;dn=Show"/>
    </item>
    <item>
      <title>Show Two S01E02 720p</title>
      <link>https://indexer.test/dl/2</link>
      <guid>https://indexer.test/details/2</guid>
      <size>1.5 GB</size>
      <enclosure url="https://indexer.test/dl/2.magnet" length="1610612736"/>
      <torznab:attr name="seeders" value="5"/>
      <torznab:attr name="peers" value="3"/>
      <torznab:attr name="infohash" value="ABCDEF0123456789ABCDEF0123456789ABCDEF01"/>
    </item>
    <item>
      <title>Show Three S02E03 480p</title>
      <link>https://indexer.test/dl/3.torrent</link>
      <comments>https://indexer.test/comments/3</comments>
      <attr name="infohash" value="2222222222222222222222222222222222222222"/>
      <attr name="seeders" value="7"/>
      <attr name="peers" value="10"/>
    </item>
    <item>
      <title>Show Four S03E04 2160p</title>
      <link>magnet:?xt=urn:btih:3333333333333333333333333333333333333333&amp;dn=Four</link>
      <enclosure length="524288000"/>
    </item>
    <item>
      <title>No Download URL</title>
    </item>
  </channel>
</rss>`

func TestParseTorznabXML(t *testing.T) {
	releases, err := ParseTorznabXML([]byte(sampleTorznabFeed), "MyIndexer")
	if err != nil {
		t.Fatalf("ParseTorznabXML returned error: %v", err)
	}
	if len(releases) != 4 {
		t.Fatalf("got %d releases, want 4 (item without download URL should be skipped)", len(releases))
	}

	r0 := releases[0]
	wantTitle := "[SubGroup] Show & Tell \u00a0 - 05 (1080p) [DEADBEEF]"
	if r0.Title != wantTitle {
		t.Errorf("r0.Title = %q, want %q", r0.Title, wantTitle)
	}
	if r0.Indexer != "MyIndexer" {
		t.Errorf("r0.Indexer = %q, want MyIndexer", r0.Indexer)
	}
	if !strings.HasPrefix(r0.DownloadURL, "magnet:?xt=urn:btih:1111111111111111111111111111111111111111") {
		t.Errorf("r0.DownloadURL = %q, want magneturl preferred", r0.DownloadURL)
	}
	if r0.InfoHash != "1111111111111111111111111111111111111111" {
		t.Errorf("r0.InfoHash = %q", r0.InfoHash)
	}
	if r0.InfoURL != "https://indexer.test/details/1" {
		t.Errorf("r0.InfoURL = %q, want guid", r0.InfoURL)
	}
	if r0.SizeBytes != 1073741824 {
		t.Errorf("r0.SizeBytes = %d, want 1073741824", r0.SizeBytes)
	}
	if r0.SizeHuman != "1.0 GiB" {
		t.Errorf("r0.SizeHuman = %q, want 1.0 GiB", r0.SizeHuman)
	}
	if r0.Seeders != 42 || r0.Leechers != 18 {
		t.Errorf("r0 seeders/leechers = %d/%d, want 42/18", r0.Seeders, r0.Leechers)
	}
	if r0.Quality != "1080p" {
		t.Errorf("r0.Quality = %q, want 1080p", r0.Quality)
	}
	if r0.Group != "SubGroup" {
		t.Errorf("r0.Group = %q, want SubGroup", r0.Group)
	}
	if r0.PubDate != "Mon, 01 Jan 2024 12:00:00 +0000" {
		t.Errorf("r0.PubDate = %q", r0.PubDate)
	}

	r1 := releases[1]
	if r1.DownloadURL != "https://indexer.test/dl/2.magnet" {
		t.Errorf("r1.DownloadURL = %q, want enclosure URL", r1.DownloadURL)
	}
	if r1.InfoHash != "abcdef0123456789abcdef0123456789abcdef01" {
		t.Errorf("r1.InfoHash = %q, want lowercased infohash attr", r1.InfoHash)
	}
	if r1.SizeBytes != 1610612736 || r1.SizeHuman != "1.5 GiB" {
		t.Errorf("r1 size = %d/%q, want 1610612736/1.5 GiB", r1.SizeBytes, r1.SizeHuman)
	}
	if r1.Seeders != 5 || r1.Leechers != 0 {
		t.Errorf("r1 seeders/leechers = %d/%d, want 5/0 (peers below seeders clamps)", r1.Seeders, r1.Leechers)
	}

	r2 := releases[2]
	if r2.DownloadURL != "https://indexer.test/dl/3.torrent" {
		t.Errorf("r2.DownloadURL = %q, want link fallback", r2.DownloadURL)
	}
	if r2.InfoURL != "https://indexer.test/comments/3" {
		t.Errorf("r2.InfoURL = %q, want comments fallback", r2.InfoURL)
	}
	if r2.InfoHash != "2222222222222222222222222222222222222222" {
		t.Errorf("r2.InfoHash = %q, want bare attr infohash", r2.InfoHash)
	}
	if r2.Leechers != 3 {
		t.Errorf("r2.Leechers = %d, want 3", r2.Leechers)
	}

	r3 := releases[3]
	if ExtractHash(r3.DownloadURL) != "3333333333333333333333333333333333333333" {
		t.Errorf("r3.DownloadURL = %q, want magnet link", r3.DownloadURL)
	}
	if r3.InfoHash != "3333333333333333333333333333333333333333" {
		t.Errorf("r3.InfoHash = %q, want hash extracted from link", r3.InfoHash)
	}
	if r3.SizeBytes != 524288000 || r3.SizeHuman != "500.0 MiB" {
		t.Errorf("r3 size = %d/%q, want 524288000/500.0 MiB", r3.SizeBytes, r3.SizeHuman)
	}
}

func TestParseTorznabXMLLenientEntities(t *testing.T) {
	raw := `<rss><channel><item>
		<title>Show &amp; Tell &nbsp; Special S01E01 1080p</title>
		<link>https://indexer.test/dl/malformed</link>
	</item></channel></rss>`
	releases, err := ParseTorznabXML([]byte(raw), "Lenient")
	if err != nil {
		t.Fatalf("ParseTorznabXML on HTML entities returned error: %v", err)
	}
	if len(releases) != 1 {
		t.Fatalf("got %d releases, want 1", len(releases))
	}
	if !strings.Contains(releases[0].Title, "&") || !strings.Contains(releases[0].Title, "\u00a0") {
		t.Errorf("Title = %q, want decoded & and nbsp entities", releases[0].Title)
	}
}

func TestParseTorznabXMLInvalidXML(t *testing.T) {
	if _, err := ParseTorznabXML([]byte(`<rss><channel><item>`), "Bad"); err == nil {
		t.Fatal("expected error for truncated XML")
	}
}

func TestSearchTorznabAndTestTorznab(t *testing.T) {
	var lastQuery url.Values
	var lastPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastQuery = r.URL.Query()
		lastPath = r.URL.Path
		w.Header().Set("Content-Type", "application/xml")
		if lastQuery.Get("t") == "caps" {
			_, _ = io.WriteString(w, `<caps><server title="Test"/></caps>`)
			return
		}
		_, _ = io.WriteString(w, sampleTorznabFeed)
	}))
	defer srv.Close()

	c := New()
	ctx := context.Background()
	idx := TorznabIndexer{
		ID:      "custom",
		Name:    "Custom Torznab",
		URL:     srv.URL + "/api?existing=keep",
		APIKey:  "secret-key",
		Enabled: true,
	}

	releases, err := c.SearchTorznab(ctx, idx, "Hotel Inhumans", "shows", "tt1234567", 2, 10)
	if err != nil {
		t.Fatalf("SearchTorznab returned error: %v", err)
	}
	if len(releases) != 4 {
		t.Fatalf("got %d releases, want 4", len(releases))
	}
	if lastPath != "/api" {
		t.Errorf("request path = %q, want /api", lastPath)
	}
	wantQuery := map[string]string{
		"existing": "keep",
		"apikey":   "secret-key",
		"t":        "tvsearch",
		"q":        "Hotel Inhumans",
		"imdbid":   "1234567",
		"season":   "2",
		"ep":       "10",
	}
	for k, want := range wantQuery {
		if got := lastQuery.Get(k); got != want {
			t.Errorf("query %s = %q, want %q", k, got, want)
		}
	}

	_, err = c.SearchTorznab(ctx, idx, "Dune", "movie", "tt0133093", 0, 0)
	if err != nil {
		t.Fatalf("SearchTorznab movie returned error: %v", err)
	}
	if lastQuery.Get("t") != "movie" || lastQuery.Get("imdbid") != "0133093" {
		t.Errorf("movie query = %v, want t=movie imdbid=0133093", lastQuery)
	}
	if lastQuery.Has("season") || lastQuery.Has("ep") {
		t.Errorf("movie query should omit season/ep, got %v", lastQuery)
	}

	_, err = c.SearchTorznab(ctx, idx, "Frieren", "anime", "", 0, 0)
	if err != nil {
		t.Fatalf("SearchTorznab anime returned error: %v", err)
	}
	if lastQuery.Get("t") != "search" {
		t.Errorf("anime query t = %q, want search", lastQuery.Get("t"))
	}
	if lastQuery.Has("imdbid") {
		t.Errorf("anime query should omit imdbid, got %v", lastQuery)
	}

	noKeyIdx := idx
	noKeyIdx.APIKey = ""
	_, err = c.SearchTorznab(ctx, noKeyIdx, "Dune", "movie", "", 0, 0)
	if err != nil {
		t.Fatalf("SearchTorznab without apikey returned error: %v", err)
	}
	if lastQuery.Has("apikey") {
		t.Errorf("query without API key should omit apikey, got %v", lastQuery)
	}

	if err := c.TestTorznab(ctx, idx); err != nil {
		t.Fatalf("TestTorznab returned error: %v", err)
	}
	if lastQuery.Get("t") != "caps" || lastQuery.Get("apikey") != "secret-key" || lastQuery.Get("existing") != "keep" {
		t.Errorf("TestTorznab query = %v", lastQuery)
	}
}

func TestTorznabErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bad-status":
			w.WriteHeader(http.StatusInternalServerError)
		case "/missing-caps":
			_, _ = io.WriteString(w, `<rss><channel/></rss>`)
		default:
			_, _ = io.WriteString(w, `<caps/>`)
		}
	}))
	defer srv.Close()

	c := New()
	ctx := context.Background()

	if err := c.TestTorznab(ctx, TorznabIndexer{Name: "Bad", URL: srv.URL + "/bad-status"}); err == nil {
		t.Error("expected error for HTTP 500 from TestTorznab")
	}
	if err := c.TestTorznab(ctx, TorznabIndexer{Name: "NoCaps", URL: srv.URL + "/missing-caps"}); err == nil {
		t.Error("expected error when caps response lacks <caps>")
	}
	if _, err := c.SearchTorznab(ctx, TorznabIndexer{Name: "BadURL", URL: "://bad"}, "q", "anime", "", 0, 0); err == nil {
		t.Error("expected error for malformed indexer URL")
	}
}

func TestCircuitBreaker(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	cb := NewCircuitBreaker()
	cb.now = func() time.Time { return now }

	if ok, _ := cb.Allow("indexer-a"); !ok {
		t.Fatal("new breaker should allow requests")
	}

	cb.RecordFailure("indexer-a", errors.New("timeout 1"))
	if ok, _ := cb.Allow("indexer-a"); !ok {
		t.Fatal("breaker should stay closed after 1 failure")
	}
	snap := cb.Snapshot()
	if st := snap["indexer-a"]; st.ConsecutiveFailures != 1 || st.Open || st.LastError != "timeout 1" {
		t.Fatalf("unexpected state after 1 failure: %+v", st)
	}

	cb.RecordFailure("indexer-a", errors.New("timeout 2"))
	ok, until := cb.Allow("indexer-a")
	if ok {
		t.Fatal("breaker should open after 2nd failure")
	}
	if got, want := until, now.Add(30*time.Second); !got.Equal(want) {
		t.Fatalf("open until = %v, want %v", got, want)
	}
	snap = cb.Snapshot()
	if st := snap["indexer-a"]; !st.Open || st.ConsecutiveFailures != 2 || st.LastError != "timeout 2" || !st.OpenUntil.Equal(now.Add(30*time.Second)) {
		t.Fatalf("unexpected state after 2nd failure: %+v", st)
	}

	cb.RecordFailure("indexer-a", errors.New("timeout 3"))
	ok, until = cb.Allow("indexer-a")
	if ok {
		t.Fatal("breaker should remain open after 3rd failure")
	}
	if got, want := until, now.Add(2*time.Minute); !got.Equal(want) {
		t.Fatalf("3rd failure open until = %v, want %v", got, want)
	}

	cb.RecordFailure("indexer-a", errors.New("timeout 4"))
	if _, until = cb.Allow("indexer-a"); !until.Equal(now.Add(10 * time.Minute)) {
		t.Fatalf("4th failure open until = %v, want %v", until, now.Add(10*time.Minute))
	}
	cb.RecordFailure("indexer-a", errors.New("timeout 5"))
	if _, until = cb.Allow("indexer-a"); !until.Equal(now.Add(30 * time.Minute)) {
		t.Fatalf("5th failure open until = %v, want %v", until, now.Add(30*time.Minute))
	}
	cb.RecordFailure("indexer-a", errors.New("timeout 6"))
	if _, until = cb.Allow("indexer-a"); !until.Equal(now.Add(30 * time.Minute)) {
		t.Fatalf("6th failure should stay capped at 30m, got %v", until)
	}

	// Advance past the open window: half-open probe is allowed.
	now = now.Add(31 * time.Minute)
	if ok, _ := cb.Allow("indexer-a"); !ok {
		t.Fatal("breaker should allow half-open probe past OpenUntil")
	}
	if st := cb.Snapshot()["indexer-a"]; st.Open {
		t.Fatalf("snapshot should compute Open=false past OpenUntil, got %+v", st)
	}

	cb.RecordSuccess("indexer-a")
	if ok, _ := cb.Allow("indexer-a"); !ok {
		t.Fatal("breaker should allow after RecordSuccess")
	}
	st := cb.Snapshot()["indexer-a"]
	if st.ConsecutiveFailures != 0 || st.Open || !st.OpenUntil.IsZero() || st.LastError != "" || !st.LastSuccess.Equal(now) {
		t.Fatalf("unexpected state after success: %+v", st)
	}

	// Reset one indexer and all indexers.
	cb.RecordFailure("indexer-b", errors.New("b failed"))
	cb.RecordFailure("indexer-c", errors.New("c failed"))
	cb.Reset("indexer-b")
	snap = cb.Snapshot()
	if _, exists := snap["indexer-b"]; exists {
		t.Error("Reset(indexer-b) should remove indexer-b state")
	}
	if _, exists := snap["indexer-c"]; !exists {
		t.Error("Reset(indexer-b) should keep indexer-c state")
	}
	cb.Reset("")
	if len(cb.Snapshot()) != 0 {
		t.Errorf("Reset(\"\") should clear all state, got %v", cb.Snapshot())
	}

	// Snapshot must return copies, not internal pointers.
	cb.RecordFailure("indexer-d", errors.New("d failed"))
	snap = cb.Snapshot()
	cp := snap["indexer-d"]
	cp.ConsecutiveFailures = 99
	if got := cb.Snapshot()["indexer-d"].ConsecutiveFailures; got != 1 {
		t.Errorf("Snapshot leaked internal state: got failures %d, want 1", got)
	}
}

func TestFetchTorznabCapsAndSecretRedaction(t *testing.T) {
	capsXML := `<?xml version="1.0" encoding="UTF-8"?>
<caps>
  <searching>
    <search available="yes" supportedParams="q"/>
    <tv-search available="yes" supportedParams="q,season,ep,imdbid"/>
    <movie-search available="yes" supportedParams="q,imdbid"/>
  </searching>
  <categories>
    <category id="2000" name="Movies"><subcat id="2040" name="Movies/HD"/></category>
    <category id="5000" name="TV"><subcat id="5070" name="TV/Anime"/></category>
  </categories>
</caps>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("apikey") == "bad-secret-999" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(capsXML))
	}))
	defer srv.Close()

	c := New()
	caps, err := c.FetchTorznabCaps(context.Background(), TorznabIndexer{
		ID:     "priv-1",
		Name:   "Private Tracker",
		URL:    srv.URL + "/api",
		APIKey: "good-key",
	})
	if err != nil {
		t.Fatalf("FetchTorznabCaps: %v", err)
	}
	if !caps.SearchAvailable || !caps.TVSearchAvailable || !caps.MovieAvailable {
		t.Fatalf("unexpected searching caps: %+v", caps)
	}
	if len(caps.Categories) != 4 {
		t.Fatalf("expected 4 categories (2 top + 2 sub), got %+v", caps.Categories)
	}

	// Verify API key is scrubbed from error messages.
	_, err = c.FetchTorznabCaps(context.Background(), TorznabIndexer{
		ID:     "priv-1",
		Name:   "Private Tracker",
		URL:    srv.URL + "/api",
		APIKey: "bad-secret-999",
	})
	if err == nil {
		t.Fatal("expected HTTP 401 error")
	}
	if strings.Contains(err.Error(), "bad-secret-999") {
		t.Fatalf("API key leaked in error message: %v", err)
	}
}

func TestMultiSearchCustomTorznabAndCircuitBreaker(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Query().Get("q") == "failme" {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		if r.URL.Query().Get("cat") != "2000,2040" {
			http.Error(w, "missing cat param", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel><item>
    <title>Dune.2021.1080p.BluRay.x265-GRP</title>
    <enclosure url="https://tracker.example/dl/123.torrent?apikey=k" length="2147483648" type="application/x-bittorrent"/>
    <torznab:attr name="seeders" value="42"/>
    <torznab:attr name="peers" value="50"/>
  </item></channel>
</rss>`))
	}))
	defer srv.Close()

	c := New()
	custom := []TorznabIndexer{{
		ID:         "priv-movies",
		Name:       "Private Movies",
		URL:        srv.URL + "/api",
		APIKey:     "secret-key",
		Categories: []string{"movie", "2000", "2040"},
		Enabled:    true,
	}}
	// Only our offline Torznab runs (no hardcoded built-in indexers).
	resp := c.MultiSearch(context.Background(), MultiSearchRequest{
		Query:          "Dune 2021",
		Kind:           "movie",
		CustomIndexers: custom,
	})
	if len(resp.Releases) != 1 || resp.Releases[0].Indexer != "Private Movies" {
		t.Fatalf("unexpected custom Torznab releases: %+v (sources=%+v)", resp.Releases, resp.Sources)
	}

	// Trip the circuit breaker with 2 consecutive failures, then verify 3rd call skips network!
	for i := 0; i < 2; i++ {
		_ = c.MultiSearch(context.Background(), MultiSearchRequest{
			Query:          "failme",
			Kind:           "movie",
			CustomIndexers: custom,
		})
	}
	callsBeforeOpen := calls
	respOpen := c.MultiSearch(context.Background(), MultiSearchRequest{
		Query:          "Dune 2021",
		Kind:           "movie",
		CustomIndexers: custom,
	})
	if calls != callsBeforeOpen {
		t.Fatalf("expected open circuit breaker to skip HTTP call, calls went %d -> %d", callsBeforeOpen, calls)
	}
	if len(respOpen.Sources) != 1 || !strings.Contains(respOpen.Sources[0].Error, "circuit open") {
		t.Fatalf("expected circuit open summary, got %+v", respOpen.Sources)
	}
}
