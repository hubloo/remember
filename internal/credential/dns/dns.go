// Package dns resolves the host of a base URL through the resolver of the system, as claude does
// when it connects.
package dns

import (
	"context"
	"fmt"
	"net"
	"net/netip"

	"github.com/hubloo/remember/internal/credential"
)

// resolver is the Resolver of the system.
type resolver struct {
	net *net.Resolver
}

// NewResolver returns the Resolver of the system: its hosts file and its DNS.
func NewResolver() credential.Resolver {
	return &resolver{net: net.DefaultResolver}
}

// Resolve returns the addresses of host, each IPv4 address as one.
func (r *resolver) Resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	addrs, err := r.net.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("resolve the host of a base URL: %w", err)
	}
	// The resolver gives an IPv4 address in an IPv6 one at times.
	for i, addr := range addrs {
		addrs[i] = addr.Unmap()
	}
	return addrs, nil
}
