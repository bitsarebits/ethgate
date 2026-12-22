package config_test

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bitsarebits/ethgate/internal/config"
)

func TestLoadWithEnv_PrecedenceAndDefaults(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		yamlContent *string
		env         map[string]string
		want        config.Config
	}{
		"Env-only mode applies built-in defaults": {
			yamlContent: nil,
			env: map[string]string{
				"ETHGATE_UPSTREAM_URL": "https://sepolia.example.com/v2/key",
			},
			want: config.Config{
				Server: config.ServerConfig{
					ListenAddr:      config.DefaultServerListenAddr,
					ShutdownTimeout: config.DefaultServerShutdownTimeout,
					LogLevel:        config.DefaultServerLogLevel,
				},
				Proxy: config.ProxyConfig{
					MaxBodyBytes: config.DefaultProxyMaxBodyBytes,
				},
				Upstream: config.UpstreamConfig{
					URL:              "https://sepolia.example.com/v2/key",
					Name:             "",
					Timeout:          config.DefaultUpstreamTimeout,
					MaxResponseBytes: config.DefaultUpstreamMaxResponseBytes,
				},
			},
		},
		"Empty YAML file falls back to defaults and env": {
			yamlContent: new(""),
			env: map[string]string{
				"ETHGATE_UPSTREAM_URL": "https://sepolia.example.com",
			},
			want: config.Config{
				Server: config.ServerConfig{
					ListenAddr:      config.DefaultServerListenAddr,
					ShutdownTimeout: config.DefaultServerShutdownTimeout,
					LogLevel:        config.DefaultServerLogLevel,
				},
				Proxy: config.ProxyConfig{
					MaxBodyBytes: config.DefaultProxyMaxBodyBytes,
				},
				Upstream: config.UpstreamConfig{
					URL:              "https://sepolia.example.com",
					Name:             "",
					Timeout:          config.DefaultUpstreamTimeout,
					MaxResponseBytes: config.DefaultUpstreamMaxResponseBytes,
				},
			},
		},
		"Comment-only YAML file falls back to defaults and env": {
			yamlContent: new("# ethgate config\n# intentionally blank\n"),
			env: map[string]string{
				"ETHGATE_UPSTREAM_URL": "https://sepolia.example.com",
			},
			want: config.Config{
				Server: config.ServerConfig{
					ListenAddr:      config.DefaultServerListenAddr,
					ShutdownTimeout: config.DefaultServerShutdownTimeout,
					LogLevel:        config.DefaultServerLogLevel,
				},
				Proxy: config.ProxyConfig{
					MaxBodyBytes: config.DefaultProxyMaxBodyBytes,
				},
				Upstream: config.UpstreamConfig{
					URL:              "https://sepolia.example.com",
					Name:             "",
					Timeout:          config.DefaultUpstreamTimeout,
					MaxResponseBytes: config.DefaultUpstreamMaxResponseBytes,
				},
			},
		},
		"Partial YAML preserves omitted defaults": {
			yamlContent: new(`
server:
  listen_addr: "127.0.0.1:9090"
upstream:
  url: "http://127.0.0.1:8545"
`),
			env: nil,
			want: config.Config{
				Server: config.ServerConfig{
					ListenAddr:      "127.0.0.1:9090",
					ShutdownTimeout: config.DefaultServerShutdownTimeout,
					LogLevel:        config.DefaultServerLogLevel,
				},
				Proxy: config.ProxyConfig{
					MaxBodyBytes: config.DefaultProxyMaxBodyBytes,
				},
				Upstream: config.UpstreamConfig{
					URL:              "http://127.0.0.1:8545",
					Name:             "",
					Timeout:          config.DefaultUpstreamTimeout,
					MaxResponseBytes: config.DefaultUpstreamMaxResponseBytes,
				},
			},
		},
		"Full YAML overrides all defaults": {
			yamlContent: new(`
server:
  listen_addr: "[::1]:8545"
  shutdown_timeout: 25s
  log_level: "WARN"
proxy:
  max_body_bytes: 2048
upstream:
  url: "https://mainnet.example.com/rpc"
  name: "mainnet-primary"
  timeout: 15s
  max_response_bytes: 4096
`),
			env: nil,
			want: config.Config{
				Server: config.ServerConfig{
					ListenAddr:      "[::1]:8545",
					ShutdownTimeout: 25 * time.Second,
					LogLevel:        "WARN",
				},
				Proxy: config.ProxyConfig{
					MaxBodyBytes: 2048,
				},
				Upstream: config.UpstreamConfig{
					URL:              "https://mainnet.example.com/rpc",
					Name:             "mainnet-primary",
					Timeout:          15 * time.Second,
					MaxResponseBytes: 4096,
				},
			},
		},
		"Environment variables override every YAML field": {
			yamlContent: new(`
server:
  listen_addr: "127.0.0.1:9090"
  shutdown_timeout: 25s
  log_level: "warn"
proxy:
  max_body_bytes: 2048
upstream:
  url: "https://yaml.example.com"
  name: "yaml-node"
  timeout: 15s
  max_response_bytes: 4096
`),
			env: map[string]string{
				"ETHGATE_SERVER_LISTEN_ADDR":          ":7070",
				"ETHGATE_SERVER_SHUTDOWN_TIMEOUT":     "3s",
				"ETHGATE_SERVER_LOG_LEVEL":            "debug",
				"ETHGATE_PROXY_MAX_BODY_BYTES":        "512",
				"ETHGATE_UPSTREAM_URL":                "https://env.example.com/v2/key",
				"ETHGATE_UPSTREAM_NAME":               "env-node",
				"ETHGATE_UPSTREAM_TIMEOUT":            "500ms",
				"ETHGATE_UPSTREAM_MAX_RESPONSE_BYTES": "8192",
			},
			want: config.Config{
				Server: config.ServerConfig{
					ListenAddr:      ":7070",
					ShutdownTimeout: 3 * time.Second,
					LogLevel:        "debug",
				},
				Proxy: config.ProxyConfig{
					MaxBodyBytes: 512,
				},
				Upstream: config.UpstreamConfig{
					URL:              "https://env.example.com/v2/key",
					Name:             "env-node",
					Timeout:          500 * time.Millisecond,
					MaxResponseBytes: 8192,
				},
			},
		},
		"Empty ETHGATE_UPSTREAM_NAME clears YAML name": {
			yamlContent: new(`
upstream:
  url: "https://yaml.example.com"
  name: "yaml-node"
`),
			env: map[string]string{
				"ETHGATE_UPSTREAM_NAME": "",
			},
			want: config.Config{
				Server: config.ServerConfig{
					ListenAddr:      config.DefaultServerListenAddr,
					ShutdownTimeout: config.DefaultServerShutdownTimeout,
					LogLevel:        config.DefaultServerLogLevel,
				},
				Proxy: config.ProxyConfig{
					MaxBodyBytes: config.DefaultProxyMaxBodyBytes,
				},
				Upstream: config.UpstreamConfig{
					URL:              "https://yaml.example.com",
					Name:             "",
					Timeout:          config.DefaultUpstreamTimeout,
					MaxResponseBytes: config.DefaultUpstreamMaxResponseBytes,
				},
			},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var path string
			if tc.yamlContent != nil {
				path = writeTempYAML(t, *tc.yamlContent)
			}

			got, err := config.LoadWithEnv(path, envLookup(tc.env))
			if err != nil {
				t.Fatalf("LoadWithEnv() unexpected error: %v", err)
			}
			if got == nil {
				t.Fatal("LoadWithEnv() returned nil config with nil error")
			}
			if *got != tc.want {
				t.Fatalf("LoadWithEnv() =\n%+v\nwant:\n%+v", *got, tc.want)
			}
		})
	}
}

func TestLoadWithEnv_FileAndYAMLErrors(t *testing.T) {
	t.Parallel()

	t.Run("Missing explicit config file fails fast", func(t *testing.T) {
		t.Parallel()
		missingPath := filepath.Join(t.TempDir(), "does-not-exist.yaml")
		cfg, err := config.LoadWithEnv(missingPath, envLookup(map[string]string{
			"ETHGATE_UPSTREAM_URL": "https://sepolia.example.com",
		}))
		if cfg != nil || err == nil {
			t.Fatalf("LoadWithEnv(missing) = (%v, %v), want (nil, non-nil error)", cfg, err)
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("error %v does not wrap os.ErrNotExist", err)
		}
	})

	badYAMLTests := map[string]string{
		"Malformed YAML syntax": `
upstream:
  url: [unclosed
`,
		"Unknown top-level key rejected by KnownFields": `
unknown_section:
  foo: bar
upstream:
  url: "https://sepolia.example.com"
`,
		"Misspelled nested key rejected by KnownFields": `
proxy:
  max_body_byte: 1024
upstream:
  url: "https://sepolia.example.com"
`,
		"Invalid YAML duration": `
upstream:
  url: "https://sepolia.example.com"
  timeout: "not-a-duration"
`,
		"Second YAML document rejected": `
upstream:
  url: "https://node1.example.com"
---
upstream:
  url: "https://node2.example.com"
`,
		"Trailing syntax error after first document rejected": `
upstream:
  url: "https://node1.example.com"
---
: invalid: [yaml
`,
	}

	for name, content := range badYAMLTests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := writeTempYAML(t, content)
			cfg, err := config.LoadWithEnv(path, envLookup(nil))
			if cfg != nil || err == nil {
				t.Fatalf("LoadWithEnv(bad yaml) = (%v, %v), want (nil, non-nil error)", cfg, err)
			}
		})
	}
}

func TestLoadWithEnv_EnvParseErrors(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		envKey string
		envVal string
	}{
		"Empty shutdown timeout": {
			envKey: "ETHGATE_SERVER_SHUTDOWN_TIMEOUT",
			envVal: "",
		},
		"Shutdown timeout missing unit": {
			envKey: "ETHGATE_SERVER_SHUTDOWN_TIMEOUT",
			envVal: "10",
		},
		"Non-numeric max body bytes": {
			envKey: "ETHGATE_PROXY_MAX_BODY_BYTES",
			envVal: "1MiB",
		},
		"Empty max body bytes": {
			envKey: "ETHGATE_PROXY_MAX_BODY_BYTES",
			envVal: "",
		},
		"Invalid upstream timeout": {
			envKey: "ETHGATE_UPSTREAM_TIMEOUT",
			envVal: "fast",
		},
		"Non-numeric max response bytes": {
			envKey: "ETHGATE_UPSTREAM_MAX_RESPONSE_BYTES",
			envVal: "ten",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := map[string]string{
				"ETHGATE_UPSTREAM_URL": "https://sepolia.example.com",
				tc.envKey:              tc.envVal,
			}

			cfg, err := config.LoadWithEnv("", envLookup(env))
			if cfg != nil || err == nil {
				t.Fatalf("LoadWithEnv(%s=%q) = (%v, %v), want (nil, non-nil error)", tc.envKey, tc.envVal, cfg, err)
			}
			if !strings.Contains(err.Error(), tc.envKey) {
				t.Fatalf("error %q does not identify env var %q", err.Error(), tc.envKey)
			}
		})
	}
}

func TestLoadWithEnv_ExampleConfig(t *testing.T) {
	t.Parallel()

	examplePath := filepath.Join("..", "..", "configs", "ethgate.example.yaml")
	cfg, err := config.LoadWithEnv(examplePath, envLookup(nil))
	if err != nil {
		t.Fatalf("LoadWithEnv(%q) unexpected error: %v", examplePath, err)
	}
	if cfg.Server.ListenAddr != ":8080" {
		t.Fatalf("Server.ListenAddr = %q, want %q", cfg.Server.ListenAddr, ":8080")
	}
	if cfg.Upstream.Name != "sepolia-primary" {
		t.Fatalf("Upstream.Name = %q, want %q", cfg.Upstream.Name, "sepolia-primary")
	}
}

func TestLoad_UsesProcessEnv(t *testing.T) {
	t.Setenv("ETHGATE_UPSTREAM_URL", "https://process-env.example.com")
	t.Setenv("ETHGATE_SERVER_LOG_LEVEL", "debug")

	cfg, err := config.Load("")
	if err != nil {
		t.Fatalf("Load(\"\") unexpected error: %v", err)
	}
	if cfg.Upstream.URL != "https://process-env.example.com" {
		t.Fatalf("Upstream.URL = %q, want %q", cfg.Upstream.URL, "https://process-env.example.com")
	}
	if cfg.Server.LogLevel != "debug" {
		t.Fatalf("Server.LogLevel = %q, want %q", cfg.Server.LogLevel, "debug")
	}
}

func TestConfig_Validate(t *testing.T) {
	t.Parallel()

	validTests := map[string]func(*config.Config){
		"Default valid config": func(_ *config.Config) {},
		"Minimum port 1": func(c *config.Config) {
			c.Server.ListenAddr = ":1"
		},
		"Maximum port 65535": func(c *config.Config) {
			c.Server.ListenAddr = "127.0.0.1:65535"
		},
		"IPv6 listen address": func(c *config.Config) {
			c.Server.ListenAddr = "[::1]:8080"
		},
		"HTTP upstream scheme": func(c *config.Config) {
			c.Upstream.URL = "http://127.0.0.1:8545"
		},
		"Mixed-case log level": func(c *config.Config) {
			c.Server.LogLevel = "WaRn"
		},
	}

	for name, mutate := range validTests {
		t.Run("Valid/"+name, func(t *testing.T) {
			t.Parallel()
			cfg := validConfig()
			mutate(&cfg)
			if err := cfg.Validate(); err != nil {
				t.Fatalf("Validate() unexpected error: %v", err)
			}
		})
	}

	invalidTests := map[string]struct {
		mutate       func(*config.Config)
		forbidSecret string
	}{
		"Empty listen_addr": {
			mutate: func(c *config.Config) { c.Server.ListenAddr = "" },
		},
		"Listen addr missing port": {
			mutate: func(c *config.Config) { c.Server.ListenAddr = "127.0.0.1" },
		},
		"Listen addr empty port": {
			mutate: func(c *config.Config) { c.Server.ListenAddr = "127.0.0.1:" },
		},
		"Listen addr non-numeric port": {
			mutate: func(c *config.Config) { c.Server.ListenAddr = ":http" },
		},
		"Listen addr port zero": {
			mutate: func(c *config.Config) { c.Server.ListenAddr = ":0" },
		},
		"Listen addr negative port": {
			mutate: func(c *config.Config) { c.Server.ListenAddr = ":-1" },
		},
		"Listen addr port above 65535": {
			mutate: func(c *config.Config) { c.Server.ListenAddr = ":65536" },
		},
		"Zero shutdown timeout": {
			mutate: func(c *config.Config) { c.Server.ShutdownTimeout = 0 },
		},
		"Negative shutdown timeout": {
			mutate: func(c *config.Config) { c.Server.ShutdownTimeout = -time.Second },
		},
		"Empty log level": {
			mutate: func(c *config.Config) { c.Server.LogLevel = "" },
		},
		"Unknown log level": {
			mutate: func(c *config.Config) { c.Server.LogLevel = "trace" },
		},
		"Numeric slog offset rejected": {
			mutate: func(c *config.Config) { c.Server.LogLevel = "INFO+4" },
		},
		"Zero max_body_bytes": {
			mutate: func(c *config.Config) { c.Proxy.MaxBodyBytes = 0 },
		},
		"Negative max_body_bytes": {
			mutate: func(c *config.Config) { c.Proxy.MaxBodyBytes = -1 },
		},
		"Empty upstream URL": {
			mutate: func(c *config.Config) { c.Upstream.URL = "" },
		},
		"Malformed upstream URL redacts secret": {
			mutate:       func(c *config.Config) { c.Upstream.URL = "https://example.com/\x7f/SUPER_SECRET_KEY" },
			forbidSecret: "SUPER_SECRET_KEY",
		},
		"Unsupported upstream scheme": {
			mutate: func(c *config.Config) { c.Upstream.URL = "wss://example.com/ws" },
		},
		"Missing upstream hostname": {
			mutate: func(c *config.Config) { c.Upstream.URL = "https:///v2/key" },
		},
		"Upstream URL fragment rejected and redacted": {
			mutate:       func(c *config.Config) { c.Upstream.URL = "https://example.com/v2/key#SECRET_FRAG" },
			forbidSecret: "SECRET_FRAG",
		},
		"Upstream URL credentials rejected and redacted": {
			mutate:       func(c *config.Config) { c.Upstream.URL = "https://admin:SECRET_PASS@example.com/v2/key" },
			forbidSecret: "SECRET_PASS",
		},
		"Zero upstream timeout": {
			mutate: func(c *config.Config) { c.Upstream.Timeout = 0 },
		},
		"Negative upstream timeout": {
			mutate: func(c *config.Config) { c.Upstream.Timeout = -5 * time.Second },
		},
		"Zero max_response_bytes": {
			mutate: func(c *config.Config) { c.Upstream.MaxResponseBytes = 0 },
		},
		"Negative max_response_bytes": {
			mutate: func(c *config.Config) { c.Upstream.MaxResponseBytes = -100 },
		},
	}

	for name, tc := range invalidTests {
		t.Run("Invalid/"+name, func(t *testing.T) {
			t.Parallel()
			cfg := validConfig()
			tc.mutate(&cfg)
			err := cfg.Validate()
			if err == nil {
				t.Fatalf("Validate() returned nil error for %s", name)
			}
			if tc.forbidSecret != "" && strings.Contains(err.Error(), tc.forbidSecret) {
				t.Fatalf("error %q leaked secret %q", err.Error(), tc.forbidSecret)
			}
		})
	}
}

func TestServerConfig_SlogLevel(t *testing.T) {
	t.Parallel()

	validTests := map[string]struct {
		raw  string
		want slog.Level
	}{
		"debug lowercase": {raw: "debug", want: slog.LevelDebug},
		"debug uppercase": {raw: "DEBUG", want: slog.LevelDebug},
		"info lowercase":  {raw: "info", want: slog.LevelInfo},
		"info mixed":      {raw: "Info", want: slog.LevelInfo},
		"warn lowercase":  {raw: "warn", want: slog.LevelWarn},
		"warn uppercase":  {raw: "WARN", want: slog.LevelWarn},
		"error lowercase": {raw: "error", want: slog.LevelError},
		"error uppercase": {raw: "ERROR", want: slog.LevelError},
	}

	for name, tc := range validTests {
		t.Run("Valid/"+name, func(t *testing.T) {
			t.Parallel()
			sc := config.ServerConfig{LogLevel: tc.raw}
			got, err := sc.SlogLevel()
			if err != nil {
				t.Fatalf("SlogLevel(%q) unexpected error: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("SlogLevel(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}

	invalidLevels := []string{"", "trace", "warning", "INFO+2", "info "}
	for _, raw := range invalidLevels {
		t.Run("Invalid/"+raw, func(t *testing.T) {
			t.Parallel()
			sc := config.ServerConfig{LogLevel: raw}
			got, err := sc.SlogLevel()
			if err == nil {
				t.Fatalf("SlogLevel(%q) = (%v, nil), want non-nil error", raw, got)
			}
			if got != 0 {
				t.Fatalf("SlogLevel(%q) on error returned %v, want zero value 0", raw, got)
			}
		})
	}
}

func validConfig() config.Config {
	return config.Config{
		Server: config.ServerConfig{
			ListenAddr:      config.DefaultServerListenAddr,
			ShutdownTimeout: config.DefaultServerShutdownTimeout,
			LogLevel:        config.DefaultServerLogLevel,
		},
		Proxy: config.ProxyConfig{
			MaxBodyBytes: config.DefaultProxyMaxBodyBytes,
		},
		Upstream: config.UpstreamConfig{
			URL:              "https://sepolia.example.com/v2/key",
			Name:             "sepolia",
			Timeout:          config.DefaultUpstreamTimeout,
			MaxResponseBytes: config.DefaultUpstreamMaxResponseBytes,
		},
	}
}

func writeTempYAML(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ethgate.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp yaml: %v", err)
	}
	return path
}

func envLookup(vars map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := vars[key]
		return v, ok
	}
}
