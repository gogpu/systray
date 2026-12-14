package internal

import (
	"sync"
	"testing"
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
	q.close()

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

	q.close()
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
