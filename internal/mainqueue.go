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
// objects. The cleanup close is given runs on the next drain, after the
// batch, so it is never dropped with the ops ahead of it.
type opsQueue struct {
	mu      sync.Mutex
	ops     []queuedOp
	closed  bool
	cleanup func() // scheduled by close, run once by the next drain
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
// next pass. Must be called on the platform's main thread. After the batch
// it runs the cleanup close scheduled, if any.
//
// If close runs while a batch is being drained, the ops behind it in the
// batch are dropped: their done is closed without running f, so waiters
// return and nothing touches released objects. A close that lands after
// this drain's snapshot leaves its cleanup for the next drain.
func (q *opsQueue) drain() {
	q.mu.Lock()
	ops := q.ops
	q.ops = nil
	cleanup := q.cleanup
	q.cleanup = nil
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

	if cleanup != nil {
		cleanup()
	}
}

// isClosed reports whether close has run.
func (q *opsQueue) isClosed() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.closed
}

// close marks the queue closed and closes the done of every queued op
// without running it, so callers waiting on a dropped op return. The first
// call also stores cleanup for the next drain and calls dispatch — both
// under the queue lock, like push, so dispatch cannot observe the queue as
// closed and cleanup is scheduled at most once. It reports whether this
// call did the closing.
func (q *opsQueue) close(cleanup, dispatch func()) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.closed {
		return false
	}

	q.closed = true
	for _, op := range q.ops {
		close(op.done)
	}
	q.ops = nil
	q.cleanup = cleanup
	if dispatch != nil {
		dispatch()
	}
	return true
}
