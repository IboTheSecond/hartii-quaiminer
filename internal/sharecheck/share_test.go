package sharecheck

import (
	"bytes"
	"errors"
	"math/big"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStrictNetworkBoundary(t *testing.T) {
	for _, lane := range []Lane{SHABCH, SHABTC, Scrypt} {
		for _, tc := range []struct {
			hash int64
			want Decision
		}{{99, Eligible}, {100, Invalid}, {101, Invalid}} {
			if got := Classify(lane, big.NewInt(tc.hash), big.NewInt(100), true); got != tc.want {
				t.Errorf("%s hash %d got %d want %d", lane, tc.hash, got, tc.want)
			}
		}
	}
	if Classify(KawPoW, big.NewInt(2), big.NewInt(3), true) != Withheld {
		t.Fatal("block leaked")
	}
	if Classify(KawPoW, big.NewInt(2), big.NewInt(3), false) != Invalid {
		t.Fatal("KawPoW must use upstream validity, not donor rule")
	}
	for _, bad := range []*big.Int{nil, big.NewInt(0), big.NewInt(-1)} {
		if Classify(SHABTC, big.NewInt(1), bad, false) != Invalid {
			t.Fatal("bad target")
		}
	}
}

func sample() (Job, Submission) {
	return Job{ID: "template1", Lane: Scrypt, Session: "workerA", Extra1: [4]byte{1, 2, 3, 4}, Prefix: "a1", Suffix: "00fe", Difficulty: 8, MinTime: 100, MaxTime: 130, Expires: time.Unix(160, 0)}, Submission{"template1", "workerA", "abcdef01", "00000065", "00000010"}
}
func TestCoinbaseRoundTrip(t *testing.T) {
	for _, lane := range []Lane{SHABCH, SHABTC, Scrypt} {
		j, s := sample()
		j.Lane = lane
		notices, err := j.Notices()
		if err != nil {
			t.Fatal(err)
		}
		if notices.Difficulty != 8 || notices.Coinbase2 != "0000000000fe" || notices.Extra2Size != 4 {
			t.Fatalf("bad notify %+v", notices)
		}
		a, err := j.Rebuild(s, time.Unix(110, 0))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(a.Coinbase, []byte{0xa1, 1, 2, 3, 4, 0xab, 0xcd, 0xef, 1, 0, 0, 0, 0, 0, 0xfe}) || a.Time != 101 || a.Nonce != 16 {
			t.Fatalf("wrong submission %x", a.Coinbase)
		}
		j.Extra1[0] = 42
		b, err := j.Rebuild(s, time.Unix(110, 0))
		if err != nil || bytes.Equal(a.Coinbase, b.Coinbase) {
			t.Fatal("session not bound")
		}
		s.Extra2 = "abcdef02"
		c, err := j.Rebuild(s, time.Unix(110, 0))
		if err != nil || bytes.Equal(b.Coinbase, c.Coinbase) {
			t.Fatal("worker extra ignored")
		}
	}
}
func TestRefuseBadSubmission(t *testing.T) {
	j, s := sample()
	for _, change := range []func(*Submission){func(a *Submission) { a.ID = "old" }, func(a *Submission) { a.Session = "workerB" }, func(a *Submission) { a.Extra2 = "abcdef" }, func(a *Submission) { a.NTime = "00000083" }, func(a *Submission) { a.NTime = "00000063" }, func(a *Submission) { a.Nonce = "0000000g" }, func(a *Submission) { a.Nonce = "-0000001" }} {
		bad := s
		change(&bad)
		if _, err := j.Rebuild(bad, time.Unix(110, 0)); err == nil {
			t.Error("accepted invalid worker submission")
		}
	}
	if _, err := j.Rebuild(s, j.Expires); err == nil {
		t.Error("expired")
	}
	j.Lane = KawPoW
	if _, err := j.Rebuild(s, time.Unix(110, 0)); err == nil {
		t.Error("wrong protocol")
	}
}
func TestBoundedDuplicateDecisions(t *testing.T) {
	seen := NewProofs(1)
	var n atomic.Int32
	var wg sync.WaitGroup
	now := time.Unix(10, 0)
	var id, other [32]byte
	id[0] = 1
	other[0] = 2
	for range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if seen.Admit(id, now, now.Add(time.Minute)) == nil {
				n.Add(1)
			}
		}()
	}
	wg.Wait()
	if n.Load() != 1 {
		t.Fatalf("%d accepted", n.Load())
	}
	if !errors.Is(seen.Admit(id, now, now.Add(time.Minute)), ErrDuplicate) {
		t.Fatal("replay")
	}
	if !errors.Is(seen.Admit(other, now, now.Add(time.Minute)), ErrCapacity) {
		t.Fatal("live entries evicted")
	}
	if err := seen.Admit(other, now.Add(time.Minute), now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
}
