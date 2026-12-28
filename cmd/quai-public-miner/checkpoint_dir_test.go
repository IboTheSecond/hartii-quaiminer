// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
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
	for _, want := range []string{dir, "another miner", "-checkpoint-dir", "-discover-anchor", "-prime-knot-hash", "-prime-knot-zone-height", "Ctrl+C"} {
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
