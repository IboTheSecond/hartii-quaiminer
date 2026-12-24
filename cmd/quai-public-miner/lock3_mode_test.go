package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/dominant-strategies/go-quai/common"
	"github.com/dominant-strategies/go-quai/internal/passcheck"
	"golang.org/x/crypto/sha3"
)

type stubPassRPC struct {
	deskCode  string
	planCode  string
	active    bool
	paidUntil uint64
}

func makeStubCode(tag string) (string, string) {
	raw := []byte("stub-" + tag)
	h := sha3.NewLegacyKeccak256()
	h.Write(raw)
	return "0x" + hex.EncodeToString(raw), "0x" + hex.EncodeToString(h.Sum(nil))
}

func (s *stubPassRPC) Read(_ context.Context, method string, params ...any) (json.RawMessage, error) {
	enc := func(v string) (json.RawMessage, error) {
		b, _ := json.Marshal(v)
		return b, nil
	}
	switch method {
	case "quai_chainId":
		return enc("0x9")
	case "quai_blockNumber":
		return enc("0xb32000")
	case "quai_getCode":
		a := strings.ToLower(params[0].(string))
		switch a {
		case strings.ToLower(passcheck.DefaultUnlockDesk):
			return enc(s.deskCode)
		case strings.ToLower(passcheck.DefaultPlanAddress):
			return enc(s.planCode)
		default:
			return enc("0x")
		}
	case "quai_call":
		data := params[0].(map[string]string)["data"]
		switch {
		case data == "0xb6b97664": // salesPaused
			return enc(fmt.Sprintf("0x%064x", 0))
		case data == "0xb40a5627": // bidCount
			return enc(fmt.Sprintf("0x%064x", 1))
		case data == "0xa3d89844": // totalEscrow
			return enc(fmt.Sprintf("0x%064x", 2000))
		case strings.HasPrefix(data, "0x454a2ab3"): // bid(1)
			bidder := strings.Repeat("0", 24) + "00606ee2ff3a26b20213906a41aa8cafcb251237"
			recip := strings.Repeat("0", 24) + "0056df2a04c03734dbbe42542f30ea6a5ddafef8"
			return enc("0x" + bidder +
				fmt.Sprintf("%064x", 3) +
				fmt.Sprintf("%064x", 1200) +
				fmt.Sprintf("%064x", 18499198) +
				fmt.Sprintf("%064x", 1) +
				fmt.Sprintf("%064x", 2000) +
				recip)
		case strings.HasPrefix(data, "0x9f8a13d7"): // isActive
			if s.active {
				return enc(fmt.Sprintf("0x%064x", 1))
			}
			return enc(fmt.Sprintf("0x%064x", 0))
		case strings.HasPrefix(data, "0x92cff5fe"): // paidUntil
			return enc(fmt.Sprintf("0x%064x", s.paidUntil))
		}
	}
	return nil, fmt.Errorf("unexpected %s", method)
}

func TestExpandHartiiSubcommandLock3Preset(t *testing.T) {
	args, done, err := expandHartiiSubcommand([]string{"lock3", "-scrypt", "127.0.0.1:3334"})
	if err != nil || done {
		t.Fatalf("unexpected done=%t err=%v", done, err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"-lock3", "-auto-anchor", "-publish-stock-workshares", "-sustained-publication", "-scrypt 127.0.0.1:3334"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expanded args %q missing %q", joined, want)
		}
	}
}

func TestLock3RuntimeEnforces100QuaiPassAndEffectiveLock(t *testing.T) {
	deskCode, deskHash := makeStubCode("desk")
	planCode, planHash := makeStubCode("plan")
	now := time.Unix(1_798_000_000, 0).UTC()
	rpc := &stubPassRPC{
		deskCode:  deskCode,
		planCode:  planCode,
		active:    false,
		paidUntil: 0,
	}
	cfg := passcheck.DefaultConfig()
	cfg.DeskCodeHash = deskHash
	cfg.PlanCodeHash = planHash
	v, err := passcheck.NewVerifierWithReader(rpc, cfg)
	if err != nil {
		t.Fatal(err)
	}
	rt := &lock3Runtime{
		verifier:    v,
		desk:        common.HexToAddress(passcheck.DefaultUnlockDesk, zone),
		defaultLock: 3,
		requirePass: true,
	}
	rt.deskOK.Store(true)

	if got := rt.EffectiveLock(0); got != 3 {
		t.Fatalf("expected worker lock=0 to upgrade to defaultLock 3, got %d", got)
	}
	if got := rt.EffectiveLock(2); got != 2 {
		t.Fatalf("expected explicit worker lock=2 to be preserved, got %d", got)
	}

	miner := common.HexToAddress("0x0047AA92E8eC858e848d3fC789DDA376536f2d29", zone)
	if err := rt.AuthorizeWorker(miner, now); err == nil || !strings.Contains(err.Error(), "100 QUAI / 30d") {
		t.Fatalf("unsubscribed miner was permitted: %v", err)
	}

	qiMiner := common.HexToAddress("0x00800000000000000000000000000000000000bb", zone)
	if err := rt.AuthorizeWorker(qiMiner, now); err == nil {
		t.Fatal("Qi miner address was permitted in Lock-3 mode")
	}

	rpc.active = true
	rpc.paidUntil = uint64(now.Add(30 * 24 * time.Hour).Unix())
	if err := rt.AuthorizeWorker(miner, now); err != nil {
		t.Fatalf("subscribed miner rejected: %v", err)
	}

	rt.deskOK.Store(false)
	if err := rt.AuthorizeWorker(miner, now); err == nil {
		t.Fatal("halted desk monitor permitted work")
	}
}
