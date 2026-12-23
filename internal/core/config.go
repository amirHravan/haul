package core

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/dustin/go-humanize"
)

type Network struct {
	ProxyEnv       string `toml:"proxy_env"`
	Origin         string
	Headers        map[string]string `toml:"header_env"`
	ConnectTimeout time.Duration     `toml:"connect_timeout"`
	Timeout        time.Duration
}

type Config struct {
	Network   Network
	Downloads struct {
		Budget      int  `toml:"connection_budget"`
		PerHost     int  `toml:"connections_per_host"`
		Adaptive    bool `toml:"adaptive_connections"`
		Directory   string
		Max         int    `toml:"max_concurrent"`
		Connections int    `toml:"connections_per_download"`
		Split       string `toml:"min_split_size"`
		Limit       string `toml:"speed_limit"`
	}
	Retry struct {
		Attempts int           `toml:"max_attempts"`
		Initial  time.Duration `toml:"initial_delay"`
		Max      time.Duration `toml:"max_delay"`
	}
	Playlists struct {
		Parallel int `toml:"default_parallel"`
	}
	UI struct {
		Theme                 string
		Layout                string
		ReducedMotion         bool          `toml:"reduced_motion"`
		TransparentBackground bool          `toml:"transparent_background"`
		Refresh               time.Duration `toml:"refresh_interval"`
		Graph                 bool          `toml:"show_graph"`
		Pieces                bool          `toml:"show_pieces"`
		ASCII                 bool
		Mouse                 bool
	}
	Desktop struct {
		Tray, Notifications, Files, Failures, Summaries bool
		Disk                                            bool   `toml:"disk_alerts"`
		Action                                          bool   `toml:"action_alerts"`
		Quiet                                           string `toml:"quiet_hours"`
		GroupThreshold                                  int    `toml:"group_threshold"`
	}
	Keybindings map[string]string
}

func Dir(kind string) string {
	root := os.Getenv("XDG_" + kind + "_HOME")
	home, _ := os.UserHomeDir()
	if root == "" {
		root = filepath.Join(home, map[string]string{"DATA": ".local/share", "CONFIG": ".config", "STATE": ".local/state"}[kind])
	}
	if kind == "RUNTIME" {
		root = os.Getenv("XDG_RUNTIME_DIR")
		if root == "" {
			return filepath.Join(Dir("STATE"), "run")
		}
	}
	return filepath.Join(root, "haul")
}
func Socket() string     { return filepath.Join(Dir("RUNTIME"), "daemon.sock") }
func ConfigFile() string { return filepath.Join(Dir("CONFIG"), "config.toml") }
func Load() (Config, error) {
	var c Config
	c.Network.ConnectTimeout = 10 * time.Second
	c.Network.Timeout = 60 * time.Second
	d := &c.Downloads
	d.Directory = "~/Downloads"
	d.Max = 3
	d.Connections = 8
	d.Split = "8MiB"
	d.Limit = "0"
	c.Retry.Attempts = 5
	c.Retry.Initial = 2 * time.Second
	c.Retry.Max = 2 * time.Minute
	c.Playlists.Parallel = 1
	c.UI.Layout = "compact"
	c.UI.Theme = "dark"
	c.UI.TransparentBackground = true
	c.UI.Refresh = 500 * time.Millisecond
	c.UI.Graph = true
	c.UI.Pieces = true
	c.Desktop.Tray = true
	c.Desktop.Notifications = true
	c.Desktop.Files, c.Desktop.Failures, c.Desktop.Summaries = true, true, true
	c.Desktop.GroupThreshold = 5
	meta, e := toml.DecodeFile(ConfigFile(), &c)
	if e != nil && !os.IsNotExist(e) {
		return c, e
	}
	if unknown := meta.Undecoded(); len(unknown) > 0 {
		return c, fmt.Errorf("unknown configuration key %s", unknown[0])
	}
	if s, err := ParseSchedule(c.Desktop.Quiet); err != nil || !s.At.IsZero() || c.Desktop.GroupThreshold < 1 {
		return c, fmt.Errorf("invalid quiet hours or group threshold")
	}
	if c.Network.Timeout < time.Second || c.Network.ConnectTimeout < time.Second {
		return c, fmt.Errorf("network timeouts must be at least one second")
	}
	if c.UI.Layout != "compact" && c.UI.Layout != "spacious" {
		return c, fmt.Errorf("layout must be compact or spacious")
	}
	d.Directory = Expand(d.Directory)
	if !filepath.IsAbs(d.Directory) || d.Max < 1 || d.Max > 128 || d.Connections < 1 || d.Connections > 16 || c.Playlists.Parallel < 1 || c.UI.Refresh < 100*time.Millisecond || c.UI.Refresh > 5*time.Second || c.Retry.Initial <= 0 || c.Retry.Attempts < 0 || c.Retry.Max < c.Retry.Initial {
		return c, fmt.Errorf("invalid directory, concurrency, retry or refresh settings in %s", ConfigFile())
	}
	if d.Budget == 0 {
		d.Budget = d.Max * d.Connections
	}
	if d.PerHost == 0 {
		d.PerHost = d.Budget
	}
	if d.PerHost < 1 || d.Budget < 1 {
		return c, fmt.Errorf("connection limits must be positive")
	}
	split, e := humanize.ParseBytes(d.Split)
	if e != nil || split < 1<<20 || split > 1<<30 {
		return c, fmt.Errorf("min_split_size must be 1 MiB to 1 GiB")
	}
	limit, e := ParseRate(d.Limit)
	if e != nil {
		return c, fmt.Errorf("invalid speed_limit")
	}
	d.Split = fmt.Sprint(split)
	d.Limit = fmt.Sprint(limit)
	return c, nil
}
