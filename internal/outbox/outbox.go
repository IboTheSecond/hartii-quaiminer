// Package outbox serializes newline-delimited frames for one worker. A stalled
// peer loses its session, never one half of a difficulty/notify queue entry.
package outbox

import (
	"bytes"
	"context"
	"net"
	"time"
)

type Writer struct {
	ctx   context.Context
	stop  context.CancelFunc
	done  chan struct{}
	queue chan []byte
}

// New takes ownership of conn. Only the writer goroutine touches its socket.
func New(ctx context.Context, conn net.Conn, limit int, timeout time.Duration) *Writer {
	if limit <= 0 || limit > 256 || timeout <= 0 || timeout > 10*time.Second || conn == nil {
		panic("invalid worker writer configuration")
	}
	ctx, cancel := context.WithCancel(ctx)
	w := &Writer{ctx: ctx, stop: cancel, done: make(chan struct{}), queue: make(chan []byte, limit)}
	go w.run(conn, timeout)
	return w
}
func (w *Writer) run(c net.Conn, timeout time.Duration) {
	defer close(w.done)
	defer c.Close()
	defer w.stop()
	for {
		select {
		case <-w.ctx.Done():
			return
		case b := <-w.queue:
			if w.ctx.Err() != nil || c.SetWriteDeadline(time.Now().Add(timeout)) != nil {
				return
			}
			n, err := c.Write(b)
			if err != nil || n != len(b) {
				return
			}
		}
	}
}

// Offer copies one ordered batch. A true result means queued, never delivered.
func (w *Writer) Offer(lines ...[]byte) bool {
	if len(lines) == 0 || w.ctx.Err() != nil {
		return false
	}
	const maxBatch = 64 << 10
	size := 0
	for _, l := range lines {
		if len(l) == 0 || len(l) >= maxBatch-size || bytes.IndexAny(l, "\r\n") >= 0 {
			return false
		}
		size += len(l) + 1
	}
	buf := make([]byte, 0, size)
	for _, l := range lines {
		buf = append(buf, l...)
		buf = append(buf, '\n')
	}
	select {
	case w.queue <- buf:
		return true
	default:
		w.stop()
		return false
	}
}

// Stop is non-blocking. Wait for Done to join the writer after its write deadline.
func (w *Writer) Stop()                 { w.stop() }
func (w *Writer) Done() <-chan struct{} { return w.done }
