// Package frontiercheck selects a quorum tip and recovers its verified parent.
package frontiercheck

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"time"
)

var (
	ErrClosed         = errors.New("frontier closed")
	ErrFetchLimit     = errors.New("parent fetches at capacity")
	ErrParentMismatch = errors.New("parent is not linked to the requested tip")
)

// Header identifies independently validated work. Hashes must use one canonical encoding.
type Header struct {
	Hash, Parent string
	Height       uint64
}

// Peer describes an authenticated sender and its observed transport address.
type Peer struct {
	ID   string
	Addr netip.Addr
}

type VerifyVote func(context.Context, Peer, Header) error
type VerifyParent func(context.Context, Header) error
type FetchParent func(context.Context, string) (Header, error)

type Config struct {
	Clock                                        func() time.Time
	VoteTTL, ParentTTL, StaleAfter, FetchTimeout time.Duration
	Quorum, MaxFetches, MaxParents               int
	MaxRollback                                  uint64
	VerifyVote                                   VerifyVote
	VerifyParent                                 VerifyParent
	FetchParent                                  FetchParent
}

// Snapshot exposes quorum before parent recovery. Ready gates job publication.
// Revision advances when the ready tip changes.
type Snapshot struct {
	Candidate, Parent       Header
	Groups                  int
	HasQuorum, Ready, Stale bool
	Revision                uint64
	LastProgress            time.Time
}

type vote struct {
	header   Header
	group    netip.Prefix
	observed time.Time
	sequence uint64
}

type cachedParent struct {
	header Header
	cached time.Time
}

type Frontier struct {
	cfg                Config
	mu                 sync.Mutex
	votes              map[string]vote
	parents            map[string]cachedParent
	pending            map[string]struct{}
	sequence, revision uint64
	last               Header
	highWater          uint64
	progress           time.Time
	closed             bool
	shutdown           context.Context
	cancel             context.CancelFunc
	fetches            sync.WaitGroup
}

func New(cfg Config) (*Frontier, error) {
	if cfg.Quorum < 1 || cfg.MaxFetches < 1 || cfg.MaxParents < 1 ||
		cfg.VoteTTL <= 0 || cfg.ParentTTL <= 0 || cfg.StaleAfter <= 0 || cfg.FetchTimeout <= 0 {
		return nil, errors.New("positive frontier times, quorum and limits required")
	}
	if cfg.VerifyVote == nil || cfg.VerifyParent == nil || cfg.FetchParent == nil {
		return nil, errors.New("frontier requires vote and parent validators and a parent fetcher")
	}
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Frontier{
		cfg: cfg, votes: make(map[string]vote), parents: make(map[string]cachedParent),
		pending: make(map[string]struct{}), progress: cfg.Clock(), shutdown: ctx, cancel: cancel,
	}, nil
}

func peerPrefix(addr netip.Addr) (netip.Prefix, bool) {
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.Zone() != "" {
		return netip.Prefix{}, false
	}
	bits := 48
	if addr.Is4() {
		bits = 24
	}
	return netip.PrefixFrom(addr, bits).Masked(), true
}

// Observe tracks one latest live vote per authenticated identity. The first
// receipt fixes the expiration of duplicates, and lower live votes are ignored.
func (f *Frontier) Observe(ctx context.Context, peer Peer, h Header) error {
	group, eligible := peerPrefix(peer.Addr)
	if !eligible || peer.ID == "" || h.Hash == "" || h.Parent == "" || h.Hash == h.Parent || h.Height == 0 {
		return errors.New("invalid frontier vote")
	}
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return ErrClosed
	}
	f.sequence++
	sequence, observed := f.sequence, f.cfg.Clock()
	f.mu.Unlock()

	if err := f.cfg.VerifyVote(ctx, peer, h); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	now := f.cfg.Clock()
	f.prune(now)
	if now.Sub(observed) >= f.cfg.VoteTTL {
		return nil
	}
	if old, exists := f.votes[peer.ID]; exists {
		if old.sequence > sequence || h.Height < old.header.Height {
			return nil
		}
		if h == old.header {
			old.sequence = sequence
			f.votes[peer.ID] = old
			return nil
		}
	}
	f.votes[peer.ID] = vote{header: h, group: group, observed: observed, sequence: sequence}
	f.snapshotLocked(now)
	return nil
}

func (f *Frontier) prune(now time.Time) {
	for id, v := range f.votes {
		if now.Sub(v.observed) >= f.cfg.VoteTTL {
			delete(f.votes, id)
		}
	}
	for hash, p := range f.parents {
		if now.Sub(p.cached) >= f.cfg.ParentTTL {
			delete(f.parents, hash)
		}
	}
}

func (f *Frontier) selectTip() (Header, int) {
	groups := make(map[netip.Prefix]Header)
	for _, v := range f.votes {
		if h, ok := groups[v.group]; ok && h != v.header {
			groups[v.group] = Header{}
		} else if !ok {
			groups[v.group] = v.header
		}
	}
	counts := make(map[Header]int)
	for _, h := range groups {
		if h.Hash != "" {
			counts[h]++
		}
	}
	var selected Header
	groupsForSelected := 0
	for h, n := range counts {
		if n < f.cfg.Quorum {
			continue
		}
		if h.Height > selected.Height || h.Height == selected.Height &&
			(n > groupsForSelected || n == groupsForSelected && earlier(h, selected)) {
			selected, groupsForSelected = h, n
		}
	}
	return selected, groupsForSelected
}

func earlier(a, b Header) bool {
	if a.Hash != b.Hash {
		return strings.Compare(a.Hash, b.Hash) < 0
	}
	return strings.Compare(a.Parent, b.Parent) < 0
}

func linked(tip, parent Header) bool {
	return tip.Height > 0 && parent.Height == tip.Height-1 && parent.Hash == tip.Parent
}

func (f *Frontier) Snapshot() Snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snapshotLocked(f.cfg.Clock())
}

func (f *Frontier) snapshotLocked(now time.Time) Snapshot {
	s := Snapshot{Revision: f.revision, LastProgress: f.progress}
	s.Stale = now.Sub(f.progress) >= f.cfg.StaleAfter
	if f.closed {
		return s
	}
	f.prune(now)
	s.Candidate, s.Groups = f.selectTip()
	s.HasQuorum = s.Groups >= f.cfg.Quorum
	if !s.HasQuorum {
		return s
	}
	candidate := s.Candidate
	p, exists := f.parents[candidate.Parent]
	if !exists || !linked(candidate, p.header) {
		return s
	}
	s.Parent = p.header
	if candidate.Height < f.highWater && f.highWater-candidate.Height > f.cfg.MaxRollback {
		return s
	}
	if candidate.Height > f.highWater {
		f.highWater, f.progress = candidate.Height, now
		s.LastProgress, s.Stale = now, false
	}
	if s.Stale {
		return s
	}
	if candidate != f.last {
		f.last = candidate
		f.revision++
	}
	s.Ready, s.Revision = true, f.revision
	return s
}

func (f *Frontier) validateParent(ctx context.Context, h Header) error {
	if h.Hash == "" || h.Parent == h.Hash || (h.Height > 0 && h.Parent == "") {
		return errors.New("invalid frontier parent")
	}
	return f.cfg.VerifyParent(ctx, h)
}

// CacheParent independently validates and caches a parent without casting a vote.
func (f *Frontier) CacheParent(ctx context.Context, h Header) error {
	if err := f.validateParent(ctx, h); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	now := f.cfg.Clock()
	f.prune(now)
	selected, _ := f.selectTip()
	f.cacheLocked(h, now, selected.Parent)
	f.snapshotLocked(now)
	return nil
}

func (f *Frontier) cacheLocked(h Header, now time.Time, preserve string) {
	if _, exists := f.parents[h.Hash]; exists {
		return
	}
	if len(f.parents) == f.cfg.MaxParents {
		var oldest string
		for hash, p := range f.parents {
			if hash == preserve {
				continue
			}
			if oldest == "" || p.cached.Before(f.parents[oldest].cached) || (p.cached.Equal(f.parents[oldest].cached) && hash < oldest) {
				oldest = hash
			}
		}
		if oldest == "" {
			return
		}
		delete(f.parents, oldest)
	}
	f.parents[h.Hash] = cachedParent{header: h, cached: now}
}

// Recover fetches the selected tip's exact missing parent. Call it from a paced
// worker. Duplicate calls for the same in-flight hash return immediately.
func (f *Frontier) Recover(ctx context.Context) error {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return ErrClosed
	}
	s := f.snapshotLocked(f.cfg.Clock())
	if !s.HasQuorum || s.Parent.Hash != "" {
		f.mu.Unlock()
		return nil
	}
	tip, hash := s.Candidate, s.Candidate.Parent
	if _, pending := f.pending[hash]; pending {
		f.mu.Unlock()
		return nil
	}
	if len(f.pending) >= f.cfg.MaxFetches {
		f.mu.Unlock()
		return ErrFetchLimit
	}
	f.pending[hash] = struct{}{}
	f.fetches.Add(1)
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		delete(f.pending, hash)
		f.mu.Unlock()
		f.fetches.Done()
	}()

	ctx, cancel := context.WithTimeout(ctx, f.cfg.FetchTimeout)
	defer cancel()
	stop := context.AfterFunc(f.shutdown, cancel)
	defer stop()
	p, err := f.cfg.FetchParent(ctx, hash)
	if err != nil {
		return err
	}
	if !linked(tip, p) {
		return ErrParentMismatch
	}
	if err := f.validateParent(ctx, p); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	now := f.cfg.Clock()
	f.prune(now)
	if selected, _ := f.selectTip(); selected == tip {
		f.cacheLocked(p, now, hash)
		f.snapshotLocked(now)
	}
	return nil
}

// Close cancels recovery work and waits for the fetch/validation adapters to return.
func (f *Frontier) Close() {
	f.mu.Lock()
	f.closed = true
	f.cancel()
	f.mu.Unlock()
	f.fetches.Wait()
}
