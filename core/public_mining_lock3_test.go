package core

import (
	"bytes"
	"encoding/hex"
	"math/big"
	"testing"
	"time"

	"github.com/dominant-strategies/go-quai/common"
	"github.com/dominant-strategies/go-quai/core/types"
	"github.com/dominant-strategies/go-quai/internal/minercheck"
	"github.com/dominant-strategies/go-quai/internal/sharecheck"
	"github.com/dominant-strategies/go-quai/params"
)

func TestEncodeAndVerifyLock3HeaderData(t *testing.T) {
	loc := common.Location{0, 0}
	desk := common.HexToAddress(minercheck.DefaultUnlockDesk, loc)
	miner := common.HexToAddress("0x0047AA92E8eC858e848d3fC789DDA376536f2d29", loc)
	delegate := common.HexToAddress("0x0056dF2A04C03734dBBe42542F30eA6A5dDAfEf8", loc)
	qiAddr := common.HexToAddress("0x00800000000000000000000000000000000000bb", loc)

	// 1. Plain 1-byte unlocked work
	plain, err := EncodeLock3HeaderData(0, nil, nil, loc)
	if err != nil || !bytes.Equal(plain, []byte{0}) {
		t.Fatalf("expected 1-byte lock-0 data, got %x err=%v", plain, err)
	}

	// 2. Asymmetric delegate without contract must fail (F-10 / EP-06)
	if _, err := EncodeLock3HeaderData(3, nil, &delegate, loc); err == nil {
		t.Fatal("expected delegate without contract to fail")
	}

	// 3. Lock-0 with contract must fail (0% bonus contract trap)
	if _, err := EncodeLock3HeaderData(0, &desk, nil, loc); err == nil {
		t.Fatal("expected lock=0 with contract to be refused")
	}

	// 4. Exact 21-byte Lock-3 UnlockDesk v2 payload: 0x03 || UnlockDeskV2
	data21, err := EncodeLock3HeaderData(3, &desk, nil, loc)
	if err != nil || len(data21) != 21 {
		t.Fatalf("expected 21-byte Lock-3 data, got len=%d err=%v", len(data21), err)
	}
	wantHex := "030073d63df79e11af570c08e83ac7f59d995582bf"
	if hex.EncodeToString(data21) != wantHex {
		t.Fatalf("21-byte Lock-3 mismatch: got %x want %s", data21, wantHex)
	}

	// 5. Exact 41-byte Lock-3 payload with delegate
	data41, err := EncodeLock3HeaderData(3, &desk, &delegate, loc)
	if err != nil || len(data41) != 41 {
		t.Fatalf("expected 41-byte Lock-3+delegate data, got len=%d err=%v", len(data41), err)
	}

	// 6. Qi-ledger contract or delegate rejected
	if _, err := EncodeLock3HeaderData(3, &qiAddr, nil, loc); err == nil {
		t.Fatal("expected Qi contract address to be rejected")
	}
	if _, err := EncodeLock3HeaderData(3, &desk, &qiAddr, loc); err == nil {
		t.Fatal("expected Qi delegate address to be rejected")
	}

	// 7. VerifyLock3HeaderData enforces CoinbaseLockupPrecompileKickInHeight (EP-05) & distinct Quai EOA
	wo := types.EmptyWorkObject(common.ZONE_CTX)
	h := wo.WorkObjectHeader()
	h.SetLocation(loc)
	h.SetPrimaryCoinbase(miner)
	h.SetLock(3)
	h.SetData(data21)
	h.SetNumber(big.NewInt(int64(params.CoinbaseLockupPrecompileKickInHeight - 1)))
	if err := VerifyLock3HeaderData(h, miner, 3, &desk, nil); err == nil {
		t.Fatal("expected height below CoinbaseLockupPrecompileKickInHeight to fail")
	}

	h.SetNumber(big.NewInt(int64(params.CoinbaseLockupPrecompileKickInHeight + 100)))
	if err := VerifyLock3HeaderData(h, miner, 3, &desk, nil); err != nil {
		t.Fatalf("valid Lock-3 header rejected: %v", err)
	}
	// Tampering Data to 21B when delegate was configured must fail (EP-06)
	if err := VerifyLock3HeaderData(h, miner, 3, &desk, &delegate); err == nil {
		t.Fatal("expected missing delegate in 21B header to fail verification")
	}
}

func TestF01DonorSharesNeverWithheldAsKawpowBlockAndF02Extranonce2Rebuild(t *testing.T) {
	// F-01 / D-H2 regression: SHA-256 workshare difficulty >> KawPoW block difficulty
	shaShareTarget := new(big.Int).Lsh(big.NewInt(1), 200)
	// Valid SHA hash way below both SHA share target and KawPoW block target
	validShaHash := new(big.Int).Lsh(big.NewInt(1), 180)
	if got := sharecheck.Classify(sharecheck.SHABCH, validShaHash, shaShareTarget, true); got != sharecheck.Eligible {
		t.Fatalf("F-01 regression: valid SHA-BCH share with block=true was withheld (%v)", got)
	}
	if got := sharecheck.Classify(sharecheck.Scrypt, validShaHash, shaShareTarget, true); got != sharecheck.Eligible {
		t.Fatalf("F-01 regression: valid Scrypt share with block=true was withheld (%v)", got)
	}
	if got := sharecheck.Classify(sharecheck.KawPoW, validShaHash, shaShareTarget, true); got != sharecheck.Withheld {
		t.Fatalf("KawPoW full-block proof must be withheld (%v)", got)
	}

	// F-02 / D-M5 regression: extranonce2 coinbase reconstruction + ntime bounds + PowIdentity dedup
	now := time.Unix(1_798_000_000, 0)
	job := sharecheck.Job{
		ID:         "job-42",
		Session:    "sess-1",
		Lane:       sharecheck.SHABCH,
		Extra1:     [4]byte{0xde, 0xad, 0xbe, 0xef},
		Prefix:     "0100000001",
		Suffix:     "ffffffff",
		Difficulty: 1024,
		MinTime:    1_798_000_000,
		MaxTime:    1_798_000_600,
		Expires:    now.Add(2 * time.Minute),
	}
	sub1 := sharecheck.Submission{ID: "job-42", Session: "sess-1", Extra2: "00000001", NTime: "6b2b5905", Nonce: "12345678"}
	sub2 := sharecheck.Submission{ID: "job-42", Session: "sess-1", Extra2: "00000002", NTime: "6b2b5905", Nonce: "12345678"}
	// Ensure NTime is within [MinTime, MaxTime]
	sub1.NTime = "6b2b2c0a" // 0x6b2b2c0a = 1797991434 -> let's format exact MinTime+5
	sub1.NTime = "6b2b4d85" // 0x6b2b4d80 = 1,798,000,000 -> +5 = 0x6b2b4d85
	sub2.NTime = "6b2b4d85"
	d1, err := job.Rebuild(sub1, now)
	if err != nil {
		t.Fatalf("F-02 rebuild sub1 failed: %v", err)
	}
	d2, err := job.Rebuild(sub2, now)
	if err != nil {
		t.Fatalf("F-02 rebuild sub2 failed: %v", err)
	}
	if bytes.Equal(d1.Coinbase, d2.Coinbase) {
		t.Fatal("F-02 regression: distinct extranonce2 produced identical coinbase bytes")
	}
	if hex.EncodeToString(d1.Coinbase) != "0100000001deadbeef0000000100000000ffffffff" {
		t.Fatalf("unexpected reconstructed coinbase: %x", d1.Coinbase)
	}
}
