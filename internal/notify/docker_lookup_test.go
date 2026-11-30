package notify

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDNS is a name server reached through a resolver's Dial: it answers
// one name, with the A and AAAA records given, and a family whose answer
// is failing gets SERVFAIL. Any other name does not exist.
type fakeDNS struct {
	name string // as asked, with the trailing dot

	mu       sync.Mutex
	a, aaaa  []netip.Addr
	failAAAA bool
}

func (f *fakeDNS) set(a, aaaa []string, failAAAA bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.a, f.aaaa, f.failAAAA = nil, nil, failAAAA
	for _, s := range a {
		f.a = append(f.a, netip.MustParseAddr(s))
	}
	for _, s := range aaaa {
		f.aaaa = append(f.aaaa, netip.MustParseAddr(s))
	}
}

// dial gives the resolver one end of a pipe and serves the other. A pipe
// is not a PacketConn, so the resolver frames each message as over TCP.
func (f *fakeDNS) dial(context.Context, string, string) (net.Conn, error) {
	client, srv := net.Pipe()
	go func() {
		defer func() { _ = srv.Close() }()
		for {
			var size [2]byte
			if _, err := io.ReadFull(srv, size[:]); err != nil {
				return
			}
			q := make([]byte, binary.BigEndian.Uint16(size[:]))
			if _, err := io.ReadFull(srv, q); err != nil {
				return
			}
			out := f.answer(q)
			if out == nil {
				return
			}
			framed := binary.BigEndian.AppendUint16(nil, uint16(len(out))) //nolint:gosec // a reply of a few records
			if _, err := srv.Write(append(framed, out...)); err != nil {
				return
			}
		}
	}()
	return client, nil
}

// answer builds the reply to one query, or nil for a query it cannot read.
func (f *fakeDNS) answer(q []byte) []byte {
	if len(q) < 12 {
		return nil
	}
	// The question's name, as labels, then its type and class.
	i := 12
	var labels []string
	for i < len(q) && q[i] != 0 {
		n := int(q[i])
		if i+1+n > len(q) {
			return nil
		}
		labels = append(labels, string(q[i+1:i+1+n]))
		i += 1 + n
	}
	i++
	if i+4 > len(q) {
		return nil
	}
	question := q[12 : i+4]
	qtype := binary.BigEndian.Uint16(q[i:])
	name := strings.ToLower(strings.Join(labels, ".")) + "."

	f.mu.Lock()
	var addrs []netip.Addr
	rcode := uint16(0)
	switch {
	case name != f.name:
		rcode = 3 // NXDOMAIN
	case qtype == 1:
		addrs = f.a
	case qtype == 28 && f.failAAAA:
		rcode = 2 // SERVFAIL
	case qtype == 28:
		addrs = f.aaaa
	}
	f.mu.Unlock()

	out := make([]byte, 12, 512)
	copy(out, q[:2])                                  // the query's ID
	binary.BigEndian.PutUint16(out[2:], 0x8180|rcode) // a reply, recursion asked and available
	binary.BigEndian.PutUint16(out[4:], 1)
	binary.BigEndian.PutUint16(out[6:], uint16(len(addrs))) //nolint:gosec // a few test addresses
	out = append(out, question...)
	for _, a := range addrs {
		out = append(out, 0xc0, 12) // the question's name
		out = binary.BigEndian.AppendUint16(out, qtype)
		out = binary.BigEndian.AppendUint16(out, 1)
		out = binary.BigEndian.AppendUint32(out, 60)
		b := a.AsSlice()
		out = binary.BigEndian.AppendUint16(out, uint16(len(b))) //nolint:gosec // 4 or 16 bytes
		out = append(out, b...)
	}
	return out
}

// SPEC 14.10: when the Docker host's AAAA lookup fails while its A lookup
// answers, the lookup has not confirmed where the Docker host is, so the
// Docker port is refused: a dual-stack proxy may have moved its IPv6
// address meanwhile. The guard's own resolver is used, on a fake name
// server.
func TestDockerLookupFailsOnAPartialAnswer(t *testing.T) {
	ctx := context.Background()
	dns := &fakeDNS{name: "docker-proxy.test."}
	dns.set([]string{"172.18.0.5"}, []string{"fd00::5"}, false)

	// A plain resolver takes the partial answer as a success; this is what
	// the guard must not do.
	loose := &net.Resolver{PreferGo: true, Dial: dns.dial}
	dns.set([]string{"172.18.0.5"}, nil, true)
	if got, err := loose.LookupNetIP(ctx, "ip", "docker-proxy.test."); err != nil || len(got) != 1 {
		t.Fatalf("the fake name server does not give a partial answer: %v, %v", got, err)
	}

	// The guard's resolver, on the fake name server; hook.lan is the target.
	g := newGuard()
	f := &fakeNet{}
	f.install(g)
	lookup := netResolver(dns.dial)
	g.lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
		if host == "hook.lan" {
			return []netip.Addr{netip.MustParseAddr("fd00::6")}, nil
		}
		return lookup(ctx, host)
	}
	dns.set([]string{"172.18.0.5"}, []string{"fd00::5"}, false)
	g.setDocker("tcp://docker-proxy.test.:2375")
	// The proxy keeps its IPv4 address and moves to fd00::6 while the AAAA
	// lookup fails.
	dns.set([]string{"172.18.0.5"}, nil, true)
	if _, err := g.dialContext(ctx, "tcp", "hook.lan:2375"); !errors.Is(err, ErrDockerUnconfirmed) {
		t.Errorf("connect during a failed AAAA lookup: %v, want ErrDockerUnconfirmed", err)
	}
	if len(f.dialed) != 0 {
		t.Errorf("dialled %v", f.dialed)
	}
	// Once both families answer, the new address is known and refused.
	dns.set([]string{"172.18.0.5"}, []string{"fd00::6"}, false)
	if _, err := g.dialContext(ctx, "tcp", "hook.lan:2375"); !errors.Is(err, ErrAddressRefused) {
		t.Errorf("connect once the lookup answers: %v, want ErrAddressRefused", err)
	}
}

// SPEC 14.10: a Docker host that resolved once and then answers that its
// name does not exist keeps its known address refused, at the lookup and
// at the socket.
func TestDockerRefusalSurvivesNXDOMAIN(t *testing.T) {
	ctx := context.Background()
	g := newGuard()
	f := &fakeNet{names: map[string][]string{"docker-proxy": {"172.18.0.5"}, "hook.lan": {"172.18.0.5"}}}
	f.install(g)
	g.setDocker("tcp://docker-proxy:2375")
	delete(f.names, "docker-proxy")
	if !g.lookUpDocker(ctx) {
		t.Fatal("NXDOMAIN is an answer, not a failed lookup")
	}
	for _, addr := range []string{"172.18.0.5:2375", "hook.lan:2375"} {
		if _, err := g.dialContext(ctx, "tcp", addr); !errors.Is(err, ErrAddressRefused) {
			t.Errorf("connect %s: %v, want ErrAddressRefused", addr, err)
		}
	}
	if err := g.control("tcp4", "172.18.0.5:2375", nil); !errors.Is(err, ErrAddressRefused) {
		t.Errorf("socket check: %v, want ErrAddressRefused", err)
	}
	if len(f.dialed) != 0 {
		t.Errorf("dialled %v", f.dialed)
	}
}

// SPEC 8.12, 14.10: a delivery on the Docker port while the Docker host's
// lookup fails is retried, since the failure may pass, and is logged as an
// unconfirmed Docker host, not as an address webhooks may not reach.
func TestUnconfirmedDockerHostIsRetried(t *testing.T) {
	n, st, logs := newTest(t, testKey)
	f := &fakeNet{names: map[string][]string{"docker-proxy": {"172.18.0.5"}, "hook.lan": {"172.18.0.9"}}}
	f.install(n.guard)
	n.RefuseDocker("tcp://docker-proxy:2375")
	// The Docker host resolved at start; now its name server fails.
	n.guard.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "hook.lan" {
			return []netip.Addr{netip.MustParseAddr("172.18.0.9")}, nil
		}
		return nil, &net.DNSError{Err: "server misbehaving", Name: host, IsTemporary: true}
	}
	n.transport = n.guard.transport()
	addRaw(t, n, st, Generic, "http://hook.lan:2375/hook/"+token, "en")
	run(t, n)
	n.Emit(Message{Event: Start, World: world})
	waitFor(t, "three attempts", func() bool { return strings.Count(logs.String(), "webhook delivery failed") == 3 })
	time.Sleep(50 * time.Millisecond)
	out := logs.String()
	if strings.Count(out, "will_retry=true") != 2 || !strings.Contains(out, "could not confirm the Docker host") {
		t.Errorf("not retried as an unconfirmed Docker host:\n%s", out)
	}
	if strings.Contains(out, "may not reach") || strings.Contains(out, "172.18.0") || strings.Contains(out, token) {
		t.Errorf("the log calls the address refused or names it:\n%s", out)
	}
	if len(f.dialed) != 0 {
		t.Errorf("dialled %v", f.dialed)
	}
}
