package realtime

import (
	"sync"
	"testing"
)

func TestStreamLimiterPerClientCap(t *testing.T) {
	limiter := newStreamLimiter(100, 3)

	for i := range 3 {
		if got := limiter.acquire("1.2.3.4"); got != admitted {
			t.Fatalf("connection %d refused, want admitted", i+1)
		}
	}
	if got := limiter.acquire("1.2.3.4"); got != refusedPerIP {
		t.Errorf("fourth connection = %v, want refusedPerIP", got)
	}

	// A different client is unaffected by one noisy neighbour.
	if got := limiter.acquire("5.6.7.8"); got != admitted {
		t.Errorf("other client refused: %v", got)
	}

	limiter.release("1.2.3.4")
	if got := limiter.acquire("1.2.3.4"); got != admitted {
		t.Errorf("slot not freed on release: %v", got)
	}
}

// TestStreamLimiterGlobalCap is the memory ceiling: streams are anonymous, so without
// it one script can open as many as the instance has memory for.
func TestStreamLimiterGlobalCap(t *testing.T) {
	limiter := newStreamLimiter(5, 100)

	for i := range 5 {
		if got := limiter.acquire(ipFor(i)); got != admitted {
			t.Fatalf("connection %d refused, want admitted", i+1)
		}
	}
	if got := limiter.acquire("9.9.9.9"); got != refusedTotal {
		t.Errorf("over-capacity connection = %v, want refusedTotal", got)
	}

	limiter.release(ipFor(0))
	if got := limiter.acquire("9.9.9.9"); got != admitted {
		t.Errorf("capacity not freed on release: %v", got)
	}
}

func TestStreamLimiterReleasesCleanly(t *testing.T) {
	limiter := newStreamLimiter(100, 10)

	for i := range 10 {
		limiter.acquire(ipFor(i))
	}
	for i := range 10 {
		limiter.release(ipFor(i))
	}

	total, clients := limiter.stats()
	if total != 0 {
		t.Errorf("total = %d after releasing everything, want 0", total)
	}
	// Per-client entries are deleted at zero so the map cannot grow without bound.
	if clients != 0 {
		t.Errorf("%d client entries left behind, want 0", clients)
	}

	// Releasing more than was acquired must not underflow into a negative count.
	limiter.release("never-acquired")
	if total, _ := limiter.stats(); total != 0 {
		t.Errorf("total = %d after an unmatched release, want 0", total)
	}
}

func TestStreamLimiterConcurrent(t *testing.T) {
	limiter := newStreamLimiter(50, 50)

	var wg sync.WaitGroup
	for i := range 200 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if limiter.acquire(ipFor(i%5)) == admitted {
				limiter.release(ipFor(i % 5))
			}
		}(i)
	}
	wg.Wait()

	total, clients := limiter.stats()
	if total != 0 || clients != 0 {
		t.Errorf("leaked under concurrency: total=%d clients=%d", total, clients)
	}
}

func ipFor(i int) string {
	return "10.0.0." + string(rune('0'+i%10)) + "-" + string(rune('a'+i/10))
}
