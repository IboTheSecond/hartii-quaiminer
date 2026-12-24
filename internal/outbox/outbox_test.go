package outbox

import (
	"bytes"
	"context"
	"io"
	"net"
	"testing"
	"time"
)

func TestStalledSessionDoesNotBlockOtherWorker(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, b := net.Pipe()
	defer b.Close()
	slow := New(ctx, a, 2, time.Second)
	defer slow.Stop()
	c, d := net.Pipe()
	defer d.Close()
	fast := New(ctx, c, 2, time.Second)
	defer fast.Stop()
	if !slow.Offer([]byte("pending")) {
		t.Fatal("failed to offer initial frame")
	}
	for range 4 {
		slow.Offer([]byte("overflow"))
	}
	if slow.Offer([]byte("after")) {
		t.Fatal("stalled session still open")
	}
	msg := []byte("difficulty")
	if !fast.Offer(msg, []byte("job")) {
		t.Fatal("healthy client failed")
	}
	msg[0] = 'X'
	d.SetReadDeadline(time.Now().Add(time.Second))
	received := make([]byte, len("difficulty\njob\n"))
	if _, e := io.ReadFull(d, received); e != nil || !bytes.Equal(received, []byte("difficulty\njob\n")) {
		t.Fatalf("out of order or lost: %q %v", received, e)
	}
	cancel()
	for _, s := range []*Writer{slow, fast} {
		select {
		case <-s.Done():
		case <-time.After(2 * time.Second):
			t.Fatal("shutdown stuck")
		}
		if s.Offer([]byte("new")) {
			t.Fatal("accepted after shutdown")
		}
	}
}
func TestMalformedLineAndDeadline(t *testing.T) {
	c, d := net.Pipe()
	defer d.Close()
	w := New(context.Background(), c, 2, 50*time.Millisecond)
	defer w.Stop()
	if w.Offer([]byte("two\nlines")) || w.Offer(nil) {
		t.Fatal("invalid framing")
	}
	if !w.Offer([]byte("ok")) {
		t.Fatal("unexpected refusal")
	}
	select {
	case <-w.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("write timeout ignored")
	}
}
