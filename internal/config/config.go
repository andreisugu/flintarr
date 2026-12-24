package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type TransmissionConfig struct {
	Host string `yaml:"host"`
	Port int    `yaml:"port"`
	User string `yaml:"user"`
	Pass string `yaml:"pass"`
}

type QBittorrentConfig struct {
	URL  string `yaml:"url"`
	User string `yaml:"user"`
	Pass string `yaml:"pass"`
}

type SABnzbdConfig struct {
	URL    string `yaml:"url"`
	APIKey string `yaml:"api_key"`
}

type NZBGetConfig struct {
	URL  string `yaml:"url"`
	User string `yaml:"user"`
	Pass string `yaml:"pass"`
}

type WebDAVConfig struct {
	URL    string `yaml:"url"`
	User   string `yaml:"user"`
	Pass   string `yaml:"pass"`
	Prefix string `yaml:"prefix"`
}

type NotifyConfig struct {
	Type   string `yaml:"type"` // "ntfy" | "discord" | "webhook" | "apprise" | ""
	URL    string `yaml:"url"`
	Secret string `yaml:"secret"`
}

type Secrets struct {
	Transmission TransmissionConfig `yaml:"transmission"`
	QBittorrent  QBittorrentConfig  `yaml:"qbittorrent"`
	SABnzbd      SABnzbdConfig      `yaml:"sabnzbd"`
	NZBGet       NZBGetConfig       `yaml:"nzbget"`
	WebDAV       WebDAVConfig       `yaml:"webdav"`
	Notify       NotifyConfig       `yaml:"notify"`
}

type Config struct {
	ListenAddr       string
	WatchlistPath    string
	SecretsPath      string
	CachePath        string
	StatePath        string
	MediaMountRoot   string
	RouterMediaRoot  string
	WebDAVPrefix     string
	RescanWebhookURL string
	SubtitleLangs    string
	FlexgetCtlPath   string
	WebDir           string
	RefreshInterval  time.Duration

	TransmissionWebURL string
	BasePath           string
	WebhookSecret      string
	AuthMode           string // "none" | "header" | "token"
	AuthHeader         string
	AuthToken          string
	APIKey             string
	TrustedProxies     string
	EnableMetrics      bool
	AllowPublicICS     bool
	StorageMode        string // "auto" | "webdav" | "local"
	UseHardlinks       bool
	DownloadPathMap    string // comma-separated remote=local prefix mappings
	Downloader         string // "auto" | "transmission" | "qbittorrent" | "sabnzbd" | "nzbget"
	IndexersPath       string // optional YAML file defining user-configured indexers

	Secrets Secrets
}

func Default() Config {
	return Config{
		ListenAddr:       "127.0.0.1:8989",
		WatchlistPath:    "/etc/flexget/watchlist.yml",
		SecretsPath:      "/etc/flexget/secrets.yml",
		CachePath:        "/var/lib/flexget/flintarr-cache.json",
		StatePath:        "/var/lib/flexget/flintarr-state.json",
		MediaMountRoot:   "/mnt/nas/media",
		RouterMediaRoot:  "/mnt/media",
		WebDAVPrefix:     "/media/",
		RescanWebhookURL: "",
		SubtitleLangs:    "eng",
		FlexgetCtlPath:   "/usr/local/bin/flexget-ctl",
		RefreshInterval:  6 * time.Hour,

		TransmissionWebURL: "",
		BasePath:           "",
		WebhookSecret:      "",
		AuthMode:           "none",
		AuthHeader:         "Remote-User",
		AuthToken:          "",
		APIKey:             "",
		TrustedProxies:     "127.0.0.1/32,::1/128",
		EnableMetrics:      false,
		AllowPublicICS:     false,
		StorageMode:        "auto",
		UseHardlinks:       true,
		DownloadPathMap:    "",
		Downloader:         "auto",
		IndexersPath:       "",
	}
}

// NormalizeBasePath canonicalizes a URL base path: surrounding whitespace and
// leading/trailing slashes are stripped, then a single leading "/" is added.
// An empty or root-only input normalizes to "".
func NormalizeBasePath(raw string) string {
	s := strings.Trim(strings.TrimSpace(raw), "/")
	if s == "" {
		return ""
	}
	return "/" + s
}

// ApplyEnv overlays environment variables onto cfg. Precedence is meant to be
// default < env < CLI flag, so ApplyEnv must run before flag registration.
// A variable only overwrites its field when non-empty; secret values
// (FLINTARR_WEBHOOK_SECRET, FLINTARR_AUTH_TOKEN) are kept verbatim while all
// other values are trimmed of surrounding whitespace.
func ApplyEnv(cfg *Config, getenv func(string) string) error {
	strField := func(name string, dst *string, secret bool) {
		raw := getenv(name)
		if secret {
			if raw != "" {
				*dst = raw
			}
			return
		}
		if v := strings.TrimSpace(raw); v != "" {
			*dst = v
		}
	}
	strField("FLINTARR_LISTEN", &cfg.ListenAddr, false)
	strField("FLINTARR_WATCHLIST", &cfg.WatchlistPath, false)
	strField("FLINTARR_SECRETS", &cfg.SecretsPath, false)
	strField("FLINTARR_CACHE", &cfg.CachePath, false)
	strField("FLINTARR_STATE", &cfg.StatePath, false)
	strField("FLINTARR_MEDIA_MOUNT", &cfg.MediaMountRoot, false)
	strField("FLINTARR_ROUTER_MEDIA", &cfg.RouterMediaRoot, false)
	strField("FLINTARR_WEBDAV_PREFIX", &cfg.WebDAVPrefix, false)
	strField("FLINTARR_FLEXGET_CTL", &cfg.FlexgetCtlPath, false)
	strField("FLINTARR_RESCAN_WEBHOOK", &cfg.RescanWebhookURL, false)
	strField("FLINTARR_SUBTITLE_LANGS", &cfg.SubtitleLangs, false)
	strField("FLINTARR_WEB_DIR", &cfg.WebDir, false)
	strField("FLINTARR_TRANSMISSION_WEB_URL", &cfg.TransmissionWebURL, false)
	strField("FLINTARR_WEBHOOK_SECRET", &cfg.WebhookSecret, true)
	strField("FLINTARR_AUTH_HEADER", &cfg.AuthHeader, false)
	strField("FLINTARR_AUTH_TOKEN", &cfg.AuthToken, true)
	strField("FLINTARR_API_KEY", &cfg.APIKey, true)
	strField("FLINTARR_TRUSTED_PROXIES", &cfg.TrustedProxies, false)
	strField("FLINTARR_DOWNLOAD_PATH_MAP", &cfg.DownloadPathMap, false)
	strField("FLINTARR_INDEXERS", &cfg.IndexersPath, false)

	if v := strings.TrimSpace(getenv("FLINTARR_BASE_PATH")); v != "" {
		cfg.BasePath = NormalizeBasePath(v)
	}
	if v := strings.ToLower(strings.TrimSpace(getenv("FLINTARR_AUTH_MODE"))); v != "" {
		cfg.AuthMode = v
	}
	if v := strings.ToLower(strings.TrimSpace(getenv("FLINTARR_STORAGE_MODE"))); v != "" {
		cfg.StorageMode = v
	}
	if v := strings.ToLower(strings.TrimSpace(getenv("FLINTARR_DOWNLOADER"))); v != "" {
		cfg.Downloader = v
	}
	if v := strings.TrimSpace(getenv("FLINTARR_REFRESH")); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("env FLINTARR_REFRESH: invalid duration %q: %w", v, err)
		}
		cfg.RefreshInterval = d
	}
	boolField := func(name string, dst *bool) error {
		v := strings.TrimSpace(getenv(name))
		if v == "" {
			return nil
		}
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("env %s: invalid bool %q: %w", name, v, err)
		}
		*dst = b
		return nil
	}
	if err := boolField("FLINTARR_ENABLE_METRICS", &cfg.EnableMetrics); err != nil {
		return err
	}
	if err := boolField("FLINTARR_ALLOW_PUBLIC_ICS", &cfg.AllowPublicICS); err != nil {
		return err
	}
	if err := boolField("FLINTARR_HARDLINKS", &cfg.UseHardlinks); err != nil {
		return err
	}
	return nil
}

func LoadSecrets(path string) (Secrets, error) {
	var s Secrets
	raw, err := os.ReadFile(path)
	if err != nil {
		return s, fmt.Errorf("read secrets %s: %w", path, err)
	}
	if err := yaml.Unmarshal(raw, &s); err != nil {
		return s, fmt.Errorf("parse secrets %s: %w", path, err)
	}
	if strings.TrimSpace(s.Transmission.Host) == "" && strings.TrimSpace(s.QBittorrent.URL) == "" {
		return s, fmt.Errorf("secrets %s missing transmission.host or qbittorrent.url", path)
	}
	if s.Transmission.Host != "" && s.Transmission.Port == 0 {
		s.Transmission.Port = 9091
	}
	return s, nil
}
