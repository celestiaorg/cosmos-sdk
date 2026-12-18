# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Overview

This is Celestia's standalone Cosmos SDK repository (`celestiaorg/cosmos-sdk`), based on `cosmos/cosmos-sdk` v0.50.14 (see "Relationship to upstream" in README.md) and consumed by celestia-app through a `replace` directive. CometBFT is replaced with `celestiaorg/celestia-core`. The `origin` remote is this repository, upstream Cosmos SDK is `cosmos/cosmos-sdk`, and the default branch is `main`. Release lines live on `release/*` branches (for example `release/v0.53.x-celestia` for celestia-app v12.x). Backport a PR from `main` with its `backport:<version>` label; see `.github/mergify.yml`. Pull requests opened before October 2026 live in `celestiaorg/cosmos-sdk-archive`.

Key Celestia-specific changes: lazy migrations for x/staking and x/slashing, CIP-30 support, BlockAPI exposure through app gRPC server, distribution rewards are not auto-claimed, default ABCI gRPC port changed to 36658, default keyring backend changed to `test`.

## Build Commands

```bash
make build              # Build simd binary to ./build/
make install            # Install simd to $GOPATH/bin
make build-linux-amd64  # Cross-compile for Linux amd64
```

## Testing

```bash
# Unit tests (runs across all sub-modules)
make test-unit

# Run a single test
go test -v -run TestName ./path/to/package/...

# Run tests for a specific package
go test ./x/bank/keeper/...

# Integration and E2E tests (from tests/ directory)
make test-integration   # 30m timeout
make test-e2e           # 30m timeout, race detector, requires 'e2e' build tag

# Race detector
make test-race

# Simulation tests
make test-sim-nondeterminism
make test-sim-import-export
```

Test tags used by `make test-unit`: `cgo ledger test_ledger_mock norace`.

## Linting

```bash
make lint               # Lint all sub-modules (installs golangci-lint v2.5.0 if needed)
make lint-fix           # Lint with auto-fix
```

Linting iterates over every `go.mod` in the repo and runs `golangci-lint` with `.golangci.yml`. Generated proto files (`*.pb.go`, `*.pb.gw.go`, `*.pulsar.go`) are excluded.

## Protobuf

```bash
make proto-gen          # Generate protobuf code (requires Docker)
make proto-lint         # Lint proto files
make proto-format       # Format proto files
```

Proto definitions are in `proto/cosmos/` and use Buf (`buf.yaml`). Generation scripts are in `scripts/protocgen.sh` and `scripts/protocgen-pulsar.sh`.

## Multi-Module Repository

The repo contains multiple Go modules with separate `go.mod` files. The root module replaces some via local paths:

* `api/` - API type definitions (`cosmossdk.io/api`)
* `log/` - Logging interface (`cosmossdk.io/log`)
* `core/` - Core interfaces (`cosmossdk.io/core`)
* `math/` - Int/Dec math types (`cosmossdk.io/math`)
* `errors/` - Error types (`cosmossdk.io/errors`)
* `store/` - State store implementations (`cosmossdk.io/store`)
* `collections/` - State collections library (`cosmossdk.io/collections`)
* `depinject/` - Dependency injection framework (`cosmossdk.io/depinject`)
* `simapp/` - Example/test application
* `tests/` - Integration and E2E test suites

When tidying dependencies: `make tidy-all` runs `go mod tidy` across all sub-modules.

## Architecture

**baseapp/** - Core ABCI application framework. Handles message routing, state management, gas metering, and gRPC server integration.

**x/** - Application modules (auth, bank, staking, slashing, gov, distribution, mint, evidence, upgrade, etc.). Each module follows the Cosmos SDK module pattern with keeper, types, client/cli, and migrations sub-packages.

**types/** - Core SDK types: accounts, addresses, coins, context, messages, transactions, module interfaces.

**codec/** - Serialization layer with both Protobuf and Amino (legacy) codecs.

**server/** - Application startup, CometBFT integration, gRPC server management. Includes Celestia-specific BlockAPI proxy service for standalone mode.

**client/** - CLI framework built on Cobra, transaction broadcasting, key management.

**runtime/** - App initialization and module wiring using depinject.

**testutil/** - Test helpers including `DefaultContext()` for in-memory store contexts, `CreateKeyringAccounts()`, CLI test helpers, and network simulation utilities.

**simapp/** - Reference application used for testing. Has two wiring modes: modern depinject (`app.go`) and legacy (`app_v1.go`, enabled with `app_v1` build tag).

## Key Replace Directives

In `go.mod`, CometBFT is replaced with celestia-core. Check `go.mod` for the pinned version:

```go
github.com/cometbft/cometbft => github.com/celestiaorg/celestia-core vX.Y.Z
```

## Code Conventions

- Keep godoc comments short and easy to understand: one or two plain-language sentences saying what the thing does. Avoid big blocks of text — they are hard to read and reason about.

## Pull Requests

- PR titles: `type(scope)!: [level] subject` — conventional commit, with the subject starting with exactly one of `[low]`, `[medium]`, `[high]` (e.g. `docs: [low] clarify setup`, `fix(x/staking)!: [high] reject weak keys`). See [README.md#contributing](README.md#contributing) for the levels.
- `[high]` covers `x/` module state machine logic, baseapp/ABCI, store, ante handlers, migrations, and consensus-breaking changes. Use the higher level when unsure.
- Include the tag in the description with a brief reason, e.g. `Review level: [low] — documentation only.`

## Benchmarking

Every PR that changes non-test Go code must be benchmarked against its base branch before it is opened or marked ready, to show it does not regress performance.

- Write a benchmark that targets exactly the code path the PR changes, with realistic inputs; existing benchmarks rarely isolate the change.
- Run that same benchmark on the base commit and on the PR head, on the same machine: `go test -run '^$' -bench <Name> -benchmem -count 10 ./<pkg> > {base,head}.txt`, then `benchstat base.txt head.txt`. If the benchmark calls new APIs, write it against the behaviour both versions share.
- Keep the benchmark code out of the PR diff; put the benchstat summary (or a short before/after table) in the PR description and note that it was run out of tree.
- Fix any statistically significant regression in time, bytes, or allocs per op, or justify it in the PR description.
- Docs, CI, and test-only changes are exempt.

## Security PRs

- For PRs that resolve Hacken bug bounty reports, do not include details about the bug in the PR description. Instead, link to a Linear issue that contains more details on the bug and the link to the Hacken bug bounty report.
