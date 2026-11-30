package notify

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// The addresses a webhook may not reach (SPEC 14.10): this machine
// (loopback, the unspecified address), link-local ones such as a cloud's
// metadata service at 169.254.169.254, and the Docker host or socket proxy
// Foreman controls containers through. An AI client can be steered by game
// chat (SPEC 14.12), and Docker acts on a bare POST, so a webhook there
// would let players restart or pause any container. Private RFC 1918 and
// ULA addresses stay allowed: home ntfy and Gotify servers live there.

// ErrAddressRefused is why a connection to a refused address fails. It
// never holds the address.
var ErrAddressRefused = errors.New("the target's address is this machine, a link-local address or Foreman's Docker connection, which webhooks may not reach")

// ErrDockerUnconfirmed is why a connection on the Docker host's port fails
// while the Docker host's own lookup fails or takes too long: it may have
// moved to the target's address. The failure may pass, so a delivery
// tries again. It never holds the address.
var ErrDockerUnconfirmed = errors.New("could not confirm the Docker host's address")

var (
	// nat64 is the well-known NAT64 prefix: through a NAT64 gateway an
	// address in it reaches the IPv4 address in its last four bytes.
	nat64 = netip.MustParsePrefix("64:ff9b::/96")
	// ipv4Compatible is the deprecated ::a.b.c.d form, which some stacks
	// still route to a.b.c.d, and nat64Local is the local-use NAT64 prefix
	// (RFC 8215), whose gateway may carry the IPv4 address at any of
	// several offsets. Both are refused outright.
	ipv4Compatible = netip.MustParsePrefix("::/96")
	nat64Local     = netip.MustParsePrefix("64:ff9b:1::/48")
)

// reached is the address a connection to a reaches, which every check and
// comparison uses: without an IPv6 zone, which routing ignores for any
// address that is not link-local and netip compares, an IPv4-mapped address
// as IPv4, and a NAT64 address as the IPv4 address it carries. It is the
// zero Addr, which refusedAddr refuses, for an address whose IPv4 address
// cannot be told.
func reached(a netip.Addr) netip.Addr {
	a = a.WithZone("").Unmap()
	switch {
	case ipv4Compatible.Contains(a), nat64Local.Contains(a):
		return netip.Addr{}
	case nat64.Contains(a):
		b := a.As16()
		return netip.AddrFrom4([4]byte(b[12:]))
	}
	return a
}

// refusedAddr reports whether a webhook may not connect to a.
func refusedAddr(a netip.Addr) bool {
	a = reached(a)
	return !a.IsValid() || a.IsLoopback() || a.IsUnspecified() ||
		a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsInterfaceLocalMulticast() ||
		(a.Is4() && a.As4()[0] == 0)
}

// refusedName reports whether a host is a name for this machine or a
// literal address a webhook may not reach, before any lookup. A name that
// is not ASCII is refused too: a connection looks up its ASCII (punycode)
// form, which the lookup made when it is saved would not, so the admin
// enters that form. The host is checked as typed: lowercasing turns some
// letters, such as the Kelvin sign, into ASCII ones.
func refusedName(host string) bool {
	for i := 0; i < len(host); i++ {
		if host[i] >= utf8.RuneSelf {
			return true
		}
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return refusedAddr(a)
	}
	return false
}

// Resolver looks a host name up, as net.Resolver.LookupNetIP does.
type Resolver func(ctx context.Context, host string) ([]netip.Addr, error)

// strictKey marks a lookup's context as the Docker host's, which must not
// answer for one address family when the other failed.
type strictKey struct{}

// netResolver is the guard's lookup: the system's, through dial when it is
// not nil. For the Docker host's name it is Go's resolver with strict
// errors, so when one address family answers and the other fails, the
// lookup fails, where a plain lookup would answer with the one family and
// leave out an address the Docker host may have just moved to.
func netResolver(dial func(ctx context.Context, network, address string) (net.Conn, error)) Resolver {
	plain := &net.Resolver{PreferGo: dial != nil, Dial: dial}
	strict := &net.Resolver{PreferGo: true, StrictErrors: true, Dial: dial}
	return func(ctx context.Context, host string) ([]netip.Addr, error) {
		if ctx.Value(strictKey{}) != nil {
			return strict.LookupNetIP(ctx, "ip", host)
		}
		return plain.LookupNetIP(ctx, "ip", host)
	}
}

// saveLookupTimeout bounds the lookup made when a webhook is saved; a slow
// name server must not hold the page up for long.
const saveLookupTimeout = 2 * time.Second

// dialHeadStart is how long one address is given before the next is tried
// beside it, as net.Dialer does for dual-stack hosts.
const dialHeadStart = 300 * time.Millisecond

// maxDialAddrs is how many of a name's addresses one attempt dials, so a
// name with many dead addresses cannot keep dialling.
const maxDialAddrs = 8

// dialDeadlineKey carries an attempt's deadline to its dials. net/http dials
// with a context that outlives the request, so without it a dial would
// start, or wait, after the attempt has ended.
type dialDeadlineKey struct{}

// withDialDeadline bounds every lookup and dial made for ctx's request by
// deadline.
func withDialDeadline(ctx context.Context, deadline time.Time) context.Context {
	return context.WithValue(ctx, dialDeadlineKey{}, deadline)
}

// guard checks each connection a webhook makes. The name is looked up
// here and only the addresses checked are dialled, and the dialer checks
// the address once more as it connects, so a name that answers differently
// at connect time (DNS rebinding) cannot pass.
type guard struct {
	// lookup looks up the names webhooks connect to and the Docker host's,
	// whose context strictKey marks.
	lookup    Resolver
	dial      func(ctx context.Context, network, address string) (net.Conn, error)
	headStart time.Duration

	mu sync.Mutex
	// dockerHost and dockerPort are a tcp:// DOCKER_HOST; empty for a unix
	// socket, which a URL cannot name.
	dockerHost string
	dockerPort int
	// dockerKnown is every address dockerHost has resolved to, as reached
	// gives it; empty until it first resolves. It only grows: an answer
	// that lacks an address, as when only the AAAA lookup fails, does not
	// mean the Docker host stopped listening there.
	dockerKnown []netip.Addr
	// dockerLookup holds a token while a lookup of dockerHost runs, so one
	// runs at a time.
	dockerLookup chan struct{}
}

func newGuard() *guard {
	g := &guard{
		lookup:       netResolver(nil),
		headStart:    dialHeadStart,
		dockerLookup: make(chan struct{}, 1),
	}
	d := &net.Dialer{Timeout: 5 * time.Second, Control: g.control}
	g.dial = d.DialContext
	return g
}

// setDocker reads a DOCKER_HOST value and looks its name up once, so the
// refusal holds from the start even if a later lookup fails. A value that
// is not tcp://host:port refuses nothing more: unix sockets cannot be
// reached by a URL.
func (g *guard) setDocker(dockerHost string) {
	host, port := parseDockerHost(dockerHost)
	g.mu.Lock()
	g.dockerHost, g.dockerPort, g.dockerKnown = host, port, nil
	g.mu.Unlock()
	if host != "" {
		g.lookUpDocker(context.Background())
	}
}

// parseDockerHost returns the host and port of a tcp:// DOCKER_HOST, or
// "" and 0.
func parseDockerHost(dockerHost string) (string, int) {
	u, err := url.Parse(dockerHost)
	if err != nil || !strings.EqualFold(u.Scheme, "tcp") || u.Hostname() == "" {
		return "", 0
	}
	// The Docker client posts to http://host[:port], so no port means 80.
	port := 80
	if p := u.Port(); p != "" {
		if port, err = strconv.Atoi(p); err != nil {
			return "", 0
		}
	}
	return strings.ToLower(u.Hostname()), port
}

// docker returns the Docker host and port.
func (g *guard) docker() (string, int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.dockerHost, g.dockerPort
}

// namesDocker reports whether a webhook URL names the Docker host and port
// as written, so a save is refused before any lookup.
func (g *guard) namesDocker(u *url.URL) bool {
	dockerHost, dockerPort := g.docker()
	if dockerHost == "" || urlPort(u) != dockerPort {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == dockerHost {
		return true
	}
	a, err1 := netip.ParseAddr(host)
	b, err2 := netip.ParseAddr(dockerHost)
	return err1 == nil && err2 == nil && reached(a) == reached(b)
}

// urlPort is the port a URL connects to.
func urlPort(u *url.URL) int {
	if p, err := strconv.Atoi(u.Port()); err == nil {
		return p
	}
	if strings.EqualFold(u.Scheme, "https") {
		return 443
	}
	return 80
}

// checkWritten refuses an address that names a refused host as written,
// without any lookup.
func (g *guard) checkWritten(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return ErrURLInvalid
	}
	if refusedName(u.Hostname()) || g.namesDocker(u) {
		return ErrURLRefused
	}
	return nil
}

// checkURL refuses an address that names a refused host as written, or
// whose name stands for a refused address now. A lookup that fails or
// takes too long refuses nothing: each connection is checked again. A
// Docker host whose own lookup fails refuses the save, as a connection is.
func (g *guard) checkURL(ctx context.Context, raw string) error {
	if err := g.checkWritten(raw); err != nil {
		return err
	}
	u, _ := url.Parse(raw)
	host := u.Hostname()
	ctx, cancel := context.WithTimeout(ctx, saveLookupTimeout)
	defer cancel()
	found, err := g.addrs(ctx, host)
	if err != nil {
		return nil
	}
	if g.refusal(ctx, found, urlPort(u)) != nil {
		return ErrURLRefused
	}
	return nil
}

// addrs is a literal address, or what a name looks up to.
func (g *guard) addrs(ctx context.Context, host string) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a}, nil
	}
	return g.lookup(ctx, host)
}

// lookUpDocker looks the Docker host's name up, within ctx and
// saveLookupTimeout, and adds what it answers to the known addresses.
// Lookups run one at a time. It reports whether the name server answered
// in time: a name that does not exist is an answer and adds nothing, while
// a timeout or a failed server is not, nor is an answer for one address
// family when the other failed.
func (g *guard) lookUpDocker(ctx context.Context) bool {
	select {
	case g.dockerLookup <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	defer func() { <-g.dockerLookup }()
	host, _ := g.docker()
	ctx, cancel := context.WithTimeout(ctx, saveLookupTimeout)
	defer cancel()
	found, err := g.addrs(context.WithValue(ctx, strictKey{}, true), host)
	if err != nil {
		var dnsErr *net.DNSError
		return ctx.Err() == nil && errors.As(err, &dnsErr) && dnsErr.IsNotFound
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if host != g.dockerHost {
		// setDocker named another host meanwhile; keep nothing from this one.
		return true
	}
	for _, a := range found {
		if a = reached(a); a.IsValid() && !slices.Contains(g.dockerKnown, a) {
			g.dockerKnown = append(g.dockerKnown, a)
		}
	}
	return true
}

// onDockerPort reports whether port is the Docker host's.
func (g *guard) onDockerPort(port int) bool {
	host, dockerPort := g.docker()
	return host != "" && port == dockerPort
}

// dockerRefuses reports whether a connection to a on port reaches the
// Docker host as far as is known now: port is its port, and a is one of
// its addresses or none is known yet. It looks nothing up.
func (g *guard) dockerRefuses(a netip.Addr, port int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.dockerHost == "" || port != g.dockerPort {
		return false
	}
	return len(g.dockerKnown) == 0 || slices.Contains(g.dockerKnown, reached(a))
}

// refusal is why a webhook may not connect to one of addrs on port, or
// nil. On the Docker port the Docker host is looked up again first, so a
// socket proxy that has just moved is refused at its new address; when
// that lookup does not answer within ctx, the connection is refused with
// ErrDockerUnconfirmed.
func (g *guard) refusal(ctx context.Context, addrs []netip.Addr, port int) error {
	for _, a := range addrs {
		if refusedAddr(a) {
			return ErrAddressRefused
		}
	}
	if !g.onDockerPort(port) {
		return nil
	}
	if !g.lookUpDocker(ctx) {
		return ErrDockerUnconfirmed
	}
	for _, a := range addrs {
		if g.dockerRefuses(a, port) {
			return ErrAddressRefused
		}
	}
	return nil
}

// control is the dialer's last check, on the address it is connecting to.
func (g *guard) control(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil || refusedAddr(ap.Addr()) || g.dockerRefuses(ap.Addr(), int(ap.Port())) {
		return ErrAddressRefused
	}
	return nil
}

// dialContext looks the host up, refuses the connection when any of its
// addresses is refused, and dials the first maxDialAddrs checked addresses,
// all within the attempt's deadline. That deadline is set on the
// connection too, so it bounds the TLS handshake, which net/http times on
// its own clock, and every read; the transport keeps no idle connection,
// so the deadline never reaches a later attempt.
func (g *guard) dialContext(ctx context.Context, network, address string) (net.Conn, error) {
	deadline, bounded := ctx.Value(dialDeadlineKey{}).(time.Time)
	if bounded {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return nil, err
	}
	found, err := g.addrs(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, ErrAddressRefused
	}
	if err := g.refusal(ctx, found, int(port)); err != nil {
		return nil, err
	}
	ordered := interleave(found)
	aps := make([]netip.AddrPort, 0, min(len(ordered), maxDialAddrs))
	for _, a := range ordered[:min(len(ordered), maxDialAddrs)] {
		aps = append(aps, netip.AddrPortFrom(a.Unmap(), uint16(port)))
	}
	conn, err := g.race(ctx, network, aps)
	if err == nil && bounded {
		if err = conn.SetDeadline(deadline); err != nil {
			_ = conn.Close()
			return nil, err
		}
	}
	return conn, err
}

// interleave orders addresses so the two families alternate, the family of
// the first address first, so one family that does not answer delays the
// other by one head start only.
func interleave(addrs []netip.Addr) []netip.Addr {
	var same, other []netip.Addr
	first := addrs[0].Unmap().Is4()
	for _, a := range addrs {
		if a.Unmap().Is4() == first {
			same = append(same, a)
		} else {
			other = append(other, a)
		}
	}
	out := make([]netip.Addr, 0, len(addrs))
	for i := 0; i < len(same) || i < len(other); i++ {
		if i < len(same) {
			out = append(out, same[i])
		}
		if i < len(other) {
			out = append(out, other[i])
		}
	}
	return out
}

// race dials aps in order, starting the next one when the last fails or
// after a head start, and returns the first connection made. No dial
// starts once ctx ends, and every dial still waiting ends when race
// returns; a connection one of them still makes is closed.
func (g *guard) race(ctx context.Context, network string, aps []netip.AddrPort) (net.Conn, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
	}
	results := make(chan result, len(aps))
	next, pending := 0, 0
	start := func() {
		ap := aps[next]
		next++
		pending++
		go func() {
			conn, err := g.dial(ctx, network, ap.String())
			results <- result{conn, err}
		}()
	}
	closeLate := func() {
		go func(n int) {
			for range n {
				if r := <-results; r.conn != nil {
					_ = r.conn.Close()
				}
			}
		}(pending)
	}
	start()
	timer := time.NewTimer(g.headStart)
	defer timer.Stop()
	var first error
	for pending > 0 {
		select {
		case r := <-results:
			pending--
			if r.err == nil {
				closeLate()
				return r.conn, nil
			}
			if first == nil {
				first = r.err
			}
			if next < len(aps) && ctx.Err() == nil {
				start()
				timer.Reset(g.headStart)
			}
		case <-timer.C:
			if next < len(aps) && ctx.Err() == nil {
				start()
				timer.Reset(g.headStart)
			}
		case <-ctx.Done():
			closeLate()
			return nil, ctx.Err()
		}
	}
	return nil, first
}

// transport is an HTTP transport whose every connection goes through the
// guard and serves one attempt. It uses no proxy from the environment: a
// proxy would connect to the target itself, out of the guard's sight.
func (g *guard) transport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.DisableKeepAlives = true
	t.DialContext = g.dialContext
	return t
}
