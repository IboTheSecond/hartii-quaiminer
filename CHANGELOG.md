# Changelog

## v1.1.1 — 2026-12-28 (The start command works)

### Fixed
- **The documented start command did not work since v1.0.0.** `lock3` turned on `-auto-anchor` without a checkpoint folder, so it stopped with "automatic anchor requires a private checkpoint directory". The miner now makes a private folder in your user config folder and prints its path. `-checkpoint-dir` still chooses another one.
- A taken Stratum port is reported at once, before the miner touches the network.
- A start that fails before any work (port in use, no peers, no new block) no longer leaves the marker that blocks the next automatic start.

### Changed
- One checkpoint folder serves one running miner: a second one is refused and told how to use its own.
- The "did not stop cleanly" message now says what to do.

## v1.1.0 — 2026-12-26 (Free for everyone)

### Changed
- **The nodeless miner is free.** The 100 QUAI / 30 days pass is gone: the client no longer reads the `SubscriptionPlan` contract and never asks for a payment.
- `hartii-quaiminer check -miner <0x00...>` replaces `check-pass`. The old name still works. Its JSON output now has `miner_ok` in place of the pass fields.
- `internal/passcheck` is now `internal/minercheck`.

### Kept
- The safety checks: chain id, pinned `UnlockDesk v2` code hash, `!salesPaused()`, and a payout address that is a plain Quai-ledger wallet. A contract address is refused because the desk cannot buy from it.

### Removed
- The flags `-pass-contract` and `-pass-codehash`.

### Fixed
- The screen counts a share as published only after the network accepted it. It used to count shares that were refused or never sent.
- The screen no longer shows a made-up "2 of 2" peer quorum. It shows whether the headers are verified.
- A paused desk, a changed desk contract or a wrong chain now stops new work at the next check. Before, the grace window for failed reads could keep work going for up to 7 minutes.
- A long list of desk bids can no longer use up the startup timeout.
- macOS (`arm64`) binaries are part of the release again.


## v1.0.0 — 2026-12-24 (Hartii Nodeless Lock-3 Quai Miner)

### Added
- **21-Byte / 41-Byte Lock-3 `WorkObjectHeader.Data` Routing (`core/public_mining.go`, `cmd/quai-public-miner/lock3_mode.go`).** Encodes `[0x03 || UnlockDesk v2]` (`0x0073d63dF79E11AF570C08E83ac7F59d995582bF`) directly into `WorkObjectHeader.Data` prior to `SealHash()` and donor coinbase Merkle commitment, matching `go-quai v0.57.1` `validateUncleData` consensus rules (`core/headerchain_validation.go:512-533`) with bidirectional `VerifyLock3HeaderData` validation on every issued job and solved share.
- **Fail-Closed Cyprus-1 `UnlockDesk v2` & `100 QUAI / 30 Days` On-Chain Pass Gate (`internal/passcheck`, `internal/deskcheck`, `internal/desktransport`).** Verifies `quai_chainId == 0x9`, `CoinbaseLockupPrecompileKickInHeight` (`604,800`), `UnlockDesk v2` pinned runtime `keccak256` (`0x67229faad011ba4ffe3830bc23bf44eb0faa3753c98b4340d52bb119e173e734`), `!salesPaused()`, downward newest-first `bid(uint256)` Lock-3 coverage with rounded `trancheUnlockHeight`, Cyprus-1 Quai-ledger EOA payout validation (`0x00[0-7]...`, `quai_getCode == "0x"`), and active miner subscription on Cyprus-1 `SubscriptionPlan` **`0x006108790A7c338DcaB8975487715F29347563b9`** (`100 QUAI / 30 days`, pinned runtime `keccak256` `0xa068ef07452620d183f5f9c7fa44421767ebec4a1e1d2daac65b76bfa97197f5`).
- **One-Command Presets & Hartii Camel TUI (`internal/tui`, `lock3`, `check-pass`, `tui-preview`).**
  - `hartii-quaiminer check-pass -miner <0x00...>` runs a read-only Cyprus-1 pre-flight check against `UnlockDesk v2` and `SubscriptionPlan`.
  - `hartii-quaiminer lock3 -sha 127.0.0.1:3333` enables Lock-3 P2P workshare mining with the non-blocking 36-frame truecolor/ANSI256/ASCII **Hartii Camel TUI** (automatically falling back to plain log lines on non-TTY pipes).
- **Hardened Support Packages (`internal/sharecheck`, `internal/frontiercheck`, `internal/outbox`) & Patched Toolchain.** Built with Go `1.27.5` and `github.com/buger/jsonparser v1.1.2`; adds native Windows (`windows/amd64`) and macOS (`darwin/arm64`) compatibility alongside Linux (`linux/amd64`).

### Improvements Made Beyond the Ask
- Restored native Windows (`windows/amd64`) and macOS (`darwin/arm64`) cross-platform compatibility (`common/fdlimit/fdlimit_windows.go`, `fdlimit_darwin.go`, `cmd/quai-public-miner/os_windows.go`, `os_unix.go`) so ASIC/GPU operators on Windows 10/11, macOS Apple Silicon, and Linux can all run `hartii-quaiminer` without WSL or a VM.
- Added bounded transient-RPC grace (`passGrace`, default `10m`, capped before `paidUntil`) for already-verified active subscribers so a brief 30-second public RPC 429 burst does not drop active ASIC Stratum sessions while unverified or expired wallets still fail closed immediately.
- Added GitHub Actions cross-OS CI & release matrix (`.github/workflows/release.yml`) producing SHA-256 checksummed binaries for Linux, Windows, and macOS.

### Ideas Intentionally Not Done
- Did not bundle a custodial pool payout splitter or require any miner private key: `hartii-quaiminer` remains 100% self-custodial (coinbase rewards lock straight to the miner's own Cyprus-1 Quai address inside the protocol precompile).
- Did not weaken or bypass `go-quai v0.57.1` `UncleWorkShareClassification` or `validateUncleData` rules.

---

## Upstream History (`quai-public-miner`)

### v0.1.0-beta.2 — prerelease
- Individual authorized QUAI and Qi payout identities on all mining lanes.
- Payout-independent template observation and central notification scheduling.
- Explicit bounded automatic anchor policy accepting independently verified sequential Prime hints, with manual recovery mode.

### v0.1.0-beta.1 — 2026-12-06
- Initial standalone Colosseum Zone 0,0 ordinary-workshare beta with embedded Stratum for SHA-BCH, Scrypt and KawPoW.
