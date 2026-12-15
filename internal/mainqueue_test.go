package internal

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOpsQueueFIFO(t *testing.T) {
	q := newOpsQueue()
	var got []int
	dones := make([]<-chan struct{}, 0, 3)
	for i := range 3 {
		i := i
		done, ok := q.push(func() { got = append(got, i) }, func() {})
		if !ok {
			t.Fatalf("push %d dropped on an open queue", i)
		}
		dones = append(dones, done)
	}
	q.drain()
	for i, done := range dones {
		select {
		case <-done:
		default:
			t.Fatalf("done %d not closed after drain", i)
		}
	}
	if len(got) != 3 || got[0] != 0 || got[1] != 1 || got[2] != 2 {
		t.Fatalf("ops ran out of order: %v", got)
	}
}

func TestOpsQueuePushNeverBlocks(t *testing.T) {
	q := newOpsQueue()
	ran := 0
	for range 200 { // far past any fixed buffer: push must never block
		done, ok := q.push(func() { ran++ }, func() {})
		if !ok {
			t.Fatal("push dropped on an open queue")
		}
		select {
		case <-done:
			t.Fatal("done closed before drain")
		default:
		}
	}
	q.drain()
	if ran != 200 {
		t.Fatalf("drain ran %d of 200 ops", ran)
	}
}

func TestOpsQueueClosedPushDropped(t *testing.T) {
	q := newOpsQueue()
	q.close(nil, nil)

	ran := 0
	dispatches := 0
	done, ok := q.push(func() { ran++ }, func() { dispatches++ })
	if ok {
		t.Fatal("push on a closed queue was accepted")
	}
	if done != nil {
		t.Fatal("closed push returned a done channel")
	}
	if dispatches != 0 {
		t.Fatal("dispatch called on a closed queue")
	}

	q.drain()
	if ran != 0 {
		t.Fatal("op ran after close")
	}
}

func TestOpsQueueCloseDropsQueued(t *testing.T) {
	q := newOpsQueue()
	ran := 0
	done1, ok1 := q.push(func() { ran++ }, func() {})
	done2, ok2 := q.push(func() { ran++ }, func() {})
	if !ok1 || !ok2 {
		t.Fatal("push dropped on an open queue")
	}

	q.close(nil, nil)
	// close must close the queued ops' done channels without running them,
	// so a caller waiting on a dropped op returns.
	for _, done := range []<-chan struct{}{done1, done2} {
		select {
		case <-done:
		default:
			t.Fatal("done not closed by close()")
		}
	}

	q.drain()
	if ran != 0 {
		t.Fatal("queued op ran after close")
	}
}

func TestOpsQueueDispatchUnderLock(t *testing.T) {
	q := newOpsQueue()
	dispatches := 0
	done, ok := q.push(func() {}, func() {
		dispatches++
		if q.mu.TryLock() {
			q.mu.Unlock()
			t.Error("dispatch ran without holding the queue lock")
		}
	})
	if !ok {
		t.Fatal("push dropped on an open queue")
	}
	if dispatches != 1 {
		t.Fatalf("dispatch called %d times for one push", dispatches)
	}
	q.drain()
	<-done
}

// TestOpsQueueDrainDropsOpsAfterClose covers an op that closes the queue
// mid-batch, like a Destroy landing while the main thread drains: ops
// queued behind it in the same drain must not run, and their callers must
// still be released.
func TestOpsQueueDrainDropsOpsAfterClose(t *testing.T) {
	q := newOpsQueue()

	var ran []int
	done1, ok1 := q.push(func() { ran = append(ran, 1) }, func() {})
	done2, ok2 := q.push(func() {
		ran = append(ran, 2)
		q.close(nil, nil)
	}, func() {})
	done3, ok3 := q.push(func() { ran = append(ran, 3) }, func() {})
	if !ok1 || !ok2 || !ok3 {
		t.Fatal("push dropped on an open queue")
	}

	q.drain()

	if len(ran) != 2 || ran[0] != 1 || ran[1] != 2 {
		t.Fatalf("ops ran %v, want [1 2]: op behind close must be dropped", ran)
	}
	for i, done := range []<-chan struct{}{done1, done2, done3} {
		select {
		case <-done:
		default:
			t.Fatalf("done %d not closed after drain", i)
		}
	}
}

// TestOpsQueueDispatchNeverAfterClose stresses push against close: dispatch
// runs under the queue lock, so no dispatch may observe the queue as closed
// — the flag stands in for close() having returned.
func TestOpsQueueDispatchNeverAfterClose(t *testing.T) {
	q := newOpsQueue()
	var closed atomic.Bool
	var lateDispatches atomic.Int32

	start := make(chan struct{})
	const workers = 8
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for {
				_, ok := q.push(func() {}, func() {
					if closed.Load() {
						lateDispatches.Add(1)
					}
				})
				if !ok {
					return
				}
			}
		}()
	}

	close(start)
	q.close(nil, nil)
	closed.Store(true)
	wg.Wait()

	if n := lateDispatches.Load(); n != 0 {
		t.Fatalf("dispatch ran %d times after close returned", n)
	}
}

// TestOpsQueueCloseReleasesWaiters is the "queue full + Destroy" negative
// test: ops are never drained (the run loop is gone), and close must still
// release every caller waiting on its done channel.
func TestOpsQueueCloseReleasesWaiters(t *testing.T) {
	q := newOpsQueue()

	const waiters = 64
	dones := make([]<-chan struct{}, 0, waiters)
	for range waiters {
		done, ok := q.push(func() {}, func() {})
		if !ok {
			t.Fatal("push dropped on an open queue")
		}
		dones = append(dones, done)
	}

	released := make(chan struct{})
	go func() {
		defer close(released)
		for _, done := range dones {
			<-done
		}
	}()

	// Nobody drains: this is the state after the event loop has exited.
	q.close(nil, nil)

	select {
	case <-released:
	case <-time.After(10 * time.Second):
		t.Fatal("close did not release queued waiters")
	}
}

func TestOpsQueueConcurrentPushDrain(t *testing.T) {
	q := newOpsQueue()
	const workers = 8
	const opsPerWorker = 50

	results := make([][]int, workers)
	for w := range workers {
		results[w] = make([]int, opsPerWorker)
	}

	// Play the main thread: keep draining until every worker is done.
	stop := make(chan struct{})
	drainerDone := make(chan struct{})
	go func() {
		defer close(drainerDone)
		for {
			select {
			case <-stop:
				return
			default:
				q.drain()
			}
		}
	}()

	var wg sync.WaitGroup
	for w := range workers {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range opsPerWorker {
				i := i
				done, ok := q.push(func() { results[w][i] = i*2 + 1 }, func() {})
				if !ok {
					t.Error("push dropped on an open queue")
					return
				}
				<-done
			}
		}()
	}
	wg.Wait()
	close(stop)
	<-drainerDone

	for w := range workers {
		for i := range opsPerWorker {
			if want := i*2 + 1; results[w][i] != want {
				t.Errorf("worker %d op %d: got %d, want %d", w, i, results[w][i], want)
			}
		}
	}
}

// TestOpsQueueCloseSchedulesCleanupOnce covers concurrent closes like
// repeated Destroy calls: only the first stores the cleanup and dispatches,
// the next drain runs it once, and later closes and drains leave it alone.
func TestOpsQueueCloseSchedulesCleanupOnce(t *testing.T) {
	q := newOpsQueue()

	var cleanups, dispatches, firsts atomic.Int32
	cleanup := func() { cleanups.Add(1) }
	dispatch := func() { dispatches.Add(1) }

	const callers = 8
	var wg sync.WaitGroup
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if q.close(cleanup, dispatch) {
				firsts.Add(1)
			}
		}()
	}
	wg.Wait()

	if n := firsts.Load(); n != 1 {
		t.Fatalf("close returned true %d times, want 1", n)
	}
	if n := dispatches.Load(); n != 1 {
		t.Fatalf("dispatch called %d times, want 1", n)
	}

	q.drain()
	if n := cleanups.Load(); n != 1 {
		t.Fatalf("cleanup ran %d times after drain, want 1", n)
	}
	q.drain()
	if n := cleanups.Load(); n != 1 {
		t.Fatalf("cleanup ran %d times after a second drain, want 1", n)
	}

	if q.close(cleanup, dispatch) {
		t.Error("close after the first returned true")
	}
	if n := dispatches.Load(); n != 1 {
		t.Fatalf("dispatch called %d times after a later close, want 1", n)
	}
	q.drain()
	if n := cleanups.Load(); n != 1 {
		t.Fatalf("cleanup ran %d times after a later close and drain, want 1", n)
	}
}

// TestOpsQueueCloseReleasesWaitersBeforeDrain covers a caller blocked on its
// done channel when close lands with no drain running: close must release
// it, and the queued op must not run on the next drain.
func TestOpsQueueCloseReleasesWaitersBeforeDrain(t *testing.T) {
	q := newOpsQueue()

	var ran bool
	waiter := make(chan bool, 1) // push accepted
	go func() {
		done, ok := q.push(func() { ran = true }, func() {})
		if !ok {
			waiter <- false
			return
		}
		<-done
		waiter <- true
	}()

	// Wait until the op is actually queued.
	deadline := time.Now().Add(5 * time.Second)
	for {
		q.mu.Lock()
		n := len(q.ops)
		q.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("op was not queued")
		}
		time.Sleep(time.Millisecond)
	}

	var cleanups atomic.Int32
	if !q.close(func() { cleanups.Add(1) }, nil) {
		t.Fatal("first close returned false")
	}

	select {
	case ok := <-waiter:
		if !ok {
			t.Fatal("push rejected on an open queue")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("close did not release the waiter before any drain")
	}

	q.drain()
	if ran {
		t.Error("queued op ran on the drain after close")
	}
	if n := cleanups.Load(); n != 1 {
		t.Fatalf("cleanup ran %d times, want 1", n)
	}
}
