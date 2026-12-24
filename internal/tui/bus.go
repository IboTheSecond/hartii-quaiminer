// Package tui renders read-only miner telemetry without depending on the miner.
package tui

import (
	"sync"
	"sync/atomic"
	"time"
)

type Kind string

const (
	Snapshot    Kind = "snapshot"
	TipAdvanced Kind = "tip_advanced"
	Published   Kind = "published"
	Rejected    Kind = "rejected"
	Withheld    Kind = "withheld"
	Included    Kind = "included"
	Credited    Kind = "credited"
	SalePending Kind = "sale_pending"
	Paid        Kind = "paid"
	DeskFail    Kind = "desk_fail"
	Halt        Kind = "halt"
)

// Status and Event contain values only. Reason and Algorithm must contain
// public summaries supplied by the adapter, never raw errors or credentials.
type Status struct {
	Tip            uint64
	TipAgeSeconds  uint64
	QuorumOK       bool
	QuorumPeers    uint64
	QuorumRequired uint64
	DeskOK         bool
	StratumReady   bool
	Halted         bool
	Published      uint64
	Nonces         uint64
}

type Event struct {
	Kind      Kind
	At        time.Time
	Status    Status
	Algorithm string
	Reason    string
}

type Sink interface{ Emit(Event) }
type NopSink struct{}

func (NopSink) Emit(Event) {}

type Telemetry struct {
	Status     Status
	HaltReason string
	At         time.Time
	revision   uint64
	ready      bool
}

const DefaultBusCapacity = 64

// Bus keeps recent activity in a bounded queue and safety state in a separate
// atomic slot. The producer never waits for the consumer or its writer.
type Bus struct {
	events  chan Event
	wake    chan struct{}
	done    chan struct{}
	once    sync.Once
	latest  atomic.Pointer[Telemetry]
	dropped atomic.Uint64
}

func NewBus(capacity int) *Bus {
	if capacity <= 0 {
		capacity = DefaultBusCapacity
	}
	return &Bus{
		events: make(chan Event, capacity),
		wake:   make(chan struct{}, 1),
		done:   make(chan struct{}),
	}
}

func (b *Bus) Emit(event Event) {
	if b == nil {
		return
	}
	select {
	case <-b.done:
		return
	default:
	}
	switch event.Kind {
	case Snapshot, Halt, DeskFail:
		b.update(event)
	case TipAdvanced, Published, Rejected, Withheld, Included, Credited, SalePending, Paid:
		select {
		case b.events <- event:
		default:
			b.dropped.Add(1)
		}
	}
}

func (b *Bus) update(event Event) {
	var next Telemetry
	for {
		previous := b.latest.Load()
		if previous != nil {
			next = *previous
		}
		// Delayed safety alerts still fail closed. Keep the highest timestamp
		// as a watermark so a stale snapshot cannot clear a newer alert.
		if event.Kind == Snapshot && !event.At.IsZero() && event.At.Before(next.At) {
			return
		}
		if event.At.After(next.At) {
			next.At = event.At
		}
		next.revision++
		switch event.Kind {
		case Snapshot:
			next.Status = event.Status
			switch {
			case next.Status.Halted:
				next.HaltReason = safeReason(event.Reason, next.HaltReason, "miner halted")
			case next.Status.QuorumOK && next.Status.DeskOK:
				next.ready = true
				next.HaltReason = ""
			case next.ready && next.HaltReason == "":
				next.HaltReason = "quorum lost"
				if next.Status.QuorumOK {
					next.HaltReason = "desk unavailable"
				}
			}
		case Halt:
			next.Status.Halted = true
			next.HaltReason = safeReason(event.Reason, "", "miner halted")
		case DeskFail:
			next.Status.DeskOK = false
			next.HaltReason = safeReason(event.Reason, "", "desk unavailable")
		}
		// A socket may still be listening while work is frozen. Only
		// advertise readiness when the same snapshot allows work.
		if next.HaltReason != "" || !next.Status.QuorumOK || !next.Status.DeskOK || next.Status.Halted {
			next.Status.StratumReady = false
		}
		published := next
		if b.latest.CompareAndSwap(previous, &published) {
			break
		}
	}
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

func safeReason(reason, prior, fallback string) string {
	if clean := Sanitize(reason, 128); clean != "" {
		return clean
	}
	if prior != "" {
		return prior
	}
	return fallback
}

func (b *Bus) Latest() Telemetry {
	if latest := b.latest.Load(); latest != nil {
		return *latest
	}
	return Telemetry{}
}

func (b *Bus) Dropped() uint64       { return b.dropped.Load() }
func (b *Bus) Done() <-chan struct{} { return b.done }

// Close wakes the renderer and rejects new emits. An emit already admitted
// may finish concurrently. Stop producers first if a final drain is required.
func (b *Bus) Close() { b.once.Do(func() { close(b.done) }) }
