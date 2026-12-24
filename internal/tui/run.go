package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

type Mode uint8

const (
	Plain Mode = iota
	JSON
	Interactive
	Static
)

type Options struct {
	Mode        Mode
	Theme       string
	Speed       string
	ASCII       bool
	Compact     bool
	Simulation  bool
	Width       int
	Height      int
	TickerLines int
	Size        func() (int, int)
}

func (o Options) Interval() time.Duration {
	switch o.Speed {
	case "slow":
		return 250 * time.Millisecond
	case "brisk":
		return time.Second / 12
	case "off":
		return time.Second
	default:
		return 125 * time.Millisecond
	}
}

type Terminal struct {
	TTY, Force, Plain, JSON, VerifyOnly bool
	Term                                string
}

func (t Terminal) Mode() (Mode, error) {
	switch {
	case t.VerifyOnly:
		return Plain, nil
	case t.JSON:
		return JSON, nil
	case t.Plain:
		return Plain, nil
	case !t.TTY || t.Term == "" || t.Term == "dumb":
		if t.Force {
			return Plain, errors.New("interactive mode requires an ANSI terminal")
		}
		return Plain, nil
	default:
		return Interactive, nil
	}
}

type record struct {
	At           string `json:"at"`
	Source       string `json:"source,omitempty"`
	Kind         Kind   `json:"kind"`
	State        string `json:"state"`
	Reason       string `json:"reason,omitempty"`
	Algorithm    string `json:"algorithm,omitempty"`
	Tip          uint64 `json:"tip"`
	QuorumOK     bool   `json:"quorum_ok"`
	DeskOK       bool   `json:"desk_ok"`
	StratumReady bool   `json:"stratum_ready"`
	Published    uint64 `json:"published"`
	Nonces       uint64 `json:"nonces"`
	Dropped      uint64 `json:"dropped"`
}

func line(w io.Writer, item record, mode Mode) error {
	if mode == JSON {
		return json.NewEncoder(w).Encode(item)
	}
	if item.Source != "" {
		item.Source += " "
	}
	_, err := fmt.Fprintf(w, "%s%s event=%s state=%s tip=%d quorum_ok=%t desk_ok=%t stratum_ready=%t published=%d nonces=%d dropped=%d algorithm=%q reason=%q\n",
		item.Source, item.At, item.Kind, item.State, item.Tip, item.QuorumOK, item.DeskOK,
		item.StratumReady, item.Published, item.Nonces, item.Dropped, item.Algorithm, item.Reason)
	return err
}

// Run consumes one Bus. Cancellation exits at the next writer boundary. For
// bounded observer shutdown with a slow transport, provide a deadline writer.
func Run(ctx context.Context, bus *Bus, out io.Writer, opt Options) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("telemetry observer stopped after a writer or renderer panic")
		}
	}()
	renderer := terminalRenderer{out: out, theme: opt.Theme}
	if opt.Mode == Interactive {
		defer func() {
			if restoreErr := renderer.restore(); restoreErr != nil {
				err = errors.Join(err, restoreErr)
			}
		}()
		if err := renderer.write("\x1b[?1049h\x1b[?25l\x1b[2J"); err != nil {
			return err
		}
	}
	var tick <-chan time.Time
	if opt.Mode == Interactive {
		timer := time.NewTicker(opt.Interval())
		defer timer.Stop()
		tick = timer.C
	}
	var view View
	var latestRevision uint64
	getRecord := func(data Telemetry, event Event) record {
		at := event.At
		if at.IsZero() {
			at = time.Now()
		}
		item := record{
			At: at.UTC().Format(time.RFC3339Nano), Kind: event.Kind, State: stateLabels[view.state(data, time.Now())],
			Reason: Sanitize(event.Reason, 128), Algorithm: Sanitize(event.Algorithm, 24),
			Tip: data.Status.Tip, QuorumOK: data.Status.QuorumOK, DeskOK: data.Status.DeskOK,
			StratumReady: data.Status.StratumReady, Published: data.Status.Published,
			Nonces: data.Status.Nonces, Dropped: bus.Dropped(),
		}
		if opt.Simulation {
			item.Source = "SIMULATION"
		}
		return item
	}
	headless := opt.Mode == Plain || opt.Mode == JSON
	snapshot := func() error {
		data := bus.Latest()
		if data.revision == latestRevision {
			return nil
		}
		latestRevision = data.revision
		if data.HaltReason != "" {
			view.publishedUntil, view.creditedUntil, view.tipUntil = time.Time{}, time.Time{}, time.Time{}
		}
		if !headless {
			return nil
		}
		kind := Snapshot
		if data.HaltReason != "" {
			kind = Halt
		}
		return line(out, getRecord(data, Event{At: data.At, Kind: kind, Reason: data.HaltReason}), opt.Mode)
	}
	activity := func(ev Event) error {
		if err := snapshot(); err != nil {
			return err
		}
		data := bus.Latest()
		if data.HaltReason == "" {
			view.activity(ev, time.Now())
		}
		if headless {
			return line(out, getRecord(data, ev), opt.Mode)
		}
		return nil
	}
	draw := func() error {
		if headless {
			return nil
		}
		if opt.Size != nil {
			if columns, rows := opt.Size(); columns > 0 && rows > 0 {
				opt.Width, opt.Height = columns, rows
			}
		}
		data := bus.Latest()
		frame := view.Frame(data, opt, time.Now())
		if opt.Height > 0 {
			frame = frame[:min(opt.Height, len(frame))]
		}
		if opt.Mode == Static {
			_, err := io.WriteString(out, strings.Join(frame, "\n")+"\n")
			return err
		}
		return renderer.draw(frame, data.HaltReason != "")
	}
	if opt.Mode == Interactive {
		if err := draw(); err != nil {
			return err
		}
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-bus.done:
			if err := snapshot(); err != nil {
				return err
			}
			for range cap(bus.events) {
				select {
				case event := <-bus.events:
					if err := activity(event); err != nil {
						return err
					}
				default:
					return draw()
				}
			}
			return draw()
		case <-bus.wake:
			if err := snapshot(); err != nil {
				return err
			}
			if opt.Mode == Interactive {
				if err := draw(); err != nil {
					return err
				}
			}
		case event := <-bus.events:
			if err := activity(event); err != nil {
				return err
			}
		case <-tick:
			if err := draw(); err != nil {
				return err
			}
		}
	}
}

type terminalRenderer struct {
	out      io.Writer
	theme    string
	previous []string
	halted   bool
}

func (r *terminalRenderer) write(s string) error {
	n, err := io.WriteString(r.out, s)
	if err == nil && n != len(s) {
		return io.ErrShortWrite
	}
	return err
}

func (r *terminalRenderer) restore() (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("terminal restoration failed after a writer panic")
		}
	}()
	reset := "\x1b[0m"
	if r.theme == "no-color" {
		reset = ""
	}
	return r.write("\x1b[?2026l" + reset + "\x1b[?25h\x1b[?1049l")
}

func (r *terminalRenderer) draw(rows []string, halted bool) error {
	var body strings.Builder
	for i := range max(len(rows), len(r.previous)) {
		if i >= len(rows) {
			fmt.Fprintf(&body, "\x1b[%d;1H\x1b[2K", i+1)
			continue
		}
		if i < len(r.previous) && rows[i] == r.previous[i] && r.halted == halted {
			continue
		}
		fmt.Fprintf(&body, "\x1b[%d;1H\x1b[2K", i+1)
		style := r.style(i, halted)
		body.WriteString(style)
		body.WriteString(rows[i])
		if style != "" {
			body.WriteString("\x1b[0m")
		}
	}
	if body.Len() == 0 {
		return nil
	}
	if err := r.write("\x1b[?2026h" + body.String() + "\x1b[?2026l"); err != nil {
		return err
	}
	r.previous, r.halted = rows, halted
	return nil
}

func (r *terminalRenderer) style(row int, halted bool) string {
	if r.theme == "no-color" || row > 1 {
		return ""
	}
	if r.theme == "mono" {
		if row == 1 && halted {
			return "\x1b[1;7m"
		}
		return "\x1b[1m"
	}
	if row == 1 && halted {
		if r.theme == "cobalt-light" {
			return "\x1b[1;38;5;124m"
		}
		return "\x1b[1;38;5;203m"
	}
	if r.theme == "cobalt-light" {
		return "\x1b[1;38;5;26m"
	}
	return "\x1b[1;38;5;75m"
}
