package tui

import (
	"fmt"
	"strings"
	"time"
)

type animation int

const (
	stateBoot animation = iota
	statePatrol
	statePublished
	stateCredited
	stateTip
	stateHalt
)

var stateLabels = [...]string{"SYNCING", "READY", "PUBLISHED", "CREDITED", "TIP ADVANCED", "FAIL-CLOSED"}

// View is owned by a single renderer. A new View can produce a standalone
// frame from the latest telemetry with no clock or terminal side effects.
type View struct {
	publishedUntil, creditedUntil, tipUntil time.Time
	burst                                   int
	frame, x                                int
	last                                    time.Time
	recent                                  [10]string
	count                                   int
}

func (v *View) state(data Telemetry, now time.Time) animation {
	switch {
	case data.HaltReason != "":
		return stateHalt
	case !data.ready:
		return stateBoot
	case now.Before(v.creditedUntil):
		return stateCredited
	case now.Before(v.publishedUntil):
		return statePublished
	case now.Before(v.tipUntil):
		return stateTip
	default:
		return statePatrol
	}
}

func (v *View) activity(event Event, now time.Time) {
	switch event.Kind {
	case Published:
		if !now.Before(v.creditedUntil) {
			if now.Before(v.publishedUntil) {
				v.publishedUntil = v.publishedUntil.Add(1200 * time.Millisecond)
				if limit := now.Add(3 * time.Second); v.publishedUntil.After(limit) {
					v.publishedUntil = limit
				}
				v.burst++
			} else {
				v.burst = 1
				v.publishedUntil = now.Add(1800 * time.Millisecond)
			}
		}
	case Credited:
		v.creditedUntil = now.Add(3 * time.Second)
		v.publishedUntil = time.Time{}
	case TipAdvanced:
		v.tipUntil = now.Add(600 * time.Millisecond)
	}
	label := strings.ReplaceAll(strings.ToUpper(string(event.Kind)), "_", " ")
	if algorithm := Sanitize(event.Algorithm, 12); algorithm != "" {
		label += " / " + algorithm
	}
	if reason := Sanitize(event.Reason, 100); reason != "" {
		label += " / " + reason
	}
	copy(v.recent[1:], v.recent[:len(v.recent)-1])
	v.recent[0] = label
	v.count = min(v.count+1, len(v.recent))
}

func (v *View) Frame(data Telemetry, options Options, now time.Time) []string {
	width := options.Width
	if width == 0 {
		width = 92
	}
	width = max(2, min(width, 180)) - 1 // Reserve the terminal's wrap column.
	status := data.Status
	state := v.state(data, now)
	if state == stateHalt {
		v.publishedUntil, v.creditedUntil, v.tipUntil = time.Time{}, time.Time{}, time.Time{}
	}
	if options.Speed != "off" && (v.last.IsZero() || now.Sub(v.last) >= options.Interval()) {
		v.last = now
		v.frame++
		if state == statePatrol && v.frame%2 == 0 {
			v.x++
		}
	}
	headline := "QUAIMINER / CYPRUS-1 LOCK-3"
	if options.Simulation {
		headline = "SIMULATION / " + headline
	}
	label := stateLabels[state]
	if state == statePublished && v.burst > 1 {
		label = fmt.Sprintf("%s x%d", label, v.burst)
	}
	health := "DESK / waiting"
	if state == stateHalt && !status.DeskOK {
		health = "DESK / unavailable"
	} else if status.DeskOK {
		health = "DESK / verified"
	}
	headers := "HEADERS / waiting"
	if status.QuorumOK {
		headers = "HEADERS / verified"
	}
	tip := fmt.Sprintf("TIP / %d (%ds)", status.Tip, status.TipAgeSeconds)
	shares := fmt.Sprintf("PUBLISHED / %d", status.Published)
	lines := []string{headline, "[" + label + "]"}
	if data.HaltReason != "" {
		lines = append(lines, data.HaltReason)
	}
	if width < 51 {
		return fit(append(lines, tip, headers, shares, health), width)
	}

	compact := width < 75 || options.Compact
	art, horizon, warning, pulse := unicodeSprites, "─", "━", "▸◈▸"
	if options.ASCII {
		art, horizon, warning, pulse = asciiSprites, "-", "=", ">>>"
	}
	frames := art[state]
	frame := 0
	if options.Speed != "off" {
		frame = v.frame % len(frames)
	}
	x := 2 + v.x%(width-25)
	if state == stateBoot {
		x = (width - 24) / 2
	}
	if options.Speed == "off" {
		x = (width - 24) / 2
	}
	caption := "HARTII CARAVAN"
	if state == statePatrol && status.StratumReady && status.Published == 0 {
		caption += " / LISTENING FOR WORKSHARES"
	}
	lines = append(lines, "", caption)
	start := 0
	if compact && state == statePatrol {
		start = 1
	}
	for _, row := range frames[frame][start:] {
		lines = append(lines, strings.Repeat(" ", x)+strings.TrimRight(row, " "))
	}
	rail := strings.Repeat(horizon, width)
	if state == stateHalt {
		rail = strings.Repeat(warning, width)
	} else if now.Before(v.tipUntil) && options.Speed != "off" {
		pulseAt := (v.frame * 5) % (width - 3)
		rail = strings.Repeat(horizon, pulseAt) + pulse + strings.Repeat(horizon, width-pulseAt-3)
	}
	lines = append(lines, rail)
	nonces := fmt.Sprintf("NONCES / %d", status.Nonces)
	listener := "STRATUM / waiting"
	if status.StratumReady {
		listener = "STRATUM / listening"
	}
	if compact {
		lines = append(lines, tip, headers, health, listener, shares, nonces)
	} else {
		lines = append(lines, columns(tip, headers, width), columns(health, listener, width), columns(shares, nonces, width))
	}
	ticker := options.TickerLines
	if ticker == 0 {
		ticker = 3
		if compact {
			ticker = 2
		} else if width >= 99 {
			ticker = 5
		}
	}
	if count := min(ticker, v.count); count > 0 {
		lines = append(lines, "", "RECENT ACTIVITY")
		lines = append(lines, v.recent[:count]...)
	}
	return fit(lines, width)
}

func columns(left, right string, width int) string {
	return fmt.Sprintf("%-*s%s", width/2, Sanitize(left, width/2-2), right)
}

func fit(lines []string, width int) []string {
	for i, line := range lines {
		cells := []rune(line)
		if len(cells) > width {
			lines[i] = string(cells[:width])
		}
	}
	return lines
}
