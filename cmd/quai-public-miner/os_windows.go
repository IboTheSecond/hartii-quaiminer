// SPDX-License-Identifier: GPL-3.0-only
//go:build windows

package main

import (
	"os"
	"syscall"
	"time"
)

const openPrivateFlags = 0

func isPrivateDirMode(mode os.FileMode) bool {
	return mode.IsDir()
}

func isPrivateFileMode(mode os.FileMode) bool {
	return mode.IsRegular()
}

func syncDir(_ string) error {
	return nil
}

func openPrivateReadFile(path string) (*os.File, error) {
	var lastErr error
	for attempt := 0; attempt < 15; attempt++ {
		f, err := os.OpenFile(path, os.O_RDONLY|openPrivateFlags, 0)
		if err == nil || os.IsNotExist(err) {
			return f, err
		}
		lastErr = err
		time.Sleep(2 * time.Millisecond)
	}
	return nil, lastErr
}

func atomicReplaceFile(src, dst string) error {
	var lastErr error
	for attempt := 0; attempt < 15; attempt++ {
		if err := os.Rename(src, dst); err == nil {
			return nil
		} else {
			lastErr = err
		}
		time.Sleep(2 * time.Millisecond)
	}
	return lastErr
}

func processCPUTimes() (user, sys time.Duration, ok bool) {
	h, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0, 0, false
	}
	var creation, exit, kernel, usr syscall.Filetime
	if err := syscall.GetProcessTimes(h, &creation, &exit, &kernel, &usr); err != nil {
		return 0, 0, false
	}
	ftToDur := func(ft syscall.Filetime) time.Duration {
		ticks := (uint64(ft.HighDateTime) << 32) | uint64(ft.LowDateTime)
		return time.Duration(ticks * 100) // 100-ns intervals
	}
	return ftToDur(usr), ftToDur(kernel), true
}
