package agentd

import (
	"testing"
	"time"
)

func TestLaunchQueueOrderAndBound(t *testing.T) {
	done := make(chan struct{})
	defer close(done)
	q := newLaunchQueue(done)
	entered, release := make(chan struct{}), make(chan struct{})
	if !q.submit(func() { close(entered); <-release }) {
		t.Fatal("first admission")
	}
	<-entered
	results := make(chan int, 16)
	for i := 0; i < 16; i++ {
		if !q.submit(func() { results <- i }) {
			t.Fatalf("admission %d", i)
		}
	}
	if q.submit(func() { t.Error("overflow executed") }) {
		t.Fatal("unbounded queue")
	}
	close(release)
	for i := 0; i < 16; i++ {
		select {
		case got := <-results:
			if got != i {
				t.Fatalf("order: got %d want %d", got, i)
			}
		case <-time.After(time.Second):
			t.Fatal("worker stalled")
		}
	}
}

func TestLaunchQueueShutdownDropsPending(t *testing.T) {
	done := make(chan struct{})
	q := newLaunchQueue(done)
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	q.submit(func() { close(entered); <-release; close(finished) })
	<-entered
	ran := make(chan struct{}, 1)
	q.submit(func() { ran <- struct{}{} })
	close(done)
	if q.submit(func() { ran <- struct{}{} }) {
		t.Fatal("accepted after shutdown")
	}
	close(release)
	<-finished
	// The queued callback must never execute, including when both select arms
	// are ready at disconnect.
	select {
	case <-ran:
		t.Fatal("queued launch survived disconnect")
	case <-time.After(20 * time.Millisecond):
	}
}
