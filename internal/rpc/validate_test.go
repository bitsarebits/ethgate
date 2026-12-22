package rpc_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/bitsarebits/ethgate/internal/rpc"
)

func TestValidateRequests(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		request     rpc.Request
		wantErrCode int
	}{
		"Array params & number ID": {
			request: rpc.Request{
				JSONRPC: "2.0",
				Method:  "mock",
				Params:  json.RawMessage("[]"),
				ID:      json.RawMessage("1"),
			},
			wantErrCode: 0,
		},
		"Object params & string ID": {
			request: rpc.Request{
				JSONRPC: "2.0",
				Method:  "mock",
				Params:  json.RawMessage("{}"),
				ID:      json.RawMessage(`"abc"`),
			},
			wantErrCode: 0,
		},
		"Omitted params & null ID": {
			request: rpc.Request{
				JSONRPC: "2.0",
				Method:  "mock",
				Params:  nil,
				ID:      json.RawMessage("null"),
			},
			wantErrCode: 0,
		},
		"Whitespace-padded fields": {
			request: rpc.Request{
				JSONRPC: "2.0",
				Method:  "mock",
				Params:  json.RawMessage(" []"),
				ID:      json.RawMessage(" 42"),
			},
			wantErrCode: 0,
		},
		"Wrong version": {
			request: rpc.Request{
				JSONRPC: "1.7",
				Method:  "mock",
				Params:  json.RawMessage("[]"),
				ID:      json.RawMessage("1"),
			},
			wantErrCode: rpc.CodeInvalidRequest,
		},
		"Empty version": {
			request: rpc.Request{
				JSONRPC: "",
				Method:  "mock",
				Params:  json.RawMessage("[]"),
				ID:      json.RawMessage("1"),
			},
			wantErrCode: rpc.CodeInvalidRequest,
		},
		"Empty method": {
			request: rpc.Request{
				JSONRPC: "2.0",
				Method:  "",
				Params:  json.RawMessage("[]"),
				ID:      json.RawMessage("1"),
			},
			wantErrCode: rpc.CodeInvalidRequest,
		},
		"Reserved method": {
			request: rpc.Request{
				JSONRPC: "2.0",
				Method:  "rpc.internal",
				Params:  json.RawMessage("[]"),
				ID:      json.RawMessage("1"),
			},
			wantErrCode: rpc.CodeInvalidRequest,
		},
		"Missing ID": {
			request: rpc.Request{
				JSONRPC: "2.0",
				Method:  "mock",
				Params:  json.RawMessage("[]"),
				ID:      nil,
			},
			wantErrCode: rpc.CodeInvalidRequest,
		},
		"Blank ID": {
			request: rpc.Request{
				JSONRPC: "2.0",
				Method:  "mock",
				Params:  json.RawMessage("[]"),
				ID:      json.RawMessage("  "),
			},
			wantErrCode: rpc.CodeInvalidRequest,
		},
		"Disallowed ID type \"{}\"": {
			request: rpc.Request{
				JSONRPC: "2.0",
				Method:  "mock",
				Params:  json.RawMessage("[]"),
				ID:      json.RawMessage("{}"),
			},
			wantErrCode: rpc.CodeInvalidRequest,
		},
		"Disallowed ID type \"[]\"": {
			request: rpc.Request{
				JSONRPC: "2.0",
				Method:  "mock",
				Params:  json.RawMessage("[]"),
				ID:      json.RawMessage("[]"),
			},
			wantErrCode: rpc.CodeInvalidRequest,
		},
		"Disallowed ID type \"true\"": {
			request: rpc.Request{
				JSONRPC: "2.0",
				Method:  "mock",
				Params:  json.RawMessage("[]"),
				ID:      json.RawMessage("true"),
			},
			wantErrCode: rpc.CodeInvalidRequest,
		},
		"Disallowed ID type \"false\"": {
			request: rpc.Request{
				JSONRPC: "2.0",
				Method:  "mock",
				Params:  json.RawMessage("[]"),
				ID:      json.RawMessage("false"),
			},
			wantErrCode: rpc.CodeInvalidRequest,
		},
		"Non-structured params \"123\"": {
			request: rpc.Request{
				JSONRPC: "2.0",
				Method:  "mock",
				Params:  json.RawMessage("123"),
				ID:      json.RawMessage("1"),
			},
			wantErrCode: rpc.CodeInvalidRequest,
		},
		"Non-structured params \"x\"": {
			request: rpc.Request{
				JSONRPC: "2.0",
				Method:  "mock",
				Params:  json.RawMessage(`"x"`),
				ID:      json.RawMessage("1"),
			},
			wantErrCode: rpc.CodeInvalidRequest,
		},
		"Non-structured params \"null\"": {
			request: rpc.Request{
				JSONRPC: "2.0",
				Method:  "mock",
				Params:  json.RawMessage("null"),
				ID:      json.RawMessage("1"),
			},
			wantErrCode: rpc.CodeInvalidRequest,
		},
		"Malformed array params": {
			request: rpc.Request{
				JSONRPC: "2.0",
				Method:  "mock",
				Params:  json.RawMessage("[invalid"),
				ID:      json.RawMessage("1"),
			},
			wantErrCode: rpc.CodeInvalidRequest,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := tc.request.Validate()
			if tc.wantErrCode == 0 {
				if err != nil {
					t.Fatalf("got %v but was expecting no errors", err)
				}
				return
			}

			if rpcErr, ok := errors.AsType[*rpc.RPCError](err); !ok || rpcErr.Code != tc.wantErrCode {
				t.Fatalf("got %v, want code %d", err, tc.wantErrCode)
			}
		})
	}
}

func TestValidateResponse(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		resp       rpc.Response
		wantErrMsg string
	}{
		"Wrong jsonrpc version": {
			resp: rpc.Response{
				JSONRPC: "1.7",
				Result:  json.RawMessage(`"MockResult"`),
				Error:   nil,
				ID:      json.RawMessage("1"),
			},
			wantErrMsg: "jsonrpc",
		},
		"Missing jsonrpc version": {
			resp: rpc.Response{
				Result: json.RawMessage(`"MockResult"`),
				Error:  nil,
				ID:     json.RawMessage("1"),
			},
			wantErrMsg: "jsonrpc",
		},
		"Missing ID": {
			resp: rpc.Response{
				JSONRPC: "2.0",
				Result:  json.RawMessage(`"MockResult"`),
				Error:   nil,
			},
			wantErrMsg: "id",
		},
		"Blank ID": {
			resp: rpc.Response{
				JSONRPC: "2.0",
				Result:  json.RawMessage(`"MockResult"`),
				Error:   nil,
				ID:      json.RawMessage("  "),
			},
			wantErrMsg: "id",
		},
		"Disallowed ID type \"{}\"": {
			resp: rpc.Response{
				JSONRPC: "2.0",
				Result:  json.RawMessage(`"MockResult"`),
				Error:   nil,
				ID:      json.RawMessage("{}"),
			},
			wantErrMsg: "id",
		},
		"Disallowed ID type \"[]\"": {
			resp: rpc.Response{
				JSONRPC: "2.0",
				Result:  json.RawMessage(`"MockResult"`),
				Error:   nil,
				ID:      json.RawMessage("[]"),
			},
			wantErrMsg: "id",
		},
		"Disallowed ID type \"true\"": {
			resp: rpc.Response{
				JSONRPC: "2.0",
				Result:  json.RawMessage(`"MockResult"`),
				Error:   nil,
				ID:      json.RawMessage("true"),
			},
			wantErrMsg: "id",
		},
		"Disallowed ID type \"false\"": {
			resp: rpc.Response{
				JSONRPC: "2.0",
				Result:  json.RawMessage(`"MockResult"`),
				Error:   nil,
				ID:      json.RawMessage("false"),
			},
			wantErrMsg: "id",
		},
		"Neither Result nor Error set": {
			resp: rpc.Response{
				JSONRPC: "2.0",
				ID:      json.RawMessage("1"),
			},
			wantErrMsg: "missing both",
		},
		"both Result and Error set": {
			resp: rpc.Response{
				JSONRPC: "2.0",
				Result:  json.RawMessage(`"MockResult"`),
				Error: &rpc.RPCError{
					Code:    rpc.CodeUpstreamUnavailable,
					Message: "MockError",
				},
				ID: json.RawMessage("1"),
			},
			wantErrMsg: "contains both",
		},
		"Valid Result": {
			resp: rpc.Response{
				JSONRPC: "2.0",
				Result:  json.RawMessage(`"MockResult"`),
				Error:   nil,
				ID:      json.RawMessage("1"),
			},
			wantErrMsg: "",
		},
		"Valid Error": {
			resp: rpc.Response{
				JSONRPC: "2.0",
				Result:  nil,
				Error: &rpc.RPCError{
					Code:    rpc.CodeUpstreamUnavailable,
					Message: "MockError",
				},
				ID: json.RawMessage("1"),
			},
			wantErrMsg: "",
		},
		"Valid null result": {
			resp: rpc.Response{
				JSONRPC: "2.0",
				Result:  json.RawMessage("null"),
				Error:   nil,
				ID:      json.RawMessage("1"),
			},
			wantErrMsg: "",
		},
		"Whitespace-only Result and nil Error": {
			resp: rpc.Response{
				JSONRPC: "2.0",
				Result:  json.RawMessage("  "),
				Error:   nil,
				ID:      json.RawMessage("1"),
			},
			wantErrMsg: "missing both",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := tc.resp.Validate()
			if err == nil && tc.wantErrMsg != "" {
				t.Fatalf("Error should contain %q but it's nil", tc.wantErrMsg)
			}

			if tc.wantErrMsg == "" && err != nil {
				t.Fatalf("got %q, want nil", err.Error())
			}

			if err != nil && !strings.Contains(err.Error(), tc.wantErrMsg) {
				t.Fatalf("got %q, should contain %q", err, tc.wantErrMsg)
			}
		})
	}
}

func TestRPCError_Error(t *testing.T) {
	t.Parallel()
	e := &rpc.RPCError{
		Code:    rpc.CodeParseError,
		Message: "Parse error",
	}

	want := "jsonrpc error -32700: Parse error"
	got := e.Error()
	if got != want {
		t.Fatalf(`got %q, want %q`, got, want)
	}
}

func TestStatusText(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		code int
		want string
	}{
		"Parse error": {
			code: rpc.CodeParseError,
			want: "Parse error",
		},
		"Invalid Request": {
			code: rpc.CodeInvalidRequest,
			want: "Invalid Request",
		},
		"Method not found": {
			code: rpc.CodeMethodNotFound,
			want: "Method not found",
		},
		"Invalid params": {
			code: rpc.CodeInvalidParams,
			want: "Invalid params",
		},
		"Internal error": {
			code: rpc.CodeInternalError,
			want: "Internal error",
		},
		"Upstream unavailable": {
			code: rpc.CodeUpstreamUnavailable,
			want: "Upstream unavailable",
		},
		"Server error bottom": {
			code: -32099,
			want: "Server error",
		},
		"Server error top": {
			code: -32001,
			want: "Server error",
		},
		"Below parse error": {
			code: -32701,
			want: "",
		},
		"Below internal error": {
			code: -32604,
			want: "",
		},
		"Above invalid request": {
			code: -32599,
			want: "",
		},
		"Below server error range": {
			code: -32100,
			want: "",
		},
		"Above server error range": {
			code: -31999,
			want: "",
		},
		"Zero code": {
			code: 0,
			want: "",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := rpc.StatusText(tc.code)
			if got != tc.want {
				t.Fatalf("StatusText(%d) = %q, want %q", tc.code, got, tc.want)
			}
		})
	}
}

func TestIsValidID(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		id   json.RawMessage
		want bool
	}{
		"Number ID": {
			id:   json.RawMessage("1"),
			want: true,
		},
		"String ID": {
			id:   json.RawMessage(`"abc"`),
			want: true,
		},
		"Null ID": {
			id:   json.RawMessage("null"),
			want: true,
		},
		"Whitespace-padded ID": {
			id:   json.RawMessage(" 42 "),
			want: true,
		},
		"Nil ID": {
			id:   nil,
			want: false,
		},
		"Empty ID": {
			id:   json.RawMessage(""),
			want: false,
		},
		"Whitespace-only ID": {
			id:   json.RawMessage("   "),
			want: false,
		},
		"Object ID": {
			id:   json.RawMessage("{}"),
			want: false,
		},
		"Array ID": {
			id:   json.RawMessage("[]"),
			want: false,
		},
		"Boolean true ID": {
			id:   json.RawMessage("true"),
			want: false,
		},
		"Boolean false ID": {
			id:   json.RawMessage("false"),
			want: false,
		},
		"Negative number ID": {
			id:   json.RawMessage("-1"),
			want: true,
		},
		"Empty string ID": {
			id:   json.RawMessage(`""`),
			want: true,
		},
		"Non-JSON token ID": {
			id:   json.RawMessage("mock"),
			want: false,
		},
		"Unclosed string ID": {
			id:   json.RawMessage(`"abc`),
			want: false,
		},
		"Trailing garbage ID": {
			id:   json.RawMessage("123abc"),
			want: false,
		},
		"Invalid null-like ID": {
			id:   json.RawMessage("nullx"),
			want: false,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := rpc.IsValidID(tc.id)
			if got != tc.want {
				t.Fatalf("IsValidID(%q) = %v, want %v", tc.id, got, tc.want)
			}
		})
	}
}
