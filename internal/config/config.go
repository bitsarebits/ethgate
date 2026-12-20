package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/bitsarebits/ethgate/internal/proxy"
	"github.com/bitsarebits/ethgate/internal/upstream"
	"gopkg.in/yaml.v3"
)

// Default configuration values used when fields are omitted from YAML and environment variables.
const (
	DefaultServerListenAddr         = ":8080"
	DefaultServerShutdownTimeout    = 10 * time.Second
	DefaultServerLogLevel           = "info"
	DefaultProxyMaxBodyBytes        = proxy.DefaultMaxBodyBytes
	DefaultUpstreamTimeout          = upstream.DefaultTimeout
	DefaultUpstreamMaxResponseBytes = upstream.DefaultMaxResponseBytes
)

// Config holds all runtime settings for the ethgate proxy server.
type Config struct {
	Server   ServerConfig   `yaml:"server"`
	Proxy    ProxyConfig    `yaml:"proxy"`
	Upstream UpstreamConfig `yaml:"upstream"`
}

// ServerConfig holds HTTP server binding, shutdown, and logging settings.
type ServerConfig struct {
	ListenAddr      string        `yaml:"listen_addr"`
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout"`
	LogLevel        string        `yaml:"log_level"`
}

// ProxyConfig holds JSON-RPC proxy handler limits.
type ProxyConfig struct {
	MaxBodyBytes int64 `yaml:"max_body_bytes"`
}

// UpstreamConfig holds connection settings for the upstream Ethereum RPC node.
type UpstreamConfig struct {
	URL              string        `yaml:"url"`
	Name             string        `yaml:"name"`
	Timeout          time.Duration `yaml:"timeout"`
	MaxResponseBytes int64         `yaml:"max_response_bytes"`
}

// Load reads configuration from the YAML file at path (if non-empty), applies
// ETHGATE_* environment variable overrides, and validates the resulting Config.
func Load(path string) (*Config, error) {
	return LoadWithEnv(path, nil)
}

// LoadWithEnv behaves like Load but resolves environment variables using lookupEnv.
// If lookupEnv is nil, it falls back to os.LookupEnv.
func LoadWithEnv(path string, lookupEnv func(string) (string, bool)) (*Config, error) {
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}

	cfg := Config{
		Server: ServerConfig{
			ListenAddr:      DefaultServerListenAddr,
			ShutdownTimeout: DefaultServerShutdownTimeout,
			LogLevel:        DefaultServerLogLevel,
		},
		Proxy: ProxyConfig{
			MaxBodyBytes: DefaultProxyMaxBodyBytes,
		},
		Upstream: UpstreamConfig{
			Timeout:          DefaultUpstreamTimeout,
			MaxResponseBytes: DefaultUpstreamMaxResponseBytes,
		},
	}

	if path != "" {
		fileConfigs, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("config: read file %q: %w", path, err)
		}

		dec := yaml.NewDecoder(bytes.NewReader(fileConfigs))
		dec.KnownFields(true)
		err = dec.Decode(&cfg)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("config: decode yaml %q: %w", path, err)
		}

		if err == nil {
			var extra any
			if err = dec.Decode(&extra); !errors.Is(err, io.EOF) {
				if err == nil {
					return nil, fmt.Errorf("config: second document found in %q", path)
				}
				return nil, fmt.Errorf("config: decode trailing data in %q: %w", path, err)
			}
		}
	}

	if val, ok := lookupEnv("ETHGATE_UPSTREAM_URL"); ok {
		cfg.Upstream.URL = val
	}

	if val, ok := lookupEnv("ETHGATE_SERVER_LISTEN_ADDR"); ok {
		cfg.Server.ListenAddr = val
	}

	if val, ok := lookupEnv("ETHGATE_SERVER_SHUTDOWN_TIMEOUT"); ok {
		timeout, err := time.ParseDuration(val)
		if err != nil {
			return nil, fmt.Errorf("config: parse ETHGATE_SERVER_SHUTDOWN_TIMEOUT: %w", err)
		}
		cfg.Server.ShutdownTimeout = timeout
	}

	if val, ok := lookupEnv("ETHGATE_SERVER_LOG_LEVEL"); ok {
		cfg.Server.LogLevel = val
	}

	if val, ok := lookupEnv("ETHGATE_PROXY_MAX_BODY_BYTES"); ok {
		maxBodyBytes, err := strconv.ParseInt(val, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("config: parse ETHGATE_PROXY_MAX_BODY_BYTES: %w", err)
		}
		cfg.Proxy.MaxBodyBytes = maxBodyBytes
	}

	if val, ok := lookupEnv("ETHGATE_UPSTREAM_NAME"); ok {
		cfg.Upstream.Name = val
	}

	if val, ok := lookupEnv("ETHGATE_UPSTREAM_TIMEOUT"); ok {
		timeout, err := time.ParseDuration(val)
		if err != nil {
			return nil, fmt.Errorf("config: parse ETHGATE_UPSTREAM_TIMEOUT: %w", err)
		}
		cfg.Upstream.Timeout = timeout
	}

	if val, ok := lookupEnv("ETHGATE_UPSTREAM_MAX_RESPONSE_BYTES"); ok {
		maxResponseBytes, err := strconv.ParseInt(val, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("config: parse ETHGATE_UPSTREAM_MAX_RESPONSE_BYTES: %w", err)
		}
		cfg.Upstream.MaxResponseBytes = maxResponseBytes
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	return &cfg, nil
}

// Validate checks that all configuration fields are present and within valid bounds.
func (c *Config) Validate() error {
	if c.Server.ListenAddr == "" {
		return errors.New("config: server.listen_addr: must not be empty")
	}

	_, port, err := net.SplitHostPort(c.Server.ListenAddr)
	if err != nil {
		return fmt.Errorf("config: validate listen address: %w", err)
	}

	intPort, err := strconv.Atoi(port)
	if err != nil {
		return fmt.Errorf("config: validate listen address: %w", err)
	}

	if intPort < 1 || intPort > 65535 {
		return fmt.Errorf("config: server.listen_addr: invalid port %d", intPort)
	}

	if c.Server.ShutdownTimeout <= 0 {
		return fmt.Errorf("config: server.shutdown_timeout: must be greater than zero (got %s)", c.Server.ShutdownTimeout)
	}

	if _, err := c.Server.SlogLevel(); err != nil {
		return err
	}

	if c.Proxy.MaxBodyBytes <= 0 {
		return fmt.Errorf("config: max body bytes: %d: must be greater than zero", c.Proxy.MaxBodyBytes)
	}

	if c.Upstream.URL == "" {
		return errors.New("config: upstream.url: must not be empty")
	}

	u, err := url.Parse(c.Upstream.URL)
	if err != nil {
		if urlErr, ok := errors.AsType[*url.Error](err); ok {
			return fmt.Errorf("config: invalid url: %w", urlErr.Err)
		}
		return errors.New("config: invalid url")
	}

	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("config: upstream: only http and https accepted: got %q", u.Scheme)
	}

	if u.Hostname() == "" {
		return errors.New("config: hostname missing")
	}

	if u.Fragment != "" {
		return errors.New("config: fragment must be empty")
	}

	if u.User != nil {
		return errors.New("config: user must be empty")
	}

	if c.Upstream.Timeout <= 0 {
		return fmt.Errorf("config: upstream timeout: %s: must be greater than zero", c.Upstream.Timeout)
	}

	if c.Upstream.MaxResponseBytes <= 0 {
		return fmt.Errorf("config: max response bytes: %d: must be greater than zero", c.Upstream.MaxResponseBytes)
	}

	return nil
}

// SlogLevel parses LogLevel case-insensitively into a slog.Level.
// It accepts only "debug", "info", "warn", and "error".
func (sc *ServerConfig) SlogLevel() (slog.Level, error) {
	level := strings.ToLower(sc.LogLevel)
	switch level {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return 0, fmt.Errorf("config: invalid slog level: %q", level)
}
