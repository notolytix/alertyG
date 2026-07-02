package config

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/BurntSushi/toml"
)

const envPrefix = "ALERTYG_"

type Config struct {
	Application Application      `toml:"application"`
	Routes      map[string]Route `toml:"routes"`
	Templates   Templates        `toml:"templates"`
}

type Application struct {
	Addr               string `toml:"addr"`
	LogLevel           string `toml:"log_level"`
	ResolvedTTLMinutes int    `toml:"resolved_ttl_minutes"`
	Logger             string `toml:"logger"`
	ProxyURL           string `toml:"proxy_url"`
	Timezone           string `toml:"timezone"`
}

type Route struct {
	WebhookURL string `toml:"webhook_url"`
}

type Templates struct {
	Header  string `toml:"header"`
	Message string `toml:"message"`
}

type Overrides struct {
	Addr     *string
	ProxyURL *string
	LogLevel *string
	Logger   *string
}

func Defaults() *Config {
	return &Config{
		Application: Application{
			Addr:               ":7313",
			LogLevel:           "info",
			ResolvedTTLMinutes: 30,
			Logger:             "text",
			ProxyURL:           "",
			Timezone:           "Europe/Sofia",
		},
		Routes:    map[string]Route{},
		Templates: Templates{},
	}
}

func Load(path string, flags Overrides) (*Config, error) {
	cfg := Defaults()
	if _, err := toml.DecodeFile(path, cfg); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("decode config %q: %w", path, err)
	}
	envOverrides().apply(cfg)
	flags.apply(cfg)

	if err := validate(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func validate(cfg *Config) error {
	if err := validateAddr(cfg.Application.Addr); err != nil {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Application.LogLevel)) {
	case "debug", "info", "warn", "warning", "error":
	default:
		return fmt.Errorf("invalid log_level %q: must be debug|info|warn|error", cfg.Application.LogLevel)
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Application.Logger)) {
	case "text", "json":
	default:
		return fmt.Errorf("invalid logger %q: must be text|json", cfg.Application.Logger)
	}
	if err := validateRoutes(cfg); err != nil {
		return err
	}
	if cfg.Application.ProxyURL == "" {
		return nil
	}
	u, err := url.ParseRequestURI(cfg.Application.ProxyURL)
	if err != nil {
		return fmt.Errorf("invalid proxy_url %q: %w", cfg.Application.ProxyURL, err)
	}
	if u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("invalid proxy_url %q: must include scheme and host", cfg.Application.ProxyURL)
	}
	return nil
}

func validateRoutes(cfg *Config) error {
	for name, r := range cfg.Routes {
		u, err := url.ParseRequestURI(r.WebhookURL)
		if err != nil {
			return fmt.Errorf("route %q: invalid webhook_url %q: %w", name, r.WebhookURL, err)
		}
		if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("route %q: webhook_url %q must be an http(s) URL with a host", name, r.WebhookURL)
		}
	}
	if len(cfg.Routes) > 0 && strings.TrimSpace(cfg.Templates.Message) == "" {
		return errors.New("templates.message must not be empty when routes are configured")
	}
	return nil
}

func validateAddr(addr string) error {
	if strings.TrimSpace(addr) == "" {
		return errors.New("addr must not be empty")
	}
	if _, port, err := net.SplitHostPort(addr); err != nil || port == "" {
		return fmt.Errorf("invalid addr %q: must be in host:port form", addr)
	}
	return nil
}

func (o Overrides) apply(cfg *Config) {
	if o.Addr != nil {
		cfg.Application.Addr = *o.Addr
	}
	if o.ProxyURL != nil {
		cfg.Application.ProxyURL = *o.ProxyURL
	}
	if o.LogLevel != nil {
		cfg.Application.LogLevel = *o.LogLevel
	}
	if o.Logger != nil {
		cfg.Application.Logger = *o.Logger
	}
}

func envOverrides() Overrides {
	var o Overrides
	if v, ok := os.LookupEnv(envPrefix + "ADDR"); ok {
		o.Addr = &v
	}
	if v, ok := os.LookupEnv(envPrefix + "PROXY_URL"); ok {
		o.ProxyURL = &v
	}
	if v, ok := os.LookupEnv(envPrefix + "LOG_LEVEL"); ok {
		o.LogLevel = &v
	}
	if v, ok := os.LookupEnv(envPrefix + "LOGGER"); ok {
		o.Logger = &v
	}
	return o
}

func OverridesFromFlags(fs *flag.FlagSet) Overrides {
	var o Overrides
	fs.Visit(func(f *flag.Flag) {
		getter, ok := f.Value.(flag.Getter)
		if !ok {
			return
		}
		switch f.Name {
		case "addr":
			if v, ok := getter.Get().(string); ok {
				o.Addr = &v
			}
		case "proxy_url":
			if v, ok := getter.Get().(string); ok {
				o.ProxyURL = &v
			}
		case "log_level":
			if v, ok := getter.Get().(string); ok {
				o.LogLevel = &v
			}
		case "logger":
			if v, ok := getter.Get().(string); ok {
				o.Logger = &v
			}
		}
	})
	return o
}
