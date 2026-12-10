package rpc

import (
	"bytes"
	"fmt"
	"strings"
)

// Standard JSON-RPC 2.0 and proxy server error codes.
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603

	// CodeUpstreamUnavailable is returned by ethgate when no healthy upstream can serve the request.
	CodeUpstreamUnavailable = -32000
)

// Error implements the standard error interface.
func (e *RPCError) Error() string {
	return fmt.Sprintf("jsonrpc error %d: %s", e.Code, e.Message)
}

// Validate checks that the request conforms to the JSON-RPC 2.0 envelope rules.
func (r *Request) Validate() error {
	if r.JSONRPC != "2.0" {
		return &RPCError{Code: CodeInvalidRequest, Message: "invalid jsonrpc version"}
	}
	if r.Method == "" {
		return &RPCError{Code: CodeInvalidRequest, Message: "missing method"}
	}
	if strings.HasPrefix(r.Method, "rpc.") {
		return &RPCError{Code: CodeInvalidRequest, Message: "reserved method prefix"}
	}

	id := bytes.TrimSpace(r.ID)
	if len(id) == 0 {
		return &RPCError{Code: CodeInvalidRequest, Message: "missing id: notifications are not supported"}
	}
	if id[0] == '{' || id[0] == '[' || id[0] == 't' || id[0] == 'f' {
		return &RPCError{Code: CodeInvalidRequest, Message: "invalid id type"}
	}

	params := bytes.TrimSpace(r.Params)
	if len(params) > 0 && params[0] != '[' && params[0] != '{' {
		return &RPCError{Code: CodeInvalidRequest, Message: "params must be an array or object"}
	}

	return nil
}
