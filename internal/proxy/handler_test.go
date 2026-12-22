package proxy_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/bitsarebits/ethgate/internal/proxy"
	"github.com/bitsarebits/ethgate/internal/rpc"
)

type ctxKey struct{}

type stubForwarder struct {
	forwardFn func(ctx context.Context, req *rpc.Request) (*rpc.Response, error)
	calls     int
	gotCtx    context.Context
	gotReq    *rpc.Request
}

func (s *stubForwarder) Forward(ctx context.Context, req *rpc.Request) (*rpc.Response, error) {
	s.calls++
	s.gotCtx = ctx
	s.gotReq = req
	if s.forwardFn == nil {
		return nil, nil
	}
	return s.forwardFn(ctx, req)
}

const baseBody = `{"jsonrpc": "2.0","method": "mock", "id": "1"}`

func TestNewHandler(t *testing.T) {
	t.Parallel()

	t.Run("Nil forwarder", func(t *testing.T) {
		t.Parallel()
		h, err := proxy.NewHandler(nil, slog.Default(), proxy.DefaultMaxBodyBytes)
		if h != nil || err == nil {
			t.Fatalf("NewHandler(nil, slog, %d) = (%v, %v), want (nil, non-nil error)", proxy.DefaultMaxBodyBytes, h, err)
		}
	})

	t.Run("Nil logger", func(t *testing.T) {
		t.Parallel()
		forwarder := &stubForwarder{
			forwardFn: func(_ context.Context, _ *rpc.Request) (*rpc.Response, error) {
				return nil, errors.New("forward failed")
			},
		}
		h, err := proxy.NewHandler(forwarder, nil, proxy.DefaultMaxBodyBytes)

		if h == nil || err != nil {
			t.Fatalf("NewHandler(stubForwarder, nil, %d) = (%v, %v), want (non-nil handler, nil error)", proxy.DefaultMaxBodyBytes, h, err)
		}

		rec := doPost(t, h, baseBody)

		if forwarder.calls != 1 {
			t.Fatalf("call = got %d, want 1", forwarder.calls)
		}

		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP response code: got %d, want %d", rec.Code, http.StatusOK)
		}

		var resp rpc.Response

		if err = json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("JSON unmarshal failed: %v\n%v", err, rec.Body.String())
		}
		if resp.Error == nil {
			t.Fatalf("JSON-RPC with nil error:\n%+v", resp)
		}
		if resp.Error.Code != rpc.CodeUpstreamUnavailable {
			t.Fatalf(
				"RPC Error code: got %d, want %d\n%v",
				resp.Error.Code,
				rpc.CodeUpstreamUnavailable,
				rec.Body.String(),
			)
		}
	})

	maxBodyBytesTests := map[string]struct {
		maxBodyBytes  int64
		expectedLimit int64
	}{
		"Zero maxBodyBytes": {
			maxBodyBytes:  0,
			expectedLimit: proxy.DefaultMaxBodyBytes,
		},
		"Negative maxBodyBytes": {
			maxBodyBytes:  -1,
			expectedLimit: proxy.DefaultMaxBodyBytes,
		},
		"Small custom maxBodyBytes": {
			maxBodyBytes:  64,
			expectedLimit: 64,
		},
	}

	for name, tc := range maxBodyBytesTests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			forwarder := &stubForwarder{
				forwardFn: func(_ context.Context, _ *rpc.Request) (*rpc.Response, error) {
					return &rpc.Response{
						JSONRPC: "2.0",
						Result:  json.RawMessage(`"Mock"`),
						ID:      json.RawMessage(`"1"`),
					}, nil
				},
			}
			h := newTestHandler(t, forwarder, tc.maxBodyBytes)

			if int(tc.expectedLimit)-len(baseBody) < 0 {
				t.Fatalf("baseBody string: %d bytes. Expected limit: %d bytes.", len(baseBody), int(tc.expectedLimit))
			}
			body := baseBody + strings.Repeat(" ", int(tc.expectedLimit)-len(baseBody))
			rec := doPost(t, h, body)

			if forwarder.calls != 1 {
				t.Fatalf("at limit: call = got %d, want 1", forwarder.calls)
			}

			if rec.Code != http.StatusOK {
				t.Fatalf("at limit: HTTP response code: got %d, want %d", rec.Code, http.StatusOK)
			}

			body += " "
			rec = doPost(t, h, body)

			if forwarder.calls != 1 {
				t.Fatalf("over limit: call = got %d, want 1", forwarder.calls)
			}

			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("over limit: HTTP response code: got %d, want %d", rec.Code, http.StatusRequestEntityTooLarge)
			}
		})
	}
}

func TestServeHTTP(t *testing.T) {
	t.Parallel()

	tableHTTP := map[string]struct {
		method      string
		contentType string
		body        io.Reader
		wantStatus  int
		wantAllow   string
	}{
		"Non-POST method": {
			method:      http.MethodGet,
			contentType: "application/json",
			body:        strings.NewReader(baseBody),
			wantStatus:  http.StatusMethodNotAllowed,
			wantAllow:   "POST",
		},

		"Missing Content-Type": {
			method:      http.MethodPost,
			contentType: "",
			body:        strings.NewReader(baseBody),
			wantStatus:  http.StatusUnsupportedMediaType,
			wantAllow:   "",
		},
		"Non-JSON Content-Type": {
			method:      http.MethodPost,
			contentType: "application/ld+json",
			body:        strings.NewReader(baseBody),
			wantStatus:  http.StatusUnsupportedMediaType,
			wantAllow:   "",
		},
		"Body exceeding maxBodyBytes": {
			method:      http.MethodPost,
			contentType: "application/json",
			body:        strings.NewReader(baseBody + strings.Repeat(" ", int(proxy.DefaultMaxBodyBytes)-len(baseBody)+1)),
			wantStatus:  http.StatusRequestEntityTooLarge,
			wantAllow:   "",
		},
		"Failing body read": {
			method:      http.MethodPost,
			contentType: "application/json",
			body:        iotest.ErrReader(errors.New("read failed")),
			wantStatus:  http.StatusBadRequest,
			wantAllow:   "",
		},
	}

	for name, tc := range tableHTTP {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			forwarder := &stubForwarder{
				forwardFn: func(_ context.Context, _ *rpc.Request) (*rpc.Response, error) {
					return &rpc.Response{
						JSONRPC: "2.0",
						Result:  json.RawMessage(`"Mock"`),
						ID:      json.RawMessage(`"1"`),
					}, nil
				},
			}
			h := newTestHandler(t, forwarder, proxy.DefaultMaxBodyBytes)

			req := httptest.NewRequest(tc.method, "/", tc.body)
			if tc.contentType != "" {
				req.Header.Set("Content-Type", tc.contentType)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if forwarder.calls != 0 {
				t.Fatalf("calls: got %d, want 0", forwarder.calls)
			}

			if allow := rec.Header().Get("Allow"); allow != tc.wantAllow {
				t.Fatalf(`HTTP "Allow": got %q, want %q`, allow, tc.wantAllow)
			}

			if rec.Code != tc.wantStatus {
				t.Fatalf("HTTP response code: got %d, want %d", rec.Code, tc.wantStatus)
			}
		})
	}

	tableJSONRPC := map[string]struct {
		body        string
		forwardFn   func(ctx context.Context, req *rpc.Request) (*rpc.Response, error)
		wantCalls   int
		wantErrCode int
		wantID      string
		wantMsg     string
	}{
		"Malformed JSON": {
			body:        `{"jsonrpc":`,
			forwardFn:   nil,
			wantCalls:   0,
			wantErrCode: rpc.CodeParseError,
			wantID:      "null",
			wantMsg:     rpc.StatusText(rpc.CodeParseError),
		},
		"Trailing garbage": {
			body:        baseBody + "garbage",
			forwardFn:   nil,
			wantCalls:   0,
			wantErrCode: rpc.CodeParseError,
			wantID:      "null",
			wantMsg:     rpc.StatusText(rpc.CodeParseError),
		},
		"Wrong JSON type": {
			body:        `{"jsonrpc": "2.0", "method": 123, "id": "1"}`,
			forwardFn:   nil,
			wantCalls:   0,
			wantErrCode: rpc.CodeInvalidRequest,
			wantID:      "null",
			wantMsg:     rpc.StatusText(rpc.CodeInvalidRequest),
		},
		"Validation Error (valid ID)": {
			body:        `{"jsonrpc": "1.3", "method": "mock", "id": "1"}`,
			forwardFn:   nil,
			wantCalls:   0,
			wantErrCode: rpc.CodeInvalidRequest,
			wantID:      `"1"`,
			wantMsg:     "",
		},
		"Validation Error (invalid ID)": {
			body:        `{"jsonrpc": "2.0", "method": "mock", "id": true}`,
			forwardFn:   nil,
			wantCalls:   0,
			wantErrCode: rpc.CodeInvalidRequest,
			wantID:      "null",
			wantMsg:     "",
		},
		"Validation Error (missing ID -> notification)": {
			body:        `{"jsonrpc": "2.0", "method": "mock"}`,
			forwardFn:   nil,
			wantCalls:   0,
			wantErrCode: rpc.CodeInvalidRequest,
			wantID:      "null",
			wantMsg:     "",
		},
		"Upstream error": {
			body: baseBody,
			forwardFn: func(ctx context.Context, req *rpc.Request) (*rpc.Response, error) {
				return nil, errors.New("dial tcp 10.0.0.5:8545: connection refused")
			},
			wantCalls:   1,
			wantErrCode: rpc.CodeUpstreamUnavailable,
			wantID:      `"1"`,
			wantMsg:     rpc.StatusText(rpc.CodeUpstreamUnavailable),
		},
		"Nil upstream response": {
			body: baseBody,
			forwardFn: func(ctx context.Context, req *rpc.Request) (*rpc.Response, error) {
				return nil, nil
			},
			wantCalls:   1,
			wantErrCode: rpc.CodeInternalError,
			wantID:      `"1"`,
			wantMsg:     rpc.StatusText(rpc.CodeInternalError),
		},
		"JSON-RPC batch array rejected": {
			body:        `[{"jsonrpc": "2.0", "method": "eth_blockNumber", "id": 1}]`,
			forwardFn:   nil,
			wantCalls:   0,
			wantErrCode: rpc.CodeInvalidRequest,
			wantID:      "null",
			wantMsg:     rpc.StatusText(rpc.CodeInvalidRequest),
		},
		"Empty batch array rejected": {
			body:        `[]`,
			forwardFn:   nil,
			wantCalls:   0,
			wantErrCode: rpc.CodeInvalidRequest,
			wantID:      "null",
			wantMsg:     rpc.StatusText(rpc.CodeInvalidRequest),
		},
	}

	for name, tc := range tableJSONRPC {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			forwarder := &stubForwarder{
				forwardFn: tc.forwardFn,
			}
			h := newTestHandler(t, forwarder, proxy.DefaultMaxBodyBytes)

			rec := doPost(t, h, tc.body)

			if rec.Code != http.StatusOK {
				t.Fatalf("HTTP Code: got %d, want %d", rec.Code, http.StatusOK)
			}

			if contentType := rec.Header().Get("Content-Type"); contentType != "application/json" {
				t.Fatalf("Content-Type: got %q, want application/json", contentType)
			}

			var resp rpc.Response
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("JSON unmarshal failed: %v\n%v", err, rec.Body.String())
			}

			if resp.Error == nil {
				t.Fatalf("JSON-RPC with nil error:\n%+v", resp)
			}

			if resp.JSONRPC != "2.0" {
				t.Fatalf(`response jsonrpc: got %q, want "2.0"`, resp.JSONRPC)
			}

			if len(resp.Result) != 0 {
				t.Fatalf("Result is not empty:\n%q\n", string(resp.Result))
			}

			if forwarder.calls != tc.wantCalls {
				t.Fatalf("calls: got %d, want %d", forwarder.calls, tc.wantCalls)
			}

			if resp.Error.Code != tc.wantErrCode {
				t.Fatalf("Error code: got %d, want %d", resp.Error.Code, tc.wantErrCode)
			}

			if string(resp.ID) != tc.wantID {
				t.Fatalf("Response ID: got %q, want %q", string(resp.ID), tc.wantID)
			}

			if resp.Error.Message == "" {
				t.Fatalf("Empty response message:\n%v\n", resp.Error)
			}

			if tc.wantMsg != "" && resp.Error.Message != tc.wantMsg {
				t.Fatalf("Response Error Message: got %q, want %q", resp.Error.Message, tc.wantMsg)
			}
		})
	}

	tableSuccess := []string{
		"application/json",
		"application/json; charset=utf-8",
	}

	for _, contentType := range tableSuccess {
		t.Run(contentType, func(t *testing.T) {
			t.Parallel()
			forwarder := &stubForwarder{
				forwardFn: func(_ context.Context, _ *rpc.Request) (*rpc.Response, error) {
					return &rpc.Response{
						JSONRPC: "2.0",
						Result:  json.RawMessage(`"mockResult"`),
						ID:      json.RawMessage(`"1"`),
					}, nil
				},
			}
			h := newTestHandler(t, forwarder, proxy.DefaultMaxBodyBytes)

			taggedCtx := context.WithValue(context.Background(), ctxKey{}, "mockTag")
			body := `{"jsonrpc": "2.0", "method": "mockMethod", "params": [1, 2, 7], "id": "1"}`
			req := httptest.NewRequestWithContext(taggedCtx, http.MethodPost, "/", strings.NewReader(body))
			req.Header.Set("Content-Type", contentType)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("HTTP Code: got %d, want %d", rec.Code, http.StatusOK)
			}

			if got := rec.Header().Get("Content-Type"); got != "application/json" {
				t.Fatalf("Content-Type: got %q, want application/json", got)
			}

			if forwarder.calls != 1 {
				t.Fatalf("calls: got %d, want 1\n%v", forwarder.calls, rec.Body.String())
			}

			if got := forwarder.gotCtx.Value(ctxKey{}); got != "mockTag" {
				t.Fatalf("ctx value: got %v, want %q", got, "mockTag")
			}

			if got := forwarder.gotReq.JSONRPC; got != "2.0" {
				t.Fatalf("request jsonrpc: got %q, want %q", got, "2.0")
			}

			if got := forwarder.gotReq.Method; got != "mockMethod" {
				t.Fatalf("request method: got %q, want %q", got, "mockMethod")
			}

			if got := forwarder.gotReq.Params; string(got) != "[1, 2, 7]" {
				t.Fatalf("request params: got %q, want %q", string(got), "[1, 2, 7]")
			}

			if got := forwarder.gotReq.ID; string(got) != `"1"` {
				t.Fatalf("request ID: got %v, want %q", string(got), `"1"`)
			}

			var resp rpc.Response
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("JSON unmarshal failed: %v\n%v", err, rec.Body.String())
			}

			if resp.Error != nil {
				t.Fatalf("JSON-RPC with non-nil error:\n%+v", resp)
			}

			if resp.JSONRPC != "2.0" {
				t.Fatalf(`response jsonrpc: got %q, want "2.0"`, resp.JSONRPC)
			}

			if got := string(resp.Result); got != `"mockResult"` {
				t.Fatalf("response result: got %q, want %q", got, `"mockResult"`)
			}

			if got := string(resp.ID); got != `"1"` {
				t.Fatalf("Response ID: got %q, want %q", got, `"1"`)
			}
		})
	}

	t.Run("Response Marshal", func(t *testing.T) {
		t.Parallel()
		forwarder := &stubForwarder{
			forwardFn: func(ctx context.Context, req *rpc.Request) (*rpc.Response, error) {
				return &rpc.Response{
					JSONRPC: "2.0",
					Result:  json.RawMessage(`{invalid`),
					ID:      json.RawMessage(`"1"`),
				}, nil
			},
		}
		h := newTestHandler(t, forwarder, proxy.DefaultMaxBodyBytes)
		rec := doPost(t, h, baseBody)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("HTTP Code: got %d, want %d", rec.Code, http.StatusInternalServerError)
		}

		if forwarder.calls != 1 {
			t.Fatalf("calls: got %d, want 1", forwarder.calls)
		}

		if got := rec.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
			t.Fatalf("response Content-Type: got %q, want %q", got, "text/plain; charset=utf-8")
		}
	})

	t.Run("Upstream JSON-RPC error passed through verbatim", func(t *testing.T) {
		t.Parallel()
		forwarder := &stubForwarder{
			forwardFn: func(_ context.Context, _ *rpc.Request) (*rpc.Response, error) {
				return &rpc.Response{
					JSONRPC: "2.0",
					Error: &rpc.RPCError{
						Code:    -32000,
						Message: "execution reverted",
						Data:    json.RawMessage(`"0x08c379a0"`),
					},
					ID: json.RawMessage(`"1"`),
				}, nil
			},
		}
		h := newTestHandler(t, forwarder, proxy.DefaultMaxBodyBytes)
		rec := doPost(t, h, baseBody)

		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP Code: got %d, want %d", rec.Code, http.StatusOK)
		}

		var resp rpc.Response
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("JSON unmarshal failed: %v", err)
		}
		if resp.Error == nil {
			t.Fatalf("expected non-nil RPC error, got %+v", resp)
		}
		if resp.Error.Code != -32000 || resp.Error.Message != "execution reverted" || string(resp.Error.Data) != `"0x08c379a0"` {
			t.Fatalf("upstream RPC error altered: got %+v", resp.Error)
		}
		if string(resp.ID) != `"1"` {
			t.Fatalf("Response ID: got %q, want %q", string(resp.ID), `"1"`)
		}
	})

	t.Run("Client context cancellation suppresses error log and response", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		forwarder := &stubForwarder{
			forwardFn: func(reqCtx context.Context, _ *rpc.Request) (*rpc.Response, error) {
				cancel()
				return nil, reqCtx.Err()
			},
		}

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelError}))
		h, err := proxy.NewHandler(forwarder, logger, proxy.DefaultMaxBodyBytes)
		if err != nil {
			t.Fatalf("NewHandler() unexpected error: %v", err)
		}

		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", strings.NewReader(baseBody))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Body.Len() != 0 {
			t.Fatalf("expected empty body on client cancel, got %q", rec.Body.String())
		}
		if logBuf.Len() != 0 {
			t.Fatalf("expected no error logs on client cancel, got %q", logBuf.String())
		}
	})
}

func doPost(t *testing.T, h http.Handler, payload string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func newTestHandler(t *testing.T, forwarder *stubForwarder, maxBodyBytes int64) *proxy.Handler {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	h, err := proxy.NewHandler(forwarder, logger, maxBodyBytes)

	if h == nil || err != nil {
		t.Fatalf(
			"NewHandler(stubForwarder, slog, %d) = (%v, %v), want (non-nil handler, nil error)",
			maxBodyBytes,
			h,
			err)
	}

	return h
}
