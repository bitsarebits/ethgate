package rpc

import (
	"bytes"
	"encoding/json"
	"errors"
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

// StatusText returns the standard JSON-RPC 2.0 error message for code, or an empty string if unknown.
func StatusText(code int) string {
	switch code {
	case CodeParseError:
		return "Parse error"
	case CodeInvalidRequest:
		return "Invalid Request"
	case CodeMethodNotFound:
		return "Method not found"
	case CodeInvalidParams:
		return "Invalid params"
	case CodeInternalError:
		return "Internal error"
	case CodeUpstreamUnavailable:
		return "Upstream unavailable"
	default:
		if code <= -32000 && code >= -32099 {
			return "Server error"
		}
		return ""
	}
}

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

	if msg := validateID(r.ID); msg != "" {
		return &RPCError{Code: CodeInvalidRequest, Message: msg}
	}

	params := bytes.TrimSpace(r.Params)
	if len(params) > 0 && (!json.Valid(params) || (params[0] != '[' && params[0] != '{')) {
		return &RPCError{Code: CodeInvalidRequest, Message: "params must be an array or object"}
	}

	return nil
}

// Validate checks that the response conforms to the JSON-RPC 2.0 envelope rules.
func (r *Response) Validate() error {
	if r.JSONRPC != "2.0" {
		return errors.New("invalid jsonrpc version")
	}

	if msg := validateID(r.ID); msg != "" {
		return errors.New(msg)
	}

	hasRes := len(bytes.TrimSpace(r.Result)) > 0
	hasErr := r.Error != nil
	if !hasRes && !hasErr {
		return errors.New("response missing both result and error")
	}

	if hasRes && hasErr {
		return errors.New("response contains both result and error")
	}

	return nil
}

// IsValidID reports whether id is a non-empty, valid JSON-RPC 2.0 request/response ID.
func IsValidID(id json.RawMessage) bool {
	return validateID(id) == ""
}

// validateID checks whether id is a valid JSON-RPC 2.0 request/response ID and returns
// an error message if invalid, or an empty string if valid.
func validateID(id json.RawMessage) string {
	id = bytes.TrimSpace(id)
	if len(id) == 0 {
		return "missing id"
	}
	if !json.Valid(id) {
		return "invalid id"
	}
	switch id[0] {
	case '"', 'n', '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return ""
	default:
		return "invalid id type"
	}
}
