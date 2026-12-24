package deskcheck

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"math/big"
	"testing"
	"time"
)

func amount(n int64) *big.Int { return big.NewInt(n) }
func address(n byte) Address  { return Address{19: n} }
func hash(n byte) Hash        { return Hash{31: n} }

func TestUnlockRounding(t *testing.T) {
	for _, tc := range []struct{ first, want uint64 }{
		{12190000, 18450000}, {12192799, 18450000}, {12192800, 18500000},
	} {
		got, err := EstimateUnlock(tc.first, tc.first, 50000, 6307200)
		if err != nil || got.Earliest.Epoch != 244 || got.Earliest.Height != tc.want || !got.Certain() {
			t.Fatalf("first %d: %+v, %v", tc.first, got, err)
		}
	}
	got, err := EstimateUnlock(12192799, 12192800, 50000, 6307200)
	if err != nil || got.Certain() {
		t.Fatalf("straddled rounding: %+v, %v", got, err)
	}
	if _, err := EstimateUnlock(^uint64(0), ^uint64(0), 1, 1); err == nil {
		t.Fatal("overflow accepted")
	}
}

func TestDecodeBid(t *testing.T) {
	raw := make([]byte, 7*32)
	raw[31], raw[63], raw[95], raw[127], raw[159], raw[191], raw[223] = 4, 3, 200, 99, 1, 77, 5
	hexABI := func(b []byte) string { return "0x" + hex.EncodeToString(b) }
	b, err := DecodeBid(hexABI(raw))
	if err != nil || b.Bidder != address(4) || b.LockByte != 3 || b.DiscountBPS != 200 || b.MaxUnlockHeight != 99 || !b.Active || b.Escrow.Cmp(amount(77)) != 0 || b.Recipient != address(5) {
		t.Fatalf("%+v, %v", b, err)
	}
	for _, data := range []string{"0X" + hex.EncodeToString(raw), hexABI(raw) + "00", hexABI(raw[:len(raw)-1]), hexABI(raw)[:len(hexABI(raw))-1] + "g"} {
		if _, err := DecodeBid(data); err == nil {
			t.Fatal("malformed ABI accepted")
		}
	}
	for _, i := range []int{0, 62, 93, 119, 128, 159, 192} {
		bad := bytes.Clone(raw)
		bad[i] = 2
		if _, err := DecodeBid(hexABI(bad)); err == nil {
			t.Fatalf("padding or bool accepted at %d", i)
		}
	}
	if _, err := DecodeQuantityUint64("0x00"); err == nil {
		t.Fatal("leading zero accepted")
	}
	if _, err := DecodeQuantityUint64("0x10000000000000000"); err == nil {
		t.Fatal("overflow accepted")
	}
	if got, err := DecodeQuantityUint64("0x0"); err != nil || got != 0 {
		t.Fatalf("zero got %d, %v", got, err)
	}
}

func fixture() (Tranche, Bid, Policy) {
	return Tranche{Owner: address(1), Miner: address(1), LockByte: 3, UnlockHeight: 200, Face: amount(102), Registered: true, ObservedAt: hash(3)},
		Bid{Active: true, Bidder: address(2), Recipient: address(3), LockByte: 3, MaxUnlockHeight: 200, Escrow: amount(100), DiscountBPS: 333, MaxFeeBPS: 300, FeeCapKnown: true},
		Policy{Mode: RequireExecutable, MaxDiscountBPS: 500, MinPrice: amount(98), MaxBids: 100, MaxAge: time.Minute}
}

func TestCoverage(t *testing.T) {
	tr, b, p := fixture()
	q := Assess(tr, b, 100, 300, p)
	if q.Outcome != Executable || q.Price.Cmp(amount(98)) != 0 || q.Fee.Cmp(amount(2)) != 0 || q.Total.Cmp(amount(100)) != 0 {
		t.Fatalf("exact escrow: %+v", q)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*Tranche, *Bid, *Policy)
	}{
		{"escrow short", func(_ *Tranche, b *Bid, _ *Policy) { b.Escrow = amount(99) }},
		{"seller price", func(_ *Tranche, _ *Bid, p *Policy) { p.MinPrice = amount(99) }},
		{"discount cap", func(_ *Tranche, _ *Bid, p *Policy) { p.MaxDiscountBPS = 200 }},
		{"fee cap", func(_ *Tranche, b *Bid, _ *Policy) { b.MaxFeeBPS = 299 }},
		{"recipient is owner", func(tr *Tranche, b *Bid, _ *Policy) { b.Recipient = tr.Owner }},
		{"buyer is owner", func(tr *Tranche, b *Bid, _ *Policy) { b.Bidder = tr.Owner }},
		{"inactive", func(_ *Tranche, b *Bid, _ *Policy) { b.Active = false }},
		{"wrong lock", func(_ *Tranche, b *Bid, _ *Policy) { b.LockByte = 2 }},
		{"mature", func(tr *Tranche, _ *Bid, _ *Policy) { tr.UnlockHeight = 100 }},
		{"too late", func(_ *Tranche, b *Bid, _ *Policy) { b.MaxUnlockHeight = 199 }},
		{"overflow", func(tr *Tranche, _ *Bid, _ *Policy) { tr.Face = new(big.Int).Lsh(amount(1), 255) }},
		{"zero price", func(tr *Tranche, _ *Bid, p *Policy) { tr.Face = amount(1); p.MinPrice = amount(0) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, b, p := fixture()
			tc.mutate(&tr, &b, &p)
			if q := Assess(tr, b, 100, 300, p); q.Outcome != Unavailable {
				t.Fatalf("%+v", q)
			}
		})
	}
	tr.Face = nil
	if q := Assess(tr, b, 100, 300, p); q.Outcome != Conditional {
		t.Fatalf("unknown face: %+v", q)
	}
	tr, b, p = fixture()
	tr.Registered = false
	point := UnlockPoint{Epoch: 1, Height: 200}
	tr.ProjectedUnlock = &UnlockEstimate{Earliest: point, Latest: point}
	if q := Assess(tr, b, 100, 300, p); q.Outcome != Projected {
		t.Fatalf("estimate: %+v", q)
	}
	tr.ProjectedUnlock.Latest.Height = 201
	if q := Assess(tr, b, 100, 300, p); q.Outcome != Conditional {
		t.Fatalf("uncertain unlock: %+v", q)
	}
	tr, b, p = fixture()
	b.MaxFeeBPS = 0
	if q := Assess(tr, b, 100, 300, p); q.Outcome != Executable {
		t.Fatalf("no fee cap: %+v", q)
	}
}

type fakeReader struct {
	anchor  Anchor
	count   uint64
	match   uint64
	fail    uint64
	pause   bool
	calls   uint64
	change  bool
	anchors int
}

func (f *fakeReader) Anchor(ctx context.Context) (Anchor, error) {
	f.anchors++
	got := f.anchor
	if f.change && f.anchors > 1 {
		got.BlockHash = hash(80)
	}
	return got, ctx.Err()
}
func (f *fakeReader) Book(_ context.Context, at Anchor, _ *big.Int) (Book, error) {
	if at != f.anchor {
		return Book{}, errors.New("wrong anchor")
	}
	return Book{BidCount: f.count, FeeBPS: 300, Paused: f.pause}, nil
}
func (f *fakeReader) Bid(ctx context.Context, at Anchor, id uint64) (Bid, error) {
	f.calls++
	if at != f.anchor || id == f.fail {
		return Bid{}, errors.New("simulated failed read")
	}
	_, b, _ := fixture()
	b.Active = id == f.match
	return b, ctx.Err()
}
func TestScanAndRevalidate(t *testing.T) {
	now := time.Unix(1000, 0)
	identity := Identity{ChainID: 9, Genesis: hash(1), Source: "local-fixture", Desk: address(4), DeskCode: hash(2), Payout: address(1)}
	at := Anchor{Identity: identity, Height: 100, BlockHash: hash(3), BlockTime: now, Verified: true, PayoutEOA: true}
	tr, _, p := fixture()
	ctx := context.Background()
	for _, tc := range []struct {
		name              string
		change            func(*fakeReader, *Policy)
		complete, allowed bool
		calls             uint64
	}{
		{"bid outside both windows", func(*fakeReader, *Policy) {}, true, true, 100},
		{"bounded", func(_ *fakeReader, p *Policy) { p.MaxBids = 64 }, false, false, 64},
		{"partial", func(f *fakeReader, _ *Policy) { f.fail = 40 }, false, false, 100},
		{"empty", func(f *fakeReader, _ *Policy) { f.count = 0 }, true, false, 0},
		{"paused", func(f *fakeReader, _ *Policy) { f.pause = true }, true, false, 0},
		{"hold and paused", func(f *fakeReader, p *Policy) { f.pause = true; p.Mode = HoldToMaturity }, false, true, 0},
		{"wrong identity", func(f *fakeReader, _ *Policy) { f.anchor.DeskCode = hash(4) }, false, false, 0},
		{"stale", func(f *fakeReader, _ *Policy) { f.anchor.BlockTime = now.Add(-time.Hour) }, false, false, 0},
		{"reorg", func(f *fakeReader, _ *Policy) { f.change = true }, false, false, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeReader{anchor: at, count: 100, match: 35}
			p := p
			tc.change(f, &p)
			got, err := Check(ctx, f, identity, tr, p, now)
			if got.Complete != tc.complete || (Revalidate(ctx, f, got, now) == nil) != tc.allowed || f.calls != tc.calls {
				t.Fatalf("%+v, err=%v calls=%d", got, err, f.calls)
			}
		})
	}
	f := &fakeReader{anchor: at, count: 100, match: 35}
	got, err := Check(ctx, f, identity, tr, p, now)
	if err != nil {
		t.Fatal(err)
	}
	if Revalidate(ctx, f, got, now.Add(time.Minute)) == nil {
		t.Fatal("expired quote revalidated")
	}
	f.anchor.BlockHash = hash(7)
	if Revalidate(ctx, f, got, now) == nil {
		t.Fatal("reorg quote revalidated")
	}
	f.anchor = at
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if Revalidate(cancelled, f, got, now) == nil {
		t.Fatal("cancelled quote revalidated")
	}
}
