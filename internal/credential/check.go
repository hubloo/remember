package credential

import (
	"context"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxBaseURLSize is the size of the longest base URL kept, in bytes: far past the address of any
// API.
const MaxBaseURLSize = 2048

// CheckAgent returns ErrUnknownAgent for a type of agent Agents does not name. The error leaves the
// type out: it comes from a request, which a sentence of the API never quotes.
func CheckAgent(agent string) error {
	if !slices.Contains(Agents(), agent) {
		return fmt.Errorf("the server takes the credentials of %s alone: %w", strings.Join(Agents(), ", "), ErrUnknownAgent)
	}
	return nil
}

// CheckBaseURL returns why the server refuses baseURL as the address of the API of the credentials
// of a person, or nil; an empty base URL, the default of the agent, passes. The server's claude
// connects there with the key of the person, and the answer may come back into their memory: a
// person who is not the owner of the server must reach nothing through it that they could not reach
// themselves. So it returns
//
//   - ErrInvalidBaseURL for a base URL longer than MaxBaseURLSize, that is no URL with a host, that
//     holds a user, a backslash, white space or a control character, which the parsers of claude and
//     of the server could read as different hosts, or whose host is not in ASCII, which claude maps
//     (full-width digits become digits): a name of the DNS is given in punycode;
//   - ErrBaseURLInClear for a base URL in plain http, which would carry the key in clear;
//   - ErrBaseURLRefused for a host that names the server's own networks: localhost and the names
//     under it, a host whose last label is a number (claude reads it as an IPv4 address, whatever
//     the number), and an address that public refuses.
//
// A name passes whatever it resolves to: the keeper and the source resolve it (see checkHost). The
// errors leave the base URL out.
func CheckBaseURL(baseURL string) error {
	if baseURL == "" {
		return nil
	}
	if len(baseURL) > MaxBaseURLSize {
		return fmt.Errorf("a base URL of %d bytes, past the %d of the longest kept: %w", len(baseURL), MaxBaseURLSize, ErrInvalidBaseURL)
	}
	if strings.ContainsFunc(baseURL, func(r rune) bool { return r <= ' ' || r == '\\' || r == 0x7f }) {
		return fmt.Errorf("a base URL holding a backslash, white space or a control character: %w", ErrInvalidBaseURL)
	}
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.Opaque != "" {
		return fmt.Errorf("a base URL that is not an http or https URL: %w", ErrInvalidBaseURL)
	}
	if u.User != nil {
		return fmt.Errorf("a base URL that names a user: %w", ErrInvalidBaseURL)
	}
	if strings.ContainsFunc(u.Hostname(), func(r rune) bool { return r >= utf8.RuneSelf }) {
		return fmt.Errorf("a base URL whose host is not in ASCII: give the name in punycode (xn--): %w", ErrInvalidBaseURL)
	}
	if u.Scheme != "https" {
		return fmt.Errorf("a base URL in plain http, where the key would travel in clear: give an https one: %w", ErrBaseURLInClear)
	}
	if internal(u.Hostname()) {
		return fmt.Errorf("a base URL whose host is an address of the networks of the server: "+
			"give the name of the API, reached over https: %w", ErrBaseURLRefused)
	}
	return nil
}

// resolveTimeout bounds the resolution of the host of a base URL, which a request or a call of the
// model waits for.
const resolveTimeout = 3 * time.Second

// checkHost returns ErrBaseURLRefused when baseURL, which CheckBaseURL takes, names a host that
// resolves to an address of the server's networks, and ErrBaseURLUnresolved when it resolves to
// none within resolveTimeout; nil for an empty base URL. A name that resolves into the range of
// benchmarks passes (fakeIP). What claude does once it connects is out of reach: it resolves the
// host again on its own, so a name whose answer changes between the two (DNS rebinding) is not
// caught, and it may follow a redirect of the API (307, 308) to an address of the server's
// networks.
func checkHost(ctx context.Context, resolver Resolver, baseURL string) error {
	if err := CheckBaseURL(baseURL); err != nil || baseURL == "" {
		return err
	}
	// CheckBaseURL parsed it.
	u, _ := url.Parse(baseURL)
	ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()
	addrs, err := resolver.Resolve(ctx, u.Hostname())
	if err != nil || len(addrs) == 0 {
		return fmt.Errorf("a base URL whose host the server cannot resolve: %w", ErrBaseURLUnresolved)
	}
	for _, addr := range addrs {
		if !public(addr) && !fakeIP(addr) {
			return fmt.Errorf("a base URL whose host resolves to an address of the networks of the server: %w", ErrBaseURLRefused)
		}
	}
	return nil
}

// internal tells whether host, the host of a URL, names the server's own networks: localhost, a
// name under it, or an address written as numbers that is not a public one.
func internal(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return !public(addr)
	}
	// claude reads a host whose last label is a number, in decimal, octal or hex, as an IPv4
	// address (127.1, 2130706433, 0x7f000001), which no name of the DNS ends with: such a host is
	// taken for an address of the server's networks, whatever number it is.
	labels := strings.Split(host, ".")
	return number(labels[len(labels)-1])
}

// benchmarks is the range of the benchmarks of network devices (RFC 2544), which public refuses.
var benchmarks = netip.MustParsePrefix("198.18.0.0/15")

// fakeIP tells whether addr, an address a name resolved to, is one a proxy of fake IPs gives: the
// proxies of a machine that route its traffic by name (Clash, Surge, sing-box in their fake-IP
// mode) answer every name with an address of the range of benchmarks, and connect to the name
// itself once a connection reaches that address. A server behind one resolves the name of a
// gateway there, and reaches the gateway through it: such an answer passes. An address written in
// a base URL never does, nor an IPv6 address that carries it, which no such proxy answers.
func fakeIP(addr netip.Addr) bool {
	return addr.Is4() && benchmarks.Contains(addr)
}

// refused are the ranges of the addresses that public refuses beyond what netip tells: neither
// loopback, private, link-local, unspecified nor multicast, yet no address of an API on the
// internet.
var refused = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),     // this network (RFC 791)
	netip.MustParsePrefix("100.64.0.0/10"), // shared between the customers of an operator, behind its NAT (RFC 6598)
	netip.MustParsePrefix("192.0.0.0/24"),  // assignments of the IETF protocols (RFC 6890)
	benchmarks,
	netip.MustParsePrefix("240.0.0.0/4"),    // reserved, the limited broadcast included (RFC 1112, RFC 919)
	netip.MustParsePrefix("64:ff9b:1::/48"), // NAT64 local to a network, whose prefix may embed an IPv4 anywhere (RFC 8215)
	netip.MustParsePrefix("2001::/32"),      // Teredo, a tunnel to a host behind a NAT (RFC 4380)
	netip.MustParsePrefix("fec0::/10"),      // site-local, deprecated yet still routed by some networks (RFC 3879)
}

// The ranges of the IPv6 addresses that carry an IPv4 address, which a translator or a tunnel
// reaches: public checks the IPv4 address too.
var (
	// nat64 carries the IPv4 address in its last 32 bits (RFC 6052).
	nat64 = netip.MustParsePrefix("64:ff9b::/96")
	// compatible carries it in its last 32 bits, deprecated (RFC 4291).
	compatible = netip.MustParsePrefix("::/96")
	// translated carries it in its last 32 bits (RFC 2765).
	translated = netip.MustParsePrefix("::ffff:0:0:0/96")
	// sixToFour carries it in the 32 bits after its first 16 (RFC 3056).
	sixToFour = netip.MustParsePrefix("2002::/16")
)

// public tells whether addr may be the address of an API on the internet: neither loopback,
// private, link-local, unspecified nor multicast, in none of the ranges refused, nor in a zone of an
// interface; an IPv6 address that carries an IPv4 address, mapped, translated, compatible, of NAT64
// or of 6to4, is public only when that IPv4 address is.
func public(addr netip.Addr) bool {
	if addr.Zone() != "" {
		return false
	}
	addr = addr.Unmap()
	if v4, ok := embedded(addr); ok {
		return public(v4)
	}
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	for _, p := range refused {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}

// embedded returns the IPv4 address that addr, an IPv6 address, carries for a translator or a
// tunnel, and false for one that carries none.
func embedded(addr netip.Addr) (netip.Addr, bool) {
	if !addr.Is6() {
		return netip.Addr{}, false
	}
	b := addr.As16()
	switch {
	case nat64.Contains(addr), compatible.Contains(addr), translated.Contains(addr):
		return netip.AddrFrom4([4]byte(b[12:16])), true
	case sixToFour.Contains(addr):
		return netip.AddrFrom4([4]byte(b[2:6])), true
	}
	return netip.Addr{}, false
}

// number tells whether label is a number as a URL parser reads the parts of an IPv4 address: digits,
// or 0x and hex digits.
func number(label string) bool {
	digits := "0123456789"
	if rest, ok := strings.CutPrefix(label, "0x"); ok {
		label, digits = rest, "0123456789abcdef"
		if label == "" {
			return true
		}
	}
	return label != "" && strings.Trim(label, digits) == ""
}
