package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bitsarebits/ethgate/internal/rpc"
)

// DefaultTimeout and DefaultMaxResponseBytes define the fallback request
// timeout and maximum response payload size when not set in Config.
const (
	DefaultTimeout          = 10 * time.Second
	DefaultMaxResponseBytes = 10 * 1024 * 1024
	maxDrainBytes           = 4 * 1024
	maxErrorBytes           = 256
)

// Config holds the settings for a single HTTP JSON-RPC upstream client.
// URL is required; zero-value optional fields fall back to safe defaults.
// Name defaults to the URL host, and Timeout must not be set alongside HTTPClient.
type Config struct {
	URL              string
	Name             string
	Timeout          time.Duration
	MaxResponseBytes int64
	HTTPClient       *http.Client
}

// HTTPStatusError represents a non-200 HTTP response returned by an upstream node.
type HTTPStatusError struct {
	Code      int
	nodeLabel string
	Message   string
}

// Client forwards JSON-RPC 2.0 requests to a single Ethereum node over HTTP.
type Client struct {
	httpEngine       *http.Client
	endpointURL      string
	label            string
	maxResponseBytes int64
	ownsHTTPClient   bool
}

// Name returns the configured upstream label.
func (c *Client) Name() string {
	return c.label
}

// Error implements the standard error interface.
func (e *HTTPStatusError) Error() string {
	if e.Message == "" {
		if e.nodeLabel == "" {
			return fmt.Sprintf("upstream: HTTP error code %d", e.Code)
		}
		return fmt.Sprintf("upstream: %s: HTTP error code %d", e.nodeLabel, e.Code)
	}
	if e.nodeLabel == "" {
		return fmt.Sprintf("upstream: HTTP error code %d, %s", e.Code, e.Message)
	}
	return fmt.Sprintf("upstream: %s: HTTP error code %d, %s", e.nodeLabel, e.Code, e.Message)
}

// NewClient validates cfg and returns a configured Client. It returns an error
// if URL is invalid, uses an unsupported scheme, includes credentials or a
// fragment, or if both HTTPClient and Timeout are specified.
func NewClient(cfg Config) (*Client, error) {
	if cfg.HTTPClient != nil && cfg.Timeout != 0 {
		return nil, errors.New("upstream: both HTTPClient and Timeout provided")
	}

	u, err := ParseURL(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("upstream: url: %w", err)
	}

	if cfg.Name == "" {
		cfg.Name = u.Host
	}

	if cfg.MaxResponseBytes <= 0 {
		cfg.MaxResponseBytes = DefaultMaxResponseBytes
	}

	httpClient := cfg.HTTPClient
	ownsHTTPClient := false
	if httpClient == nil {
		ownsHTTPClient = true
		if cfg.Timeout <= 0 {
			cfg.Timeout = DefaultTimeout
		}

		transport, ok := http.DefaultTransport.(*http.Transport)
		if ok && transport != nil {
			transport = transport.Clone()
		} else {
			dialer := &net.Dialer{
				Timeout:   30 * time.Second,
				KeepAlive: 30 * time.Second,
			}

			transport = &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				DialContext:           dialer.DialContext,
				ForceAttemptHTTP2:     true,
				MaxIdleConns:          100,
				IdleConnTimeout:       90 * time.Second,
				TLSHandshakeTimeout:   10 * time.Second,
				ExpectContinueTimeout: 1 * time.Second,
			}
		}
		transport.MaxIdleConnsPerHost = 100

		httpClient = &http.Client{
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
			Timeout: cfg.Timeout,
		}
	}

	return &Client{
		httpEngine:       httpClient,
		endpointURL:      cfg.URL,
		label:            cfg.Name,
		maxResponseBytes: cfg.MaxResponseBytes,
		ownsHTTPClient:   ownsHTTPClient,
	}, nil
}

// Forward sends req to the configured upstream Ethereum node over HTTP and
// returns the validated JSON-RPC 2.0 response. Non-200 HTTP responses are
// returned as *HTTPStatusError, and transport errors omit the raw endpoint URL.
func (c *Client) Forward(ctx context.Context, req *rpc.Request) (*rpc.Response, error) {
	if req == nil {
		return nil, fmt.Errorf("upstream: %s: nil request", c.label)
	}

	reqBody, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("upstream: %s: marshal request: %w", c.label, err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpointURL, bytes.NewReader(reqBody))
	if err != nil {
		return nil, c.redactURLError(err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	httpResp, err := c.httpEngine.Do(httpReq)
	if err != nil {
		return nil, c.redactURLError(err)
	}

	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(httpResp.Body, maxDrainBytes))
		_ = httpResp.Body.Close()
	}()

	if httpResp.StatusCode != http.StatusOK {
		respBody, err := io.ReadAll(io.LimitReader(httpResp.Body, maxErrorBytes))
		if err != nil {
			return nil, &HTTPStatusError{
				Code:      httpResp.StatusCode,
				nodeLabel: c.label,
				Message:   err.Error(),
			}
		}
		return nil, &HTTPStatusError{
			Code:      httpResp.StatusCode,
			nodeLabel: c.label,
			Message:   strings.Join(strings.Fields(string(respBody)), " "),
		}
	}

	respBody, err := io.ReadAll(io.LimitReader(httpResp.Body, c.maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("upstream: %s: read response body: %w", c.label, err)
	}

	if int64(len(respBody)) > c.maxResponseBytes {
		return nil, fmt.Errorf("upstream: %s: response size limit (%d bytes)", c.label, c.maxResponseBytes)
	}

	var rpcResp rpc.Response
	if err := json.Unmarshal(respBody, &rpcResp); err != nil {
		return nil, fmt.Errorf("upstream: %s: unmarshal response: %w", c.label, err)
	}

	if err := rpcResp.Validate(); err != nil {
		return nil, fmt.Errorf("upstream: %s: invalid response: %w", c.label, err)
	}

	trimReqID := bytes.TrimSpace(req.ID)
	trimRespID := bytes.TrimSpace(rpcResp.ID)
	if !bytes.Equal(trimReqID, trimRespID) {
		return nil, fmt.Errorf(
			"upstream: %s: request id %s does not match response id %s",
			c.label,
			string(trimReqID),
			string(trimRespID),
		)
	}

	return &rpcResp, nil
}

func (c *Client) redactURLError(err error) error {
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		return fmt.Errorf("upstream: %s: %s: %w", c.label, urlErr.Op, urlErr.Err)
	}
	return fmt.Errorf("upstream: %s: %w", c.label, err)
}

// CloseIdleConnections closes any idle connections held by an internally
// managed HTTP client. It is a no-op when a custom HTTPClient was supplied.
func (c *Client) CloseIdleConnections() {
	if c.ownsHTTPClient {
		c.httpEngine.CloseIdleConnections()
	}
}

// ParseURL parses and validates an upstream Ethereum JSON-RPC endpoint URL.
// It requires an http or https scheme with a non-empty host, rejects fragments
// and embedded credentials, and redacts raw URLs from parse errors.
func ParseURL(rawURL string) (*url.URL, error) {
	if rawURL == "" {
		return nil, errors.New("must not be empty")
	}

	u, err := url.Parse(rawURL)
	if err != nil {
		if urlErr, ok := errors.AsType[*url.Error](err); ok {
			return nil, fmt.Errorf("invalid url: %w", urlErr.Err)
		}
		return nil, errors.New("invalid url")
	}

	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("only http and https accepted: got %q", u.Scheme)
	}

	if u.Hostname() == "" {
		return nil, errors.New("hostname missing")
	}

	if u.Fragment != "" {
		return nil, errors.New("fragment must be empty")
	}

	if u.User != nil {
		return nil, errors.New("user must be empty")
	}
	return u, nil
}
