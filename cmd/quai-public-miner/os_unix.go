// SPDX-License-Identifier: GPL-3.0-only
//go:build !windows

package main

import (
	"errors"
	"os"
	"syscall"
	"time"
)

const openPrivateFlags = syscall.O_NOFOLLOW | syscall.O_NONBLOCK

func isPrivateDirMode(mode os.FileMode) bool {
	return mode.IsDir() && mode.Perm()&0077 == 0
}

func isPrivateFileMode(mode os.FileMode) bool {
	return mode.IsRegular() && mode.Perm() == 0600
}

func syncDir(dir string) error {
	directory, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

func openPrivateReadFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|openPrivateFlags, 0)
}

func atomicReplaceFile(src, dst string) error {
	return os.Rename(src, dst)
}

func processCPUTimes() (user, sys time.Duration, ok bool) {
	var usage syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &usage) != nil {
		return 0, 0, false
	}
	return time.Duration(usage.Utime.Nano()), time.Duration(usage.Stime.Nano()), true
}
