package api_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/api"
)

func TestTheJoinsOfAClientAddressAreLimited(t *testing.T) {
	spies, all := newRoutes()
	s := newServer(t, all)
	join := func(remoteAddr string) int {
		r := request(http.MethodPost, "/v1/join", "{}")
		r.RemoteAddr = remoteAddr
		return serve(s.join, joiner, r).Code
	}

	for range api.JoinLimit {
		assert.Equal(t, http.StatusOK, join("203.0.113.7:50000"))
	}
	r := request(http.MethodPost, "/v1/join", "{}")
	r.RemoteAddr = "203.0.113.7:50001"
	rec := serve(s.network, laptop, r)

	assert.Equal(t, http.StatusTooManyRequests, rec.Code, "a client is its address, whatever its port and listener")
	assert.Equal(t, string(api.RateLimited), apiError(t, rec).GetCode())
	assert.Equal(t, "60", rec.Header().Get("Retry-After"))
	assert.Equal(t, "close", rec.Header().Get("Connection"))
	assert.Equal(t, http.StatusOK, join("203.0.113.8:50000"), "another address joins")

	*s.clock = s.clock.Add(2 * api.JoinWindow)
	assert.Equal(t, http.StatusOK, join("203.0.113.7:50000"), "the client joins again once the window passed")
	assert.Equal(t, api.JoinLimit+2, spies.join.calls)
}

func TestTheLimitSlidesOverTheWindowBefore(t *testing.T) {
	now := time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)
	l := api.NewLimiter(4, time.Minute, func() time.Time { return now })
	for range 4 {
		assert.True(t, l.Allow("203.0.113.7:1"))
	}
	assert.False(t, l.Allow("203.0.113.7:1"))

	now = now.Add(time.Minute + 30*time.Second)
	assert.True(t, l.Allow("203.0.113.7:1"), "half of the window before still counts: 2 of 4")
	assert.True(t, l.Allow("203.0.113.7:1"))
	assert.False(t, l.Allow("203.0.113.7:1"))

	now = now.Add(2 * time.Minute)
	for range 4 {
		assert.True(t, l.Allow("203.0.113.7:1"), "two windows later, nothing counts")
	}
}

func TestAClientIsItsAddressOrTheNetworkOfItsIPv6Address(t *testing.T) {
	now := time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)
	l := api.NewLimiter(1, time.Minute, func() time.Time { return now })

	for _, c := range []struct {
		remoteAddr string
		allowed    bool
	}{
		{"[2001:db8:1:2::1]:443", true},
		{"[2001:db8:1:2:ffff::9%en0]:80", false},
		{"[2001:db8:1:3::1]:443", true},
		{"203.0.113.7:1", true},
		{"[::ffff:203.0.113.7]:2", false},
		{"pipe", true},
		{"pipe", false},
	} {
		assert.Equal(t, c.allowed, l.Allow(c.remoteAddr), c.remoteAddr)
	}
}

func TestTheLimitCountsABoundedNumberOfClients(t *testing.T) {
	now := time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)
	l := api.NewLimiter(2, time.Minute, func() time.Time { return now })
	for i := range api.MaxClients {
		assert.True(t, l.Allow(fmt.Sprintf("10.%d.%d.1:1", i/256, i%256)))
	}

	assert.False(t, l.Allow("192.0.2.1:1"), "a client past the bound is refused")
	assert.True(t, l.Allow("10.0.0.1:1"), "a client counted already is not")
}
