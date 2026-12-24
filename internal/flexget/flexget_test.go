package flexget

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
)

func TestHistoryUnmarshalSQLiteIntegerBool(t *testing.T) {
	raw := `{"tasks":[],"history":[],"releases":[{"series":"Black Clover","identifier":"S02E10","season":2,"number":10,"title":"ep","quality":"1080p","downloaded":0,"proper_count":0,"first_seen":"2026-12-07"},{"series":"Black Clover","identifier":"S02E11","season":2,"number":11,"title":"ep2","quality":"1080p","downloaded":1,"proper_count":0,"first_seen":"2026-12-08"}],"failed":[]}`
	var h HistoryResponse
	if err := json.Unmarshal([]byte(raw), &h); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if len(h.Releases) != 2 || bool(h.Releases[0].Downloaded) || !bool(h.Releases[1].Downloaded) {
		t.Fatalf("unexpected downloaded flags: %+v", h.Releases)
	}
}

func TestRecentLogsJournaldUnavailable(t *testing.T) {
	origPath := os.Getenv("PATH")
	defer os.Setenv("PATH", origPath)

	// Point PATH at an empty directory so journalctl cannot be found.
	os.Setenv("PATH", t.TempDir())

	_, err := RecentLogs(context.Background(), "flexget.service", 100)
	if !errors.Is(err, ErrJournaldUnavailable) {
		t.Fatalf("expected ErrJournaldUnavailable, got %v", err)
	}
}

func TestRecentLogsUnsupportedUnit(t *testing.T) {
	_, err := RecentLogs(context.Background(), "nginx.service", 100)
	if err == nil {
		t.Fatal("expected error for unsupported unit")
	}
	if errors.Is(err, ErrJournaldUnavailable) {
		t.Fatal("unsupported unit should not return ErrJournaldUnavailable")
	}
}
