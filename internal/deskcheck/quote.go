package deskcheck

import (
	"errors"
	"math"
	"math/big"
	"time"
)

const (
	basisPoints   = 10_000
	maxDeskFeeBPS = 1000
)

type UnlockPoint struct {
	Epoch  uint32
	Height uint64
}

type UnlockEstimate struct {
	Earliest UnlockPoint
	Latest   UnlockPoint
}

// Certain reports whether both epoch and rounded height are fixed across the window.
func (e UnlockEstimate) Certain() bool { return e.Earliest == e.Latest && e.Earliest.Epoch != 0 }

// EstimateUnlock uses the first possible credited block, including both ends
// of the window. An existing tranche always uses its stored unlock height.
func EstimateUnlock(first, last, epochBlocks, lockBlocks uint64) (UnlockEstimate, error) {
	if first > last || epochBlocks == 0 || lockBlocks == 0 || last > math.MaxUint64-lockBlocks {
		return UnlockEstimate{}, errors.New("invalid first-credit window or lock parameters")
	}
	if last/epochBlocks >= math.MaxUint32 {
		return UnlockEstimate{}, errors.New("epoch exceeds the stored uint32 range")
	}
	point := func(credit uint64) UnlockPoint {
		raw := credit + lockBlocks
		return UnlockPoint{Epoch: uint32(credit/epochBlocks + 1), Height: raw - raw%epochBlocks}
	}
	e := UnlockEstimate{Earliest: point(first), Latest: point(last)}
	if e.Earliest.Height == 0 || e.Latest.Height > math.MaxUint32 {
		return UnlockEstimate{}, errors.New("rounded unlock height exceeds the stored nonzero uint32 range")
	}
	return e, nil
}

type Tranche struct {
	Owner, Miner    Address
	LockByte        uint8
	UnlockHeight    uint64
	Face            *big.Int // nil means unknown
	Registered      bool
	Claimed         bool
	FirstSaleDone   bool
	ObservedAt      Hash            // registered tranche state must be read at this block hash
	ProjectedUnlock *UnlockEstimate // required for an estimate of an unregistered tranche
}

type Bid struct {
	Bidder, Recipient Address
	LockByte          uint8
	DiscountBPS       uint16
	MaxUnlockHeight   uint64
	Active            bool
	Escrow            *big.Int
	MaxFeeBPS         uint16 // zero means the reference contract does not apply the cap
	FeeCapKnown       bool
}

type Mode uint8

const (
	RequireExecutable Mode = iota
	HoldToMaturity
	AllowProjected
)

type Policy struct {
	Mode             Mode
	MaxDiscountBPS   uint16   // 0 allows no discounted bids
	MinPrice         *big.Int // nonnegative wei
	MaxBids          uint64
	MaxAge           time.Duration
	ActivationHeight uint64
}

type Outcome uint8

const (
	Unavailable Outcome = iota
	Conditional
	Projected
	Executable
)

type Quote struct {
	Outcome           Outcome
	Reason            string
	Price, Fee, Total *big.Int
}

func isUint256(n *big.Int) bool  { return n != nil && n.Sign() >= 0 && n.BitLen() <= 256 }
func quaiLedger(a Address) bool  { return a != (Address{}) && a[1]&0x80 == 0 }
func reject(reason string) Quote { return Quote{Reason: reason} }

// Assess mirrors the bid-fill price and fee arithmetic of the reference contract
// and adds the configured seller constraints. Check handles pause and identity.
func Assess(t Tranche, b Bid, height uint64, feeBPS uint16, p Policy) Quote {
	unlock := t.UnlockHeight
	heightKnown := t.Registered
	if !t.Registered && t.ProjectedUnlock != nil && t.ProjectedUnlock.Certain() {
		unlock, heightKnown = t.ProjectedUnlock.Earliest.Height, true
	}
	switch {
	case !quaiLedger(t.Owner) || !quaiLedger(t.Miner) || t.LockByte < 1 || t.LockByte > 3:
		return reject("invalid tranche owner, miner or lock byte")
	case t.Claimed || (heightKnown && height >= unlock):
		return reject("tranche is claimed or mature")
	case !b.Active || !isUint256(b.Escrow) || b.Escrow.Sign() == 0:
		return reject("bid is inactive or escrow is unavailable")
	case t.LockByte != b.LockByte || (heightKnown && unlock > b.MaxUnlockHeight):
		return reject("bid does not cover the tranche lock")
	case !quaiLedger(b.Bidder) || !quaiLedger(b.Recipient) || b.Bidder == t.Owner || b.Recipient == t.Owner:
		return reject("ineligible buyer or recipient")
	case !b.FeeCapKnown || !isUint256(p.MinPrice) || p.MaxDiscountBPS >= basisPoints || feeBPS > maxDeskFeeBPS || b.MaxFeeBPS > maxDeskFeeBPS:
		return reject("invalid price or rates")
	case b.DiscountBPS == 0 || b.DiscountBPS > p.MaxDiscountBPS:
		return reject("discount outside seller policy")
	case t.Face == nil || !heightKnown:
		return Quote{Outcome: Conditional, Reason: "tranche face or exact unlock height is unknown"}
	case !isUint256(t.Face):
		return reject("invalid tranche face")
	}
	divisor := big.NewInt(basisPoints)
	price := new(big.Int).Mul(t.Face, big.NewInt(int64(basisPoints-b.DiscountBPS)))
	if !isUint256(price) {
		return reject("bid price multiplication overflows uint256")
	}
	price.Quo(price, divisor)
	if price.Sign() == 0 || price.Cmp(p.MinPrice) < 0 {
		return reject("bid price is below seller floor or rounds to zero")
	}
	fee := new(big.Int)
	if !t.FirstSaleDone && t.Owner == t.Miner {
		fee.Mul(price, big.NewInt(int64(feeBPS)))
		if !isUint256(fee) {
			return reject("bid fee multiplication overflows uint256")
		}
		fee.Quo(fee, divisor)
		if fee.Sign() > 0 && b.MaxFeeBPS > 0 && feeBPS > b.MaxFeeBPS {
			return reject("fee rate exceeds bid cap")
		}
	}
	total := new(big.Int).Add(price, fee)
	if !isUint256(total) || b.Escrow.Cmp(total) < 0 {
		return reject("escrow does not cover price plus fee")
	}
	outcome := Executable
	if !t.Registered {
		outcome = Projected
	}
	return Quote{Outcome: outcome, Price: price, Fee: fee, Total: total}
}
