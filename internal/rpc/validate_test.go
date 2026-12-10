package rpc_test

import (
	"encoding/json"
	"errors"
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
			var rpcError *rpc.RPCError
			if !errors.As(err, &rpcError) || rpcError.Code != tc.wantErrCode {
				t.Fatalf("got %v, want code %d", err, tc.wantErrCode)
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
