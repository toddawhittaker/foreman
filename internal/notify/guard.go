package notify

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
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

// refusedAddr reports whether a webhook may not connect to a.
func refusedAddr(a netip.Addr) bool {
	a = a.Unmap()
	return !a.IsValid() || a.IsLoopback() || a.IsUnspecified() ||
		a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsInterfaceLocalMulticast() ||
		(a.Is4() && a.As4()[0] == 0)
}

// refusedName reports whether a host is a name for this machine or a
// literal address a webhook may not reach, before any lookup.
func refusedName(host string) bool {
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

// saveLookupTimeout bounds the lookup made when a webhook is saved; a slow
// name server must not hold the page up for long.
const saveLookupTimeout = 2 * time.Second

// dialHeadStart is how long one address is given before the next is tried
// beside it, as net.Dialer does for dual-stack hosts.
const dialHeadStart = 300 * time.Millisecond

// guard checks each connection a webhook makes. The name is looked up
// here and only the addresses checked are dialled, and the dialer checks
// the address once more as it connects, so a name that answers differently
// at connect time (DNS rebinding) cannot pass.
type guard struct {
	lookup    Resolver
	dial      func(ctx context.Context, network, address string) (net.Conn, error)
	headStart time.Duration

	mu sync.Mutex
	// dockerHost and dockerPort are a tcp:// DOCKER_HOST; empty for a unix
	// socket, which a URL cannot name.
	dockerHost string
	dockerPort int
	// dockerLast is the last set of addresses dockerHost resolved to; nil
	// until it first resolves.
	dockerLast []netip.Addr
}

func newGuard() *guard {
	g := &guard{
		lookup: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
		headStart: dialHeadStart,
	}
	d := &net.Dialer{Timeout: 5 * time.Second, Control: g.control}
	g.dial = d.DialContext
	return g
}

// routeAddr is a as compared with another address: an IPv4-mapped address as
// IPv4, and without an IPv6 zone, which routing ignores for any address
// that is not link-local.
func routeAddr(a netip.Addr) netip.Addr { return a.Unmap().WithZone("") }

// setDocker reads a DOCKER_HOST value and looks its name up once, so the
// refusal holds from the start even if a later lookup fails. A value that
// is not tcp://host:port refuses nothing more: unix sockets cannot be
// reached by a URL.
func (g *guard) setDocker(dockerHost string) {
	host, port := parseDockerHost(dockerHost)
	g.mu.Lock()
	g.dockerHost, g.dockerPort, g.dockerLast = host, port, nil
	g.mu.Unlock()
	if host != "" {
		ctx, cancel := context.WithTimeout(context.Background(), saveLookupTimeout)
		defer cancel()
		g.dockerAddrs(ctx)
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
	return err1 == nil && err2 == nil && routeAddr(a) == routeAddr(b)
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

// checkURL refuses an address that names a refused host as written, or
// whose name stands for a refused address now. A lookup that fails or
// takes too long refuses nothing: each connection is checked again.
func (g *guard) checkURL(ctx context.Context, raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return ErrURLInvalid
	}
	host := u.Hostname()
	if refusedName(host) || g.namesDocker(u) {
		return ErrURLRefused
	}
	ctx, cancel := context.WithTimeout(ctx, saveLookupTimeout)
	defer cancel()
	addrs, err := g.addrs(ctx, host)
	if err != nil {
		return nil
	}
	if g.anyRefused(ctx, addrs, urlPort(u)) {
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

// dockerAddrs is what the Docker host stands for: the addresses its name
// looks up to now, or the last it had when this lookup fails. known is
// false while the name has never resolved; then the Docker port is refused
// on every address.
func (g *guard) dockerAddrs(ctx context.Context) (addrs []netip.Addr, known bool) {
	host, _ := g.docker()
	if host == "" {
		return nil, true
	}
	found, err := g.addrs(ctx, host)
	g.mu.Lock()
	defer g.mu.Unlock()
	if host != g.dockerHost {
		// RefuseDocker named another host meanwhile; keep nothing from this one.
		return g.dockerLast, g.dockerLast != nil
	}
	if err == nil && len(found) > 0 {
		g.dockerLast = make([]netip.Addr, len(found))
		for i, a := range found {
			g.dockerLast[i] = routeAddr(a)
		}
	}
	return g.dockerLast, g.dockerLast != nil
}

// anyRefused reports whether a webhook may not connect to one of addrs on
// port.
func (g *guard) anyRefused(ctx context.Context, addrs []netip.Addr, port int) bool {
	for _, a := range addrs {
		if refusedAddr(a) {
			return true
		}
	}
	host, dockerPort := g.docker()
	if host == "" || port != dockerPort {
		return false
	}
	docker, known := g.dockerAddrs(ctx)
	if !known {
		return true
	}
	for _, a := range addrs {
		for _, d := range docker {
			if d == routeAddr(a) {
				return true
			}
		}
	}
	return false
}

// control is the dialer's last check, on the address it is connecting to.
func (g *guard) control(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil || refusedAddr(ap.Addr()) {
		return ErrAddressRefused
	}
	return nil
}

// dialContext looks the host up, refuses the connection when any of its
// addresses is refused, and dials the checked addresses.
func (g *guard) dialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return nil, err
	}
	addrs, err := g.addrs(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 || g.anyRefused(ctx, addrs, int(port)) {
		return nil, ErrAddressRefused
	}
	aps := make([]netip.AddrPort, 0, len(addrs))
	for _, a := range interleave(addrs) {
		aps = append(aps, netip.AddrPortFrom(a.Unmap(), uint16(port)))
	}
	return g.race(ctx, network, aps)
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
// after a head start, and returns the first connection made. Every dial
// still waiting ends when race returns; ctx bounds them all.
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
	start()
	timer := time.NewTimer(g.headStart)
	defer timer.Stop()
	var first error
	for pending > 0 {
		select {
		case r := <-results:
			pending--
			if r.err == nil {
				// Close any connection a slower dial still makes.
				go func(n int) {
					for range n {
						if r := <-results; r.conn != nil {
							_ = r.conn.Close()
						}
					}
				}(pending)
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
			if next < len(aps) {
				start()
				timer.Reset(g.headStart)
			}
		}
	}
	return nil, first
}

// transport is an HTTP transport whose every connection goes through the
// guard. It uses no proxy from the environment: a proxy would connect to
// the target itself, out of the guard's sight.
func (g *guard) transport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.DialContext = g.dialContext
	return t
}
