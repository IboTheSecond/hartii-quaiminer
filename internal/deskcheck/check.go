package deskcheck

import (
	"context"
	"errors"
	"math/big"
	"time"
)

// Identity binds the chain, Desk, payout, and provider generation. Source is a
// stable opaque identifier. Exchange it when an endpoint or trust set changes.
type Identity struct {
	ChainID      uint64
	Genesis      Hash
	Source       string
	Desk, Payout Address
	DeskCode     Hash
}

type Anchor struct {
	Identity
	Height              uint64
	BlockHash           Hash
	BlockTime           time.Time
	Verified, PayoutEOA bool
}

type Book struct {
	Paused   bool
	BidCount uint64
	FeeBPS   uint16
}

// Reader must cross-check the selected zone head against the verified frontier,
// attest payout account eligibility, and pin every state read to at.BlockHash.
// Implementations must reject missing data and surface cancellation. Bid includes
// its independently read fee cap. Book.FeeBPS is the rate for the requested face.
type Reader interface {
	Anchor(ctx context.Context) (Anchor, error)
	Book(ctx context.Context, at Anchor, face *big.Int) (Book, error)
	Bid(ctx context.Context, at Anchor, id uint64) (Bid, error)
}

type Report struct {
	Anchor   Anchor
	Scanned  uint64
	Complete bool
	BidID    uint64
	Quote    Quote
	Reason   string

	boundAnchor Anchor
	checkedAt   time.Time
	maxAge      time.Duration
	allowed     bool
}

func validateAnchor(at Anchor, expected Identity, now time.Time, maxAge time.Duration, minHeight uint64) error {
	if at.Identity != expected || !at.Verified || !at.PayoutEOA || at.Height == 0 ||
		at.Height < minHeight || at.BlockHash == (Hash{}) {
		return errors.New("Desk or payout identity could not be verified at the required head")
	}
	if at.BlockTime.IsZero() || now.Before(at.BlockTime) || now.Sub(at.BlockTime) >= maxAge {
		return errors.New("Desk head is stale or in the future")
	}
	return nil
}

func sameAnchor(a, b Anchor) bool {
	sameTime := a.BlockTime.Equal(b.BlockTime)
	a.BlockTime, b.BlockTime = time.Time{}, time.Time{}
	return sameTime && a == b
}

func readAnchor(ctx context.Context, r Reader) (Anchor, error) {
	if err := ctx.Err(); err != nil {
		return Anchor{}, err
	}
	at, err := r.Anchor(ctx)
	if cancelled := ctx.Err(); cancelled != nil {
		return Anchor{}, cancelled
	}
	if err != nil {
		return Anchor{}, errors.New("verified Desk anchor is unavailable")
	}
	return at, nil
}

// Check scans the newest IDs first with at most MaxBids sequential reads.
// A failed or truncated scan is incomplete and offers no executable quote.
func Check(ctx context.Context, r Reader, expected Identity, t Tranche, p Policy, now time.Time) (Report, error) {
	if r == nil || !expected.validRoute() || expected.Source == "" || expected.Genesis == (Hash{}) ||
		expected.DeskCode == (Hash{}) {
		return Report{}, errors.New("incomplete Desk identity configuration")
	}
	if p.MaxAge <= 0 || p.Mode > AllowProjected || p.MaxDiscountBPS >= basisPoints ||
		(p.Mode != HoldToMaturity && (p.MaxBids == 0 || !isUint256(p.MinPrice))) {
		return Report{}, errors.New("invalid Desk check policy")
	}
	at, err := readAnchor(ctx, r)
	if err != nil {
		return Report{}, err
	}
	if err := validateAnchor(at, expected, now, p.MaxAge, p.ActivationHeight); err != nil {
		return Report{}, err
	}

	result := Report{Anchor: at}
	if p.Mode == HoldToMaturity {
		result.Reason = "hold-to-maturity policy"
	} else if t.Miner != expected.Payout || (t.Registered && t.ObservedAt != at.BlockHash) {
		result.Reason = "tranche state is missing or belongs to a different payout or block"
	} else {
		scan(ctx, r, at, t, p, &result)
	}

	last, err := readAnchor(ctx, r)
	if err != nil {
		return Report{Anchor: at, Scanned: result.Scanned}, err
	}
	if !sameAnchor(at, last) {
		return Report{Anchor: at, Scanned: result.Scanned}, errors.New("Desk anchor changed or became unavailable during the check")
	}

	result.boundAnchor, result.checkedAt, result.maxAge = at, now, p.MaxAge
	result.allowed = p.Mode == HoldToMaturity || (result.Complete &&
		(result.Quote.Outcome == Executable || (p.Mode == AllowProjected && result.Quote.Outcome == Projected)))
	return result, nil
}

func scan(ctx context.Context, r Reader, at Anchor, t Tranche, p Policy, result *Report) {
	var face *big.Int
	if t.Face != nil {
		face = new(big.Int).Set(t.Face)
	}
	book, err := r.Book(ctx, at, face)
	switch {
	case err != nil || book.FeeBPS > maxDeskFeeBPS:
		result.Reason = "Desk market state is unavailable"
		return
	case book.Paused:
		result.Complete = true
		result.Reason = "Desk sales are paused"
		return
	}

	complete := book.BidCount <= p.MaxBids
	for id := book.BidCount; id > 0 && result.Scanned < p.MaxBids; id-- {
		if ctx.Err() != nil {
			complete = false
			break
		}
		result.Scanned++
		b, err := r.Bid(ctx, at, id)
		if err != nil || !isUint256(b.Escrow) || (b.Active && (!b.FeeCapKnown || b.MaxFeeBPS > maxDeskFeeBPS)) {
			complete = false
			continue
		}
		q := Assess(t, b, at.Height, book.FeeBPS, p)
		if q.Outcome > result.Quote.Outcome ||
			(q.Outcome >= Projected && q.Outcome == result.Quote.Outcome && q.Price.Cmp(result.Quote.Price) > 0) {
			result.Quote, result.BidID = q, id
		}
	}
	result.Complete = complete
	if !complete {
		result.Quote, result.BidID = Quote{}, 0
		result.Reason = "Desk bid scan is incomplete"
	} else if result.Quote.Outcome == Unavailable {
		result.Reason = "complete Desk scan found no eligible coverage"
	}
}

// Revalidate checks a package-issued report immediately before it is relied on.
// Work issuance and snapshot refresh scheduling belong to the caller.
func Revalidate(ctx context.Context, r Reader, report Report, now time.Time) error {
	if r == nil || !report.allowed {
		return errors.New("Desk policy does not permit work on this evidence")
	}
	if now.Before(report.checkedAt) || now.Sub(report.checkedAt) >= report.maxAge {
		return errors.New("Desk evidence has expired")
	}
	at, err := readAnchor(ctx, r)
	if err != nil {
		return err
	}
	if !sameAnchor(at, report.boundAnchor) {
		return errors.New("Desk identity or head changed")
	}
	return validateAnchor(at, report.boundAnchor.Identity, now, report.maxAge, 0)
}
