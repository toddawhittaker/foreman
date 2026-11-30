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

// guard checks each connection a webhook makes. The name is looked up
// here and only the addresses checked are dialled, and the dialer checks
// the address once more as it connects, so a name that answers differently
// at connect time (DNS rebinding) cannot pass.
type guard struct {
	// dockerHost and dockerPort are a tcp:// DOCKER_HOST; empty for a unix
	// socket, which a URL cannot name.
	dockerHost string
	dockerPort int
	lookup     func(ctx context.Context, host string) ([]netip.Addr, error)
	dial       func(ctx context.Context, network, address string) (net.Conn, error)
}

func newGuard() *guard {
	g := &guard{lookup: func(ctx context.Context, host string) ([]netip.Addr, error) {
		return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	}}
	d := &net.Dialer{Timeout: 5 * time.Second, Control: g.control}
	g.dial = d.DialContext
	return g
}

// setDocker reads a DOCKER_HOST value. A value that is not tcp://host:port
// refuses nothing more: unix sockets cannot be reached by a URL.
func (g *guard) setDocker(dockerHost string) {
	g.dockerHost, g.dockerPort = "", 0
	u, err := url.Parse(dockerHost)
	if err != nil || !strings.EqualFold(u.Scheme, "tcp") || u.Hostname() == "" {
		return
	}
	// The Docker client posts to http://host[:port], so no port means 80.
	port := 80
	if p := u.Port(); p != "" {
		if port, err = strconv.Atoi(p); err != nil {
			return
		}
	}
	g.dockerHost, g.dockerPort = strings.ToLower(u.Hostname()), port
}

// namesDocker reports whether a webhook URL names the Docker host and port
// as written, so a save is refused before any lookup.
func (g *guard) namesDocker(u *url.URL) bool {
	if g.dockerHost == "" || urlPort(u) != g.dockerPort {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == g.dockerHost {
		return true
	}
	a, err1 := netip.ParseAddr(host)
	b, err2 := netip.ParseAddr(g.dockerHost)
	return err1 == nil && err2 == nil && a.Unmap() == b.Unmap()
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

// checkURL refuses an address that names a refused host as written.
func (g *guard) checkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return ErrURLInvalid
	}
	if refusedName(u.Hostname()) || g.namesDocker(u) {
		return ErrURLRefused
	}
	return nil
}

// dockerAddrs is what the Docker host's name stands for now. A failed
// lookup refuses nothing more; the other refusals still hold.
func (g *guard) dockerAddrs(ctx context.Context) []netip.Addr {
	if g.dockerHost == "" {
		return nil
	}
	if a, err := netip.ParseAddr(g.dockerHost); err == nil {
		return []netip.Addr{a.Unmap()}
	}
	addrs, err := g.lookup(ctx, g.dockerHost)
	if err != nil {
		return nil
	}
	for i := range addrs {
		addrs[i] = addrs[i].Unmap()
	}
	return addrs
}

// refused reports whether a webhook may not connect to ap. docker is the
// Docker host's addresses.
func (g *guard) refused(ap netip.AddrPort, docker []netip.Addr) bool {
	if refusedAddr(ap.Addr()) {
		return true
	}
	if int(ap.Port()) != g.dockerPort {
		return false
	}
	for _, d := range docker {
		if d == ap.Addr().Unmap() {
			return true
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
// addresses is refused, and dials the checked addresses in turn.
func (g *guard) dialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return nil, err
	}
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{a}
	} else if addrs, err = g.lookup(ctx, host); err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, ErrAddressRefused
	}
	docker := g.dockerAddrs(ctx)
	for _, a := range addrs {
		if g.refused(netip.AddrPortFrom(a.Unmap(), uint16(port)), docker) {
			return nil, ErrAddressRefused
		}
	}
	var last error
	for _, a := range addrs {
		conn, err := g.dial(ctx, network, netip.AddrPortFrom(a.Unmap(), uint16(port)).String())
		if err == nil {
			return conn, nil
		}
		last = err
	}
	return nil, last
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
