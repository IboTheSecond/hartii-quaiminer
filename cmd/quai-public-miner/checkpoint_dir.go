// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"fmt"
	"os"
	"path/filepath"
)

const checkpointHint = "choose a folder only you can open with -checkpoint-dir <folder> (Linux and macOS: mkdir -m 700 <folder>)"

// autoCheckpointDir gives -auto-anchor the folder its safety evidence lives in.
// A folder named with -checkpoint-dir wins. Without one it is the user's own
// config folder, made when missing, so the marker and the height floor of an
// earlier run are found again next time.
func autoCheckpointDir(given string, autoAnchor bool, userConfigDir func() (string, error)) (string, error) {
	if given != "" || !autoAnchor {
		return given, nil
	}
	base, err := userConfigDir()
	if err != nil {
		return "", fmt.Errorf("-auto-anchor found no user config folder (%w); %s", err, checkpointHint)
	}
	dir := filepath.Join(base, "hartii-quaiminer", "checkpoint")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("-auto-anchor cannot make its private folder %s (%w); %s", dir, err, checkpointHint)
	}
	return dir, nil
}
