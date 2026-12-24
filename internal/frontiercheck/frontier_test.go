package frontiercheck

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var (
	parent = Header{Hash: "p", Parent: "older", Height: 8}
	tip    = Header{Hash: "q", Parent: "p", Height: 9}
	next   = Header{Hash: "r", Parent: "q", Height: 10}
	one    = Peer{ID: "one", Addr: netip.MustParseAddr("11.0.0.1")}
	two    = Peer{ID: "two", Addr: netip.MustParseAddr("12.0.0.1")}
)

func setup(t *testing.T, fetch FetchParent, change func(*Config)) (*Frontier, func(time.Duration)) {
	t.Helper()
	if fetch == nil {
		fetch = func(context.Context, string) (Header, error) { return parent, nil }
	}
	start := time.Unix(100, 0)
	var elapsed atomic.Int64
	cfg := Config{
		Clock:   func() time.Time { return start.Add(time.Duration(elapsed.Load())) },
		VoteTTL: 5 * time.Second, ParentTTL: 10 * time.Second, StaleAfter: 6 * time.Second,
		Quorum: 2, MaxFetches: 1, MaxParents: 4, FetchTimeout: 2 * time.Second,
		VerifyVote: func(context.Context, Peer, Header) error { return nil },
		VerifyParent: func(_ context.Context, h Header) error {
			if strings.HasPrefix(h.Hash, "invalid") {
				return errors.New("invalid fixture")
			}
			return nil
		},
		FetchParent: fetch,
	}
	if change != nil {
		change(&cfg)
	}
	f, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	return f, func(d time.Duration) { elapsed.Add(int64(d)) }
}

func votes(t *testing.T, f *Frontier, h Header, peers ...Peer) {
	t.Helper()
	for _, peer := range peers {
		if err := f.Observe(context.Background(), peer, h); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMissingParentAndNonVotingCache(t *testing.T) {
	ctx := context.Background()
	var fetched []string
	f, tick := setup(t, func(_ context.Context, hash string) (Header, error) {
		fetched = append(fetched, hash)
		return parent, nil
	}, nil)
	if err := f.CacheParent(ctx, parent); err != nil {
		t.Fatal(err)
	}
	if s := f.Snapshot(); s.HasQuorum {
		t.Fatalf("cache manufactured quorum: %+v", s)
	}
	tick(10 * time.Second)
	votes(t, f, tip, one, two)
	if s := f.Snapshot(); !s.HasQuorum || s.Candidate != tip || s.Ready {
		t.Fatalf("missing-parent candidate unreachable: %+v", s)
	}
	if err := f.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	first := f.Snapshot()
	if !first.Ready || first.Parent != parent {
		t.Fatalf("missing parent did not recover: %+v", first)
	}
	tick(time.Second)
	votes(t, f, parent, one, two)
	votes(t, f, tip, one, two)
	if err := f.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if s := f.Snapshot(); s != first || len(fetched) != 1 || fetched[0] != parent.Hash {
		t.Fatalf("repeat mutated progress or refetched: %+v %v", s, fetched)
	}
	tick(4 * time.Second)
	if s := f.Snapshot(); s.Ready || s.HasQuorum {
		t.Fatalf("votes failed to expire on schedule: %+v", s)
	}
	tick(time.Second)
	votes(t, f, tip, one, two)
	if s := f.Snapshot(); !s.Stale || s.Ready || s.LastProgress != first.LastProgress {
		t.Fatalf("same tip restarted a stalled watchdog: %+v", s)
	}
}

func TestIndependentPrefixesAndDeterministicFork(t *testing.T) {
	f, _ := setup(t, nil, nil)
	sibling := Peer{ID: "sibling", Addr: netip.MustParseAddr("::ffff:11.0.0.250")}
	three := Peer{ID: "three", Addr: netip.MustParseAddr("2001:4860:1:1::1")}
	four := Peer{ID: "four", Addr: netip.MustParseAddr("2001:4860:2:1::1")}
	fork := Header{Hash: "a", Parent: "p", Height: 9}
	votes(t, f, tip, one, sibling)
	if f.Snapshot().HasQuorum {
		t.Fatal("duplicate prefix counted twice")
	}
	votes(t, f, tip, two)
	votes(t, f, fork, four, three)
	if s := f.Snapshot(); s.Candidate != fork {
		t.Fatalf("tied candidates did not sort by hash: %+v", s)
	}
	votes(t, f, fork, sibling)
	if s := f.Snapshot(); !s.HasQuorum || s.Candidate != fork || s.Groups != 2 {
		t.Fatalf("equivocating prefix counted: %+v", s)
	}
}

func TestConcurrentFetchDoesNotClobberNewTip(t *testing.T) {
	ctx := context.Background()
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	f, _ := setup(t, func(ctx context.Context, hash string) (Header, error) {
		calls.Add(1)
		close(started)
		select {
		case <-ctx.Done():
			return Header{}, ctx.Err()
		case <-release:
			return parent, nil
		}
	}, nil)
	votes(t, f, tip, one, two)
	done := make(chan error, 1)
	go func() { done <- f.Recover(ctx) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("fetch did not start")
	}
	if err := f.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	votes(t, f, next, one, two)
	if err := f.Recover(ctx); !errors.Is(err, ErrFetchLimit) {
		t.Fatalf("concurrency bound returned %v", err)
	}
	if err := f.CacheParent(ctx, tip); err != nil {
		t.Fatal(err)
	}
	want := f.Snapshot()
	if want.Candidate != next || !want.Ready {
		t.Fatalf("new tip blocked by original fetch: %+v", want)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if s := f.Snapshot(); s != want || calls.Load() != 1 {
		t.Fatalf("obsolete response clobbered tip or duplicate fetch ran: %+v", s)
	}
}

func TestSupportedReorgAndWrongParent(t *testing.T) {
	ctx := context.Background()
	forkParent := Header{Hash: "alt", Parent: "older", Height: 7}
	fork := Header{Hash: "branch", Parent: "alt", Height: 8}
	f, tick := setup(t, nil, func(cfg *Config) { cfg.MaxRollback = 1 })
	votes(t, f, tip, one, two)
	if err := f.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	first := f.Snapshot()
	tick(5 * time.Second)
	votes(t, f, fork, one, two)
	if err := f.Recover(ctx); !errors.Is(err, ErrParentMismatch) {
		t.Fatalf("wrong hash response returned %v", err)
	}
	if err := f.CacheParent(ctx, forkParent); err != nil {
		t.Fatal(err)
	}
	if s := f.Snapshot(); !s.Ready || s.Candidate != fork || s.LastProgress != first.LastProgress || s.Revision <= first.Revision {
		t.Fatalf("supported rollback did not install or changed watchdog progress: %+v", s)
	}
}

func TestCloseCancelsFetch(t *testing.T) {
	started := make(chan struct{})
	f, _ := setup(t, func(ctx context.Context, _ string) (Header, error) {
		close(started)
		<-ctx.Done()
		return Header{}, ctx.Err()
	}, nil)
	votes(t, f, tip, one, two)
	done := make(chan error, 1)
	go func() { done <- f.Recover(context.Background()) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("fetch did not start")
	}
	f.Close()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("fetch did not observe cancellation: %v", err)
	}
	if f.Snapshot().Ready {
		t.Fatal("closed frontier is ready")
	}
}

func TestInvalidParentNeverEnablesWork(t *testing.T) {
	ctx := context.Background()
	bad := Header{Hash: "invalid-work", Parent: "older", Height: 8}
	candidate := Header{Hash: "child", Parent: bad.Hash, Height: 9}
	f, _ := setup(t, func(context.Context, string) (Header, error) { return bad, nil }, nil)
	votes(t, f, candidate, one, two)
	if f.CacheParent(ctx, bad) == nil || f.Recover(ctx) == nil {
		t.Fatal("invalid work passed independent parent verification")
	}
	if s := f.Snapshot(); !s.HasQuorum || s.Ready || s.Parent != (Header{}) {
		t.Fatalf("invalid work entered cache: %+v", s)
	}
}
