package config

import (
	"flag"
	"os"
	"path/filepath"
	"testing"
)

func writeConfig(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}
	return path
}

func assertEqual[T comparable](t *testing.T, name string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %v, want %v", name, got, want)
	}
}

func TestLoadConfig(t *testing.T) {
	const sample = `
[application]
addr = "0.0.0.0:7313"
log_level = "debug"
resolved_ttl_minutes = 30
logger = "json"

[routes]
[routes.devops]
webhook_url = "https://example.com/devops"
[routes.monitoring]
webhook_url = "https://example.com/monitoring"

[templates]
header = "H"
message = "M"
`

	cfg, err := Load(writeConfig(t, sample), Overrides{})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	assertEqual(t, "Application.Addr", cfg.Application.Addr, "0.0.0.0:7313")
	assertEqual(t, "Application.LogLevel", cfg.Application.LogLevel, "debug")
	assertEqual(t, "Application.ResolvedTTLMinutes", cfg.Application.ResolvedTTLMinutes, 30)
	assertEqual(t, "Application.Logger", cfg.Application.Logger, "json")

	assertEqual(t, "len(Routes)", len(cfg.Routes), 2)
	assertEqual(t, "Routes[devops].WebhookURL", cfg.Routes["devops"].WebhookURL, "https://example.com/devops")
	assertEqual(t, "Routes[monitoring].WebhookURL", cfg.Routes["monitoring"].WebhookURL, "https://example.com/monitoring")

	assertEqual(t, "Templates.Header", cfg.Templates.Header, "H")
	assertEqual(t, "Templates.Message", cfg.Templates.Message, "M")
}

func TestLoadInvalidTOML(t *testing.T) {
	path := writeConfig(t, "this is = not = valid")
	if _, err := Load(path, Overrides{}); err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestLoad_RouteValidation(t *testing.T) {
	tests := []struct {
		name    string
		route   string
		wantErr bool
	}{
		{"valid https", `webhook_url = "https://chat.googleapis.com/v1/spaces/x/messages"`, false},
		{"valid http", `webhook_url = "http://relay.internal:8080/hook"`, false},
		{"empty", `webhook_url = ""`, true},
		{"missing scheme", `webhook_url = "chat.googleapis.com/v1"`, true},
		{"unsupported scheme", `webhook_url = "ftp://example.com/hook"`, true},
		{"scheme only", `webhook_url = "https://"`, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sample := "[routes]\n[routes.devops]\n" + tc.route + "\n\n[templates]\nmessage = \"{}\"\n"
			_, err := Load(writeConfig(t, sample), Overrides{})
			if tc.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("Load returned error: %v", err)
			}
		})
	}
}

func TestLoad_RoutesRequireMessageTemplate(t *testing.T) {
	sample := "[routes]\n[routes.devops]\nwebhook_url = \"https://example.com/hook\"\n"
	if _, err := Load(writeConfig(t, sample), Overrides{}); err == nil {
		t.Fatal("expected error for missing templates.message, got nil")
	}
}

func TestLoad_InvalidLogLevel(t *testing.T) {
	sample := "[application]\nlog_level = \"verbose\"\n"
	if _, err := Load(writeConfig(t, sample), Overrides{}); err == nil {
		t.Fatal("expected error for invalid log_level, got nil")
	}
}

func TestLoad_InvalidLogger(t *testing.T) {
	sample := "[application]\nlogger = \"xml\"\n"
	if _, err := Load(writeConfig(t, sample), Overrides{}); err == nil {
		t.Fatal("expected error for invalid logger, got nil")
	}
}

func TestLoad_NoRoutesAllowsEmptyMessageTemplate(t *testing.T) {
	if _, err := Load(writeConfig(t, precedenceSample), Overrides{}); err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
}

const precedenceSample = `
[application]
addr = "127.0.0.1:1000"
proxy_url = "http://file-proxy:8080"
`

func TestLoadPrecedence_FileOnly(t *testing.T) {
	cfg, err := Load(writeConfig(t, precedenceSample), Overrides{})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	assertEqual(t, "Addr", cfg.Application.Addr, "127.0.0.1:1000")
	assertEqual(t, "ProxyURL", cfg.Application.ProxyURL, "http://file-proxy:8080")
}

func TestLoadPrecedence_EnvOverridesFile(t *testing.T) {
	t.Setenv("ALERTYG_ADDR", "0.0.0.0:2000")
	t.Setenv("ALERTYG_PROXY_URL", "http://env-proxy:8080")

	cfg, err := Load(writeConfig(t, precedenceSample), Overrides{})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	assertEqual(t, "Addr", cfg.Application.Addr, "0.0.0.0:2000")
	assertEqual(t, "ProxyURL", cfg.Application.ProxyURL, "http://env-proxy:8080")
}

func TestLoadPrecedence_FlagsOverrideEnvAndFile(t *testing.T) {
	t.Setenv("ALERTYG_ADDR", "0.0.0.0:2000")
	t.Setenv("ALERTYG_PROXY_URL", "http://env-proxy:8080")

	addr := "0.0.0.0:3000"
	proxy := "http://flag-proxy:8080"
	cfg, err := Load(writeConfig(t, precedenceSample), Overrides{
		Addr:     &addr,
		ProxyURL: &proxy,
	})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	assertEqual(t, "Addr", cfg.Application.Addr, "0.0.0.0:3000")
	assertEqual(t, "ProxyURL", cfg.Application.ProxyURL, "http://flag-proxy:8080")
}

func TestLoadPrecedence_InvalidEnvAddr(t *testing.T) {
	t.Setenv("ALERTYG_ADDR", "not-an-addr")

	if _, err := Load(writeConfig(t, precedenceSample), Overrides{}); err == nil {
		t.Fatal("expected error for invalid ALERTYG_ADDR, got nil")
	}
}

func TestLoadPrecedence_EnvOverridesLogging(t *testing.T) {
	t.Setenv("ALERTYG_LOG_LEVEL", "error")
	t.Setenv("ALERTYG_LOGGER", "json")

	cfg, err := Load(writeConfig(t, precedenceSample), Overrides{})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	assertEqual(t, "LogLevel", cfg.Application.LogLevel, "error")
	assertEqual(t, "Logger", cfg.Application.Logger, "json")
}

func TestLoad_MissingFileUsesDefaults(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist.toml")

	cfg, err := Load(missing, Overrides{})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	defaults := Defaults()
	assertEqual(t, "Addr", cfg.Application.Addr, defaults.Application.Addr)
	assertEqual(t, "LogLevel", cfg.Application.LogLevel, defaults.Application.LogLevel)
	assertEqual(t, "ResolvedTTLMinutes", cfg.Application.ResolvedTTLMinutes, defaults.Application.ResolvedTTLMinutes)
	assertEqual(t, "Logger", cfg.Application.Logger, defaults.Application.Logger)
	assertEqual(t, "ProxyURL", cfg.Application.ProxyURL, defaults.Application.ProxyURL)
}

func TestLoad_MissingFileWithFlagsAndEnv(t *testing.T) {
	t.Setenv("ALERTYG_PROXY_URL", "http://env-proxy:8080")

	addr := "0.0.0.0:9999"
	missing := filepath.Join(t.TempDir(), "does-not-exist.toml")

	cfg, err := Load(missing, Overrides{Addr: &addr})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	assertEqual(t, "Addr (from flag)", cfg.Application.Addr, "0.0.0.0:9999")
	assertEqual(t, "ProxyURL (from env)", cfg.Application.ProxyURL, "http://env-proxy:8080")
	assertEqual(t, "LogLevel (from defaults)", cfg.Application.LogLevel, Defaults().Application.LogLevel)
}

func TestLoad_PartialFileKeepsDefaults(t *testing.T) {
	const partial = `
[application]
addr = "127.0.0.1:1234"
`
	cfg, err := Load(writeConfig(t, partial), Overrides{})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	assertEqual(t, "Addr (from file)", cfg.Application.Addr, "127.0.0.1:1234")
	assertEqual(t, "LogLevel (from defaults)", cfg.Application.LogLevel, Defaults().Application.LogLevel)
	assertEqual(t, "ResolvedTTLMinutes (from defaults)", cfg.Application.ResolvedTTLMinutes, Defaults().Application.ResolvedTTLMinutes)
	assertEqual(t, "Logger (from defaults)", cfg.Application.Logger, Defaults().Application.Logger)
}

func TestOverridesFromFlags(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.String("addr", "", "")
	fs.String("proxy_url", "", "")

	if err := fs.Parse([]string{"-addr=0.0.0.0:4000"}); err != nil {
		t.Fatalf("parse: %v", err)
	}

	o := OverridesFromFlags(fs)
	if o.Addr == nil || *o.Addr != "0.0.0.0:4000" {
		t.Errorf("Addr override = %v, want 0.0.0.0:4000", o.Addr)
	}
	if o.ProxyURL != nil {
		t.Errorf("ProxyURL override = %v, want nil (flag not set)", *o.ProxyURL)
	}
}

func TestLoad_InvalidProxyURL(t *testing.T) {
	tests := []struct {
		name  string
		proxy string
	}{
		{"no scheme or host", "file-proxy"},
		{"missing host", "http://"},
		{"missing scheme", "//host:8080"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			contents := "[application]\nproxy_url = \"" + tc.proxy + "\"\n"
			if _, err := Load(writeConfig(t, contents), Overrides{}); err == nil {
				t.Fatalf("expected error for proxy_url %q", tc.proxy)
			}
		})
	}
}

func TestValidate_EmptyAddrRejected(t *testing.T) {
	empty := ""
	if _, err := Load(writeConfig(t, ""), Overrides{Addr: &empty}); err == nil {
		t.Fatal("expected error for empty addr, got nil")
	}
}

func TestOverridesFromFlags_AllFields(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.String("addr", "", "")
	fs.String("proxy_url", "", "")
	fs.String("log_level", "", "")
	fs.String("logger", "", "")

	args := []string{
		"-addr=0.0.0.0:5000",
		"-proxy_url=http://p:8080",
		"-log_level=debug",
		"-logger=json",
	}
	if err := fs.Parse(args); err != nil {
		t.Fatalf("parse: %v", err)
	}

	o := OverridesFromFlags(fs)
	if o.Addr == nil || *o.Addr != "0.0.0.0:5000" {
		t.Errorf("Addr = %v, want 0.0.0.0:5000", o.Addr)
	}
	if o.ProxyURL == nil || *o.ProxyURL != "http://p:8080" {
		t.Errorf("ProxyURL = %v, want http://p:8080", o.ProxyURL)
	}
	if o.LogLevel == nil || *o.LogLevel != "debug" {
		t.Errorf("LogLevel = %v, want debug", o.LogLevel)
	}
	if o.Logger == nil || *o.Logger != "json" {
		t.Errorf("Logger = %v, want json", o.Logger)
	}
}

type nonGetterValue string

func (v *nonGetterValue) String() string     { return string(*v) }
func (v *nonGetterValue) Set(s string) error { *v = nonGetterValue(s); return nil }

func TestOverridesFromFlags_NonGetterValueIgnored(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	var v nonGetterValue
	fs.Var(&v, "addr", "")

	if err := fs.Parse([]string{"-addr=0.0.0.0:6000"}); err != nil {
		t.Fatalf("parse: %v", err)
	}

	o := OverridesFromFlags(fs)
	if o.Addr != nil {
		t.Errorf("Addr override = %v, want nil for non-Getter flag value", *o.Addr)
	}
}
