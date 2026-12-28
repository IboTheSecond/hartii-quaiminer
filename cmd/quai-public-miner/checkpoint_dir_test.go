// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"errors"
	"flag"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dominant-strategies/go-quai/common"
	"github.com/dominant-strategies/go-quai/core/types"
)

func TestAutoCheckpointDir(t *testing.T) {
	base := filepath.Join(t.TempDir(), "Application Support")
	config := func() (string, error) { return base, nil }
	got, err := autoCheckpointDir("", true, config)
	if err != nil || got != filepath.Join(base, "hartii-quaiminer", "checkpoint") {
		t.Fatalf("%q %v", got, err)
	}
	info, err := os.Lstat(got)
	if err != nil || !isPrivateDirMode(info.Mode()) {
		t.Fatalf("not a private folder: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Fatalf("perm %v", info.Mode().Perm())
	}
	if again, err := autoCheckpointDir("", true, config); err != nil || again != got {
		t.Fatalf("the next run must find the same folder: %q %v", again, err)
	}
	if got, _ := autoCheckpointDir("mine", true, config); got != "mine" {
		t.Fatalf("the flag must win: %q", got)
	}
	if got, _ := autoCheckpointDir("", false, config); got != "" {
		t.Fatalf("a reviewed manual anchor keeps its old behaviour: %q", got)
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, broken := range map[string]func() (string, error){
		"no home":  func() (string, error) { return "", errors.New("$HOME is not defined") },
		"not made": func() (string, error) { return file, nil },
	} {
		if _, err := autoCheckpointDir("", true, broken); err == nil || !strings.Contains(err.Error(), "-checkpoint-dir") {
			t.Fatalf("%s: the error must name the next step: %v", name, err)
		}
	}
}

// The safety rule stays: an unclean run refuses the next automatic start, and
// the message says what to do.
func TestUncleanRunStillRefusesAndSaysHow(t *testing.T) {
	dir := t.TempDir()
	if err := recordReviewRequired(dir); err != nil {
		t.Fatal(err)
	}
	err := checkAutomaticRecovery(dir)
	if err == nil {
		t.Fatal("an unclean run must not be re-anchored automatically")
	}
	for _, want := range []string{dir, "-checkpoint-dir", "-discover-anchor", "-prime-knot-hash", "-prime-knot-zone-height", "Ctrl+C"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %q in: %v", want, err)
		}
	}
}

// Every lock3 command the README prints goes through the real startup checks.
// A public dashboard address is added so run() stops right after them, before
// it touches the network.
func TestReadmeLock3CommandsStart(t *testing.T) {
	readme, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	var commands [][]string
	for _, line := range strings.Split(string(readme), "\n") {
		if fields := strings.Fields(line); len(fields) > 1 && fields[0] == "hartii-quaiminer" && fields[1] == "lock3" {
			commands = append(commands, fields[1:])
		}
	}
	if len(commands) == 0 {
		t.Fatal("README shows no lock3 command")
	}
	oldArgs, oldFlags := os.Args, flag.CommandLine
	defer func() { os.Args, flag.CommandLine = oldArgs, oldFlags }()
	for _, command := range commands {
		config := t.TempDir()
		t.Setenv("APPDATA", config)         // Windows
		t.Setenv("XDG_CONFIG_HOME", config) // Linux
		t.Setenv("HOME", config)            // macOS
		args, handled, err := expandHartiiSubcommand(command)
		if err != nil || handled || !slices.Contains(args, "-auto-anchor") {
			t.Fatalf("%v expands to %v", command, args)
		}
		os.Args = append(append([]string{"hartii-quaiminer"}, args...), "-dashboard", "8.8.8.8:1")
		flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ContinueOnError)
		if err := run(); err == nil || !strings.Contains(err.Error(), "management listener") {
			t.Fatalf("%v stopped before mining could start: %v", command, err)
		}
	}
}

func markerLeft(t *testing.T, dir string) bool {
	t.Helper()
	_, err := os.Lstat(filepath.Join(dir, reviewRequiredFile))
	return err == nil
}

func TestCrashBeforeAndAfterWork(t *testing.T) {
	dir := t.TempDir()
	b := &miningBackend{now: time.Now, timing: &frontierTiming{}, boundary: &recoveryBoundary{dir: dir}}
	b.setFrontierReady(false, frontierStartup)
	if markerLeft(t, dir) || checkAutomaticRecovery(dir) != nil {
		t.Fatal("a crash before work must not block the next start")
	}
	b.setFrontierReady(true, frontierStale)
	if !b.ready || !markerLeft(t, dir) || checkAutomaticRecovery(dir) == nil {
		t.Fatal("work was offered without the marker")
	}
}

func TestNoWorkWithoutMarker(t *testing.T) {
	b := &miningBackend{now: time.Now, timing: &frontierTiming{}, boundary: &recoveryBoundary{dir: filepath.Join(t.TempDir(), "gone")}}
	b.setFrontierReady(true, frontierStale)
	if b.ready || b.boundary.err == nil {
		t.Fatal("work offered although the marker could not be written")
	}
}

func TestHowARunEnds(t *testing.T) {
	review := frontierRecoveryRequired(types.EmptyWorkObject(common.ZONE_CTX), errors.New("competition"))
	broken := errors.New("failed to start SHA listener")
	for _, tc := range []struct {
		name                string
		before, work        bool
		phase               frontierPhase
		err                 error
		interrupted, marker bool
		want                string
	}{
		{name: "clean stop", work: true, phase: frontierStale},
		{name: "stop before work", phase: frontierStartup, interrupted: true},
		{name: "failed start", phase: frontierStartup, err: broken, want: "No work was handed out"},
		{name: "error after work", work: true, err: broken, marker: true, want: "SHA listener"},
		{name: "unresolved after work", work: true, phase: frontierUnresolved, marker: true, want: "unresolved"},
		{name: "competition before work", phase: frontierUnresolvedCompetition, interrupted: true, marker: true, want: "unresolved"},
		{name: "terminal evidence before work", err: review, marker: true, want: "reviewed frontier required"},
		{name: "older marker survives a run that never mined", before: true, interrupted: true, marker: true},
		{name: "manual recovery run clears it", before: true, work: true, phase: frontierStale},
	} {
		dir := t.TempDir()
		r := &recoveryBoundary{dir: dir}
		if tc.before {
			if err := recordReviewRequired(dir); err != nil {
				t.Fatal(err)
			}
		}
		if tc.work {
			if err := r.arm(); err != nil {
				t.Fatal(err)
			}
		}
		err := r.settle(tc.phase, tc.err, tc.interrupted)
		if (tc.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.want)) {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if markerLeft(t, dir) != tc.marker {
			t.Fatalf("%s: marker %v", tc.name, !tc.marker)
		}
	}
}

func TestNoNewBlockLeavesNoMarker(t *testing.T) {
	clock := time.Now()
	dir := t.TempDir()
	b := &miningBackend{timing: &frontierTiming{}, boundary: &recoveryBoundary{dir: dir},
		now: func() time.Time { clock = clock.Add(100 * time.Second); return clock }}
	err := (&publicPeers{}).followFrontiers(t.Context(), &publicFrontier{}, b, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "no verified successor") {
		t.Fatal(err)
	}
	err = b.boundary.settle(frontierPhase(b.frontierPhase.Load()), err, false)
	if markerLeft(t, dir) || err == nil || !strings.Contains(err.Error(), "run the same command again") {
		t.Fatalf("marker=%v %v", markerLeft(t, dir), err)
	}
}

func runMiner(t *testing.T, args ...string) error {
	t.Helper()
	oldArgs, oldFlags := os.Args, flag.CommandLine
	defer func() { os.Args, flag.CommandLine = oldArgs, oldFlags }()
	expanded, _, err := expandHartiiSubcommand(args)
	if err != nil {
		t.Fatal(err)
	}
	os.Args = append([]string{"hartii-quaiminer"}, expanded...)
	flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ContinueOnError)
	return run()
}

func TestTakenPortLeavesNoMarker(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	err = runMiner(t, "lock3", "-sha", ln.Addr().String(), "-checkpoint-dir", dir, "-dashboard", "")
	if err == nil || !strings.Contains(err.Error(), "Nothing was started") || markerLeft(t, dir) {
		t.Fatalf("marker=%v %v", markerLeft(t, dir), err)
	}
}

func TestSecondMinerIsRefused(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	release, err := lockCheckpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	err = runMiner(t, "lock3", "-checkpoint-dir", dir)
	if err == nil || !strings.Contains(err.Error(), "another miner") || !strings.Contains(err.Error(), "-checkpoint-dir <folder>") {
		t.Fatal(err)
	}
	release()
	release, err = lockCheckpoint(dir)
	if err != nil {
		t.Fatalf("the lock must be free after the first miner ends: %v", err)
	}
	release()
}
