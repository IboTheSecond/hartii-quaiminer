package deskcheck

import (
	"context"
	"testing"
	"time"
)

func TestIdentityIsCyprusOne(t *testing.T) {
	now := time.Unix(1000, 0)
	_, _, p := fixture()
	p.Mode = HoldToMaturity
	id := Identity{ChainID: 9, Genesis: hash(1), Source: "local", Desk: address(4), DeskCode: hash(2), Payout: address(1)}
	for _, change := range []func(*Identity){
		func(i *Identity) { i.ChainID = 15000 },
		func(i *Identity) { i.Payout[0] = 1; i.Desk[0] = 1 },
		func(i *Identity) { i.Payout = i.Desk },
	} {
		bad := id
		change(&bad)
		f := &fakeReader{anchor: Anchor{Identity: bad, Height: 100, BlockHash: hash(3), BlockTime: now, Verified: true, PayoutEOA: true}}
		if _, err := Check(context.Background(), f, bad, Tranche{}, p, now); err == nil {
			t.Error("wrong payout network or duplicate roles accepted")
		}
	}
}
func TestLock3Binding(t *testing.T) {
	id := Identity{ChainID: 9, Desk: address(4), Payout: address(1)}
	delegate := address(5)
	raw := append([]byte{3}, id.Desk[:]...)
	if err := id.CheckHeader(id.Payout, 3, raw, nil); err != nil {
		t.Fatal(err)
	}
	if err := id.CheckHeader(id.Payout, 3, append(raw, delegate[:]...), &delegate); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		p    Address
		lock byte
		data []byte
		d    *Address
	}{
		{id.Payout, 3, raw, &delegate}, {id.Payout, 3, append(raw, delegate[:]...), nil}, {id.Payout, 2, raw, nil}, {address(9), 3, raw, nil}, {id.Payout, 3, raw[:20], nil}, {id.Payout, 3, append([]byte{2}, id.Desk[:]...), nil},
	} {
		if id.CheckHeader(c.p, c.lock, c.data, c.d) == nil {
			t.Error("mismatched operator header accepted")
		}
	}
}
