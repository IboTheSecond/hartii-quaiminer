// Copyright 2016 The go-ethereum Authors
// This file is part of the go-ethereum library.
//
// The go-ethereum library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

//go:build windows

package fdlimit

import "fmt"

const hardlimit = 16384

// Raise tries to maximize the file descriptor allowance of this process
// to the maximum hard-limit allowed by the OS.
func Raise(max uint64) (uint64, error) {
	if max > hardlimit {
		return hardlimit, fmt.Errorf("file descriptor limit (%d) reached", hardlimit)
	}
	return max, nil
}

// Current retrieves the number of file descriptors allowed to be opened by this process.
func Current() (int, error) {
	return hardlimit, nil
}

// Maximum retrieves the maximum number of file descriptors this process is allowed to request.
func Maximum() (int, error) {
	return hardlimit, nil
}
