<div align="center">

# Trajecta

**The Agent Trajectory & Traffic Engine**

Turn real LLM API traffic into replayable, auditable, reviewable test assets.

[![Go CI](https://github.com/kingfs/Trajecta/actions/workflows/ci.yml/badge.svg)](https://github.com/kingfs/Trajecta/actions/workflows/ci.yml)
[![Latest tag](https://img.shields.io/github/v/tag/kingfs/Trajecta?color=blue)](https://github.com/kingfs/Trajecta/tags)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](./LICENSE)
[![Go Version](https://img.shields.io/github/go-mod/go-version/kingfs/Trajecta)](./go.mod)

English | [简体中文](./README.md)

<img src="./images/en/monitor-overview.png" alt="Trajecta Monitor overview (dark theme)" width="900">
<img src="./images/en/monitor-overview-light.png" alt="Trajecta Monitor overview (light theme)" width="900">

</div>

## Why Trajecta

Testing LLM applications is hard. Real calls are slow, cost money, and return different results every run. Hand-written mocks drift away from the real upstream and throw away exactly the parts that break in production: stream chunks, tool calls, token usage, status codes, and latency.

Trajecta is a **local-first record/replay proxy**. Point your SDK or CLI at it during development: requests are forwarded to the real upstream as usual while the complete HTTP exchange is written to disk byte-for-byte as a `.http` cassette. Attach `pkg/replay` to a unit test later and the same exchange replays offline — no network, no API key, no cost, deterministic results.

- **Records the real bytes** — request and response payloads, SSE chunks, status codes, and timings, stored verbatim
- **Replays for free** — `replay.NewTransport()` plugs into any SDK's `http.Client`
- **Readable and diffable** — cassettes are text: review them in a PR, edit them by hand, commit them with your tests
- **Trajectories you can see** — the monitor parses every trace into one timeline: messages, tool calls, tokens, routing decisions
- **Clear source of truth** — cassettes are authoritative for recorded traffic; the application database (Postgres in production, SQLite locally) is the derived index for trace lists and aggregates and the authoritative store for channels, credentials, routing and Responses state

## Highlights

| Capability | Description |
| --- | --- |
| Transparent proxy | Records and forwards OpenAI Chat Completions, OpenAI Responses, Anthropic Messages, Google GenAI, Vertex and other protocol families |
| Offline replay | `pkg/replay` implements `http.RoundTripper`; tests need no network and no API key |
| Stream fidelity | SSE data is stored chunk by chunk and replayed in its original chunk order, with no artificial pacing or timing simulation |
| Record format | `LLM_PROXY_V3` compact prelude plus raw HTTP bytes; legacy V2 recordings stay readable |
| Monitor UI | Go-embedded React interface: request list, session grouping, trace detail, routing decisions, audit, an Argus-backed model inventory and channel management |
| Client detection | Classifies the client harness behind a request (Claude Code, Codex, Gemini CLI, Cline, Cursor, ...) from headers and URL only (never the body), tags the trace and supports `?harness=` filtering; the classification never rewrites traffic |
| Trajectory parsing | Cassettes are parsed into an Observation IR that yields findings such as dangerous tool calls and sensitive data |
| Session export | Export a session's cumulative history as ATIF v1.8 JSONL |
| Agent interface | An MCP server exposes 23 query, reanalysis and operation-audit tools so agents read trajectories instead of scraping HTML |
| Multi-upstream routing | Channel, weight, p2c and sticky routing, with model aliases and per-model capability overrides |
| Channel key pool | A channel can hold several API keys of the same kind, used in queue order; provider plugins classify quota/credit exhaustion so the spent key cools down and the next one takes over, and an all-cooling pool answers 429 + Retry-After on both the pass-through and local Responses paths; single-key channels keep their old behaviour |
| Storage tiers | Postgres in production (with checked-in SQL migrations), SQLite locally, cassettes always authoritative |
| Operation audit | Append-only `operation_audit_logs` records sensitive management writes (users, tokens, channels, settings, operations; including failures/denials), queryable from the Monitor, CLI and MCP, without storing passwords, tokens, API keys or bodies |
| Multi-deployment merge | `trajecta export` / `trajecta import` merge another deployment's recordings, channel configuration and analysis results; the bundle is encrypted by default, channels are matched by `base_url` + primary API key (extra API keys merge/dedupe by decrypted key), and re-importing only applies the delta |

## Quick Start

### Option 1: Docker Compose (recommended)

Requires Docker and Docker Compose.

```bash
git clone https://github.com/kingfs/Trajecta.git && cd Trajecta
cp .env.example .env          # set POSTGRES_PASSWORD
docker compose -f docker-compose.yml up -d
docker compose -f docker-compose.yml exec trajecta /app/bin/trajecta \
  -c /app/config/config.yaml auth init-user --username admin --password 'change-me-123'
```

- Monitor: <https://localhost:8443> (self-signed certificate; the browser will warn) — log in with the credentials above
- Proxy: <http://localhost:8080/v1> — point your SDK's `base_url` here; set `TRAJECTA_SERVER_TLS_CERT` / `TRAJECTA_SERVER_TLS_KEY` in `.env` for HTTPS

After signing in, configure upstream URLs and API keys on the `Channels` page, then create a personal token on the `Access -> API tokens` tab: use it as the SDK's `api_key` and your requests will be proxied and recorded. The two host ports come from `TRAJECTA_HOST_SERVER_PORT` (LLM proxy, default `8080`) and `TRAJECTA_HOST_MONITOR_PORT` (Monitor, default `8443`, HTTPS) in `.env`.

The commands above use the published images; the explicit `-f docker-compose.yml` keeps the local override out. To build from the checkout instead, run `docker compose up --build -d` (or `task docker:up`) from the repository root: Compose automatically layers `docker-compose.override.yml` and builds `trajecta:local`.

Task delivery uses an embedded NATS server by default and needs no extra container; set `TRAJECTA_QUEUE_BACKEND=memory` to use the non-durable in-process backend instead. To run a standalone NATS broker, enable `COMPOSE_PROFILES=nats`, set `TRAJECTA_QUEUE_BACKEND=nats` and switch to `external` mode in `.env` as described in [Async messaging and task queues](docs/NATS_QUEUE.md).

### Option 2: From source

Requires Go 1.27+, [Task](https://taskfile.dev) optional but recommended.

```bash
task build && task run                  # Postgres-first default: config/config.yaml
CONFIG=config/examples/local-sqlite.yaml task run   # local SQLite only
```

Without Task:

```bash
export TRAJECTA_DATABASE_DSN='postgres://trajecta:trajecta@localhost:5432/trajecta?sslmode=disable'
go run ./cmd/server -c config/config.yaml
```

### Option 3: Upgrading from llm-tracelab

The project was renamed to Trajecta in `v2.0.0`, and the application database moved to Postgres. Existing deployments use the dedicated migration binary (a dry run by default):

```bash
task build:go                    # builds the server binary `server` and the CLI `trajecta`
./trajecta upgrade env           # read-only: .env, effective config, discovered legacy databases
./trajecta upgrade --apply       # merge SQLite -> rewrite cassette magic -> validate -> archive
```

It reads `.env` and maps `LLM_TRACELAB_*` onto `TRAJECTA_*`, merges the legacy SQLite rows into Postgres (skipping primary-key and unique-key duplicates), replaces only the cassette prelude magic line, validates recordings structurally, and renames the legacy databases to `*.migrated` once every primary key is verified present. Update both `.env` and `docker-compose.yml`. Full steps: [migrating from llm-tracelab](./docs/LEGACY_MIGRATION.md); breaking changes and compatibility guarantees: [CHANGELOG](./CHANGELOG.md).

## Five Minutes: Record a Call, Replay It in a Test

**1. Send one real call through the proxy** (the token comes from the monitor's `Access -> API tokens` tab):

```bash
export TRAJECTA_TOKEN=sk-xxx
curl -s http://localhost:8080/v1/chat/completions \
  -H "Authorization: Bearer ${TRAJECTA_TOKEN}" \
  -H 'Content-Type: application/json' \
  -d '{"model":"gpt-4o-mini","messages":[{"role":"user","content":"Hello"}],"stream":true}'
```

**2. The proxy writes the exchange as a cassette** at `<output_dir>/<upstream host>/<model>/<yyyy>/<mm>/<dd>/<yyyyMMdd_HHmmss>_<ns>.http`:

```text
# trajecta/v3
# meta: {"version":"LLM_PROXY_V3","meta":{"request_id":"…","time":"…","model":"gpt-4o-mini",
#        "provider":"openai","operation":"chat.completions","endpoint":"/v1/chat/completions",
#        "method":"POST","status_code":200,"duration_ms":842,"ttft_ms":210,"routing_policy":"p2c"},
#        "layout":{"req_header_len":231,"req_body_len":96,"res_header_len":120,
#        "res_body_len":512,"is_stream":true},
#        "usage":{"prompt_tokens":18,"completion_tokens":42,"total_tokens":60}}
# event: {"type":"request","time":"…","method":"POST","url":"/v1/chat/completions","body_bytes":96}
# event: {"type":"response","time":"…","status_code":200,"is_stream":true,"body_bytes":512}
# event: {"type":"llm.output_text.delta","time":"…","is_stream":true,"message":"Hello"}
# event: {"type":"llm.usage","time":"…","attributes":{"total_tokens":60}}

POST /v1/chat/completions HTTP/1.1
Content-Type: application/json
Authorization: Bearer fake-key-logging

{"model":"gpt-4o-mini","messages":[{"role":"user","content":"Hello"}],"stream":true}

HTTP/1.1 200 OK
Content-Type: text/event-stream

data: {"choices":[{"delta":{"content":"Hello"}}]}
…
data: [DONE]
```

(The example is abridged; `…` marks omitted content. With the default `debug.mask_key: true`, the recorder replaces the `Authorization` value with `Bearer fake-key-logging` and the `api-key` / `x-api-key` / `x-goog-api-key` values with `fake-key-logging`; every other header and both bodies are stored verbatim, which is what makes replay faithful.)

**3. Replay that file in a unit test**, with no network and no API key:

```go
import (
    "context"
    "net/http"
    "testing"

    "github.com/kingfs/Trajecta/pkg/replay"
    "github.com/sashabaranov/go-openai"
)

func TestChat(t *testing.T) {
    cfg := openai.DefaultConfig("fake-key")
    cfg.BaseURL = "http://localhost/v1" // the URL does not matter, the transport intercepts it
    cfg.HTTPClient = &http.Client{
        Transport: replay.NewTransport("testdata/chat.http"),
    }
    client := openai.NewClientWithConfig(cfg)

    resp, err := client.CreateChatCompletion(context.Background(), openai.ChatCompletionRequest{
        Model:    "gpt-4o-mini",
        Messages: []openai.ChatCompletionMessage{{Role: "user", Content: "Hello"}},
    })
    if err != nil {
        t.Fatal(err)
    }
    _ = resp
}
```

Any SDK that goes through `http.Client` works the same way: swap the transport, change nothing else in your application code.

## Supported Upstreams

| Upstream / surface | Provider presets | Support |
| --- | --- | --- |
| OpenAI-compatible | `openai`, `openrouter`, `fireworks`, `together`, `groq`, `xai`, `deepseek`, `moonshot`, `cerebras`, `perplexity` and more | verified / compatible |
| OpenAI Responses | native `/v1/responses` pass-through, or translated to chat completions by the local runtime | verified |
| Anthropic Messages | `anthropic` | verified |
| Google GenAI | `google_genai`, `google`, `gemini` | verified |
| Vertex AI | `vertex` (`vertex_express` / `vertex_project_location`) | verified |
| Azure OpenAI | `azure` (v1 and deployment routing) | verified |
| vLLM | `vllm` | verified |

The official provider catalog is gated by channel plugins (all disabled by default). See [protocols and providers](./docs/PROTOCOLS_AND_PROVIDERS.md). Protocol conversion defaults to XIR and is enabled by default: selectable native candidates always win, with conversion only as a fallback for non-streaming chat/messages/gemini requests. Responses uses native passthrough or the local runtime, not forwarding conversion. See [protocol conversion](./docs/PROTOCOL_CONVERSION.md).

## Architecture

```text
   SDK / CLI / Codex / Claude Code
                │  OpenAI · Anthropic · Google · Vertex
                ▼
┌──────────────────────────────────────────────────────────┐
│ server serve                                           │
│                                                          │
│   proxy ──▶ router ──▶ upstream provider (channel/key/limit)
│     │         │                                          │
│     │         └──▶ routing decisions, sticky routes, failover
│     ▼                                                    │
│   recorder ──▶ .http cassette  ← source of truth for replay
│     │                                                    │
│     ├──▶ semantic parsing ──▶ Observation IR ──▶ findings │
│     └──▶ index ──▶ application DB (Postgres prod / SQLite) │
└──────────────────────────────────────────────────────────┘
       │                                   │
       ▼                                   ▼
  Monitor UI (go:embed)              MCP server
                                           │
                                           ▼
                              pkg/replay ──▶ offline unit tests
```

| Directory | Responsibility |
| --- | --- |
| `cmd/server` | Runtime binary entry point: `serve` (plus `version` and `completion`) |
| `internal/transfer` | Cross-deployment export/import bundle format, per-table readers/writers and merge semantics |
| `cmd/trajecta`, `internal/cli` | Operations CLI and the command contract both binaries share: upgrade, layout, db, auth, provider, models, audit, analyze, doctor, status… |
| `internal/proxy` | Reverse proxy, protocol entry normalization, streaming interception |
| `internal/recorder` | Cassette recording and persistence |
| `pkg/recordfile` | Record format parsing and writing (writes V3, reads V2 and the legacy magic) |
| `pkg/replay` | Replay `http.RoundTripper` for unit tests |
| `pkg/llm` | Cross-provider request/response, stream transcript and usage normalization |
| `internal/store` | Application database and metadata index |
| `internal/upstream`, `internal/channel` | Upstream resolution, channel configuration, capabilities and probing |
| `internal/responses` | Local Responses runtime, hosted tools, audit queries |
| `pkg/observe`, `internal/observeworker`, `internal/analyzer` | Semantic parsing pipeline and audit findings |
| `internal/monitor` | Monitor HTTP API and the embedded UI |
| `internal/mcpserver` | MCP tool surface |
| `internal/trajectory` | ATIF v1.8 session trajectory rebuild and export |

Data flow, concurrency guarantees and source-of-truth boundaries are documented in [docs/ARCHITECTURE.md](./docs/ARCHITECTURE.md) (Chinese).

## Documentation

| I want to… | Read |
| --- | --- |
| See what is implemented and what is not | [Implementation status](./docs/IMPLEMENTATION_STATUS.md) |
| Understand the code layout and data flow | [Architecture and code map](./docs/ARCHITECTURE.md) |
| Point an SDK or CLI at the proxy | [Proxy usage examples](./docs/PROXY_USAGE_EXAMPLES.md) |
| Add an upstream provider, see the protocol matrix | [Protocols and providers](./docs/PROTOCOLS_AND_PROVIDERS.md), [protocol reference](./docs/protocol-reference/README.md) |
| Manage channels, models, credentials and limits | [Routing, channels and credentials](./docs/ROUTING_AND_CREDENTIALS.md) |
| Keep real API keys, SSH private keys, national IDs and phone numbers away from the provider | [Secret masking](./docs/SECRET_MASKING.md) (Chinese) |
| Audit alerts for hidden characters, ANSI escapes, forged model delimiters, canaries, dangerous links, internal/metadata endpoints and encoded payloads | [Content safety DFAs](./docs/CONTENT_SECURITY_DFA.md) (Chinese) |
| Use Codex or the local Responses runtime | [Local Responses runtime](./docs/RESPONSES_RUNTIME.md) |
| Use the monitor | [Monitor guide](./docs/MONITOR_GUIDE.md) |
| Let an agent query trajectories over MCP | [MCP guide](./docs/MCP_GUIDE.md) |
| Deploy, migrate and retain data | [Storage and deployment](./docs/STORAGE_AND_DEPLOYMENT.md) |
| Tune and troubleshoot long-running Postgres | [PostgreSQL operations](./docs/POSTGRES_OPERATIONS.md) |
| Contribute, run tests and CI | [Development](./docs/DEVELOPMENT.md), [CONTRIBUTING](./CONTRIBUTING.md) |
| See what changed in each release | [CHANGELOG](./CHANGELOG.md) |
| Read the AI-oriented project conventions | [AGENTS.md](./AGENTS.md) |

The complete documentation index is [docs/README.md](./docs/README.md). Detailed reference documents are written in Chinese.

## Screenshots

<div align="center">
<img src="./images/en/monitor-traces.png" alt="Request list" width="46%">
<img src="./images/en/monitor-trace-detail.png" alt="Trace detail: timeline, protocol, audit and performance" width="46%">
<br>
<img src="./images/en/monitor-providers.png" alt="Provider and channel management" width="70%">
</div>

Trace detail has four main tabs: conversation, timeline, usage and raw data. Legacy `?tab=` names such as tools, resources, audit, trajectory, statistics, request and protocol still open the corresponding folds or sub-views. See the [Monitor guide](./docs/MONITOR_GUIDE.md).

## Project Status and Scope

For versions and release notes, see [GitHub Releases](https://github.com/kingfs/Trajecta/releases) and [CHANGELOG](./CHANGELOG.md). MIT licensed. Explicit non-goals:

- public multi-tenant relay, billing, top-up or subscription distribution
- Streaming protocol conversion and conversion of content that cannot be represented without loss; multimodal and semantic-field support depends on the engine and protocol pair. See [protocol conversion](./docs/PROTOCOL_CONVERSION.md).
- real execution lifecycles and container-level sandboxes for hosted `file_search` / `code_interpreter` / `computer_use`

The full comparison of scope and current implementation is in [docs/IMPLEMENTATION_STATUS.md](./docs/IMPLEMENTATION_STATUS.md).

## Contributing

Issues and pull requests are welcome. Before you start, read [CONTRIBUTING.md](./CONTRIBUTING.md): it covers the verification commands to run before submitting, the compatibility requirements for the record format, and the documentation rules (`docs/` describes current code facts only).

```bash
task check:quick     # formatting check, lint, short tests
task check:full      # adds full tests, e2e, race and a complete build
```

## License

[MIT](./LICENSE)
