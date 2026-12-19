# Cosmos SDK for Celestia

This is Celestia's independent Cosmos SDK repository. [Historical pull requests](https://github.com/celestiaorg/cosmos-sdk-archive/pulls) remain in the original fork. See the [repository migration guide and issue/comment maps](docs/repository-migration/README.md).

## Relationship to upstream

**Upstream base:** [`cosmos/cosmos-sdk` v0.50.14](https://github.com/cosmos/cosmos-sdk/releases/tag/v0.50.14), plus six later commits from upstream `release/v0.50.x`. Release tags show the base in their name, for example `v1.31.0-sdk-v0.50.14`. The `release/v0.5x.x-celestia` branch names count Celestia releases. They are not upstream SDK versions.

**Upstream fixes:** we port the upstream fixes that apply to us one at a time. We do not merge upstream releases.

**Main changes compared to upstream:**

| Area | Change | Changes consensus? |
|---|---|---|
| App version | The app version is stored in the consensus params and set in `EndBlock`. `x/upgrade` does not increment it. This is needed by the celestia-app multiplexer. | Yes |
| ABCI and celestia-core | Wired to [celestia-core](https://github.com/celestiaorg/celestia-core) instead of CometBFT. Adds hooks for the CAT and sequence-aware mempools, priority fields in `CheckTx`, timeout info in `InitChain`/`FinalizeBlock`, and the `BlockAPI` gRPC proxy. The remote ABCI default port is `36658`. | Partly |
| Celestia CIPs | [CIP-30](https://github.com/celestiaorg/CIPs/blob/main/cips/cip-030.md) and CIP-31. A cap on the max commission rate. Block `MaxGas` cannot be changed. All ante handlers run before any message runs. | Yes |
| x/distribution | Rewards are not claimed automatically. Rewards pool deposits are limited to the bond denom. Overflow guards are added. | Yes |
| Migrations | The x/staking and x/slashing store migrations run lazily. The x/slashing missed-block bitmap prefix is `0x12`, not `0x02`. Heavy bank migrations are off. | Yes |
| Vesting | Continuous vesting accounts have a start time. | Yes |
| Backported from SDK v0.55 | ML-DSA-65 account keys and hybrid accounts, with the same type URLs as upstream. ML-DSA-65 consensus keys. Validator consensus key rotation. | Yes |
| Hardening | Weak Ed25519 consensus keys are rejected. DoS limits for x/authz pruning. Fixes from audits and bug bounties in distribution, slashing, staking, evidence, multisig, tx decoding, store and baseapp. | Mostly |
| Operations | Roll back to a height. Historical account number queries. `signers` in `TxResponse`. The query router for custom ABCI queries is back. `prove` defaults to `false` for tx queries. The default keyring is `test`. | No |
| Removed | `orm`, `tools/cosmovisor`, the fuzz corpus and most of `docs/`. | No |

To see every change: `git log --no-merges v0.50.14..main`.

Read the [CHANGELOG.md](CHANGELOG.md) for more details.

## Contributing

PR titles must follow [conventional commits](https://www.conventionalcommits.org/en/v1.0.0/) (e.g. `fix:`, `feat:`, `chore:`, `docs:`) and include `!` (e.g. `feat!:`) for breaking changes. The subject must start with `[high]`, `[medium]`, or `[low]` to indicate the review thoroughness needed. For example: `fix(x/staking)!: [high] reject weak consensus keys` or `docs: [low] clarify setup instructions`. Include the same tag in the PR description and explain why you chose it.

* `[high]`: Deep review for consensus, state transitions, security, or other changes with significant risk (e.g. `x/` module state machine logic, baseapp/ABCI, store, ante handlers, migrations, consensus-breaking changes).
* `[medium]`: Standard review for code changes with limited impact and well-understood behavior.
* `[low]`: Focused review for straightforward docs, tests, or tooling changes with low risk.

Choose the higher level when unsure. A small diff can still need deep review. CI checks the title format; reviewers should confirm the chosen level. The [required review policy](.github/review-policy.md) documents how the tier sets the number of independent approvals.

Dependabot defaults to `[high]` for production Go module dependencies (security updates only) and `[medium]` for GitHub Actions and test or tooling modules. Maintainers should confirm the level and add it to the PR description with a brief explanation.

## Branches

`main` is the development line for the next celestia-app major version. Release branches are cut from `main` and take backports of fixes that also apply to the celestia-app versions they serve. To backport a PR that targets `main`, add its `backport:<version>` label (for example `backport:v0.53.x-celestia`) and Mergify opens the backport PR once it merges.

| Branch                     | Releases   | Used by celestia-app   |
|----------------------------|------------|------------------------|
| `main`                     | unreleased | `main`                 |
| `release/v0.53.x-celestia` | `v0.53.x`  | `v12.x`                |
| `release/v0.52.x-celestia` | `v0.52.x`  | `v7.x` through `v11.x` |

The `replace` directives in [celestia-app's `go.mod`](https://github.com/celestiaorg/celestia-app/blob/main/go.mod) are the source of truth for which cosmos-sdk version a celestia-app branch uses.

## Audits

| Date       | Auditor                                       | Version                                                                                              | Report                              |
|------------|-----------------------------------------------|------------------------------------------------------------------------------------------------------|-------------------------------------|
| 2025/04/22 | [Informal Systems](https://informal.systems/) | [dba8171](https://github.com/celestiaorg/cosmos-sdk/commit/dba8171d9f829d90134b1669468831625ee89b0e) | [cip-31.pdf](docs/audit/cip-31.pdf) |
