# ethgate

[![Go](https://github.com/bitsarebits/ethgate/actions/workflows/ci.yml/badge.svg)](https://github.com/bitsarebits/ethgate/actions/workflows/ci.yml)

`ethgate` is a work-in-progress Ethereum JSON-RPC 2.0 HTTP proxy written in Go.

The goal is to sit between clients (dApps, indexers, scripts) and one or more Ethereum RPC providers to handle failover, circuit breaking, finalized-only caching, and live block streaming over gRPC.

> **Status:** Work in progress. Currently supports proxying single JSON-RPC 2.0 requests to a single upstream node. Multi-upstream pooling, caching, and gRPC features are not implemented yet.

## Current Features

- HTTP `POST /` endpoint enforcing JSON-RPC 2.0 request and response envelopes (single requests only; batch arrays and notifications are rejected).
- Configurable incoming request body limits and upstream response size limits.
- Upstream HTTP client with connection pooling, redirect blocking, and automatic redaction of endpoint URLs/API keys from transport and config errors.
- Configuration via YAML file and `ETHGATE_*` environment variables.
- Structured JSON logging (`log/slog`) to stdout.
- Graceful shutdown on `SIGINT` and `SIGTERM` with a configurable drain timeout.

## Planned

- [ ] Multi-upstream pool with background health checks (`eth_blockNumber` and `finalized` head-lag tracking), read failover, and safe write routing (`eth_sendRawTransaction` without blind retries)
- [ ] Per-upstream circuit breaker (`Closed` / `Open` / `Half-Open`)
- [ ] Reorg-aware bounded in-memory LRU cache (finalized data only) and `singleflight` request deduplication
- [ ] gRPC control plane (`GetStatus`, `AddUpstream`, `RemoveUpstream`), `WatchBlocks` streaming RPC, and `ethgate-cli`
- [ ] Prometheus `/metrics`, `pprof`, multi-stage `Dockerfile`, `docker-compose.yml`, and load benchmarks

## Requirements

- Go (see `go.mod` for the toolchain version)
- `golangci-lint` (optional, for `make lint`)

## Quickstart

Build the binary:

```bash
make build
```

Run with the example config and override the upstream URL via environment variable (avoid putting real API keys into tracked YAML files):

```bash
ETHGATE_UPSTREAM_URL="https://ethereum-sepolia-rpc.publicnode.com" \
  ./bin/ethgate -config ./configs/ethgate.example.yaml
```

You can also run without a config file by passing only `ETHGATE_UPSTREAM_URL`:

```bash
ETHGATE_UPSTREAM_URL="https://ethereum-sepolia-rpc.publicnode.com" ./bin/ethgate
```

Send a JSON-RPC request:

```bash
curl -s http://localhost:8080/ \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","method":"eth_chainId","params":[],"id":1}'
```

Example response:

```json
{"jsonrpc":"2.0","result":"0xaa36a7","id":1}
```

## Configuration

Precedence: `ETHGATE_*` environment variables > YAML file > built-in defaults.

See [`configs/ethgate.example.yaml`](configs/ethgate.example.yaml) for an annotated template.

| YAML key | Environment variable | Default | Description |
| --- | --- | --- | --- |
| `server.listen_addr` | `ETHGATE_SERVER_LISTEN_ADDR` | `:8080` | TCP address to bind (`host:port`) |
| `server.shutdown_timeout` | `ETHGATE_SERVER_SHUTDOWN_TIMEOUT` | `10s` | Max duration to drain in-flight requests on shutdown |
| `server.log_level` | `ETHGATE_SERVER_LOG_LEVEL` | `info` | Log level: `debug`, `info`, `warn`, `error` |
| `proxy.max_body_bytes` | `ETHGATE_PROXY_MAX_BODY_BYTES` | `1048576` | Max incoming request body size in bytes (1 MiB) |
| `upstream.url` | `ETHGATE_UPSTREAM_URL` | *(required)* | Upstream Ethereum JSON-RPC `http`/`https` URL |
| `upstream.name` | `ETHGATE_UPSTREAM_NAME` | URL host | Label used in logs and errors |
| `upstream.timeout` | `ETHGATE_UPSTREAM_TIMEOUT` | `10s` | Per-request upstream HTTP timeout |
| `upstream.max_response_bytes` | `ETHGATE_UPSTREAM_MAX_RESPONSE_BYTES` | `10485760` | Max upstream response body size in bytes (10 MiB) |

## Development

```bash
make test       # run unit tests
make test-race  # run unit tests with race detector and coverage
make lint       # run golangci-lint
make clean      # remove bin/
```

## License

See [LICENSE](LICENSE).
