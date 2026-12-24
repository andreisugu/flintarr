package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func envMap(m map[string]string) func(string) string {
	return func(key string) string { return m[key] }
}

func TestNormalizeBasePath(t *testing.T) {
	cases := map[string]string{
		"":              "",
		"   ":           "",
		"/":             "",
		"///":           "",
		"flintarr":      "/flintarr",
		"flintarr/":     "/flintarr",
		"/flintarr":     "/flintarr",
		"/flintarr/":    "/flintarr",
		"/flintarr//":   "/flintarr",
		"//flintarr":    "/flintarr",
		"  /flintarr/ ": "/flintarr",
		"/a/b/":         "/a/b",
		"/a//b":         "/a//b",
	}
	for raw, want := range cases {
		if got := NormalizeBasePath(raw); got != want {
			t.Errorf("NormalizeBasePath(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestApplyEnvEmptyPreservesDefaults(t *testing.T) {
	cfg := Default()
	if err := ApplyEnv(&cfg, envMap(map[string]string{})); err != nil {
		t.Fatal(err)
	}
	if want := Default(); !reflect.DeepEqual(cfg, want) {
		t.Fatalf("empty env changed config:\n got %+v\nwant %+v", cfg, want)
	}

	// Whitespace-only values are treated as unset for non-secret fields.
	cfg = Default()
	err := ApplyEnv(&cfg, envMap(map[string]string{
		"FLINTARR_LISTEN":    "   ",
		"FLINTARR_REFRESH":   " ",
		"FLINTARR_AUTH_MODE": "\t ",
		"FLINTARR_BASE_PATH": "  ",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if want := Default(); !reflect.DeepEqual(cfg, want) {
		t.Fatalf("whitespace-only env changed config:\n got %+v\nwant %+v", cfg, want)
	}
}

func TestApplyEnvOverrides(t *testing.T) {
	cfg := Default()
	err := ApplyEnv(&cfg, envMap(map[string]string{
		"FLINTARR_LISTEN":               "0.0.0.0:9000",
		"FLINTARR_WATCHLIST":            "/tmp/watchlist.yml",
		"FLINTARR_SECRETS":              "/tmp/secrets.yml",
		"FLINTARR_CACHE":                "/tmp/cache.json",
		"FLINTARR_STATE":                "/tmp/state.json",
		"FLINTARR_MEDIA_MOUNT":          "/mnt/media",
		"FLINTARR_ROUTER_MEDIA":         "/router/media",
		"FLINTARR_WEBDAV_PREFIX":        "/dav/",
		"FLINTARR_FLEXGET_CTL":          "/bin/flexget-ctl",
		"FLINTARR_RESCAN_WEBHOOK":       "https://hooks.example.example/rescan",
		"FLINTARR_SUBTITLE_LANGS":       "eng,spa",
		"FLINTARR_WEB_DIR":              "/srv/flintarr-web",
		"FLINTARR_REFRESH":              "30m",
		"FLINTARR_TRANSMISSION_WEB_URL": "https://tx.example.example",
		"FLINTARR_BASE_PATH":            "flintarr/",
		"FLINTARR_WEBHOOK_SECRET":       "hooksecret",
		"FLINTARR_AUTH_MODE":            " HEADER ",
		"FLINTARR_AUTH_HEADER":          "X-Authed-User",
		"FLINTARR_AUTH_TOKEN":           "tok123",
		"FLINTARR_TRUSTED_PROXIES":      "10.0.0.0/8,192.168.0.0/16",
		"FLINTARR_ENABLE_METRICS":       "true",
		"FLINTARR_ALLOW_PUBLIC_ICS":     "1",
		"FLINTARR_STORAGE_MODE":         " LOCAL ",
		"FLINTARR_HARDLINKS":            "false",
		"FLINTARR_DOWNLOAD_PATH_MAP":    "/downloads=/data/downloads",
		"FLINTARR_DOWNLOADER":           " QBITTORRENT ",
		"FLINTARR_INDEXERS":             "/etc/flexget/indexers.yml",
	}))
	if err != nil {
		t.Fatal(err)
	}

	want := Default()
	want.ListenAddr = "0.0.0.0:9000"
	want.WatchlistPath = "/tmp/watchlist.yml"
	want.SecretsPath = "/tmp/secrets.yml"
	want.CachePath = "/tmp/cache.json"
	want.StatePath = "/tmp/state.json"
	want.MediaMountRoot = "/mnt/media"
	want.RouterMediaRoot = "/router/media"
	want.WebDAVPrefix = "/dav/"
	want.FlexgetCtlPath = "/bin/flexget-ctl"
	want.RescanWebhookURL = "https://hooks.example.example/rescan"
	want.SubtitleLangs = "eng,spa"
	want.WebDir = "/srv/flintarr-web"
	want.RefreshInterval = 30 * time.Minute
	want.TransmissionWebURL = "https://tx.example.example"
	want.BasePath = "/flintarr" // normalized
	want.WebhookSecret = "hooksecret"
	want.AuthMode = "header" // lowercased + trimmed
	want.AuthHeader = "X-Authed-User"
	want.AuthToken = "tok123"
	want.TrustedProxies = "10.0.0.0/8,192.168.0.0/16"
	want.EnableMetrics = true
	want.AllowPublicICS = true
	want.StorageMode = "local"
	want.UseHardlinks = false
	want.DownloadPathMap = "/downloads=/data/downloads"
	want.Downloader = "qbittorrent"
	want.IndexersPath = "/etc/flexget/indexers.yml"

	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("ApplyEnv overrides mismatch:\n got %+v\nwant %+v", cfg, want)
	}
}

func TestApplyEnvTrimsNonSecretsButPreservesSecrets(t *testing.T) {
	cfg := Default()
	err := ApplyEnv(&cfg, envMap(map[string]string{
		"FLINTARR_LISTEN":         "  0.0.0.0:9000  ",
		"FLINTARR_WEBHOOK_SECRET": "  sec ret  ",
		"FLINTARR_AUTH_TOKEN":     " tok ",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != "0.0.0.0:9000" {
		t.Errorf("ListenAddr = %q, want trimmed %q", cfg.ListenAddr, "0.0.0.0:9000")
	}
	if cfg.WebhookSecret != "  sec ret  " {
		t.Errorf("WebhookSecret = %q, want raw value preserved", cfg.WebhookSecret)
	}
	if cfg.AuthToken != " tok " {
		t.Errorf("AuthToken = %q, want raw value preserved", cfg.AuthToken)
	}
}

func TestApplyEnvBasePathNormalization(t *testing.T) {
	for raw, want := range map[string]string{
		"flintarr/":   "/flintarr",
		"/flintarr//": "/flintarr",
		"/":           "",
	} {
		cfg := Default()
		cfg.BasePath = "/preset"
		if err := ApplyEnv(&cfg, envMap(map[string]string{"FLINTARR_BASE_PATH": raw})); err != nil {
			t.Fatal(err)
		}
		if cfg.BasePath != want {
			t.Errorf("FLINTARR_BASE_PATH=%q => BasePath %q, want %q", raw, cfg.BasePath, want)
		}
	}
}

func TestApplyEnvInvalidDuration(t *testing.T) {
	cfg := Default()
	err := ApplyEnv(&cfg, envMap(map[string]string{"FLINTARR_REFRESH": "not-a-duration"}))
	if err == nil {
		t.Fatal("expected error for invalid FLINTARR_REFRESH")
	}
	if !strings.Contains(err.Error(), "FLINTARR_REFRESH") {
		t.Fatalf("error should name the offending variable, got: %v", err)
	}
}

func TestApplyEnvInvalidBool(t *testing.T) {
	for _, name := range []string{"FLINTARR_ENABLE_METRICS", "FLINTARR_ALLOW_PUBLIC_ICS", "FLINTARR_HARDLINKS"} {
		cfg := Default()
		err := ApplyEnv(&cfg, envMap(map[string]string{name: "maybe"}))
		if err == nil {
			t.Fatalf("%s: expected error for invalid bool", name)
		}
		if !strings.Contains(err.Error(), name) {
			t.Fatalf("%s: error should name the offending variable, got: %v", name, err)
		}
	}
}

func TestApplyEnvBoolVariants(t *testing.T) {
	cfg := Default()
	err := ApplyEnv(&cfg, envMap(map[string]string{
		"FLINTARR_ENABLE_METRICS":   "TRUE",
		"FLINTARR_ALLOW_PUBLIC_ICS": "f",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.EnableMetrics {
		t.Error("FLINTARR_ENABLE_METRICS=TRUE should parse as true")
	}
	if cfg.AllowPublicICS {
		t.Error("FLINTARR_ALLOW_PUBLIC_ICS=f should parse as false")
	}
}

func TestLoadSecretsNotifySecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.yml")
	raw := `
transmission:
  host: 127.0.0.1
  port: 9091
notify:
  type: webhook
  url: https://hooks.example.example/flintarr
  secret: s3cr3t
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	sec, err := LoadSecrets(path)
	if err != nil {
		t.Fatal(err)
	}
	if sec.Notify.Type != "webhook" {
		t.Errorf("Notify.Type = %q, want %q", sec.Notify.Type, "webhook")
	}
	if sec.Notify.Secret != "s3cr3t" {
		t.Errorf("Notify.Secret = %q, want %q", sec.Notify.Secret, "s3cr3t")
	}
	if sec.Transmission.Port != 9091 {
		t.Errorf("Transmission.Port = %d, want 9091", sec.Transmission.Port)
	}
}

func TestLoadSecretsQBittorrentOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.yml")
	raw := `
qbittorrent:
  url: http://127.0.0.1:8080
  user: admin
  pass: secret
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	sec, err := LoadSecrets(path)
	if err != nil {
		t.Fatalf("LoadSecrets qBittorrent-only failed: %v", err)
	}
	if sec.QBittorrent.URL != "http://127.0.0.1:8080" || sec.QBittorrent.User != "admin" {
		t.Fatalf("unexpected qBittorrent config: %+v", sec.QBittorrent)
	}
}
