// Copyright (c) Cathexis Development (Aegis)
// SPDX-License-Identifier: GPL-2.0-only
//
// config/config.go — Aegis configuration.
//
// Aegis embeds the Noesis framework Config (server/uplink/services/ircv3)
// and adds its own [modules.*] section for the abuse/monitoring/integration
// services that Aegis ships. This keeps the Noesis framework config stable
// as Aegis's own surface evolves.

package config

import (
	"fmt"
	"os"

	"github.com/BurntSushi/toml"
	ncfg "github.com/brandontroidl/noesis/config"
)

// Config is Aegis's top-level configuration. It re-uses Noesis's core config
// fields verbatim for compatibility with noesis.Load() / server.NewServer(),
// then adds Aegis-specific module configs.
type Config struct {
	Server   ncfg.ServerConfig   `toml:"server"`
	Uplink   ncfg.UplinkConfig   `toml:"uplink"`
	Services ncfg.ServicesConfig `toml:"services"`
	IRCv3    ncfg.IRCv3Config    `toml:"ircv3"`
	Debug    bool                `toml:"debug"`

	// Aegis-owned modules.
	Modules ModulesConfig `toml:"modules"`
}

// ModulesConfig holds the per-module settings for every Aegis service.
type ModulesConfig struct {
	Moo       MooConfig       `toml:"moo"`
	AntiIdle  AntiIdleConfig  `toml:"antiidle"`
	ChanLog   ChanLogConfig   `toml:"chanlog"`
	DNSBL     DNSBLConfig     `toml:"dnsbl"`
	MXBL      MXBLConfig      `toml:"mxbl"`
	OSFlood   OSFloodConfig   `toml:"osflood"`
	ProxyScan ProxyScanConfig `toml:"proxyscan"`
	Tickets   TicketsConfig   `toml:"tickets"`
	Track     TrackConfig     `toml:"track"`
	Vote      VoteConfig      `toml:"vote"`
	Watch     WatchConfig     `toml:"watch"`
	Webhooks  WebhooksConfig  `toml:"webhooks"`
	Wiki      WikiConfig      `toml:"wiki"`
}

// AsNoesis produces a noesis.Config with Aegis's core fields so the Noesis
// framework can bootstrap from it. The Modules field on the returned Config
// is a zero value — Aegis manages its own modules through aegis.Config.Modules.
func (c *Config) AsNoesis() *ncfg.Config {
	return &ncfg.Config{
		Server:   c.Server,
		Uplink:   c.Uplink,
		Services: c.Services,
		IRCv3:    c.IRCv3,
		Debug:    c.Debug,
		// Modules zero value is fine — Noesis modules are registered by the
		// Aegis main() if desired, using the noesis Config fields (if any).
	}
}

// Load reads and parses an Aegis TOML config file.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	cfg := &Config{
		IRCv3: ncfg.IRCv3Config{
			EnableTags:    true,
			EnableBotMode: true,
		},
		Services: ncfg.ServicesConfig{
			Prefix: "!",
			Flood: ncfg.FloodConfig{
				MaxPerSecond: 5,
				MaxBurst:     10,
				CooldownSecs: 30,
			},
		},
	}

	if err := toml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("config validation: %w", err)
	}

	return cfg, nil
}

func (c *Config) validate() error {
	if c.Server.Name == "" {
		return fmt.Errorf("server.name is required")
	}
	if c.Server.Numeric < 0 || c.Server.Numeric > 4095 {
		return fmt.Errorf("server.numeric must be 0-4095")
	}
	if c.Uplink.Host == "" {
		return fmt.Errorf("uplink.host is required")
	}
	if c.Uplink.Port <= 0 || c.Uplink.Port > 65535 {
		return fmt.Errorf("uplink.port must be 1-65535")
	}
	if c.Uplink.Password == "" {
		return fmt.Errorf("uplink.password is required")
	}
	return nil
}

// --- Aegis module config types (moved from acid's config/config.go) ---

type MooConfig struct {
	Enabled       bool     `toml:"enabled"`
	Nick          string   `toml:"nick"`
	Ident         string   `toml:"ident"`
	Gecos         string   `toml:"gecos"`
	OperChannels  []string `toml:"oper_channels"`
	AdminChannels []string `toml:"admin_channels"`
	StaffChannels []string `toml:"staff_channels"`
	SpamChannels  []string `toml:"spam_channels"`
	FloodChannels []string `toml:"flood_channels"`
	SplitChannels []string `toml:"split_channels"`
	LogChannels   []string `toml:"log_channels"`
	KlineChannels []string `toml:"kline_channels"`
	Database      string   `toml:"database"`
}

type AntiIdleConfig struct {
	Enabled           bool     `toml:"enabled"`
	Channels          []string `toml:"channels"`
	IdleThresholdSecs int      `toml:"idle_threshold_secs"`
	KickThresholdSecs int      `toml:"kick_threshold_secs"`
	CheckIntervalSecs int      `toml:"check_interval_secs"`
}

type ChanLogConfig struct {
	Enabled  bool     `toml:"enabled"`
	LogDir   string   `toml:"log_dir"`
	Channels []string `toml:"channels"`
}

type DNSBLConfig struct {
	Enabled         bool        `toml:"enabled"`
	Zones           []DNSBLZone `toml:"zones"`
	WarnThreshold   int         `toml:"warn_threshold"`
	GlineThreshold  int         `toml:"gline_threshold"`
	GlineDuration   int         `toml:"gline_duration"`
	GlineReason     string      `toml:"gline_reason"`
	CacheTTLSecs    int         `toml:"cache_ttl_secs"`
	CacheDatabase   string      `toml:"cache_database"`
	AlertChannel    string      `toml:"alert_channel"`
}

type DNSBLZone struct {
	Zone        string `toml:"zone"`
	Weight      int    `toml:"weight"`
	Description string `toml:"description"`
	Mask        int    `toml:"mask"`
}

type MXBLConfig struct {
	Enabled            bool     `toml:"enabled"`
	BlacklistedDomains []string `toml:"blacklisted_domains"`
	AlertChannel       string   `toml:"alert_channel"`
}

type OSFloodConfig struct {
	Enabled      bool   `toml:"enabled"`
	Threshold    int    `toml:"threshold"`
	WindowSecs   int    `toml:"window_secs"`
	AlertChannel string `toml:"alert_channel"`
}

type ProxyScanConfig struct {
	Enabled        bool   `toml:"enabled"`
	ScanSOCKS4     bool   `toml:"scan_socks4"`
	ScanSOCKS5     bool   `toml:"scan_socks5"`
	ScanHTTP       bool   `toml:"scan_http"`
	SOCKS4Ports    []int  `toml:"socks4_ports"`
	SOCKS5Ports    []int  `toml:"socks5_ports"`
	HTTPPorts      []int  `toml:"http_ports"`
	TargetHost     string `toml:"target_host"`
	TargetPort     int    `toml:"target_port"`
	TimeoutSecs    int    `toml:"timeout_secs"`
	MaxConcurrent  int    `toml:"max_concurrent"`
	GlineDuration  int    `toml:"gline_duration"`
	GlineReason    string `toml:"gline_reason"`
	DroneBLEnabled bool   `toml:"dronebl_enabled"`
	DroneBLKey     string `toml:"dronebl_key"`
	CacheTTLSecs   int    `toml:"cache_ttl_secs"`
	CacheDatabase  string `toml:"cache_database"`
	AlertChannel   string `toml:"alert_channel"`
}

type TrackConfig struct {
	Enabled       bool   `toml:"enabled"`
	Channel       string `toml:"channel"`
	TrackNick     bool   `toml:"track_nick"`
	TrackJoin     bool   `toml:"track_join"`
	TrackPart     bool   `toml:"track_part"`
	TrackKick     bool   `toml:"track_kick"`
	TrackNew      bool   `toml:"track_new"`
	TrackQuit     bool   `toml:"track_quit"`
	TrackAuth     bool   `toml:"track_auth"`
	TrackChanmode bool   `toml:"track_chanmode"`
	TrackUmode    bool   `toml:"track_umode"`
	ShowBursts    bool   `toml:"show_bursts"`
}

type WatchConfig struct {
	Enabled      bool   `toml:"enabled"`
	AlertChannel string `toml:"alert_channel"`
	Database     string `toml:"database"`
}

type WebhooksConfig struct {
	Enabled        bool   `toml:"enabled"`
	ListenAddr     string `toml:"listen_addr"`
	GitLabSecret   string `toml:"gitlab_secret"`
	GrafanaSecret  string `toml:"grafana_secret"`
	CommitChannel  string `toml:"commit_channel"`
	GrafanaChannel string `toml:"grafana_channel"`
}

// TicketsConfig — support ticket system (Rizon moo tickets/ port).
type TicketsConfig struct {
	Enabled      bool   `toml:"enabled"`
	Nick         string `toml:"nick"`
	Ident        string `toml:"ident"`
	Gecos        string `toml:"gecos"`
	AlertChannel string `toml:"alert_channel"`
	Database     string `toml:"database"`
}

// VoteConfig — channel vote/polling service (Rizon moo vote/ port).
type VoteConfig struct {
	Enabled        bool `toml:"enabled"`
	DefaultMinutes int  `toml:"default_minutes"`
	MaxConcurrent  int  `toml:"max_concurrent"`
}

// WikiConfig — Wikipedia/MediaWiki lookup service (Rizon moo wiki/ port).
type WikiConfig struct {
	Enabled  bool   `toml:"enabled"`
	Nick     string `toml:"nick"`
	Ident    string `toml:"ident"`
	Gecos    string `toml:"gecos"`
	Endpoint string `toml:"endpoint"`
	SiteURL  string `toml:"site_url"`
}
