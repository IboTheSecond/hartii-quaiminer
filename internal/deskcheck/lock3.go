package deskcheck

import (
	"bytes"
	"errors"
)

func (i Identity) validRoute() bool {
	return i.ChainID == 9 && i.Desk != i.Payout && i.Desk[0] == 0 && i.Payout[0] == 0 && quaiLedger(i.Desk) && quaiLedger(i.Payout)
}

// CheckHeader compares the decoded header to the operator's selected
// Cyprus-1 route. The caller must separately authenticate the Desk code and EOA.
func (i Identity) CheckHeader(payout Address, lock byte, data []byte, delegate *Address) error {
	want := 21
	if delegate != nil {
		if delegate[0] != 0 || !quaiLedger(*delegate) {
			return errors.New("invalid Cyprus-1 delegate")
		}
		want = 41
	}
	if !i.validRoute() || payout != i.Payout || lock != 3 || len(data) != want || data[0] != 3 || !bytes.Equal(data[1:21], i.Desk[:]) {
		return errors.New("Lock-3 header differs from the configured payout route")
	}
	if delegate != nil && !bytes.Equal(data[21:], delegate[:]) {
		return errors.New("wrong header delegate")
	}
	return nil
}
