package server

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/andreisugu/flintarr/internal/scanner"
)

// statusClass maps an HTTP status code to a bounded cardinality label.
func statusClass(code int) string {
	switch {
	case code >= 200 && code < 300:
		return "2xx"
	case code >= 300 && code < 400:
		return "3xx"
	case code >= 400 && code < 500:
		return "4xx"
	case code >= 500:
		return "5xx"
	default:
		return "1xx"
	}
}

// metricsCollector tracks HTTP request counts keyed by method and status class.
// Cardinality is strictly bounded: methods are normalised and status is bucketed.
type metricsCollector struct {
	mu     sync.Mutex
	counts map[string]uint64
}

func newMetricsCollector() *metricsCollector {
	return &metricsCollector{counts: make(map[string]uint64, 32)}
}

// normMethod normalises the HTTP method to a small fixed set.
func normMethod(m string) string {
	switch m {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete,
		http.MethodPatch, http.MethodHead, http.MethodOptions:
		return m
	default:
		return "OTHER"
	}
}

func (c *metricsCollector) record(method string, status int) {
	key := normMethod(method) + "|" + statusClass(status)
	c.mu.Lock()
	c.counts[key]++
	c.mu.Unlock()
}

func (c *metricsCollector) snapshot() map[string]uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	cp := make(map[string]uint64, len(c.counts))
	for k, v := range c.counts {
		cp[k] = v
	}
	return cp
}

// statusRecorder wraps http.ResponseWriter to capture the status code.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// metricsMiddleware records request counts when metrics are enabled.
func (s *Server) metricsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.metrics.record(r.Method, rec.status)
	})
}

// handleMetrics serves the Prometheus text exposition at GET /metrics.
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	var b strings.Builder

	b.WriteString("# HELP flintarr_up Whether the Flintarr server is reachable (always 1 when scraped).\n")
	b.WriteString("# TYPE flintarr_up gauge\n")
	b.WriteString("flintarr_up 1\n")

	// Series counts from watchlist.
	total, monitored, paused := 0, 0, 0
	if s.store != nil {
		if wl, err := s.store.Load(); err == nil {
			for _, sr := range wl.All() {
				total++
				if sr.Monitored {
					monitored++
				} else {
					paused++
				}
			}
		}
	}
	b.WriteString("# HELP flintarr_series_total Total series in the watchlist.\n")
	b.WriteString("# TYPE flintarr_series_total gauge\n")
	fmt.Fprintf(&b, "flintarr_series_total %d\n", total)
	b.WriteString("# HELP flintarr_series_monitored Monitored series count.\n")
	b.WriteString("# TYPE flintarr_series_monitored gauge\n")
	fmt.Fprintf(&b, "flintarr_series_monitored %d\n", monitored)
	b.WriteString("# HELP flintarr_series_paused Paused (unmonitored) series count.\n")
	b.WriteString("# TYPE flintarr_series_paused gauge\n")
	fmt.Fprintf(&b, "flintarr_series_paused %d\n", paused)

	// Wanted counts.
	missing, cutoff := 0, 0
	if s.store != nil && s.meta != nil {
		if wl, err := s.store.Load(); err == nil {
			metaMap, _, _ := s.meta.Snapshot()
			missing, cutoff = s.countWanted(wl, metaMap)
		}
	}
	b.WriteString("# HELP flintarr_wanted_missing Episodes missing from disk.\n")
	b.WriteString("# TYPE flintarr_wanted_missing gauge\n")
	fmt.Fprintf(&b, "flintarr_wanted_missing %d\n", missing)
	b.WriteString("# HELP flintarr_cutoff_unmet Episodes below cutoff quality.\n")
	b.WriteString("# TYPE flintarr_cutoff_unmet gauge\n")
	fmt.Fprintf(&b, "flintarr_cutoff_unmet %d\n", cutoff)

	// Blocklist size.
	blocklistTotal := 0
	if s.stateStore != nil {
		blocklistTotal = len(s.stateStore.Snapshot().Blocklist)
	}
	b.WriteString("# HELP flintarr_blocklist_total Entries in the release blocklist.\n")
	b.WriteString("# TYPE flintarr_blocklist_total gauge\n")
	fmt.Fprintf(&b, "flintarr_blocklist_total %d\n", blocklistTotal)

	// Transmission reachability (short timeout).
	txUp := 0
	if s.tx != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		if _, err := s.tx.Ping(ctx); err == nil {
			txUp = 1
		}
		cancel()
	}
	b.WriteString("# HELP flintarr_transmission_up Whether Transmission RPC is reachable (1) or not (0).\n")
	b.WriteString("# TYPE flintarr_transmission_up gauge\n")
	fmt.Fprintf(&b, "flintarr_transmission_up %d\n", txUp)

	// Media mount + disk stats.
	disk := scanner.StatDisk(s.mediaMountRoot)
	mediaMounted := 0
	if disk.Mounted {
		mediaMounted = 1
	}
	b.WriteString("# HELP flintarr_media_mounted Whether the media volume is mounted (1) or not (0).\n")
	b.WriteString("# TYPE flintarr_media_mounted gauge\n")
	fmt.Fprintf(&b, "flintarr_media_mounted %d\n", mediaMounted)
	b.WriteString("# HELP flintarr_disk_total_bytes Total bytes on the media volume.\n")
	b.WriteString("# TYPE flintarr_disk_total_bytes gauge\n")
	fmt.Fprintf(&b, "flintarr_disk_total_bytes %d\n", disk.TotalBytes)
	b.WriteString("# HELP flintarr_disk_free_bytes Free bytes on the media volume.\n")
	b.WriteString("# TYPE flintarr_disk_free_bytes gauge\n")
	fmt.Fprintf(&b, "flintarr_disk_free_bytes %d\n", disk.FreeBytes)

	// Cache last refresh timestamp.
	var lastRefresh int64
	if s.meta != nil {
		_, refreshedAt, _ := s.meta.Snapshot()
		if !refreshedAt.IsZero() {
			lastRefresh = refreshedAt.Unix()
		}
	}
	b.WriteString("# HELP flintarr_cache_last_refresh_timestamp_seconds Unix timestamp of last metadata cache refresh.\n")
	b.WriteString("# TYPE flintarr_cache_last_refresh_timestamp_seconds gauge\n")
	fmt.Fprintf(&b, "flintarr_cache_last_refresh_timestamp_seconds %d\n", lastRefresh)

	// HTTP request counters.
	b.WriteString("# HELP flintarr_http_requests_total Total HTTP requests by method and status class.\n")
	b.WriteString("# TYPE flintarr_http_requests_total counter\n")
	counts := s.metrics.snapshot()
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		parts := strings.SplitN(k, "|", 2)
		fmt.Fprintf(&b, "flintarr_http_requests_total{method=%q,status_class=%q} %d\n", parts[0], parts[1], counts[k])
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}
