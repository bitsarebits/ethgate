package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"

	"github.com/bitsarebits/ethgate/internal/rpc"
)

// Forwarder sends a validated JSON-RPC request to an upstream Ethereum node.
type Forwarder interface {
	Forward(ctx context.Context, req *rpc.Request) (*rpc.Response, error)
}

// Handler serves incoming Ethereum JSON-RPC requests over HTTP.
type Handler struct {
	forwarder    Forwarder
	logger       *slog.Logger
	maxBodyBytes int64
}

// DefaultMaxBodyBytes is the default maximum incoming JSON-RPC HTTP request body size (1 MiB).
const DefaultMaxBodyBytes = 1024 * 1024

// NewHandler constructs a Handler with safe defaults for logger and maxBodyBytes.
// It returns an error if forwarder is nil.
func NewHandler(forwarder Forwarder, logger *slog.Logger, maxBodyBytes int64) (*Handler, error) {
	if forwarder == nil {
		return nil, errors.New("proxy: forwarder must not be nil")
	}

	if logger == nil {
		logger = slog.Default()
	}

	if maxBodyBytes <= 0 {
		maxBodyBytes = DefaultMaxBodyBytes
	}

	return &Handler{
		forwarder:    forwarder,
		logger:       logger,
		maxBodyBytes: maxBodyBytes,
	}, nil
}

// ServeHTTP enforces HTTP boundary checks, decodes and validates the JSON-RPC
// request, forwards it upstream, and writes the JSON-RPC response.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeHTTPError(w, http.StatusMethodNotAllowed)
		return
	}

	if !isJSONContentType(r.Header.Get("Content-Type")) {
		writeHTTPError(w, http.StatusUnsupportedMediaType)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, h.maxBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeHTTPError(w, http.StatusRequestEntityTooLarge)
			return
		}
		h.logger.Error("failed to read request body", "err", err)
		writeHTTPError(w, http.StatusBadRequest)
		return
	}

	var req rpc.Request
	if err := json.Unmarshal(body, &req); err != nil {
		errCode := rpc.CodeParseError
		if _, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
			errCode = rpc.CodeInvalidRequest
		}

		h.writeRPCError(w, json.RawMessage("null"), buildRPCError(errCode))
		return
	}

	if err := req.Validate(); err != nil {
		rpcErr, ok := errors.AsType[*rpc.RPCError](err)
		if !ok {
			rpcErr = buildRPCError(rpc.CodeInvalidRequest)
		}

		id := req.ID
		if !rpc.IsValidID(req.ID) {
			id = json.RawMessage("null")
		}

		h.writeRPCError(w, id, rpcErr)
		return
	}

	resp, err := h.forwarder.Forward(r.Context(), &req)
	if err != nil {
		if errors.Is(r.Context().Err(), context.Canceled) {
			h.logger.Debug("client request canceled", "method", req.Method, "err", r.Context().Err())
			return
		}
		h.logger.Error("upstream request failed", "method", req.Method, "err", err)
		h.writeRPCError(w, req.ID, buildRPCError(rpc.CodeUpstreamUnavailable))
		return
	}

	if resp == nil {
		h.logger.Error("internal error while forwarding to upstream node", "method", req.Method)
		h.writeRPCError(w, req.ID, buildRPCError(rpc.CodeInternalError))
		return
	}

	h.writeJSON(w, resp)
}

// writeJSON marshals resp to JSON and writes it with HTTP 200 OK.
func (h *Handler) writeJSON(w http.ResponseWriter, resp *rpc.Response) {
	body, err := json.Marshal(resp)
	if err != nil {
		h.logger.Error("failed to marshal json-rpc response", "err", err)
		writeHTTPError(w, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	body = append(body, '\n')
	if _, err := w.Write(body); err != nil {
		h.logger.Error("failed to write http response", "err", err)
	}
}

// writeHTTPError writes a plain-text HTTP error response prefixed with "proxy:".
func writeHTTPError(w http.ResponseWriter, status int) {
	http.Error(
		w,
		fmt.Sprintf(
			"proxy: %d %s",
			status,
			http.StatusText(status),
		),
		status,
	)
}

// writeRPCError wraps rpcErr in a JSON-RPC 2.0 response envelope and writes it.
func (h *Handler) writeRPCError(w http.ResponseWriter, id json.RawMessage, rpcErr *rpc.RPCError) {
	h.writeJSON(w, &rpc.Response{
		JSONRPC: "2.0",
		Error:   rpcErr,
		ID:      id,
	})
}

// buildRPCError constructs an RPCError using code and its standard status text.
func buildRPCError(code int) *rpc.RPCError {
	return &rpc.RPCError{
		Code:    code,
		Message: rpc.StatusText(code),
	}
}

// isJSONContentType reports whether header has an "application/json" media type.
func isJSONContentType(header string) bool {
	mediaType, _, err := mime.ParseMediaType(header)
	return err == nil && mediaType == "application/json"
}
