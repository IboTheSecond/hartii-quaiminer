# Frontier recovery

This package is an offline implementation for the quaiminer handoff. Its fixtures use synthetic header identities, addresses and a fake clock. Integration requires the target miner checkout, Quai validation adapters and a private fixture network.

## Integration

1. Construct one `Frontier` with the miner's quorum and time limits. Set `MaxRollback` after confirming the miner's chain policy. The default allows a supported same-height fork and requires a candidate at or above the all-time ready height. A positive value permits a quorum-supported rollback within that depth of the high-water mark.
2. Convert real headers to `Header` only with canonical hash identities. Both verification callbacks must find and independently validate the original work corresponding to those identities against the correct chain context. `VerifyVote` must validate the authenticated peer and bind the header fields to the actual work, including any consensus checks needed before counting a vote. `VerifyParent` must verify the fetched work independently and bind its hash and height. The package checks that the requested hash and its immediate height link agree with the selected child.
3. Call `Observe` from the peer receive path with the authenticated identity and observed socket IP. Apply the miner's transport admission, connection caps and scoring before this call. One IPv4 /24 or IPv6 /48 contributes at most one vote, including IPv4-mapped addresses. Groups with conflicting live votes abstain. Live repeats and lower votes from the same peer preserve the previous vote and its expiration. Quorum chooses highest height, then most groups, then lexicographic hash and parent.
4. Read `Snapshot` on the tip-check clock. `HasQuorum` exposes the candidate before its parent is cached. When the parent is missing, schedule `Recover` from a paced recovery worker. The fetch adapter must honor its context, enforce the transport's read time and size limits and request exactly the supplied hash. The package bounds fetch concurrency, deduplicates in-flight hashes and discards a fetched parent when selection has changed. `CacheParent` brings independently verified backfill into the cache without increasing peer support.
5. On the miner's serialized job publication path, recheck `Snapshot.Ready` against the result being published. Use `Revision` to skip duplicate job generations. The snapshot can become unready without a revision change, so use `Ready` to stop admission when quorum or linked work expires. The watchdog advances only when a fully recoverable candidate exceeds the previous high-water height. Decouple client output from this clock with a bounded writer per client and coalescing of obsolete jobs.
6. On shutdown cancel the engine's observation and recovery contexts, close the frontier and join caller-owned workers before releasing adapter resources. Use parent validation and fetch adapters that return after cancellation. `Close` cancels and joins in-flight recovery calls.

## Verification

`go test ./internal/frontiercheck` exercises synthetic quorum, recovery, expiry, watchdog, rollback and cancellation. The target miner's consensus validation, chain connectivity and job publication require integration tests.

## Improvements made

- Preserve the selected parent during cache-capacity eviction.
- Treat conflicting votes in one prefix as abstentions, and check deterministic selection with simulated peers.

## Ideas deferred

- Wire the callbacks to real Quai work and verify peer grouping and reorg policy with the target miner on a private fixture network.
- Prove integration with the miner's Stratum writers and publication lifecycle.
