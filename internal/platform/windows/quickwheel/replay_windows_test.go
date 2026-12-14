package quickwheel

import (
	"sync"
	"testing"
	"time"
)

func TestReplayDoesNotBlockHookAndPreservesMouseStream(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var got []replayEvent
	var host sync.Mutex
	first := true
	q := newReplayQueue(func(e replayEvent) bool {
		if first {
			first = false
			close(started)
			<-release // A slow native input chain must not hold the hook thread.
		}
		host.Lock()
		got = append(got, e)
		host.Unlock()
		return true
	})
	now := time.Now()
	origin, end := triggerPoint{10, 10}, triggerPoint{40, 40}
	g := &triggerGesture{dx: 4, dy: 4, replay: q.enqueue, queue: q}
	returned := make(chan struct{})
	go func() {
		for _, e := range []replayEvent{
			{msg: triggerDown, point: origin}, {msg: triggerMove, point: end},
			{msg: 0x020a, point: end, data: 120 << 16}, {msg: triggerUp, point: end},
			{msg: 0x0201, point: end}, {msg: 0x0202, point: end},
		} {
			if !g.handle(e, now) {
				host.Lock()
				got = append(got, e) // physical events also reach the host when passed
				host.Unlock()
			}
		}
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(time.Second):
		close(release)
		q.close()
		t.Fatal("input callback waited for native replay")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		close(release)
		q.close()
		t.Fatal("native replay did not start")
	}
	close(release)
	q.close()
	want := []replayEvent{
		{msg: triggerDown, point: origin}, {msg: triggerMove, point: end},
		{msg: 0x020a, point: end, data: 120 << 16}, {msg: triggerUp, point: end},
		{msg: 0x0201, point: end}, {msg: 0x0202, point: end},
	}
	if len(got) != len(want) {
		t.Fatalf("host received %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("host received %+v, want %+v", got, want)
		}
	}
	if g.fire(now.Add(triggerHold)) {
		t.Fatal("returned drag later opened a wheel")
	}
}
