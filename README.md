# Hartii Nodeless Lock-3 Quai Miner (`hartii-quaiminer v1.0.0`)

**Zero-node Quai Cyprus-1 Lock-3 P2P workshare client** with embedded Stratum (`:3333` SHA-256, `:3334` Scrypt, `:3335` KawPoW), fail-closed **`UnlockDesk v2`** & **`100 QUAI / 30 days` on-chain pass** verification, and the **Hartii Camel TUI**.

Built on `go-quai v0.57.1` / `quai-public-miner` (`GPL-3.0-only`). CI tests **Windows (`amd64`)**, **Linux (`amd64`)**, and **macOS (`arm64`)** with Go 1.26.

---

## Why `hartii-quaiminer` Exists

Standard public Quai RPC (`quai_getBlockTemplate`) only builds unlocked (`lock = 0`) templates, and running a full `go-quai` node requires multi-slice chain synchronization and disk maintenance.

`hartii-quaiminer` connects directly to stock Quai Cyprus-1 libp2p peers for live headers and signed auxiliary templates — **zero local full node, zero LevelDB/Pebble chain sync, zero private keys, and 100% self-custody**:
1. Serves local Stratum v1 listeners for **SHA-256 ASICs (`:3333`)**, **Scrypt ASICs (`:3334`)**, and **KawPoW GPUs (`:3335`)**.
2. Stamps 21-byte Lock-3 `WorkObjectHeader.Data` (`0x03 || 0x0073d63dF79E11AF570C08E83ac7F59d995582bF`) into the sealed header before `SealHash()` and donor coinbase commitment, minting the protocol's fixed **12-month Lock-3 coinbase bonus (~+20%)** straight to **your own Cyprus-1 Quai address** inside the protocol lockup precompile (`0x000000000000000000000000000000000000000A`).
3. Fails closed unless **both** contracts are verified live on Cyprus-1 (`chainId == 9`):
   - **`UnlockDesk v2`**: [`0x0073d63dF79E11AF570C08E83ac7F59d995582bF`](https://quaiscan.io/address/0x0073d63dF79E11AF570C08E83ac7F59d995582bF) (pinned runtime `codeHash`, `!salesPaused()`, and active standing Lock-3 bid coverage).
   - **`Hartii Nodeless Lock-3 Miner` Pass (`100 QUAI / 30 days`)**: [`0x006108790A7c338DcaB8975487715F29347563b9`](https://quaiscan.io/address/0x006108790A7c338DcaB8975487715F29347563b9) (pinned runtime `codeHash`, `isActive(miner) == true`, and miner address verified as a Cyprus-1 Quai-ledger EOA `0x00[0-7]...`).
4. Once a 50,000-block epoch (~3.7 days) closes + 100 finality blocks, your locked tranche appears under **Your tranches** at **[hartiilabs.com/miner/](https://hartiilabs.com/miner/)**, where you can sell it into a live bid for instant QUAI (`0%` seller fee) or hold to maturity.

---

## Step 1 — Activate Your `100 QUAI / 30 Days` Nodeless Pass (Gas Refunded)

Every Cyprus-1 Quai payout address mining through `hartii-quaiminer` requires an active **`100 QUAI / 30 days`** pass on `SubscriptionPlan` [`0x006108790A7c338DcaB8975487715F29347563b9`](https://quaiscan.io/address/0x006108790A7c338DcaB8975487715F29347563b9) (deployed via `SubscriptionFactory` `0x007420f8fDfBa7048bB04c8B87DE12Df49176665` at Cyprus-1 block `11744168`).

- **Automatic Gas Refund:** `SubscriptionPlan.subscribe(periods)` automatically refunds your Cyprus-1 gas inside the same transaction.
- **0% Reward Cut:** Hartii takes **0%** of your mined workshares or coinbase rewards.
- **Activate in 1 Click:**
  - **LMT Desk Miner View (Pelagus):** [https://hartiilabs.com/miner/#nodeless](https://hartiilabs.com/miner/#nodeless)
  - **Hartii Pay Subscriptions (Pelagus & Blip):** [https://hartiipay.app/hpay/subscriptions?plan=0x006108790A7c338DcaB8975487715F29347563b9](https://hartiipay.app/hpay/subscriptions?plan=0x006108790A7c338DcaB8975487715F29347563b9)

---

## Step 2 — Pre-Flight Verification & Start Mining

The [v1.0.0 release](https://github.com/IboTheSecond/hartii-quaiminer/releases/tag/v1.0.0) provides Windows and Linux amd64 binaries. Verify the download against `SHA256SUMS.txt`. For Apple Silicon, use the build instructions below with the current `main` branch. The v1.0.0 tag predates the arm64 build fix.

### 1. Check Cyprus-1 Desk & Wallet Pass Status

```bash
hartii-quaiminer check-pass -miner 0x00YourCyprus1QuaiAddress
```

Exits `0` when Cyprus-1 `UnlockDesk v2`, standing Lock-3 bids, and your wallet's `100 QUAI / 30 days` pass are all verified active on chain (exits `1` with the activation link if your wallet does not have an active pass yet).

### 2. Start Lock-3 Nodeless Mining (with Hartii Camel TUI)

```bash
# SHA-256 ASICs (Bitaxe, Antminer) on :3333
hartii-quaiminer lock3 -sha 127.0.0.1:3333

# Scrypt ASICs on :3334
hartii-quaiminer lock3 -scrypt 127.0.0.1:3334

# KawPoW GPUs (T-Rex, lolMiner, hartii-kawpow) on :3335
hartii-quaiminer lock3 -kawpow 127.0.0.1:3335

# Bind to LAN IP for local-network ASICs (firewall to trusted LAN devices only!)
hartii-quaiminer lock3 -sha 192.168.1.50:3333
```

Point your ASIC or GPU Stratum worker at `stratum+tcp://<HOST>:3333` (or `:3334` / `:3335`) with username:

```text
0x00YourCyprus1QuaiAddress.rig1
```

*(Note: Lock-3 mode strictly accepts Cyprus-1 **Quai-ledger EOA** payout addresses `0x00[0-7]...` with an active pass; Qi-ledger addresses `0x00[8-f]...` and smart-contract addresses are rejected so rewards can never be locked to an unsellable or unclaimable recipient.)*

### 3. Preview the Hartii Camel TUI

```bash
hartii-quaiminer tui-preview
hartii-quaiminer tui-preview -halt
```

Pass `-no-tui` to `hartii-quaiminer lock3` if you prefer plain structured log output even in an interactive terminal.

---

## Pinned Cyprus-1 Contracts

| Contract | Cyprus-1 Address | Pinned Runtime `keccak256` |
|---|---|---|
| `UnlockDesk v2` | [`0x0073d63dF79E11AF570C08E83ac7F59d995582bF`](https://quaiscan.io/address/0x0073d63dF79E11AF570C08E83ac7F59d995582bF) | `0x67229faad011ba4ffe3830bc23bf44eb0faa3753c98b4340d52bb119e173e734` |
| `SubscriptionPlan` (`100 QUAI / 30d`) | [`0x006108790A7c338DcaB8975487715F29347563b9`](https://quaiscan.io/address/0x006108790A7c338DcaB8975487715F29347563b9) | `0xa068ef07452620d183f5f9c7fa44421767ebec4a1e1d2daac65b76bfa97197f5` |
| `SubscriptionFactory` | [`0x007420f8fDfBa7048bB04c8B87DE12Df49176665`](https://quaiscan.io/address/0x007420f8fDfBa7048bB04c8B87DE12Df49176665) | Factory creator (block `11744168`) |

---

## Build & Test From Source

Requires **Go `1.26+` (`1.27.5` recommended)** and a C compiler (`gcc` / `clang` / MinGW-w64 on Windows for `CGO_ENABLED=1` `secp256k1` bindings):

```bash
go mod verify
CGO_ENABLED=1 go test -mod=readonly -count=1 ./crypto/blake2b ./internal/... ./cmd/quai-public-miner
CGO_ENABLED=1 go test -count=1 ./core -run "TestEncodeAndVerifyLock3HeaderData|TestF01"
CGO_ENABLED=1 go build -trimpath -buildvcs=false -ldflags="-s -w" -o hartii-quaiminer ./cmd/quai-public-miner
```

---

## Honest Operational & Protocol Disclosures

1. **P2P Workshare Inclusion != Local Publication:** Broadcasting a valid Lock-3 workshare over Quai GossipSub does not guarantee chain inclusion. Inclusion depends on active Cyprus-1 block producers accepting and including your workshare within `WorkShareInclusionDepth` (`--miner.ShareTarget`).
2. **Bid Window & Cyprus-1 Gas Floor:** Standing Lock-3 bids on `UnlockDesk v2` verify `maxUnlockHeight` automatically before `hartii-quaiminer` serves work (the December 2026 bids cover 12-month tranches first credited before block `12,192,800`). Because Cyprus-1 `register + sellToBid` uses `~13 QUAI` in network gas, accumulating `>= 1,000 QUAI` face per 50,000-block epoch is recommended.
3. **Cloud Provider Policy:** Run `hartii-quaiminer` on your own hardware or dedicated mining host. **Never run cryptocurrency mining or hashing workloads on Hetzner cloud VPS instances** (prohibited by Hetzner Terms of Service).

---

## License

GNU General Public License v3.0 (`GPL-3.0-only`). See [`LICENSE`](LICENSE), [`NOTICE`](NOTICE), and [`third-party-notices/`](third-party-notices/).
