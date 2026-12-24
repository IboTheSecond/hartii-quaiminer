package tui

import "testing"

func TestNeverAdvertiseWorkWhileHalted(t *testing.T) {
	ready := Status{DeskOK: true, QuorumOK: true, StratumReady: true}
	for _, halt := range []Event{{Kind: Halt}, {Kind: DeskFail}, {Kind: Snapshot, Status: Status{Halted: true, StratumReady: true}}, {Kind: Snapshot, Status: Status{QuorumOK: false, DeskOK: true, StratumReady: true}}} {
		b := NewBus(1)
		b.Emit(Event{Kind: Snapshot, Status: ready})
		if !b.Latest().Status.StratumReady {
			t.Fatal("healthy worker marked offline")
		}
		b.Emit(halt)
		if b.Latest().Status.StratumReady {
			t.Errorf("%s still reporting ready", halt.Kind)
		}
	}
}
