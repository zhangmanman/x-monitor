package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// Default values applied when the config file omits a field.
const (
	DefaultIntervalSeconds = 1800
	DefaultMaxTextLen      = 600
	DefaultPushIntervalMS  = 4000
	DefaultBaseURL         = "https://api.fxtwitter.com"
	DefaultMaxPages        = 3
)

// SourceConfig controls where tweets are fetched from.
type SourceConfig struct {
	BaseURL  string `toml:"base_url"`
	MaxPages int    `toml:"max_pages"`
}

// Feed is one monitored X account.
type Feed struct {
	ScreenName      string `toml:"screen_name"`
	Name            string `toml:"name"`
	IncludeRetweets bool   `toml:"include_retweets"`
	IncludeReplies  bool   `toml:"include_replies"`
}

// NotifyConfig holds the configured delivery channels. An empty string means
// that channel is disabled.
type NotifyConfig struct {
	WecomWebhook   string `toml:"wecom_webhook"`
	FeishuWebhook  string `toml:"feishu_webhook"`
	GenericWebhook string `toml:"generic_webhook"`
}

// Config is the root configuration.
type Config struct {
	IntervalSeconds int          `toml:"interval_seconds"`
	MaxTextLen      int          `toml:"max_text_len"`
	PushIntervalMS  int          `toml:"push_interval_ms"`
	Source          SourceConfig `toml:"source"`
	Feeds           []Feed       `toml:"feeds"`
	Notify          NotifyConfig `toml:"notify"`
}

// Default returns a config with every default applied.
func Default() *Config {
	return &Config{
		IntervalSeconds: DefaultIntervalSeconds,
		MaxTextLen:      DefaultMaxTextLen,
		PushIntervalMS:  DefaultPushIntervalMS,
		Source: SourceConfig{
			BaseURL:  DefaultBaseURL,
			MaxPages: DefaultMaxPages,
		},
	}
}

// Dir returns the directory holding the config file, honouring XDG_CONFIG_HOME.
func Dir() string {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "x-monitor")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", ".x-monitor")
	}
	return filepath.Join(home, ".config", "x-monitor")
}

// Path returns the full path of the config file.
func Path() string { return filepath.Join(Dir(), "config.toml") }

// Load reads the config at path, layering it over Default(). A missing file is
// not an error: it yields Default(), so callers can use Validate to decide
// whether the result is usable.
func Load(path string) (*Config, error) {
	cfg := Default()
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if _, err := toml.DecodeFile(path, cfg); err != nil {
		return nil, err
	}
	cfg.normalize()
	return cfg, nil
}

// normalize fixes up hand-edited values so they match what the API returns:
// screen names are lower-case and carry no leading "@".
func (c *Config) normalize() {
	for i := range c.Feeds {
		c.Feeds[i].ScreenName = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(c.Feeds[i].ScreenName), "@")))
	}
}

// Save writes the config atomically.
func (c *Config) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.toml")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if err := toml.NewEncoder(tmp).Encode(c); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// Validate reports whether the config has enough to run.
func (c *Config) Validate() error {
	if len(c.Feeds) == 0 {
		return errors.New("no monitored accounts (use: x-monitor add <screen_name>)")
	}
	if !c.Notify.Configured() {
		return errors.New("no notify channel (use: x-monitor webhook wecom|feishu|generic <url>)")
	}
	return nil
}

// Configured reports whether at least one delivery channel is set.
func (n NotifyConfig) Configured() bool {
	return n.WecomWebhook != "" || n.FeishuWebhook != "" || n.GenericWebhook != ""
}

// HasFeed reports whether name is already monitored (case-insensitive).
func (c *Config) HasFeed(name string) bool {
	for _, f := range c.Feeds {
		if strings.EqualFold(f.ScreenName, name) {
			return true
		}
	}
	return false
}

// AddFeed adds f, or updates it when the account is already monitored. The
// screen name is normalised to lower case.
func (c *Config) AddFeed(f Feed) error {
	f.ScreenName = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(f.ScreenName), "@")))
	if f.ScreenName == "" {
		return errors.New("screen_name must not be empty")
	}
	for i := range c.Feeds {
		if strings.EqualFold(c.Feeds[i].ScreenName, f.ScreenName) {
			c.Feeds[i] = f
			return nil
		}
	}
	c.Feeds = append(c.Feeds, f)
	return nil
}

// RemoveFeed deletes name and reports whether it existed.
func (c *Config) RemoveFeed(name string) bool {
	name = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), "@")))
	for i := range c.Feeds {
		if c.Feeds[i].ScreenName == name {
			c.Feeds = append(c.Feeds[:i], c.Feeds[i+1:]...)
			return true
		}
	}
	return false
}

// SetWebhook assigns url to the named channel.
func (c *Config) SetWebhook(kind, url string) error {
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return fmt.Errorf("webhook url must start with http:// or https://, got %q", url)
	}
	switch kind {
	case "wecom":
		c.Notify.WecomWebhook = url
	case "feishu":
		c.Notify.FeishuWebhook = url
	case "generic":
		c.Notify.GenericWebhook = url
	default:
		return fmt.Errorf("unknown channel %q (want wecom, feishu or generic)", kind)
	}
	return nil
}
