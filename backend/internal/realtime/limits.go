package realtime

import "sync"

const (
	// maxSSETotal bounds concurrent streams across the whole process. Each one holds a
	// goroutine, a subscription and a buffered channel, so without a ceiling a single
	// script can exhaust a small instance's memory. Anonymous clients can open these
	// freely, which is exactly why the ceiling has to exist.
	maxSSETotal = 1500

	// maxSSEPerIP stops one client taking the whole budget. A browser needs one stream
	// per tab plus one for the catalogue, so this is generous for real use.
	maxSSEPerIP = 12
)

// streamLimiter tracks how many SSE connections are open, in total and per client.
type streamLimiter struct {
	mu       sync.Mutex
	perIP    map[string]int
	total    int
	maxTotal int
	maxPerIP int
}

func newStreamLimiter(maxTotal, maxPerIP int) *streamLimiter {
	return &streamLimiter{perIP: make(map[string]int), maxTotal: maxTotal, maxPerIP: maxPerIP}
}

// admitResult explains a refusal so the caller can pick a status code.
type admitResult int

const (
	admitted admitResult = iota
	refusedTotal
	refusedPerIP
)

// acquire reserves a slot. The caller must call release when the stream ends.
func (l *streamLimiter) acquire(ip string) admitResult {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.total >= l.maxTotal {
		return refusedTotal
	}
	if l.perIP[ip] >= l.maxPerIP {
		return refusedPerIP
	}

	l.total++
	l.perIP[ip]++
	return admitted
}

func (l *streamLimiter) release(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.total > 0 {
		l.total--
	}
	// Deleted at zero so the map cannot grow without bound as clients come and go.
	if l.perIP[ip] <= 1 {
		delete(l.perIP, ip)
		return
	}
	l.perIP[ip]--
}

// stats reports current occupancy, for tests and metrics.
func (l *streamLimiter) stats() (total, clients int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.total, len(l.perIP)
}
