package minercheck

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/sha3"
)

type fakeRPC struct {
	deskCode    string
	minerCode   string
	chainID     string
	head        string
	salesPaused bool
	bidCount    uint64
	failNext    bool
	calls       int
}

func makeCodeAndHash(seed string) (string, string) {
	raw := []byte("runtime-bytecode-" + seed)
	codeHex := "0x" + hex.EncodeToString(raw)
	h := sha3.NewLegacyKeccak256()
	h.Write(raw)
	return codeHex, "0x" + hex.EncodeToString(h.Sum(nil))
}

func abiWordUint(v uint64) string { return fmt.Sprintf("0x%064x", v) }
func abiWordBool(b bool) string {
	if b {
		return abiWordUint(1)
	}
	return abiWordUint(0)
}

func (f *fakeRPC) Read(_ context.Context, method string, params ...any) (json.RawMessage, error) {
	f.calls++
	if f.failNext {
		return nil, errors.New("rpc 429")
	}
	reply := func(s string) (json.RawMessage, error) {
		b, _ := json.Marshal(s)
		return b, nil
	}
	switch method {
	case "quai_chainId":
		return reply(f.chainID)
	case "quai_blockNumber":
		return reply(f.head)
	case "quai_getCode":
		addr := params[0].(string)
		switch strings.ToLower(addr) {
		case strings.ToLower(DefaultUnlockDesk):
			return reply(f.deskCode)
		default:
			return reply(f.minerCode)
		}
	case "quai_call":
		call := params[0].(map[string]string)
		data := call["data"]
		switch {
		case data == selSalesPaused:
			return reply(abiWordBool(f.salesPaused))
		case data == selBidCount:
			return reply(abiWordUint(f.bidCount))
		case data == selTotalEscrow:
			return reply(abiWordUint(6000))
		case strings.HasPrefix(data, selBid):
			// 7 words: bidder, lockByte=3, discount=1200, maxUnlock=18499198, active=1, escrow=2000, recipient
			bidder := strings.Repeat("0", 24) + "00606ee2ff3a26b20213906a41aa8cafcb251237"
			recip := strings.Repeat("0", 24) + "0056df2a04c03734dbbe42542f30ea6a5ddafef8"
			out := "0x" + bidder +
				fmt.Sprintf("%064x", 3) +
				fmt.Sprintf("%064x", 1200) +
				fmt.Sprintf("%064x", 18499198) +
				fmt.Sprintf("%064x", 1) +
				fmt.Sprintf("%064x", 2000) +
				recip
			return reply(out)
		}
	}
	return nil, fmt.Errorf("unhandled %s", method)
}

func TestAddressValidation(t *testing.T) {
	if _, err := ParseCyprus1QuaiAddress(DefaultUnlockDesk); err != nil {
		t.Fatalf("valid Cyprus-1 Desk rejected: %v", err)
	}
	// Qi ledger rejected
	if _, err := ParseCyprus1QuaiAddress("0x0080000000000000000000000000000000000001"); err == nil {
		t.Fatal("Qi UTXO address was accepted")
	}
	// External Ethereum address rejected
	if _, err := ParseCyprus1QuaiAddress("0x71C7656EC7ab88b098defB751B7401B5f6d8976F"); err == nil {
		t.Fatal("external EVM address was accepted")
	}
	// Bad mixed-case checksum rejected
	if _, err := ParseCyprus1QuaiAddress("0x0073D63dF79E11AF570C08E83ac7F59d995582bF"); err == nil {
		t.Fatal("corrupted EIP-55 checksum was accepted")
	}
	// Placeholder rejected
	if _, err := ParseCyprus1QuaiAddress("0x000000000000000000000000000000000000dead"); err == nil {
		t.Fatal("placeholder dead address was accepted")
	}
}

func TestDeskAndMinerWalletGate(t *testing.T) {
	deskCode, deskHash := makeCodeAndHash("desk")
	now := time.Unix(1_798_000_000, 0).UTC()
	rpc := &fakeRPC{
		deskCode:  deskCode,
		minerCode: "0x",
		chainID:   "0x9",
		head:      "0xb32000", // 11,739,136
		bidCount:  2,
	}
	cfg := DefaultConfig()
	cfg.DeskCodeHash = deskHash

	v, err := NewVerifierWithReader(rpc, cfg)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Desk health passes and caches off-loop
	snap, err := v.CheckDesk(context.Background(), now)
	if err != nil {
		t.Fatalf("CheckDesk failed: %v", err)
	}
	if snap.CoveringLock3Bids != 2 || snap.BestDiscountBPS != 1200 {
		t.Fatalf("unexpected desk bid coverage: %+v", snap)
	}
	callsAfterFirst := rpc.calls
	if _, err := v.CheckDesk(context.Background(), now.Add(30*time.Second)); err != nil {
		t.Fatal(err)
	}
	if rpc.calls != callsAfterFirst {
		t.Fatalf("CheckDesk did not honor TTL cache: %d -> %d", callsAfterFirst, rpc.calls)
	}

	// 2. Any plain wallet may mine. No payment or subscription is read.
	miner, err := ParseCyprus1QuaiAddress("0x0047AA92E8eC858e848d3fC789DDA376536f2d29")
	if err != nil {
		t.Fatal(err)
	}
	callsBefore := rpc.calls
	if _, err := v.CheckMiner(context.Background(), miner, now); err != nil {
		t.Fatalf("plain wallet was rejected: %v", err)
	}
	if got := rpc.calls - callsBefore; got != 1 {
		t.Fatalf("expected one wallet code read, got %d calls", got)
	}

	// 3. A verified wallet survives a short RPC failure, but not beyond the grace window
	rpc.failNext = true
	if _, err := v.CheckMiner(context.Background(), miner, now.Add(4*time.Minute)); err != nil {
		t.Fatalf("verified wallet should survive a transient RPC failure: %v", err)
	}
	if _, err := v.CheckMiner(context.Background(), miner, now.Add(9*time.Minute)); err == nil {
		t.Fatal("wallet was accepted beyond the grace window without a successful read")
	}
	unknown, err := ParseCyprus1QuaiAddress("0x0056Df2a04C03734dbBE42542f30EA6A5DdafEF8")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.CheckMiner(context.Background(), unknown, now); err == nil {
		t.Fatal("never-verified wallet was accepted during an RPC failure")
	}

	// 4. A contract, the desk and Qi addresses are rejected
	rpc.failNext = false
	rpc.minerCode = "0x6080604052"
	otherMiner, _ := ParseCyprus1QuaiAddress("0x0012345678901234567890123456789012345678")
	if _, err := v.CheckMiner(context.Background(), otherMiner, now); err == nil || !strings.Contains(err.Error(), "smart contract") {
		t.Fatalf("expected contract miner address to be rejected: %v", err)
	}
	// A cached wallet that gains code is dropped, with no grace.
	if _, err := v.CheckMiner(context.Background(), miner, now.Add(4*time.Minute)); err == nil {
		t.Fatal("cached wallet that became a contract was accepted")
	}
	if _, err := v.CheckMiner(context.Background(), v.deskAddr, now); err == nil {
		t.Fatal("the desk was accepted as a payout address")
	}
	qi := miner
	qi[1] = 0x80
	if _, err := v.CheckMiner(context.Background(), qi, now); err == nil {
		t.Fatal("Qi address was accepted")
	}
}

func TestPausedDeskStopsAtOnce(t *testing.T) {
	deskCode, deskHash := makeCodeAndHash("desk")
	rpc := &fakeRPC{chainID: "0x9", head: "0xb338c8", deskCode: deskCode, minerCode: "0x", bidCount: 1}
	cfg := DefaultConfig()
	cfg.DeskCodeHash = deskHash
	v, err := NewVerifierWithReader(rpc, cfg)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := v.CheckDesk(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	later := now.Add(cfg.DeskTTL + time.Second)
	rpc.failNext = true
	if _, err := v.CheckDesk(context.Background(), later); err != nil {
		t.Fatalf("a failed read should use the grace window: %v", err)
	}
	rpc.failNext, rpc.salesPaused = false, true
	if _, err := v.CheckDesk(context.Background(), later); err == nil {
		t.Fatal("a paused desk kept handing out work during the grace window")
	}
	rpc.failNext = true
	if _, err := v.CheckDesk(context.Background(), later); err == nil {
		t.Fatal("a failed read revived the snapshot from before the pause")
	}
}
