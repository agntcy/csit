# A2A Interoperability CSIT

This component hosts cross-SDK A2A interoperability checks.

The suite is structured around shared Ginkgo behaviors and per-SDK harnesses. The behavior assertions are written once, expanded across client/server transport matrices, and the language-specific differences are isolated behind Go, Rust, .NET, and Python launchers or probes.

The current coverage includes a Rust/Go suite across JSON-RPC, HTTP+JSON, and gRPC; .NET-backed suites for Rust, Go, and Python across JSON-RPC and HTTP+JSON; and Python v1.0 suites for both Go and Rust across JSON-RPC, HTTP+JSON, and gRPC. Each client/server leg is split into shared behavior slices for unary and streaming requests, task lifecycle APIs, push-config semantics, and scenario parity.

All 12 Rust/Go client-server legs are green across JSON-RPC, HTTP+JSON, and gRPC. The Go and Rust fixtures expose push-config CRUD, and CSIT validates that path from both clients against both server targets across all three transports.

The Rust/.NET suite reuses the existing Rust fixture and Rust probe, adds CSIT-owned .NET fixture and probe binaries, and covers 8 legs: 4 JSON-RPC legs (`dotnet-dotnet`, `dotnet-rust`, `rust-dotnet`, `rust-rust-dotnet`) plus the same 4 legs over HTTP+JSON. This slice does not currently cover gRPC.

The Go/.NET suite reuses the existing Go fixture with the same CSIT-owned .NET fixture and probe binaries, and covers 8 legs: 4 JSON-RPC legs (`go-go`, `go-dotnet`, `dotnet-go`, `dotnet-dotnet`) plus the same 4 legs over HTTP+JSON. This slice does not currently cover gRPC.

The Python/Go suite adds a CSIT-owned Python server and probe built against `a2a-sdk` 1.0.0 or later (`a2aproject/a2a-python`). It now covers 12 legs: 4 JSON-RPC legs (`go-go`, `go-python`, `python-go`, `python-python`), the same 4 legs over HTTP+JSON, and the same 4 legs over gRPC.

The Rust/Python suite reuses the existing Rust fixture and probe together with the same CSIT-owned Python server and probe. It now covers 12 legs: 4 JSON-RPC legs (`rust-rust`, `rust-python`, `python-rust`, `python-python`), the same 4 legs over HTTP+JSON, and the same 4 legs over gRPC.

The Python/.NET suite reuses the same CSIT-owned Python server and probe together with the same .NET fixture and probe binaries. It currently covers 8 legs: 4 JSON-RPC legs (`python-python`, `python-dotnet`, `dotnet-python`, `dotnet-dotnet`) plus the same 4 legs over HTTP+JSON. This slice does not currently cover gRPC.

The Rust 1.1 suites (Rust 1.1/Go, Rust 1.1/Python, and Rust 1.1/Rust) add the A2A 1.1 behaviors on top of the same shared behaviors. They are described in [A2A 1.1 Coverage](#a2a-11-coverage).

Push-config is covered in the .NET-backed suites as well, but only the non-.NET server legs are expected to support push-config CRUD; the .NET-server legs are expected to return the current unsupported error. The default `task test` and `task integrations:a2a:test` entrypoints run the Rust/Go, Rust/.NET, Go/.NET, Python/Go, Rust/Python, Python/.NET, and the three Rust 1.1 suites.

Across the matrix, the scenarios validate the same core interoperability behavior:

- unary and streaming `SendMessage`
- message-only responses without task creation
- lifecycle methods across `GetTask`, `ListTasks`, and `CancelTask`
- failed-task responses
- multi-turn `TASK_STATE_INPUT_REQUIRED` continuations
- long-running completion after non-blocking sends
- artifact-rich streaming updates
- structured text + data + URL artifact payloads
- extended-agent-card discovery and skill metadata
- negative-path error semantics for missing and non-cancelable tasks
- successful push-config CRUD on supported server paths across the covered transports
- preservation of a mixed text plus structured-data request payload and message metadata through task history

The fixtures are intentionally small and deterministic so the suite can run the same way locally and in CI without depending on sibling SDK checkouts.

Each leg keeps its existing suite, transport, and pair labels for Task targets, and the shared behavior slices add dedicated Ginkgo labels (`behavior-core`, `behavior-task-streaming`, `behavior-lifecycle`, `behavior-push-config`, and `behavior-parity`; the 1.1 suites add `behavior-version`, `behavior-task-exchange`, `behavior-if-generation-match`, and `behavior-task-view`) so full legs and cross-leg behavior groups can be filtered independently.

The gRPC legs follow the same agent-card discovery path as the other transports: each fixture serves `/.well-known/agent-card.json` over HTTP and advertises a separate gRPC transport endpoint from that card.

The .NET-backed slices currently require a local `dotnet` CLI for the .NET 8 SDK because the CSIT harness builds the fixture and probe from published `A2A` and `A2A.AspNetCore` NuGet packages at test time.

The Rust 1.1 slices build `fixtures/rust-1-1` from a pinned commit of the `a2a-rs` `dev-1.1` branch, so they need network access to GitHub on the first build. The Rust 1.1/Go and Rust 1.1/Python slices also use the Go and Python fixtures above.

The Python/Go, Rust/Python, Rust 1.1/Python, and Python/.NET slices require [uv](https://docs.astral.sh/uv/) and Python 3.11+. The suite runs `uv sync` in `fixtures/python`, which installs the Python SDK fixture environment from `pyproject.toml` and `uv.lock` (`a2a-sdk` 1.0.0 or later). Set `UV` to the `uv` binary if it is not on your `PATH`.

## Matrix

Legend: ✅ covered by passing automated CSIT, ❌ not currently covered by this suite.

### SDK Pair Coverage

| SDK pair | JSON-RPC | HTTP+JSON | gRPC | Component task |
| --- | --- | --- | --- | --- |
| Rust/Go | ✅ | ✅ | ✅ | `task test:rust-go` |
| Rust/.NET | ✅ | ✅ | ❌ | `task test:rust-dotnet` |
| Go/.NET | ✅ | ✅ | ❌ | `task test:go-dotnet` |
| Python/Go | ✅ | ✅ | ✅ | `task test:python-go` |
| Rust/Python | ✅ | ✅ | ✅ | `task test:rust-python` |
| Python/.NET | ✅ | ✅ | ❌ | `task test:python-dotnet` |
| Rust 1.1/Go | ✅ | ✅ | ✅ | `task test:rust11-go` |
| Rust 1.1/Python | ✅ | ✅ | ✅ | `task test:rust11-python` |
| Rust 1.1/Rust | ✅ | ✅ | ✅ | `task test:rust11-rust` |

### Rust/Go Leg Coverage

| Client -> Server | JSON-RPC | HTTP+JSON | gRPC |
| --- | --- | --- | --- |
| Go -> Go | ✅ | ✅ | ✅ |
| Go -> Rust | ✅ | ✅ | ✅ |
| Rust -> Go | ✅ | ✅ | ✅ |
| Rust -> Rust | ✅ | ✅ | ✅ |

### Rust/.NET Leg Coverage

| Client -> Server | JSON-RPC | HTTP+JSON | gRPC |
| --- | --- | --- | --- |
| .NET -> .NET | ✅ | ✅ | ❌ |
| .NET -> Rust | ✅ | ✅ | ❌ |
| Rust -> .NET | ✅ | ✅ | ❌ |
| Rust -> Rust (Rust/.NET slice) | ✅ | ✅ | ❌ |

### Go/.NET Leg Coverage

| Client -> Server | JSON-RPC | HTTP+JSON | gRPC |
| --- | --- | --- | --- |
| Go -> Go (Go/.NET slice) | ✅ | ✅ | ❌ |
| Go -> .NET | ✅ | ✅ | ❌ |
| .NET -> Go | ✅ | ✅ | ❌ |
| .NET -> .NET (Go/.NET slice) | ✅ | ✅ | ❌ |

### Python/Go Leg Coverage

| Client -> Server | JSON-RPC | HTTP+JSON | gRPC |
| --- | --- | --- | --- |
| Go -> Go (Python/Go slice) | ✅ | ✅ | ✅ |
| Go -> Python | ✅ | ✅ | ✅ |
| Python -> Go | ✅ | ✅ | ✅ |
| Python -> Python | ✅ | ✅ | ✅ |

### Rust/Python Leg Coverage

| Client -> Server | JSON-RPC | HTTP+JSON | gRPC |
| --- | --- | --- | --- |
| Rust -> Rust (Rust/Python slice) | ✅ | ✅ | ✅ |
| Rust -> Python | ✅ | ✅ | ✅ |
| Python -> Rust | ✅ | ✅ | ✅ |
| Python -> Python (Rust/Python slice) | ✅ | ✅ | ✅ |

### Python/.NET Leg Coverage

| Client -> Server | JSON-RPC | HTTP+JSON | gRPC |
| --- | --- | --- | --- |
| Python -> Python (Python/.NET slice) | ✅ | ✅ | ❌ |
| Python -> .NET | ✅ | ✅ | ❌ |
| .NET -> Python | ✅ | ✅ | ❌ |
| .NET -> .NET (Python/.NET slice) | ✅ | ✅ | ❌ |

### Behavior Coverage

| Behavior | Rust/Go | Rust/.NET | Go/.NET | Python/Go | Rust/Python | Python/.NET |
| --- | --- | --- | --- | --- | --- | --- |
| Unary `SendMessage` | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Streaming `SendMessage` | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Message-only response path | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| `GetTask`, `ListTasks`, and `CancelTask` lifecycle | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Failed-task response path | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Multi-turn input-required continuation | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Long-running completion after non-blocking send | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Artifact-rich streaming updates | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Structured text + data + URL artifact payloads | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Extended-agent-card discovery | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Extended-card security-scheme metadata where present | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Missing-task and non-cancelable-task errors | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Mixed text + structured-data payload preserved through task history | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Push-config CRUD against Rust-server targets where covered | ✅ | ✅ | n/a | n/a | ✅ | n/a |
| Unsupported push-config response against .NET-server targets | n/a | ✅ | ✅ | n/a | n/a | ✅ |
| Push-config CRUD against Go- and Python-server targets where covered | n/a | n/a | ✅ | ✅ | ✅ | ✅ |

For the .NET-backed slices, the uncovered cells are the current gRPC gap. For push-config, a ✅ means the suite verifies the expected behavior for that leg: CRUD succeeds on supported Go, Rust, or Python server targets, and the current unsupported error is returned on .NET-server targets.

For the .NET-owned fixture specifically, the public and extended cards currently omit `securitySchemes` because the released Rust resolver used by this CSIT slice does not yet accept the .NET SDK's null-filled union encoding for that field. The overall suites still validate bearer-token security metadata against the Rust, Go, and Python fixtures where that field is present.

## A2A 1.1 Coverage

A2A 1.1 is not released in any SDK yet except Rust, and only on the `dev-1.1` branch of [`a2a-rs`](https://github.com/a2aproject/a2a-rs) behind its `unstable-1-1` feature. The Go and Python SDKs the other suites use speak 1.0 only. The Rust 1.1 suites therefore test what can honestly be tested: the Rust 1.1 SDK against peers that speak 1.0, and, for the behaviors that need both ends on 1.1, the Rust 1.1 SDK against itself.

`fixtures/rust-1-1` is a second Cargo project, separate from `fixtures/rust`, because the two pin different `a2a-rs` builds. It depends on `a2a-lf`, `a2a-client-lf`, `a2a-server-lf`, `a2a-grpc` and `a2a-pb` by git at one 40-character commit of `dev-1.1`, with `unstable-1-1`, and the existing 1.0 fixture is unchanged. Move the commit with `task deps:update:rust-1-1`, which sets every `rev` to the current head of `dev-1.1` and refreshes the lock file; it is not part of `task deps:update`, which follows releases.

The 1.1 fixture serves the same agent as the 1.0 fixtures, in two forms: one that serves 1.0 and 1.1 (`rust11`, two interfaces on one URL) and one that serves 1.1 alone (`rust11only`). Its probe is the 1.1 client (`rust11`). Besides these, a raw `wire` client writes requests itself: it sets `A2A-Version`, adds the 1.1 request fields, and reads the 1.1 response fields back. Over gRPC it uses the 1.0 protobuf types and carries the 1.1 fields as unknown fields, which is how a 1.0 client sees them.

| Suite | Pairs (client-server) |
| --- | --- |
| Rust 1.1/Go (`suite-rust11-go`) | `rust11-go`, `wire-go`, `go-rust11`, `go-rust11only` |
| Rust 1.1/Python (`suite-rust11-python`) | `rust11-python`, `wire-python`, `python-rust11`, `python-rust11only` |
| Rust 1.1/Rust (`suite-rust11-rust`) | `rust11-rust11`, `rust11-rust11only`, `wire-rust11`, `wire-rust11only`, `rust-rust11`, `rust-rust11only`, `rust11-rust`, `wire-rust` |

Every pair runs on JSON-RPC, HTTP+JSON and gRPC. A client that shares a version with the server also runs the shared behaviors above. A 1.0 client against `rust11only` shares none, so it runs `version-rejected` alone.

| Behavior | What it asserts |
| --- | --- |
| `version` | Negotiation. The 1.1 client picks the newest version the peer serves; `minimum_version(1.1)` against a 1.0 peer, and `maximum_version(1.0)` or a forced 1.0 call against a 1.1-only server, fail with `VersionNotSupportedError` (-32009). The wire client sends no header, `1.0`, `1.1`, `1.2`, and `2.0` (and the query form on conforming servers) and expects the answer 3.6.2 gives. |
| `version-rejected` | A 1.0 client against `rust11only` gets `VersionNotSupportedError` rather than a transport failure or a downgrade. |
| `task-exchange` | A 1.1 task has `generation`, `createdAt`, `updatedAt`, a `timeline` ordered by generation, artifact generations, and still has `history`; on the wire, `generation` is a string over JSON and field 7 over protobuf. A 1.0 request to the same server gets none of them. |
| `if-generation-match` | Both ends on 1.1: a stale guard is refused with `TaskGenerationMismatchError` (-32010, HTTP 409, gRPC `ABORTED`) with the task id and both generations, the task is unchanged, the matching guard succeeds, and a guard on a message that creates a task is ignored. A client that goes out as 1.0 refuses to send the guard (`UnsupportedOperationError`). A 1.0 caller of a 1.1 server has the guard ignored. |
| `task-view` | `TASK_VIEW_SUMMARY` drops artifacts, history and timeline on `GetTask`, `ListTasks`, and a send's `taskView`; `FULL` and no view return everything. A 1.0 caller gets the whole task. |

Where a peer speaks only 1.0 the suite never asserts a 1.1 result against it. The 1.1 client sends such a peer nothing 1.1, the wire client's 1.0-peer checks cover header handling only, and a 1.0 server given `ifGenerationMatch` or `view` must either ignore it or refuse the request as invalid, never honor it. Which of the two a server does is written to the report (`1.0 caller with ifGenerationMatch`, `1.0 caller with view`). Go ignores both fields on every transport and the 1.1 Rust server ignores them for a 1.0 caller. Python and the 1.0 Rust crates refuse the body fields (`ifGenerationMatch`) over JSON-RPC and HTTP+JSON as unknown fields, refuse the JSON-RPC `view` the same way, and ignore the `view` query parameter over HTTP+JSON. Over gRPC all of them ignore unknown fields. The 1.0 Rust server answers a refused JSON-RPC request with -32700 where -32602 (invalid params) is the code; the suite accepts either.

### Known deviations

Some pinned 1.0 builds depart from the spec. The suite asserts what they do and records it in the report as `known deviation`, so a fixed SDK turns the pair red until the entry is removed (`interop_versions_test.go`, `native_go_versions_test.go`).

| Where | What differs | Spec |
| --- | --- | --- |
| a2a-go 2.4.0 server (all transports) | Accepts every `A2A-Version`, including none, `1.1` and `2.0`. | 3.6.2 asks for a `Major.Minor` match. a2a-go 2.5.0 added the check. |
| a2a-server-lf 0.3.0 (the 1.0 Rust server) | Accepts every `A2A-Version`. | 3.6.2 |
| a2a-sdk 1.0.2 REST server | Compares only the major, so `1.1` and `1.2` are accepted; reports a rejection as `UNIMPLEMENTED`. | 3.6.2, and 3.3.2 maps `VersionNotSupportedError` to `FAILED_PRECONDITION`. The docstring of `validate_version` says major and minor; the code compares the major. |
| a2a-sdk 1.0.2 gRPC server | Never reads `a2a-version`. | 3.6.2 |
| a2a-sdk 1.0.2 JSON-RPC server | Not an SDK difference: the CSIT Python fixture rewrites `A2A-Version` to `1.0` on every JSON-RPC request. | n/a |
| a2a-grpc 0.2.2 (the 1.0 Rust client) | Reports a rejected version over gRPC as -32002 (`TaskNotCancelable`), because it maps `FAILED_PRECONDITION` without reading the `ErrorInfo` reason. The 1.1 client reports -32009. | 3.3.2 requires an `ErrorInfo` reason to tell errors that share a status apart. |
| a2a-go 2.4.0 client, REST, against the Rust 1.1 server | Cannot read any REST error: it decodes an error body only when the type is `application/json`, and the 1.1 server answers `application/a2a+json` whatever `A2A-Version` the request carried. The caller gets a generic server error. a2a-go 2.7.0 decodes the type. | 11.1 of the 1.0.0 spec says `application/json`, and 11.1 of the 1.1 draft says `application/a2a+json` SHOULD be used; with 3.6.2 a 1.0 request should get the 1.0 type. |

## Running the Suite

From `integrations/agntcy-a2a/`:

```sh
task test
task test:rust-go
task test:rust-dotnet
task test:go-dotnet
task test:python-go
task test:rust-python
task test:python-dotnet
task test:rust11-go
task test:rust11-python
task test:rust11-rust
```

`task test` now runs the full `task test:rust-go` transport matrix plus `task test:rust-dotnet`, `task test:go-dotnet`, `task test:python-go`, `task test:rust-python`, `task test:python-dotnet`, and the three Rust 1.1 suites.

To keep the Taskfile compact, `task -l` now shows wildcard-backed task families such as `test:rust-go:*`, `test:rust-go:*:*`, and `test:rust-go:behavior:*` rather than one line per expanded matrix case. The concrete commands below still work unchanged.

The user-facing task triggers are organized by scope:

- Full suites:

```sh
task test
task test:rust-go
task test:rust-dotnet
task test:go-dotnet
task test:python-go
task test:rust-python
task test:python-dotnet
task test:rust11-go
task test:rust11-python
task test:rust11-rust
```

- Cross-suite behavior slices:

```sh
task test:behavior:core
task test:behavior:task-streaming
task test:behavior:lifecycle
task test:behavior:push-config
task test:behavior:parity
task test:behavior:version
task test:behavior:task-exchange
task test:behavior:if-generation-match
task test:behavior:task-view
```

- Rust/Go suite filters:

```sh
task test:rust-go:jsonrpc
task test:rust-go:rest
task test:rust-go:grpc
task test:rust-go:jsonrpc:go-go
task test:rust-go:jsonrpc:go-rust
task test:rust-go:jsonrpc:rust-go
task test:rust-go:jsonrpc:rust-rust
task test:rust-go:rest:go-go
task test:rust-go:rest:go-rust
task test:rust-go:rest:rust-go
task test:rust-go:rest:rust-rust
task test:rust-go:grpc:go-go
task test:rust-go:grpc:go-rust
task test:rust-go:grpc:rust-go
task test:rust-go:grpc:rust-rust
task test:rust-go:behavior:core
task test:rust-go:behavior:task-streaming
task test:rust-go:behavior:lifecycle
task test:rust-go:behavior:push-config
task test:rust-go:behavior:parity
```

- Rust/.NET suite filters:

```sh
task test:rust-dotnet:jsonrpc
task test:rust-dotnet:rest
task test:rust-dotnet:jsonrpc:dotnet-dotnet
task test:rust-dotnet:jsonrpc:dotnet-rust
task test:rust-dotnet:jsonrpc:rust-dotnet
task test:rust-dotnet:jsonrpc:rust-rust-dotnet
task test:rust-dotnet:rest:dotnet-dotnet
task test:rust-dotnet:rest:dotnet-rust
task test:rust-dotnet:rest:rust-dotnet
task test:rust-dotnet:rest:rust-rust-dotnet
task test:rust-dotnet:behavior:core
task test:rust-dotnet:behavior:task-streaming
task test:rust-dotnet:behavior:lifecycle
task test:rust-dotnet:behavior:push-config
task test:rust-dotnet:behavior:parity
```

- Go/.NET suite filters:

```sh
task test:go-dotnet:jsonrpc
task test:go-dotnet:rest
task test:go-dotnet:jsonrpc:go-go
task test:go-dotnet:jsonrpc:go-dotnet
task test:go-dotnet:jsonrpc:dotnet-go
task test:go-dotnet:jsonrpc:dotnet-dotnet
task test:go-dotnet:rest:go-go
task test:go-dotnet:rest:go-dotnet
task test:go-dotnet:rest:dotnet-go
task test:go-dotnet:rest:dotnet-dotnet
task test:go-dotnet:behavior:core
task test:go-dotnet:behavior:task-streaming
task test:go-dotnet:behavior:lifecycle
task test:go-dotnet:behavior:push-config
task test:go-dotnet:behavior:parity
```

- Python/Go suite filters:

```sh
task test:python-go:jsonrpc
task test:python-go:rest
task test:python-go:grpc
task test:python-go:jsonrpc:go-go
task test:python-go:jsonrpc:go-python
task test:python-go:jsonrpc:python-go
task test:python-go:jsonrpc:python-python
task test:python-go:rest:go-go
task test:python-go:rest:go-python
task test:python-go:rest:python-go
task test:python-go:rest:python-python
task test:python-go:grpc:go-go
task test:python-go:grpc:go-python
task test:python-go:grpc:python-go
task test:python-go:grpc:python-python
task test:python-go:behavior:core
task test:python-go:behavior:task-streaming
task test:python-go:behavior:lifecycle
task test:python-go:behavior:push-config
task test:python-go:behavior:parity
```

- Rust/Python suite filters:

```sh
task test:rust-python:jsonrpc
task test:rust-python:rest
task test:rust-python:grpc
task test:rust-python:jsonrpc:rust-rust
task test:rust-python:jsonrpc:rust-python
task test:rust-python:jsonrpc:python-rust
task test:rust-python:jsonrpc:python-python
task test:rust-python:rest:rust-rust
task test:rust-python:rest:rust-python
task test:rust-python:rest:python-rust
task test:rust-python:rest:python-python
task test:rust-python:grpc:rust-rust
task test:rust-python:grpc:rust-python
task test:rust-python:grpc:python-rust
task test:rust-python:grpc:python-python
task test:rust-python:behavior:core
task test:rust-python:behavior:task-streaming
task test:rust-python:behavior:lifecycle
task test:rust-python:behavior:push-config
task test:rust-python:behavior:parity
```

- Python/.NET suite filters:

```sh
task test:python-dotnet:jsonrpc
task test:python-dotnet:rest
task test:python-dotnet:jsonrpc:python-python
task test:python-dotnet:jsonrpc:python-dotnet
task test:python-dotnet:jsonrpc:dotnet-python
task test:python-dotnet:jsonrpc:dotnet-dotnet
task test:python-dotnet:rest:python-python
task test:python-dotnet:rest:python-dotnet
task test:python-dotnet:rest:dotnet-python
task test:python-dotnet:rest:dotnet-dotnet
task test:python-dotnet:behavior:core
task test:python-dotnet:behavior:task-streaming
task test:python-dotnet:behavior:lifecycle
task test:python-dotnet:behavior:push-config
task test:python-dotnet:behavior:parity
```

- Rust 1.1 suite filters (the same families exist for `rust11-python` and `rust11-rust`; the pairs are listed in [A2A 1.1 Coverage](#a2a-11-coverage)):

```sh
task test:rust11-go:jsonrpc
task test:rust11-go:rest
task test:rust11-go:grpc
task test:rust11-go:jsonrpc:wire-go
task test:rust11-go:grpc:go-rust11only
task test:rust11-rust:rest:rust11-rust11
task test:rust11-go:behavior:version
task test:rust11-rust:behavior:if-generation-match
task test:rust11-rust:behavior:task-view
```

The canonical Rust/.NET pair trigger is `rust-rust-dotnet`. The shorter `rust-rust` name is still kept as a compatibility alias in the Taskfile, but new usage should prefer `rust-rust-dotnet`.

From the repository root, prepend `integrations:a2a:` to any component-level task trigger:

```sh
task integrations:a2a:test:behavior:core
task integrations:a2a:test:rust-go:grpc:rust-rust
task integrations:a2a:test:rust-dotnet:jsonrpc:rust-rust-dotnet
task integrations:a2a:test:rust-go:behavior:lifecycle
task integrations:a2a:test:rust-dotnet:behavior:parity
task integrations:a2a:test:go-dotnet:rest:dotnet-go
task integrations:a2a:test:python-go:rest:python-python
task integrations:a2a:test:python-go:grpc:python-python
task integrations:a2a:test:rust-python:jsonrpc:python-rust
task integrations:a2a:test:rust-python:grpc:python-python
task integrations:a2a:test:python-dotnet:jsonrpc:dotnet-python
```

Each run writes Ginkgo JSON and JUnit reports under `integrations/agntcy-a2a/reports/`. The combined Rust/Go suite emits `report-agntcy-a2a.{json,xml}`, the combined Rust/.NET suite emits `report-agntcy-a2a-rust-dotnet.{json,xml}`, the combined Go/.NET suite emits `report-agntcy-a2a-go-dotnet.{json,xml}`, the combined Python/Go suite emits `report-agntcy-a2a-python-go.{json,xml}`, the combined Rust/Python suite emits `report-agntcy-a2a-rust-python.{json,xml}`, and the combined Python/.NET suite emits `report-agntcy-a2a-python-dotnet.{json,xml}`. The transport-scoped tasks emit `report-agntcy-a2a-jsonrpc.{json,xml}`, `report-agntcy-a2a-rest.{json,xml}`, `report-agntcy-a2a-grpc.{json,xml}`, `report-agntcy-a2a-rust-dotnet-jsonrpc.{json,xml}`, `report-agntcy-a2a-rust-dotnet-rest.{json,xml}`, `report-agntcy-a2a-go-dotnet-jsonrpc.{json,xml}`, `report-agntcy-a2a-go-dotnet-rest.{json,xml}`, `report-agntcy-a2a-python-go-jsonrpc.{json,xml}`, `report-agntcy-a2a-python-go-rest.{json,xml}`, `report-agntcy-a2a-python-go-grpc.{json,xml}`, `report-agntcy-a2a-rust-python-jsonrpc.{json,xml}`, `report-agntcy-a2a-rust-python-rest.{json,xml}`, `report-agntcy-a2a-rust-python-grpc.{json,xml}`, `report-agntcy-a2a-python-dotnet-jsonrpc.{json,xml}`, and `report-agntcy-a2a-python-dotnet-rest.{json,xml}`, and the per-case tasks emit scenario-specific report names via `-ginkgo.label-filter`. The Rust 1.1 suites follow the same scheme with `report-agntcy-a2a-rust11-go`, `report-agntcy-a2a-rust11-python` and `report-agntcy-a2a-rust11-rust` as the suite reports, then `-<transport>`, `-behavior-<behavior>`, and `-<transport>-<pair>` suffixes.

After every run, the suite also refreshes `integrations/agntcy-a2a/reports/index.html`, a static dashboard that summarizes the saved reports, links back to the raw JSON/XML artifacts, and surfaces failures in a readable HTML view. To rebuild that dashboard without rerunning tests, use `task reports:dashboard` from the component directory or `task integrations:a2a:reports:dashboard` from the repository root.

## How to Add a Test

Most new interop coverage should be added once in the shared behavior layer so the same assertions automatically run across the existing client/server matrix.

### Example: `covers task lifecycle behavior`

The existing `covers task lifecycle behavior` entry in `tests/interop_behaviors_test.go` is the reference pattern for a shared cross-SDK test:

```go
{
	name:   "covers task lifecycle behavior",
	labels: []string{"behavior-core", "behavior-lifecycle"},
	run: func(ctx context.Context, harness interopHarness, target interopTarget) {
		harness.AssertTaskLifecycle(ctx, target)
	},
}
```

That one behavior entry is expanded into multiple specs because the suite wrappers register matrices through `registerInteropTransportMatrix(...)`.

To add a new shared behavior:

1. Add a new method to `interopHarness` in `tests/interop_behaviors_test.go`.
2. Implement that method in each harness that should participate. The native Go path lives in `goSDKHarness` in `tests/native_go_harness_test.go`; the external SDK probe paths are wired through `newRustProbeHarness(...)`, `newDotNetProbeHarness(...)`, and `newPythonProbeHarness(...)` in `tests/interop_behaviors_test.go`.
3. Add a new entry to `sharedInteropBehaviorSpecs` with a stable label. If the behavior should be runnable as a first-class filtered target like the current behavior slices, extend the wildcard-backed behavior task families in `Taskfile.yml` and document the new label here.
4. If the Rust, .NET, or Python harnesses need their own focused scenario selection, add a new `probeScenario` in `tests/interop_shared_test.go`, pass it through `tests/interop_launchers_test.go`, and implement the scenario in the matching probe binary:
   `fixtures/rust/src/bin/interop-rust-probe.rs`
   `fixtures/dotnet/InteropProbe/Program.cs`
	`fixtures/python/interop_python_probe.py`
5. Run the narrowest task that exercises the new behavior first, for example `task test:rust-go:behavior:lifecycle` or `task test:behavior:lifecycle`, then run the broader suite once that path is green.

If you are adding a new leg rather than a new behavior, use the Rust/Go suite wrapper in `tests/interop_rust_go_test.go`, the Rust/.NET suite wrapper in `tests/interop_rust_dotnet_test.go`, the Go/.NET suite wrapper in `tests/interop_go_dotnet_test.go`, the Python/Go suite wrapper in `tests/interop_python_go_test.go`, the Rust/Python suite wrapper in `tests/interop_rust_python_test.go`, or the Python/.NET suite wrapper in `tests/interop_python_dotnet_test.go` as the model. Update the `clients` or `servers` tables there and let `registerInteropTransportMatrix(...)` expand the existing shared behaviors over the new matrix entry. Keep wrapper-level customization limited to matrix declarations and pair-specific overrides, as shown in `tests/interop_rust_dotnet_test.go` for the .NET-server push-config expectations.

### Adding an A2A 1.1 behavior

The 1.1 behaviors are not in `interopHarness`, because only some clients can take part. Add a method to `interop11Harness` and an entry to `interop11BehaviorSpecs` in `tests/interop_versions_test.go`, implement it in the Rust 1.1 probe (a scenario in `fixtures/rust-1-1/src/bin/interop-rust-1-1-probe.rs`, selected by a `probeScenario`) and in `wireHarness` in `tests/interop_wire_test.go`, and give the new label a column in `canonicalBehaviors` in `tools/report_dashboard.go`. The probe reads which versions the peer serves from `--server-versions` and must assert only what those versions allow. Describe the server in the suite wrapper with `serving(...)` and, for a 1.0 build that does not follow the version rules, `enforcing(...)`.
