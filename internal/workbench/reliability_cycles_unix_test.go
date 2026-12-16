//go:build linux

package workbench

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// resourceBaseline counts goroutines and open descriptors, so repeated
// lifecycle cycles can be checked for leaks.
type resourceBaseline struct{ goroutines, fds int }

func countFDs(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skip("/proc/self/fd is unavailable")
	}
	return len(entries)
}

func takeBaseline(t *testing.T) resourceBaseline {
	t.Helper()
	runtime.GC()
	return resourceBaseline{runtime.NumGoroutine(), countFDs(t)}
}

// expectBaseline waits briefly for exiting goroutines, then requires counts
// back at the baseline (with a small slack for runtime helpers).
func expectBaseline(t *testing.T, base resourceBaseline, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		runtime.GC()
		g, f := runtime.NumGoroutine(), countFDs(t)
		if g <= base.goroutines+2 && f <= base.fds+2 {
			return
		}
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<20)
			n := runtime.Stack(buf, true)
			t.Fatalf("%s: goroutines %d -> %d, fds %d -> %d\n%s", what, base.goroutines, g, base.fds, f, buf[:n])
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// 100 start/stop cycles, each start clicked repeatedly: exactly one start
// runs per cycle, every start is canceled by its stop, and nothing remains.
func TestJobManagerStartStopCyclesSingleFlightNoLeaks(t *testing.T) {
	base := takeBaseline(t)
	var manager jobManager
	var operation sync.Mutex
	var runs, live atomic.Int32
	for cycle := 0; cycle < 100; cycle++ {
		started := make(chan struct{})
		var once sync.Once
		accepted := 0
		var wg sync.WaitGroup
		var mu sync.Mutex
		for click := 0; click < 5; click++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := manager.submitWithInitiator(&operation, "start", jobInitiatorDesktop, 0, nil, nil, func() error {
					runs.Add(1)
					if live.Add(1) != 1 {
						t.Error("two start executions overlapped")
					}
					defer live.Add(-1)
					execution := manager.execution()
					once.Do(func() { close(started) })
					<-execution.ctx.Done()
					return execution.ctx.Err()
				})
				mu.Lock()
				defer mu.Unlock()
				if err == nil {
					accepted++
				} else if !errors.Is(err, errJobBusy) {
					t.Errorf("cycle %d: unexpected admission error %v", cycle, err)
				}
			}()
		}
		wg.Wait()
		if accepted != 1 {
			t.Fatalf("cycle %d: %d start submissions accepted, want 1", cycle, accepted)
		}
		awaitJobSignal(t, started)
		if _, err := manager.submit(&operation, "stop", 0, nil, nil, func() error { return nil }); err != nil {
			t.Fatal(err)
		}
		state := awaitJobIdle(t, &manager)
		if state.Kind != "stop" || state.Error != "" {
			t.Fatalf("cycle %d: stop finished as %+v", cycle, state)
		}
		if previous, ok := manager.find(state.ID); !ok || previous.Running {
			t.Fatalf("cycle %d: stop job lost", cycle)
		}
	}
	manager.close()
	if runs.Load() != 100 || live.Load() != 0 {
		t.Fatalf("runs=%d live=%d", runs.Load(), live.Load())
	}
	expectBaseline(t, base, "100 start/stop cycles")
}

// 100 interrupt/recover cycles of the shared guest control connection: the
// transport is killed after a request, the next request reopens it, and
// closing releases every process, pipe and goroutine.
func TestGuestSessionInterruptRecoverCyclesNoLeaks(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is unavailable")
	}
	base := takeBaseline(t)
	session := &guestSession{}
	lifetime, cancel := context.WithCancel(context.Background())
	var starts atomic.Int32
	command := func(ctx context.Context) *exec.Cmd {
		starts.Add(1)
		return exec.CommandContext(ctx, "python3", "-I", "-u", "-c", guestSessionServer)
	}
	for cycle := 0; cycle < 100; cycle++ {
		reply, sent, err := session.run(context.Background(), lifetime, command, "printf ok")
		if err != nil || !sent || string(reply.stdout) != "ok" {
			t.Fatalf("cycle %d: %+v %v %v", cycle, reply, sent, err)
		}
		// Interrupt: the transport ends under the service.
		session.mu.Lock()
		conn := session.conn
		session.mu.Unlock()
		conn.close()
		<-conn.ended
	}
	if starts.Load() != 100 {
		t.Fatalf("%d connections for 100 recoveries", starts.Load())
	}
	session.close()
	cancel()
	expectBaseline(t, base, "100 guest session interrupt/recover cycles")
}
