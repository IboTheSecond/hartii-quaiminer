// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"errors"
	"fmt"
	"net"
)

// The review-required marker exists so that "an unclean exit or terminal
// competition must not become an automatic re-anchor": a run that handed out
// work on a selected frontier and did not settle it, or that met evidence it
// could not resolve, must be reviewed by a person before the miner picks a
// frontier again. Before the first work nothing was mined or published on any
// frontier, so a start that fails there only repeats a first start. Terminal
// evidence is different: it latches the marker at any time.
type recoveryBoundary struct {
	dir   string
	armed bool  // work may have been handed out by this run
	err   error // the marker could not be written; no work may be offered
}

// arm writes the marker. setFrontierReady calls it before work can be issued.
func (r *recoveryBoundary) arm() error {
	if r.armed {
		return nil
	}
	if r.err = recordReviewRequired(r.dir); r.err != nil {
		return fmt.Errorf("record recovery boundary: %w", r.err)
	}
	r.armed = true
	return nil
}

var errStoppedUnresolved = errors.New("reviewed frontier required: stopped with unresolved frontier evidence")

func notStarted(err error) error {
	return fmt.Errorf("mining did not start: %w. No work was handed out, so this does not block your next start. "+
		"Check your internet connection and your computer clock, then run the same command again", err)
}

// settle decides what the end of the follower leaves behind. A marker from an
// earlier run is only cleared by a run that itself got as far as work.
func (r *recoveryBoundary) settle(phase frontierPhase, err error, interrupted bool) error {
	var review *reviewedFrontierError
	if phase == frontierUnresolvedCompetition || errors.As(err, &review) || hardFrontierLimit(err) || errors.Is(err, errFrontierDepth) {
		if err == nil {
			err = errStoppedUnresolved
		}
		return errors.Join(err, r.arm())
	}
	if !r.armed {
		if err == nil || interrupted {
			return nil
		}
		return notStarted(err)
	}
	if err != nil {
		return err
	}
	if phase == frontierUnresolved || phase == frontierVerifying {
		return errStoppedUnresolved
	}
	return clearReviewRequired(r.dir)
}

const checkpointLockFile = "miner.lock"

// lockCheckpoint keeps a second miner out of the folder for as long as this
// process lives. The system drops the lock when the process ends, also at a crash.
func lockCheckpoint(dir string) (func(), error) {
	release, err := lockFile(dir)
	if err != nil {
		return nil, fmt.Errorf("another miner on this computer is using \"%s\" (%w). "+
			"Serve all your hardware from that one command (lock3 -sha ... -scrypt ...), "+
			"or give this one its own folder and port: -checkpoint-dir <folder> -sha <ip:port>", dir, err)
	}
	return release, nil
}

// checkListeners fails at once on a taken port, before any network work.
func checkListeners(listeners [][2]string) error {
	for _, l := range listeners {
		if l[1] == "" {
			continue
		}
		ln, err := net.Listen("tcp", l[1])
		if err != nil {
			return fmt.Errorf("cannot listen on %s (%w). Another program, maybe a second miner, is using that port, or the address is not this computer's. "+
				"Stop it, or choose another one with %s <ip:port> and point your mining hardware there. Nothing was started", l[1], err, l[0])
		}
		if err := ln.Close(); err != nil {
			return err
		}
	}
	return nil
}
