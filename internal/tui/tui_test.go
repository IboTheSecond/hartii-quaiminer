package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestFullBusPreservesLatestSnapshotAndHalt(t *testing.T) {
	b := NewBus(64)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 1250 {
				b.Emit(Event{Kind: Published})
			}
		}()
	}
	wg.Wait()
	b.Emit(Event{Kind: Snapshot, Status: Status{Tip: 44, QuorumOK: true, DeskOK: true}})
	b.Emit(Event{Kind: Halt, Reason: "watchdog"})
	b.Emit(Event{Kind: Published})
	b.Close()
	if b.Dropped() != 9937 || b.Latest().Status.Tip != 44 || b.Latest().HaltReason != "watchdog" {
		t.Fatalf("drops=%d latest=%+v", b.Dropped(), b.Latest())
	}
	var out bytes.Buffer
	if err := Run(context.Background(), b, &out, Options{Mode: JSON, Simulation: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "FAIL-CLOSED") || !strings.Contains(out.String(), "watchdog") {
		t.Fatalf("halt missing: %s", out.String())
	}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if !json.Valid([]byte(line)) || !strings.Contains(line, "SIMULATION") {
			t.Fatalf("invalid fixture line %q", line)
		}
	}
}

func TestConcurrentClose(t *testing.T) {
	b := NewBus(1)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				b.Emit(Event{Kind: Snapshot})
				b.Emit(Event{Kind: TipAdvanced})
			}
			b.Close()
		}()
	}
	wg.Wait()
	select {
	case <-b.Done():
	default:
		t.Fatal("Close missed wakeup")
	}
}

func TestSanitize(t *testing.T) {
	input := "ok\x1b]52;c;drop\a\x1b[2J\x9b2J\u202e\u200b\r\nnext\x1bPdrop\x1b\\界"
	if got := Sanitize(input, 20); got != "ok next?" {
		t.Fatalf("sanitized = %q", got)
	}
	if got := Sanitize("abcdef", 5); got != "ab..." {
		t.Fatalf("truncated = %q", got)
	}
}

func TestPriorityAndRecovery(t *testing.T) {
	now := time.Unix(100, 0)
	b := NewBus(1)
	b.Emit(Event{Kind: Snapshot, Status: Status{QuorumOK: true, DeskOK: true}})
	var view View
	view.activity(Event{Kind: Published}, now)
	view.activity(Event{Kind: Published}, now)
	if view.state(b.Latest(), now) != statePublished || view.burst != 2 {
		t.Fatal("publication burst was not shown")
	}
	view.activity(Event{Kind: Credited}, now)
	view.activity(Event{Kind: TipAdvanced}, now)
	if view.state(b.Latest(), now) != stateCredited {
		t.Fatal("tip pulse interrupted the credit")
	}
	b.Emit(Event{Kind: Snapshot, Status: Status{DeskOK: true}})
	if view.state(b.Latest(), now) != stateHalt {
		t.Fatal("quorum loss was not shown")
	}
	b.Emit(Event{Kind: Snapshot, Status: Status{QuorumOK: true, DeskOK: true}})
	if view.state(b.Latest(), now.Add(4*time.Second)) != statePatrol {
		t.Fatal("healthy snapshot did not clear halt")
	}
}

func TestLayoutAndSprites(t *testing.T) {
	for _, library := range [2]spriteLibrary{asciiSprites, unicodeSprites} {
		for _, frames := range library {
			if len(frames) < 2 {
				t.Fatal("missing animated state")
			}
			for _, frame := range frames {
				for _, row := range frame {
					if utf8.RuneCountInString(row) != 24 {
						t.Fatalf("sprite row width: %q", row)
					}
				}
			}
		}
	}
	var view View
	for _, width := range []int{32, 60, 92, 110} {
		for _, line := range view.Frame(Telemetry{}, Options{Width: width, Simulation: true}, time.Now()) {
			if utf8.RuneCountInString(line) >= width {
				t.Fatalf("width %d overflow: %q", width, line)
			}
		}
	}
}

func TestDelayedHaltAndStaleHealthySnapshot(t *testing.T) {
	b := NewBus(1)
	now := time.Unix(100, 0)
	ready := Status{QuorumOK: true, DeskOK: true}
	b.Emit(Event{Kind: Snapshot, At: now, Status: ready})
	b.Emit(Event{Kind: Halt, At: now.Add(-time.Second), Reason: "watchdog"})
	b.Emit(Event{Kind: Snapshot, At: now.Add(-time.Second), Status: ready})
	if b.Latest().HaltReason != "watchdog" {
		t.Fatal("late safety event or stale healthy snapshot concealed halt")
	}
	b.Emit(Event{Kind: Snapshot, At: now.Add(time.Second), Status: ready})
	if b.Latest().HaltReason != "" {
		t.Fatal("new healthy snapshot could not clear halt")
	}
}

func TestFallbackAndTerminalRestoration(t *testing.T) {
	mode, err := (Terminal{Force: true}).Mode()
	if err == nil || mode != Plain {
		t.Fatal("forcing non-terminal output did not fail")
	}
	mode, err = (Terminal{TTY: true, Term: "dumb"}).Mode()
	if err != nil || mode != Plain {
		t.Fatal("dumb terminal did not fall back")
	}
	mode, err = (Terminal{JSON: true, Plain: true, TTY: true, Term: "xterm"}).Mode()
	if err != nil || mode != JSON {
		t.Fatal("JSON did not take precedence")
	}
	ctx, cancel := context.WithCancel(context.Background())
	var out bytes.Buffer
	writer := writeFunc(func(p []byte) (int, error) {
		n, err := out.Write(p)
		cancel()
		return n, err
	})
	err = Run(ctx, NewBus(1), writer, Options{Mode: Interactive, Theme: "no-color"})
	if err != context.Canceled || !strings.Contains(out.String(), "\x1b[?25h\x1b[?1049l") ||
		strings.Contains(out.String(), "\x1b[0m") || strings.Contains(out.String(), "\x1b[1m") {
		t.Fatalf("no-color cancellation or restoration failed: %v, %q", err, out.String())
	}
}

type writeFunc func([]byte) (int, error)

func (w writeFunc) Write(p []byte) (int, error) {
	return w(p)
}

func TestStalledWriterAndPanicRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b := NewBus(1)
	started, release := make(chan struct{}), make(chan struct{})
	var out bytes.Buffer
	writer := writeFunc(func(p []byte) (int, error) {
		if bytes.Contains(p, []byte("\x1b[?1049h")) {
			close(started)
			<-release
			panic("fixture")
		}
		return out.Write(p)
	})
	done := make(chan error, 1)
	go func() { done <- Run(ctx, b, writer, Options{Mode: Interactive}) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	emitted := make(chan struct{})
	go func() {
		b.Emit(Event{Kind: Published})
		b.Emit(Event{Kind: Published})
		b.Emit(Event{Kind: Halt})
		b.Close()
		close(emitted)
	}()
	select {
	case <-emitted:
	case <-ctx.Done():
		close(release)
		t.Fatal("producer was held by stalled writer")
	}
	close(release)
	select {
	case err := <-done:
		if err == nil || !strings.Contains(out.String(), "\x1b[?25h\x1b[?1049l") {
			t.Fatalf("panic was not isolated or terminal not restored: %v, %q", err, out.String())
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if b.Dropped() != 1 || b.Latest().HaltReason == "" {
		t.Fatal("blocked output concealed halt or broke queue bound")
	}
}
