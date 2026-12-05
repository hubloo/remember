package api

import (
	"net/netip"
	"sync"
	"time"
)

const (
	// joinLimit is how many joins a client may ask in joinWindow: a machine joins once, and a person
	// who mistyped a code a few times more.
	joinLimit  = 10
	joinWindow = time.Minute
	// maxClients bounds the clients a limiter counts in a window.
	maxClients = 4096
)

// limiter allows each client about limit requests in any window: those of the current window, and
// those of the previous one in the share of it the window still covers. A client is its address,
// or the /64 of an IPv6 address, which one machine holds whole. It counts maxClients clients a
// window at most and refuses any other, so that a flood of addresses costs it neither memory nor
// time.
type limiter struct {
	limit  int
	window time.Duration
	now    func() time.Time

	mu       sync.Mutex
	start    time.Time
	current  map[string]int
	previous map[string]int
}

func newLimiter(limit int, window time.Duration, now func() time.Time) *limiter {
	return &limiter{limit: limit, window: window, now: now, current: map[string]int{}, previous: map[string]int{}}
}

// allow tells whether a request from remoteAddr, the address of its peer, is within the limit, and
// counts it when it is.
func (l *limiter) allow(remoteAddr string) bool {
	client := clientOf(remoteAddr)
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	switch since := now.Sub(l.start); {
	case since >= 2*l.window:
		l.start, l.previous, l.current = now, map[string]int{}, map[string]int{}
	case since >= l.window:
		l.start, l.previous, l.current = l.start.Add(l.window), l.current, map[string]int{}
	}
	covered := 1 - float64(now.Sub(l.start))/float64(l.window)
	if float64(l.previous[client])*covered+float64(l.current[client]) >= float64(l.limit) {
		return false
	}
	if _, counted := l.current[client]; !counted && len(l.current) >= maxClients {
		return false
	}
	l.current[client]++
	return true
}

// clientOf returns the client a limit counts remoteAddr for: its address without its port, or the
// /64 of an IPv6 address; remoteAddr itself when it is no IP address and port.
func clientOf(remoteAddr string) string {
	addrPort, err := netip.ParseAddrPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	addr := addrPort.Addr().Unmap()
	if addr.Is4() {
		return addr.String()
	}
	prefix, _ := addr.WithZone("").Prefix(64)
	return prefix.String()
}
