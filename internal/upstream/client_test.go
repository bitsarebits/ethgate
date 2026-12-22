package upstream_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitsarebits/ethgate/internal/rpc"
	"github.com/bitsarebits/ethgate/internal/upstream"
)

func TestHTTPStatusError_Error(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		err  *upstream.HTTPStatusError
		want string
	}{
		"Code only": {
			err:  &upstream.HTTPStatusError{Code: 502},
			want: "upstream: HTTP error code 502",
		},
		"Code and message": {
			err:  &upstream.HTTPStatusError{Code: 502, Message: "bad gateway"},
			want: "upstream: HTTP error code 502, bad gateway",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := tc.err.Error(); got != tc.want {
				t.Fatalf("Error() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNewClient(t *testing.T) {
	t.Parallel()

	invalidTests := map[string]struct {
		cfg          upstream.Config
		wantErrPart  string
		forbidSecret string
	}{
		"Both HTTPClient and Timeout": {
			cfg: upstream.Config{
				URL:        "https://example.com/v2/key",
				Timeout:    5 * time.Second,
				HTTPClient: &http.Client{},
			},
			wantErrPart: "both HTTPClient and Timeout",
		},
		"Empty URL": {
			cfg:         upstream.Config{URL: ""},
			wantErrPart: "must not be empty",
		},
		"Invalid URL syntax redacts secret": {
			cfg:          upstream.Config{URL: "https://example.com/\x7f/SUPER_SECRET_KEY"},
			wantErrPart:  "invalid url",
			forbidSecret: "SUPER_SECRET_KEY",
		},
		"WebSocket scheme": {
			cfg:         upstream.Config{URL: "wss://example.com/ws"},
			wantErrPart: "only http and https",
		},
		"Missing hostname": {
			cfg:         upstream.Config{URL: "https:///v2/key"},
			wantErrPart: "hostname missing",
		},
		"Non-empty fragment": {
			cfg:         upstream.Config{URL: "https://example.com/v2/key#section"},
			wantErrPart: "fragment must be empty",
		},
		"Embedded user credentials": {
			cfg:         upstream.Config{URL: "https://user:pass@example.com/v2/key"},
			wantErrPart: "user must be empty",
		},
	}

	for name, tc := range invalidTests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, err := upstream.NewClient(tc.cfg)
			if c != nil || err == nil {
				t.Fatalf("NewClient(%+v) = (%v, %v), want (nil, non-nil error)", tc.cfg, c, err)
			}
			if !strings.Contains(err.Error(), tc.wantErrPart) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErrPart)
			}
			if tc.forbidSecret != "" && strings.Contains(err.Error(), tc.forbidSecret) {
				t.Fatalf("error %q leaked secret %q", err.Error(), tc.forbidSecret)
			}
		})
	}

	t.Run("Default name falls back to host", func(t *testing.T) {
		t.Parallel()
		c := newTestClient(t, upstream.Config{URL: "http://127.0.0.1:8545/v2/secret"})
		_, err := c.Forward(context.Background(), nil)
		if err == nil {
			t.Fatal("Forward(nil) returned nil error, want non-nil")
		}
		if !strings.Contains(err.Error(), "127.0.0.1:8545") {
			t.Fatalf("error %q does not include default host label", err.Error())
		}
		if strings.Contains(err.Error(), "secret") {
			t.Fatalf("error %q leaked URL path", err.Error())
		}
	})
}

func TestForward_Success(t *testing.T) {
	t.Parallel()

	t.Run("Valid result and outbound HTTP contract", func(t *testing.T) {
		t.Parallel()

		type capturedReq struct {
			method      string
			contentType string
			accept      string
			body        []byte
		}
		capturedCh := make(chan capturedReq, 1)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			capturedCh <- capturedReq{
				method:      r.Method,
				contentType: r.Header.Get("Content-Type"),
				accept:      r.Header.Get("Accept"),
				body:        body,
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","result":"0x10","id":"1"}`))
		}))
		defer srv.Close()

		c := newTestClient(t, upstream.Config{URL: srv.URL, Name: "test-node"})
		req := baseRequest()

		resp, err := c.Forward(context.Background(), req)
		if err != nil {
			t.Fatalf("Forward() unexpected error: %v", err)
		}

		got := <-capturedCh
		if got.method != http.MethodPost {
			t.Fatalf("HTTP method = %q, want %q", got.method, http.MethodPost)
		}
		if got.contentType != "application/json" {
			t.Fatalf("Content-Type = %q, want application/json", got.contentType)
		}
		if got.accept != "application/json" {
			t.Fatalf("Accept = %q, want application/json", got.accept)
		}

		var sent rpc.Request
		if err := json.Unmarshal(got.body, &sent); err != nil {
			t.Fatalf("unmarshal outbound request failed: %v", err)
		}
		if sent.JSONRPC != "2.0" || sent.Method != "eth_blockNumber" || string(sent.ID) != `"1"` {
			t.Fatalf("outbound request = %+v, want jsonrpc=2.0 method=eth_blockNumber id=\"1\"", sent)
		}

		if resp.JSONRPC != "2.0" || resp.Error != nil || string(resp.Result) != `"0x10"` || string(resp.ID) != `"1"` {
			t.Fatalf("unexpected response: %+v", resp)
		}
	})

	t.Run("Valid null result", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","result":null,"id":"1"}`))
		}))
		defer srv.Close()

		c := newTestClient(t, upstream.Config{URL: srv.URL, Name: "test-node"})
		resp, err := c.Forward(context.Background(), baseRequest())
		if err != nil {
			t.Fatalf("Forward() unexpected error: %v", err)
		}
		if string(resp.Result) != "null" || resp.Error != nil {
			t.Fatalf("unexpected response: %+v", resp)
		}
	})

	t.Run("Whitespace-padded matching IDs", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","result":"0x1","id": 42 }`))
		}))
		defer srv.Close()

		c := newTestClient(t, upstream.Config{URL: srv.URL, Name: "test-node"})
		req := &rpc.Request{
			JSONRPC: "2.0",
			Method:  "eth_chainId",
			ID:      json.RawMessage("  42 "),
		}
		resp, err := c.Forward(context.Background(), req)
		if err != nil {
			t.Fatalf("Forward() unexpected error: %v", err)
		}
		if string(resp.Result) != `"0x1"` {
			t.Fatalf("Result = %q, want %q", string(resp.Result), `"0x1"`)
		}
	})

	t.Run("HTTP 200 with JSON-RPC error returns response without Go error", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","error":{"code":-32000,"message":"execution reverted"},"id":"1"}`))
		}))
		defer srv.Close()

		c := newTestClient(t, upstream.Config{URL: srv.URL, Name: "test-node"})
		resp, err := c.Forward(context.Background(), baseRequest())
		if err != nil {
			t.Fatalf("Forward() returned Go error %v, want nil", err)
		}
		if resp == nil || resp.Error == nil {
			t.Fatalf("expected non-nil RPC error response, got %+v", resp)
		}
		if resp.Error.Code != -32000 || resp.Error.Message != "execution reverted" {
			t.Fatalf("resp.Error = %+v, want code=-32000 message=execution reverted", resp.Error)
		}
	})

	t.Run("HTTPS with custom HTTPClient", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","result":"0xaa36a7","id":"1"}`))
		}))
		defer srv.Close()

		c := newTestClient(t, upstream.Config{
			URL:        srv.URL,
			Name:       "tls-node",
			HTTPClient: srv.Client(),
		})
		resp, err := c.Forward(context.Background(), baseRequest())
		if err != nil {
			t.Fatalf("Forward() over TLS unexpected error: %v", err)
		}
		if string(resp.Result) != `"0xaa36a7"` {
			t.Fatalf("Result = %q, want %q", string(resp.Result), `"0xaa36a7"`)
		}
	})
}

func TestForward_RequestErrors(t *testing.T) {
	t.Parallel()

	t.Run("Nil request", func(t *testing.T) {
		t.Parallel()
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
		}))
		defer srv.Close()

		c := newTestClient(t, upstream.Config{URL: srv.URL, Name: "test-node"})
		resp, err := c.Forward(context.Background(), nil)
		if resp != nil || err == nil {
			t.Fatalf("Forward(nil) = (%v, %v), want (nil, non-nil error)", resp, err)
		}
		if calls.Load() != 0 {
			t.Fatalf("upstream calls = %d, want 0", calls.Load())
		}
	})

	t.Run("Marshal failure before network call", func(t *testing.T) {
		t.Parallel()
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
		}))
		defer srv.Close()

		c := newTestClient(t, upstream.Config{URL: srv.URL, Name: "test-node"})
		req := &rpc.Request{
			JSONRPC: "2.0",
			Method:  "eth_call",
			Params:  json.RawMessage(`{invalid`),
			ID:      json.RawMessage(`"1"`),
		}
		resp, err := c.Forward(context.Background(), req)
		if resp != nil || err == nil {
			t.Fatalf("Forward(bad params) = (%v, %v), want (nil, non-nil error)", resp, err)
		}
		if !strings.Contains(err.Error(), "marshal request") {
			t.Fatalf("error %q does not contain %q", err.Error(), "marshal request")
		}
		if calls.Load() != 0 {
			t.Fatalf("upstream calls = %d, want 0", calls.Load())
		}
	})
}

func TestForward_TransportAndContextErrors(t *testing.T) {
	t.Parallel()

	t.Run("Connection refused redacts secret path", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {}))
		closedURL := srv.URL + "/v2/SUPER_SECRET_KEY?apiKey=ANOTHER_SECRET"
		srv.Close()

		c := newTestClient(t, upstream.Config{URL: closedURL, Name: "alchemy-sepolia"})
		resp, err := c.Forward(context.Background(), baseRequest())
		if resp != nil || err == nil {
			t.Fatalf("Forward(closed server) = (%v, %v), want (nil, non-nil error)", resp, err)
		}
		if !strings.Contains(err.Error(), "alchemy-sepolia") {
			t.Fatalf("error %q missing upstream label", err.Error())
		}
		if strings.Contains(err.Error(), "SUPER_SECRET_KEY") || strings.Contains(err.Error(), "ANOTHER_SECRET") {
			t.Fatalf("error %q leaked API secret", err.Error())
		}
		if _, ok := errors.AsType[*url.Error](err); ok {
			t.Fatalf("error %q still wraps *url.Error", err.Error())
		}
	})

	t.Run("Client timeout aborts slow upstream and redacts secret", func(t *testing.T) {
		t.Parallel()
		unblock := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-unblock:
			}
		}))
		defer srv.Close()
		defer close(unblock)

		c := newTestClient(t, upstream.Config{
			URL:     srv.URL + "/v2/SUPER_SECRET_KEY",
			Name:    "slow-node",
			Timeout: 50 * time.Millisecond,
		})
		resp, err := c.Forward(context.Background(), baseRequest())
		if resp != nil || err == nil {
			t.Fatalf("Forward(slow server) = (%v, %v), want (nil, timeout error)", resp, err)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error %v does not wrap context.DeadlineExceeded", err)
		}
		if strings.Contains(err.Error(), "SUPER_SECRET_KEY") {
			t.Fatalf("error %q leaked API secret", err.Error())
		}
	})

	t.Run("Caller context cancellation preserves context.Canceled", func(t *testing.T) {
		t.Parallel()
		started := make(chan struct{})
		unblock := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			close(started)
			select {
			case <-r.Context().Done():
			case <-unblock:
			}
		}))
		defer srv.Close()
		defer close(unblock)

		c := newTestClient(t, upstream.Config{
			URL:     srv.URL + "/v2/SUPER_SECRET_KEY",
			Name:    "cancel-node",
			Timeout: 5 * time.Second,
		})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			<-started
			cancel()
		}()

		resp, err := c.Forward(ctx, baseRequest())
		if resp != nil || err == nil {
			t.Fatalf("Forward(canceled ctx) = (%v, %v), want (nil, canceled error)", resp, err)
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error %v does not wrap context.Canceled", err)
		}
		if strings.Contains(err.Error(), "SUPER_SECRET_KEY") {
			t.Fatalf("error %q leaked API secret", err.Error())
		}
	})
}

func TestForward_Non200Statuses(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		status     int
		body       string
		wantMsg    string
		wantErrStr string
	}{
		"429 normalizes whitespace": {
			status:     http.StatusTooManyRequests,
			body:       "\n  rate   limit\t\nexceeded  \n",
			wantMsg:    "rate limit exceeded",
			wantErrStr: "upstream: test-node: HTTP error code 429, rate limit exceeded",
		},
		"500 empty body": {
			status:     http.StatusInternalServerError,
			body:       "",
			wantMsg:    "",
			wantErrStr: "upstream: test-node: HTTP error code 500",
		},
		"502 truncates long error body to 256 bytes": {
			status:  http.StatusBadGateway,
			body:    strings.Repeat("x", 400),
			wantMsg: strings.Repeat("x", 256),
		},
		"401 unauthorized": {
			status:     http.StatusUnauthorized,
			body:       "invalid api key",
			wantMsg:    "invalid api key",
			wantErrStr: "upstream: test-node: HTTP error code 401, invalid api key",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			c := newTestClient(t, upstream.Config{URL: srv.URL, Name: "test-node"})
			resp, err := c.Forward(context.Background(), baseRequest())
			if resp != nil || err == nil {
				t.Fatalf("Forward(status %d) = (%v, %v), want (nil, *HTTPStatusError)", tc.status, resp, err)
			}

			statusErr, ok := errors.AsType[*upstream.HTTPStatusError](err)
			if !ok {
				t.Fatalf("error type = %T (%v), want *upstream.HTTPStatusError", err, err)
			}
			if statusErr.Code != tc.status {
				t.Fatalf("Code = %d, want %d", statusErr.Code, tc.status)
			}
			if statusErr.Message != tc.wantMsg {
				t.Fatalf("Message = %q, want %q", statusErr.Message, tc.wantMsg)
			}
			if tc.wantErrStr != "" && statusErr.Error() != tc.wantErrStr {
				t.Fatalf("Error() = %q, want %q", statusErr.Error(), tc.wantErrStr)
			}
		})
	}

	t.Run("Redirect is not followed", func(t *testing.T) {
		t.Parallel()
		var targetCalls atomic.Int32
		targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			targetCalls.Add(1)
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","result":"0x1","id":"1"}`))
		}))
		defer targetSrv.Close()

		redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", targetSrv.URL)
			w.WriteHeader(http.StatusFound)
		}))
		defer redirectSrv.Close()

		c := newTestClient(t, upstream.Config{URL: redirectSrv.URL, Name: "redirect-node"})
		resp, err := c.Forward(context.Background(), baseRequest())
		if resp != nil || err == nil {
			t.Fatalf("Forward(redirect) = (%v, %v), want (nil, *HTTPStatusError)", resp, err)
		}
		if targetCalls.Load() != 0 {
			t.Fatalf("redirect target was hit %d times, want 0", targetCalls.Load())
		}
		statusErr, ok := errors.AsType[*upstream.HTTPStatusError](err)
		if !ok || statusErr.Code != http.StatusFound {
			t.Fatalf("got (%v, ok=%v), want *HTTPStatusError with code 302", statusErr, ok)
		}
	})
}

func TestForward_ResponseBodyAndPayloadErrors(t *testing.T) {
	t.Parallel()

	t.Run("MaxResponseBytes exact boundary vs exceeded", func(t *testing.T) {
		t.Parallel()
		const validBody = `{"jsonrpc":"2.0","result":"0x1","id":"1"}`
		limit := int64(len(validBody))

		var sendOversized atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if sendOversized.Load() {
				_, _ = w.Write([]byte(validBody + " "))
				return
			}
			_, _ = w.Write([]byte(validBody))
		}))
		defer srv.Close()

		c := newTestClient(t, upstream.Config{
			URL:              srv.URL,
			Name:             "limit-node",
			MaxResponseBytes: limit,
		})

		resp, err := c.Forward(context.Background(), baseRequest())
		if err != nil || resp == nil {
			t.Fatalf("at limit: Forward() = (%v, %v), want (non-nil, nil)", resp, err)
		}

		sendOversized.Store(true)
		resp, err = c.Forward(context.Background(), baseRequest())
		if resp != nil || err == nil {
			t.Fatalf("over limit: Forward() = (%v, %v), want (nil, non-nil error)", resp, err)
		}
		if !strings.Contains(err.Error(), "response size limit") {
			t.Fatalf("error %q does not mention response size limit", err.Error())
		}
	})

	t.Run("Truncated HTTP 200 body fails read", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("short"))
		}))
		defer srv.Close()

		c := newTestClient(t, upstream.Config{URL: srv.URL, Name: "trunc-node"})
		resp, err := c.Forward(context.Background(), baseRequest())
		if resp != nil || err == nil {
			t.Fatalf("Forward(truncated 200) = (%v, %v), want (nil, read error)", resp, err)
		}
		if !strings.Contains(err.Error(), "read response body") {
			t.Fatalf("error %q does not contain %q", err.Error(), "read response body")
		}
	})

	t.Run("Truncated non-200 body still returns HTTPStatusError", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("err"))
		}))
		defer srv.Close()

		c := newTestClient(t, upstream.Config{URL: srv.URL, Name: "trunc-node"})
		resp, err := c.Forward(context.Background(), baseRequest())
		if resp != nil || err == nil {
			t.Fatalf("Forward(truncated 500) = (%v, %v), want (nil, *HTTPStatusError)", resp, err)
		}
		statusErr, ok := errors.AsType[*upstream.HTTPStatusError](err)
		if !ok || statusErr.Code != http.StatusInternalServerError || statusErr.Message == "" {
			t.Fatalf("got (%+v, ok=%v), want *HTTPStatusError 500 with read error message", statusErr, ok)
		}
	})

	badPayloads := map[string]struct {
		body        string
		wantErrPart string
	}{
		"Empty body": {
			body:        "",
			wantErrPart: "unmarshal response",
		},
		"Malformed JSON": {
			body:        `{"jsonrpc":`,
			wantErrPart: "unmarshal response",
		},
		"Trailing garbage": {
			body:        `{"jsonrpc":"2.0","result":"0x1","id":"1"}garbage`,
			wantErrPart: "unmarshal response",
		},
		"HTML page on HTTP 200": {
			body:        `<html><body>502 Bad Gateway</body></html>`,
			wantErrPart: "unmarshal response",
		},
		"Wrong JSON-RPC version": {
			body:        `{"jsonrpc":"1.0","result":"0x1","id":"1"}`,
			wantErrPart: "invalid response",
		},
		"Missing both result and error": {
			body:        `{"jsonrpc":"2.0","id":"1"}`,
			wantErrPart: "invalid response",
		},
		"Both result and error set": {
			body:        `{"jsonrpc":"2.0","result":"0x1","error":{"code":-32000,"message":"boom"},"id":"1"}`,
			wantErrPart: "invalid response",
		},
		"Mismatched ID value": {
			body:        `{"jsonrpc":"2.0","result":"0x1","id":"2"}`,
			wantErrPart: "does not match",
		},
		"Mismatched ID type": {
			body:        `{"jsonrpc":"2.0","result":"0x1","id":1}`,
			wantErrPart: "does not match",
		},
	}

	for name, tc := range badPayloads {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			c := newTestClient(t, upstream.Config{URL: srv.URL, Name: "payload-node"})
			resp, err := c.Forward(context.Background(), baseRequest())
			if resp != nil || err == nil {
				t.Fatalf("Forward(bad payload) = (%v, %v), want (nil, non-nil error)", resp, err)
			}
			if !strings.Contains(err.Error(), tc.wantErrPart) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErrPart)
			}
		})
	}
}

func TestClient_Name(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		name string
		want string
	}{
		"name provided": {
			name: "Mock",
			want: "Mock",
		},
		"empty name": {
			name: "",
			want: "example.com",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newTestClient(t, upstream.Config{URL: "https://example.com/v2/secret", Name: tc.name})
			if c.Name() != tc.want {
				t.Fatalf("get name: got %q, want %q", c.Name(), tc.want)
			}
		})
	}
}

type spyRoundTripper struct {
	closeIdleCalls atomic.Int32
}

func (s *spyRoundTripper) RoundTrip(_ *http.Request) (*http.Response, error) {
	return nil, errors.New("unexpected round trip")
}

func (s *spyRoundTripper) CloseIdleConnections() {
	s.closeIdleCalls.Add(1)
}

func TestParseURL(t *testing.T) {
	t.Parallel()

	u, err := upstream.ParseURL("https://eth-sepolia.example.com:8545/v2/key")
	if err != nil {
		t.Fatalf("ParseURL() unexpected error: %v", err)
	}
	if u.Host != "eth-sepolia.example.com:8545" {
		t.Fatalf("u.Host = %q, want %q", u.Host, "eth-sepolia.example.com:8545")
	}

	if _, err := upstream.ParseURL("https://example.com/\x7f/SECRET_KEY"); err == nil {
		t.Fatal("ParseURL(invalid) returned nil error")
	} else if strings.Contains(err.Error(), "SECRET_KEY") {
		t.Fatalf("error %q leaked secret", err.Error())
	}
}

func TestClient_CloseIdleConnections(t *testing.T) {
	t.Parallel()

	t.Run("Owned HTTPClient closes idle connections cleanly and stays usable", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","result":"0x1","id":"1"}`))
		}))
		defer srv.Close()

		c := newTestClient(t, upstream.Config{URL: srv.URL, Name: "owned-node"})
		if _, err := c.Forward(context.Background(), baseRequest()); err != nil {
			t.Fatalf("initial Forward() failed: %v", err)
		}

		c.CloseIdleConnections()
		c.CloseIdleConnections() // idempotent

		if _, err := c.Forward(context.Background(), baseRequest()); err != nil {
			t.Fatalf("Forward() after CloseIdleConnections() failed: %v", err)
		}
	})

	t.Run("Caller-injected HTTPClient is not closed", func(t *testing.T) {
		t.Parallel()
		rt := &spyRoundTripper{}
		customClient := &http.Client{Transport: rt}

		c := newTestClient(t, upstream.Config{
			URL:        "https://example.com/v2/key",
			Name:       "injected-node",
			HTTPClient: customClient,
		})

		c.CloseIdleConnections()
		if got := rt.closeIdleCalls.Load(); got != 0 {
			t.Fatalf("injected transport CloseIdleConnections calls = %d, want 0", got)
		}

		// Sanity-check that the spy hook works when the caller closes it directly.
		customClient.CloseIdleConnections()
		if got := rt.closeIdleCalls.Load(); got != 1 {
			t.Fatalf("direct CloseIdleConnections calls = %d, want 1", got)
		}
	})
}

func baseRequest() *rpc.Request {
	return &rpc.Request{
		JSONRPC: "2.0",
		Method:  "eth_blockNumber",
		ID:      json.RawMessage(`"1"`),
	}
}

func newTestClient(t *testing.T, cfg upstream.Config) *upstream.Client {
	t.Helper()
	c, err := upstream.NewClient(cfg)
	if c == nil || err != nil {
		t.Fatalf("NewClient(%+v) = (%v, %v), want (non-nil, nil)", cfg, c, err)
	}
	return c
}
