# Offline Desk coverage and identity gate

This package was built against a local UnlockDesk v2 reference and pinned lockup
logic. Its tests use simulated readers. Integration and deployment verification
belong in the actual quaiminer checkout.

## Integration

1. Copy the package into quaiminer under `internal/deskcheck`. Implement `Reader`
   with the existing read-only chain and Desk clients. Set `Identity` from
   deployment configuration, including the chain ID, genesis hash, Desk
   address, known Desk runtime code hash, payout address, and opaque provider
   generation identifier. Rotate the last identifier on endpoint or quorum
   changes.
2. Return an `Anchor` only after verifying the selected zone head against the
   miner`s independent verified frontier. Attest chain, genesis, Desk address
   and code hash, and the configured payout EOA and Quai ledger at that head.
   Set `BlockTime` from the verified block timestamp, `Verified` and
   `PayoutEOA` from the corresponding checks, and configure the activation
   height in `Policy`. Use a context deadline for each check.
3. Pin all reads to the anchor block hash, with an endpoint-supported mechanism
   that rejects noncanonical anchors. Return an error on malformed, partial, or
   inconsistent reads. `Book` reads `salesPaused()`, `bidCount()`, and the
   applicable `feeBpsForFace(face)` when the face is known. `Bid` decodes all
   seven words with `DecodeBid`, then reads `bidMaxFeeBps(id)` and sets
   `FeeCapKnown` only after validating that rate. Use the same hash for both
   calls. Decode narrow ABI words before converting to the contract`s types.
4. For a registered tranche, read the stored state and unlock height at that
   block and set `ObservedAt` to its hash. For a prospective tranche, use
   `EstimateUnlock` with the verified build`s parameters and the earliest and
   latest possible first-credit heights. Supply that result as `ProjectedUnlock`.
   An unknown face or a window crossing an epoch or rounded unlock boundary
   gives conditional coverage only. Amounts use wei and are treated as immutable
   during checks.
5. Call `Check` at startup and in one bounded refresh worker. The scan is
   sequential, descending from the current highest ID. `MaxBids` is a per-check
   read budget. A truncated or failed scan clears any quote and reports
   `Complete=false`, including when a candidate was seen before the failure.
   Integrations with large books can add a verified active-ID index or
   resumable pagination with the same completeness and anchor checks.
6. Invoke `Revalidate` immediately before issuing work that depends on the
   result, passing fresh wall-clock time. An updated head, reorg, endpoint
   change, failed identity check, or expired evidence requires a fresh check.
   Keep the refresh outside the miner`s broadcast loop. The miner should wire
   this check into the job issuance gate and keep its workshare payout
   validation independent.

`RequireExecutable` is the zero-value mode and requires a complete scan plus a
registered-tranche quote. `AllowProjected` explicitly accepts a covered
first-credit estimate under the same complete-scan rule. `HoldToMaturity`
checks identity and freshness and skips the market. `MaxDiscountBPS` and
`MinPrice` protect the seller in either quote mode. Price and first-sale fee
use separate integer floors and the same checked uint256 intermediates as the
reference. A zero fee cap or a fee rounded to zero follows the reference
contract`s cap rule.

These results describe the anchored snapshot. Bid cancellation, escrow
consumption, market pause, and on-chain state transitions can affect any
future fill. The package offers no signing, settlement, or transaction methods.
`HoldToMaturity` is a mining policy choice, and a projected quote is an
estimate. No live chain checks or settlement were performed for this package.

Run `go test ./internal/deskcheck`. The tests cover the reported unlock
boundary, price and fee rounding, the escrow edge, malformed ABI, historic bid
IDs, partial observations, paused sales, stale evidence, and reorgs.
