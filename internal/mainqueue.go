package internal

import "sync"

// queuedOp is one callback waiting to run on the platform's main thread,
// with done closed once it has run or been dropped.
type queuedOp struct {
	f    func()
	done chan struct{}
}

// opsQueue buffers callbacks that a worker goroutine wants applied on
// the platform's main thread, for platforms where the UI API is not
// thread-safe (macOS AppKit). It is a mutex-protected slice, not a channel:
// each caller waits for its own op before returning, so a goroutine has at
// most one outstanding op and the slice stays bounded by the number of
// calling goroutines — push can never block. Once closed (the tray is being
// destroyed), pushes are dropped and close closes the done of every queued
// op without running it, so waiters return and nothing touches released
// objects.
type opsQueue struct {
	mu     sync.Mutex
	ops    []queuedOp
	closed bool
}

func newOpsQueue() *opsQueue {
	return &opsQueue{}
}

// push queues f for the next drain and calls dispatch before returning, all
// under the queue lock, so close cannot run between the closed check and the
// dispatch. dispatch must not block. It returns the op's done channel —
// closed once f has run on the main thread, or once the op is dropped by
// close — or ok=false when the queue is already closed: f never runs and
// dispatch is not called.
func (q *opsQueue) push(f func(), dispatch func()) (done <-chan struct{}, ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.closed {
		return nil, false
	}

	op := queuedOp{f: f, done: make(chan struct{})}
	q.ops = append(q.ops, op)
	dispatch()
	return op.done, true
}

// drain runs every queued op in FIFO order and closes its done, defer-style
// so a panicking op still closes it. Ops pushed while draining wait for the
// next pass. Must be called on the platform's main thread.
//
// If close runs while a batch is being drained — destroyOnMainThread is
// itself a queued op — the ops behind it in the batch are dropped: their
// done is closed without running f, so waiters return and nothing touches
// released objects.
func (q *opsQueue) drain() {
	q.mu.Lock()
	ops := q.ops
	q.ops = nil
	q.mu.Unlock()

	for _, op := range ops {
		if q.isClosed() {
			close(op.done)
			continue
		}
		func() {
			defer close(op.done)
			op.f()
		}()
	}
}

// isClosed reports whether close has run.
func (q *opsQueue) isClosed() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.closed
}

// close marks the queue closed and closes the done of every queued op
// without running it, so callers waiting on a dropped op return.
func (q *opsQueue) close() {
	q.mu.Lock()
	defer q.mu.Unlock()

	q.closed = true
	for _, op := range q.ops {
		close(op.done)
	}
	q.ops = nil
}
