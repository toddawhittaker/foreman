package notify

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/secret"
)

// fakeNet is a guard's name lookup and dialer: names map to the addresses
// given, and a dial records the address and connects nowhere.
type fakeNet struct {
	mu     sync.Mutex
	names  map[string][]string
	dialed []string
}

var errNoConnect = errors.New("the fake network connects nowhere")

func (f *fakeNet) install(g *guard) {
	g.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		var out []netip.Addr
		for _, s := range f.names[host] {
			out = append(out, netip.MustParseAddr(s))
		}
		if out == nil {
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
		return out, nil
	}
	g.dial = func(_ context.Context, _, address string) (net.Conn, error) {
		f.mu.Lock()
		f.dialed = append(f.dialed, address)
		f.mu.Unlock()
		return nil, errNoConnect
	}
}

// SPEC 14.10: each refused kind of address, and the private ones that stay
// allowed, as the connection sees them.
func TestRefusedAddr(t *testing.T) {
	for _, c := range []struct {
		addr    string
		refused bool
	}{
		{"127.0.0.1", true},
		{"127.8.9.10", true},
		{"::1", true},
		{"::ffff:127.0.0.1", true},
		{"169.254.169.254", true},
		{"169.254.1.1", true},
		{"fe80::1", true},
		{"0.0.0.0", true},
		{"0.1.2.3", true},
		{"::", true},
		{"10.0.0.5", false},
		{"172.16.4.4", false},
		{"192.168.1.20", false},
		{"fd00::1", false},
		{"100.64.0.1", false},
		{"203.0.113.9", false},
		{"2001:db8::1", false},
	} {
		if got := refusedAddr(netip.MustParseAddr(c.addr)); got != c.refused {
			t.Errorf("%s: refused %v, want %v", c.addr, got, c.refused)
		}
	}
}

// SPEC 14.10: an address naming this machine, a link-local address or the
// Docker connection is refused when it is saved, with its own reason.
func TestAddRefusesUnreachableAddresses(t *testing.T) {
	n, _, _ := newTest(t, testKey)
	n.RefuseDocker("tcp://Docker-Proxy:2375")
	ctx := context.Background()
	for _, raw := range []string{
		"http://127.0.0.1:8080/hook",
		"http://127.1.2.3/hook",
		"http://localhost:8080/hook",
		"http://LOCALHOST./hook",
		"http://grafana.localhost/hook",
		"http://[::1]:8080/hook",
		"http://[::ffff:127.0.0.1]/hook",
		"http://169.254.169.254/latest/meta-data",
		"http://[fe80::1%25eth0]/hook",
		"http://0.0.0.0:8080/hook",
		"http://[::]/hook",
		"http://docker-proxy:2375/containers/abc/restart",
		"http://DOCKER-PROXY:2375/containers/abc/restart",
	} {
		_, err := n.Add(ctx, Setup{Preset: Generic, URL: secret.New(raw), Events: allEvents(), Lang: "en"}, "todd")
		if !errors.Is(err, ErrURLRefused) {
			t.Errorf("%s: %v, want ErrURLRefused", raw, err)
		}
		if err != nil && strings.Contains(err.Error(), raw) {
			t.Errorf("%s: the error holds the address", raw)
		}
	}
	if list, _ := n.List(ctx); len(list) != 0 {
		t.Errorf("a refused address was stored: %+v", list)
	}
	// Private addresses, and the proxy's host on another port, are allowed.
	for _, raw := range []string{
		"http://192.168.1.20:8080/alerts",
		"http://10.0.0.5/hook",
		"http://[fd00::5]:8080/hook",
		"http://ntfy.lan/alerts",
		"http://docker-proxy:8080/hook",
	} {
		if _, err := n.Add(ctx, Setup{Preset: Generic, URL: secret.New(raw), Events: allEvents(), Lang: "en"}, "todd"); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

// SPEC 14.10: a DOCKER_HOST given as an address is refused when a webhook
// names that address; a unix socket adds no refusal.
func TestRefuseDockerByAddress(t *testing.T) {
	n, _, _ := newTest(t, testKey)
	ctx := context.Background()
	n.RefuseDocker("tcp://192.168.1.10:2375")
	if _, err := n.Add(ctx, Setup{Preset: Generic, URL: secret.New("http://192.168.1.10:2375/x"), Events: allEvents(), Lang: "en"}, "todd"); !errors.Is(err, ErrURLRefused) {
		t.Errorf("the Docker address: %v", err)
	}
	if _, err := n.Add(ctx, Setup{Preset: Generic, URL: secret.New("http://192.168.1.10:8080/x"), Events: allEvents(), Lang: "en"}, "todd"); err != nil {
		t.Errorf("another port on the Docker host: %v", err)
	}
	n.RefuseDocker("tcp://docker")
	if _, err := n.Add(ctx, Setup{Preset: Generic, URL: secret.New("http://docker/x"), Events: allEvents(), Lang: "en"}, "todd"); !errors.Is(err, ErrURLRefused) {
		t.Errorf("no port means 80: %v", err)
	}
	n.RefuseDocker("unix:///var/run/docker.sock")
	if _, err := n.Add(ctx, Setup{Preset: Generic, URL: secret.New("http://docker/x"), Events: allEvents(), Lang: "en"}, "todd"); err != nil {
		t.Errorf("a unix socket refuses nothing more: %v", err)
	}
}

// SPEC 14.10: the check is made again when connecting, on the addresses the
// name has then, so a name that passed when saved and later answers with a
// refused address (DNS rebinding) connects nowhere.
func TestGuardRefusesAtConnectTime(t *testing.T) {
	g := newGuard()
	f := &fakeNet{names: map[string][]string{
		"rebind.example":  {"127.0.0.1"},
		"mixed.example":   {"203.0.113.9", "169.254.169.254"},
		"metadata.ex":     {"169.254.169.254"},
		"docker-proxy":    {"172.18.0.5"},
		"proxy-alias.ex":  {"172.18.0.5"},
		"ntfy.lan":        {"192.168.1.20"},
		"ula.lan":         {"fd00::5"},
		"mapped.example":  {"::ffff:127.0.0.1"},
		"unspec.example":  {"0.0.0.0"},
		"linklocal6.ex":   {"fe80::1"},
		"public.example":  {"203.0.113.9"},
		"loopback6.ex":    {"::1"},
		"nowhere.example": nil,
	}}
	f.install(g)
	g.setDocker("tcp://docker-proxy:2375")
	ctx := context.Background()
	for _, addr := range []string{
		"rebind.example:443", "mixed.example:443", "metadata.ex:80", "proxy-alias.ex:2375", "docker-proxy:2375",
		"172.18.0.5:2375", "mapped.example:80", "unspec.example:80", "linklocal6.ex:80", "loopback6.ex:80", "127.0.0.1:80",
	} {
		if _, err := g.dialContext(ctx, "tcp", addr); !errors.Is(err, ErrAddressRefused) {
			t.Errorf("%s: %v, want ErrAddressRefused", addr, err)
		}
	}
	if len(f.dialed) != 0 {
		t.Fatalf("a refused address was dialled: %v", f.dialed)
	}
	for addr, want := range map[string]string{
		"ntfy.lan:8080":       "192.168.1.20:8080",
		"ula.lan:8080":        "[fd00::5]:8080",
		"public.example:443":  "203.0.113.9:443",
		"proxy-alias.ex:8080": "172.18.0.5:8080",
		"10.0.0.5:80":         "10.0.0.5:80",
	} {
		f.dialed = nil
		if _, err := g.dialContext(ctx, "tcp", addr); !errors.Is(err, errNoConnect) {
			t.Errorf("%s: %v, want a dial", addr, err)
		}
		if len(f.dialed) != 1 || f.dialed[0] != want {
			t.Errorf("%s dialled %v, want %s", addr, f.dialed, want)
		}
	}
	// The dialer itself refuses a refused address, whatever handed it over.
	if err := g.control("tcp4", "127.0.0.1:80", nil); !errors.Is(err, ErrAddressRefused) {
		t.Errorf("control on loopback: %v", err)
	}
	if err := g.control("tcp4", "192.168.1.20:80", nil); err != nil {
		t.Errorf("control on a private address: %v", err)
	}
}

// SPEC 14.10, 8.12: a delivery to a name that now stands for this machine
// reaches nothing, is logged without the address and is not retried.
func TestDeliveryRefusesRebindToLoopback(t *testing.T) {
	n, st, logs := newTest(t, testKey)
	var h hits
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.record(r)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	// The real guard and dialer, with a lookup that answers loopback.
	g := newGuard()
	g.lookup = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	n.guard, n.transport = g, g.transport()
	addRaw(t, n, st, Generic, "http://hooks.example.org:"+port+"/hook/"+token, "en")
	run(t, n)
	n.Emit(Message{Event: Start, World: world})
	waitFor(t, "the failure log line", func() bool { return strings.Contains(logs.String(), "webhook delivery failed") })
	if h.n.Load() != 0 {
		t.Errorf("the loopback server was reached %d times", h.n.Load())
	}
	out := logs.String()
	if !strings.Contains(out, "may not reach") || !strings.Contains(out, "will_retry=false") || strings.Count(out, "webhook delivery failed") != 1 {
		t.Errorf("log: %s", out)
	}
	if strings.Contains(out, token) {
		t.Error("the log holds the address")
	}
}

// SPEC 14.10: an IPv6 zone id is not part of an address as the kernel
// routes to it, so a zoned form of the Docker address is refused when it is
// saved and when a connection is made.
func TestDockerRefusalIgnoresZone(t *testing.T) {
	n, _, _ := newTest(t, testKey)
	n.RefuseDocker("tcp://[fd00::5]:2375")
	ctx := context.Background()
	for _, raw := range []string{"http://[fd00::5%251]:2375/containers/x/restart", "http://[fd00::5%25eth0]:2375/x"} {
		if _, err := n.Add(ctx, Setup{Preset: Generic, URL: secret.New(raw), Events: allEvents(), Lang: "en"}, "todd"); !errors.Is(err, ErrURLRefused) {
			t.Errorf("save %s: %v, want ErrURLRefused", raw, err)
		}
	}
	g := newGuard()
	f := &fakeNet{names: map[string][]string{"proxy.lan": {"fd00::5"}, "zoned.ex": {"fd00::5%1"}}}
	f.install(g)
	g.setDocker("tcp://proxy.lan:2375")
	for _, addr := range []string{"[fd00::5%1]:2375", "zoned.ex:2375"} {
		if _, err := g.dialContext(ctx, "tcp", addr); !errors.Is(err, ErrAddressRefused) {
			t.Errorf("connect %s: %v, want ErrAddressRefused", addr, err)
		}
	}
	if len(f.dialed) != 0 {
		t.Errorf("a zoned Docker address was dialled: %v", f.dialed)
	}
}

// SPEC 14.10: a failed lookup of the Docker host's name does not turn its
// refusal off. The last addresses it had stay refused, and before it has
// ever resolved, any connection on the Docker port is refused.
func TestDockerRefusalSurvivesFailedLookup(t *testing.T) {
	ctx := context.Background()
	g := newGuard()
	f := &fakeNet{names: map[string][]string{"docker-proxy": {"172.18.0.5"}}}
	f.install(g)
	g.setDocker("tcp://docker-proxy:2375")
	// The name answered at start; now it does not.
	f.names["docker-proxy"] = nil
	if _, err := g.dialContext(ctx, "tcp", "172.18.0.5:2375"); !errors.Is(err, ErrAddressRefused) {
		t.Errorf("after a failed lookup: %v, want ErrAddressRefused", err)
	}
	if _, err := g.dialContext(ctx, "tcp", "172.18.0.9:2375"); !errors.Is(err, errNoConnect) {
		t.Errorf("another address on the Docker port, once the name has resolved: %v, want a dial", err)
	}

	g = newGuard()
	f = &fakeNet{names: map[string][]string{}}
	f.install(g)
	g.setDocker("tcp://docker-proxy:2375")
	if _, err := g.dialContext(ctx, "tcp", "172.18.0.5:2375"); !errors.Is(err, ErrAddressRefused) {
		t.Errorf("the name never resolved: %v, want ErrAddressRefused", err)
	}
	if _, err := g.dialContext(ctx, "tcp", "203.0.113.9:443"); !errors.Is(err, errNoConnect) {
		t.Errorf("another port while the name never resolved: %v, want a dial", err)
	}
	if len(f.dialed) != 1 || f.dialed[0] != "203.0.113.9:443" {
		t.Errorf("dialled %v", f.dialed)
	}
}

// SPEC 8.11, 14.10: a name that already stands for a refused address is
// refused when it is saved. A lookup that fails does not refuse it: the
// connection is still checked.
func TestSaveLooksTheNameUp(t *testing.T) {
	n, _, _ := newTest(t, testKey)
	f := &fakeNet{names: map[string][]string{
		"rebind.example": {"203.0.113.9", "127.0.0.1"},
		"metadata.ex":    {"169.254.169.254"},
		"proxy-alias.ex": {"172.18.0.5"},
		"docker-proxy":   {"172.18.0.5"},
		"ntfy.lan":       {"192.168.1.20"},
	}}
	f.install(n.guard)
	n.RefuseDocker("tcp://docker-proxy:2375")
	ctx := context.Background()
	for _, raw := range []string{"https://rebind.example/hook", "http://metadata.ex/latest", "http://proxy-alias.ex:2375/containers/x/restart"} {
		if _, err := n.Add(ctx, Setup{Preset: Generic, URL: secret.New(raw), Events: allEvents(), Lang: "en"}, "todd"); !errors.Is(err, ErrURLRefused) {
			t.Errorf("%s: %v, want ErrURLRefused", raw, err)
		}
		if err := n.CheckTarget(ctx, raw); !errors.Is(err, ErrURLRefused) {
			t.Errorf("CheckTarget %s: %v, want ErrURLRefused", raw, err)
		}
	}
	for _, raw := range []string{"http://ntfy.lan/alerts", "http://proxy-alias.ex:8080/hook", "https://unknown.example/hook"} {
		if _, err := n.Add(ctx, Setup{Preset: Generic, URL: secret.New(raw), Events: allEvents(), Lang: "en"}, "todd"); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

// SPEC 8.12: an address that never answers does not use up the attempt's
// time: the next one, of the other family first, is tried after a short
// head start, and the dial left waiting ends with the attempt.
func TestDialDoesNotWaitOnADeadAddress(t *testing.T) {
	g := newGuard()
	g.lookup = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("2001:db8::2"), netip.MustParseAddr("203.0.113.9")}, nil
	}
	var mu sync.Mutex
	var dialed []string
	blackHoleDone := make(chan struct{})
	g.dial = func(ctx context.Context, _, address string) (net.Conn, error) {
		mu.Lock()
		dialed = append(dialed, address)
		mu.Unlock()
		if address == "[2001:db8::1]:443" {
			<-ctx.Done()
			close(blackHoleDone)
			return nil, ctx.Err()
		}
		if address == "203.0.113.9:443" {
			c, _ := net.Pipe()
			return c, nil
		}
		return nil, errNoConnect
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	conn, err := g.dialContext(ctx, "tcp", "dual.example:443")
	if err != nil {
		t.Fatalf("dial: %v after %v; dialled %v", err, time.Since(start), dialed)
	}
	_ = conn.Close()
	if d := time.Since(start); d > time.Second {
		t.Errorf("the dial took %v", d)
	}
	select {
	case <-blackHoleDone:
	case <-time.After(time.Second):
		t.Error("the dial to the dead address did not end with the attempt")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(dialed) < 2 || dialed[1] != "203.0.113.9:443" {
		t.Errorf("dialled %v, want the IPv4 address second", dialed)
	}
}

// SPEC 14.10: an IPv6 zone, the IPv4-mapped form and the NAT64 prefix
// 64:ff9b::/96 reach the address they carry, so each is checked as that
// address. The deprecated IPv4-compatible form (::/96) and the local-use
// NAT64 prefix 64:ff9b:1::/48 are refused outright; 6to4 and Teredo
// addresses need a tunnel client on the host and stay allowed.
func TestRefusedAddrNormalises(t *testing.T) {
	for _, c := range []struct {
		addr    string
		refused bool
	}{
		{"::%eth0", true},
		{"::1%x", true},
		{"fe80::1%x", true},
		{"::ffff:127.0.0.1%x", true},
		{"64:ff9b::7f00:1", true},
		{"64:ff9b::a9fe:a9fe", true},
		{"64:ff9b::", true},
		{"::7f00:1", true},
		{"::a9fe:a9fe", true},
		{"::cb00:7109", true},
		{"64:ff9b:1::cb00:7109", true},
		{"64:ff9b:1::1", true},
		{"64:ff9b:1:ffff::1", true},
		{"2002:cb00:7109::1", false},
		{"2001:0:4136:e378:8000:63bf:3fff:fdd2", false},
		{"2001:db8::1%eth0", false},
		{"fd00::5%1", false},
		{"64:ff9b::cb00:7109", false},
		{"64:ff9b::ac12:5", false},
	} {
		if got := refusedAddr(netip.MustParseAddr(c.addr)); got != c.refused {
			t.Errorf("%s: refused %v, want %v", c.addr, got, c.refused)
		}
	}
	n, _, _ := newTest(t, testKey)
	ctx := context.Background()
	for _, raw := range []string{"http://[::%25eth0]/hook", "http://[::1%25x]/hook", "http://[64:ff9b::7f00:1]/hook", "http://[64:ff9b::a9fe:a9fe]/latest",
		"http://[::7f00:1]/hook", "http://[64:ff9b:1::cb00:7109]/hook"} {
		if _, err := n.Add(ctx, Setup{Preset: Generic, URL: secret.New(raw), Events: allEvents(), Lang: "en"}, "todd"); !errors.Is(err, ErrURLRefused) {
			t.Errorf("save %s: %v, want ErrURLRefused", raw, err)
		}
	}
	g := newGuard()
	f := &fakeNet{names: map[string][]string{"zoned-unspec.ex": {"::%eth0"}}}
	f.install(g)
	for _, addr := range []string{"[::%eth0]:80", "zoned-unspec.ex:80", "[64:ff9b::7f00:1]:80"} {
		if _, err := g.dialContext(ctx, "tcp", addr); !errors.Is(err, ErrAddressRefused) {
			t.Errorf("connect %s: %v, want ErrAddressRefused", addr, err)
		}
	}
	if err := g.control("tcp6", "[::%eth0]:80", nil); !errors.Is(err, ErrAddressRefused) {
		t.Errorf("control on zoned unspecified: %v", err)
	}
	if len(f.dialed) != 0 {
		t.Errorf("dialled %v", f.dialed)
	}
}

// SPEC 14.10: through a NAT64 gateway, 64:ff9b::ac12:5 reaches 172.18.0.5,
// so it is the Docker address when DOCKER_HOST names 172.18.0.5, and the
// other way round.
func TestDockerRefusalSeesNAT64(t *testing.T) {
	ctx := context.Background()
	n, _, _ := newTest(t, testKey)
	n.RefuseDocker("tcp://172.18.0.5:2375")
	if _, err := n.Add(ctx, Setup{Preset: Generic, URL: secret.New("http://[64:ff9b::ac12:5]:2375/containers/x/restart"), Events: allEvents(), Lang: "en"}, "todd"); !errors.Is(err, ErrURLRefused) {
		t.Errorf("save the NAT64 form: %v, want ErrURLRefused", err)
	}
	n.RefuseDocker("tcp://[64:ff9b::ac12:5]:2375")
	if _, err := n.Add(ctx, Setup{Preset: Generic, URL: secret.New("http://172.18.0.5:2375/containers/x/restart"), Events: allEvents(), Lang: "en"}, "todd"); !errors.Is(err, ErrURLRefused) {
		t.Errorf("save the IPv4 form of a NAT64 DOCKER_HOST: %v, want ErrURLRefused", err)
	}
	g := newGuard()
	f := &fakeNet{names: map[string][]string{"docker-proxy": {"172.18.0.5"}, "nat64.ex": {"64:ff9b::ac12:5"}}}
	f.install(g)
	g.setDocker("tcp://docker-proxy:2375")
	for _, addr := range []string{"[64:ff9b::ac12:5]:2375", "nat64.ex:2375"} {
		if _, err := g.dialContext(ctx, "tcp", addr); !errors.Is(err, ErrAddressRefused) {
			t.Errorf("connect %s: %v, want ErrAddressRefused", addr, err)
		}
	}
	if len(f.dialed) != 0 {
		t.Errorf("dialled %v", f.dialed)
	}
}

// SPEC 14.10: an answer that lacks an address the Docker host had, as when
// the AAAA lookup fails and the A lookup does not, does not forget it: the
// Docker host may still listen there.
func TestDockerAddressesAreNeverForgotten(t *testing.T) {
	ctx := context.Background()
	g := newGuard()
	var mu sync.Mutex
	answer := []string{"172.18.0.5", "fd00::5"}
	g.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		mu.Lock()
		defer mu.Unlock()
		var out []netip.Addr
		for _, s := range answer {
			out = append(out, netip.MustParseAddr(s))
		}
		return out, nil
	}
	g.dial = func(context.Context, string, string) (net.Conn, error) { return nil, errNoConnect }
	g.setDocker("tcp://docker-proxy:2375")
	mu.Lock()
	answer = []string{"172.18.0.5"}
	mu.Unlock()
	for range 3 {
		if _, err := g.dialContext(ctx, "tcp", "172.18.0.5:2375"); !errors.Is(err, ErrAddressRefused) {
			t.Errorf("the IPv4 Docker address: %v, want ErrAddressRefused", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := g.dialContext(ctx, "tcp", "[fd00::5]:2375"); !errors.Is(err, ErrAddressRefused) {
		t.Errorf("the IPv6 Docker address after an answer without it: %v, want ErrAddressRefused", err)
	}
}

// SPEC 14.10: lookups of the Docker host run one at a time, and every
// address any of them answered stays refused.
func TestDockerRefreshesRunOneAtATime(t *testing.T) {
	ctx := context.Background()
	g := newGuard()
	// Lookup i answers 172.18.0.i, after a pause long enough for lookups to
	// overlap if they could.
	var answers []netip.Addr
	for i := 1; i <= 20; i++ {
		answers = append(answers, netip.AddrFrom4([4]byte{172, 18, 0, byte(i)}))
	}
	var inFlight, most, calls atomic.Int32
	g.lookup = func(context.Context, string) ([]netip.Addr, error) {
		if c := inFlight.Add(1); c > most.Load() {
			most.Store(c)
		}
		defer inFlight.Add(-1)
		i := min(int(calls.Add(1)), len(answers))
		time.Sleep(5 * time.Millisecond)
		return answers[i-1 : i], nil
	}
	g.dial = func(context.Context, string, string) (net.Conn, error) { return nil, errNoConnect }
	g.setDocker("tcp://docker-proxy:2375")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { _, _ = g.dialContext(ctx, "tcp", "203.0.113.9:2375") })
	}
	wg.Wait()
	recorded := func() []netip.Addr {
		g.mu.Lock()
		defer g.mu.Unlock()
		return slices.Clone(g.dockerKnown)
	}
	waitFor(t, "every answer to be recorded", func() bool { return len(recorded()) == int(calls.Load()) })
	if m := most.Load(); m > 1 {
		t.Errorf("%d lookups of the Docker host ran at once", m)
	}
	known := recorded()
	if len(known) < 2 {
		t.Fatalf("only %d lookups ran", len(known))
	}
	for _, a := range known {
		if err := g.control("tcp4", netip.AddrPortFrom(a, 2375).String(), nil); !errors.Is(err, ErrAddressRefused) {
			t.Errorf("%s: %v, want ErrAddressRefused", a, err)
		}
	}
}

// SPEC 14.10: a connection on the Docker port looks the Docker host up
// again first, so once the socket proxy moves to a new address, that
// address is refused at once, when saved and when connecting. The dialer's
// own check refuses every Docker address on the Docker port too.
func TestDockerRefusalFollowsAMovedProxy(t *testing.T) {
	ctx := context.Background()
	g := newGuard()
	var mu sync.Mutex
	proxy := "172.18.0.5"
	var dialed []string
	g.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		mu.Lock()
		defer mu.Unlock()
		if host != "docker-proxy" {
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
		return []netip.Addr{netip.MustParseAddr(proxy)}, nil
	}
	g.dial = func(_ context.Context, _, address string) (net.Conn, error) {
		mu.Lock()
		dialed = append(dialed, address)
		mu.Unlock()
		return nil, errNoConnect
	}
	g.setDocker("tcp://docker-proxy:2375")
	move := func(to string) {
		mu.Lock()
		proxy = to
		mu.Unlock()
	}
	move("172.18.0.9")
	if _, err := g.dialContext(ctx, "tcp", "172.18.0.9:2375"); !errors.Is(err, ErrAddressRefused) {
		t.Errorf("connect to the proxy's new address: %v, want ErrAddressRefused", err)
	}
	move("172.18.0.10")
	if err := g.checkURL(ctx, "http://172.18.0.10:2375/containers/x/restart"); !errors.Is(err, ErrURLRefused) {
		t.Errorf("save the proxy's new address: %v, want ErrURLRefused", err)
	}
	if _, err := g.dialContext(ctx, "tcp", "172.18.0.9:8080"); !errors.Is(err, errNoConnect) {
		t.Errorf("another port: %v, want a dial", err)
	}
	mu.Lock()
	if len(dialed) != 1 || dialed[0] != "172.18.0.9:8080" {
		t.Errorf("dialled %v", dialed)
	}
	mu.Unlock()
	for _, a := range []string{"172.18.0.5:2375", "172.18.0.9:2375", "172.18.0.10:2375", "[::ffff:172.18.0.5]:2375"} {
		if err := g.control("tcp", a, nil); !errors.Is(err, ErrAddressRefused) {
			t.Errorf("control on %s: %v, want ErrAddressRefused", a, err)
		}
	}
	for _, a := range []string{"172.18.0.5:8080", "172.18.0.11:2375"} {
		if err := g.control("tcp4", a, nil); err != nil {
			t.Errorf("control on %s: %v", a, err)
		}
	}
}

// SPEC 14.10, 8.12: when the Docker host's lookup does not answer within
// the attempt, a connection on the Docker port is refused rather than let
// through on what was known before, as an unconfirmed Docker host that a
// later attempt may reach; other ports do not wait on it.
func TestDockerLookupThatHangsRefusesItsPort(t *testing.T) {
	g := newGuard()
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	var calls atomic.Int32
	g.lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
		if host == "docker-proxy" && calls.Add(1) > 1 {
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return []netip.Addr{netip.MustParseAddr("172.18.0.5")}, nil
	}
	g.dial = func(context.Context, string, string) (net.Conn, error) { return nil, errNoConnect }
	g.setDocker("tcp://docker-proxy:2375")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := g.dialContext(ctx, "tcp", "203.0.113.9:443"); !errors.Is(err, errNoConnect) {
		t.Errorf("another port: %v, want a dial", err)
	}
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Errorf("a connection on another port waited %v on the Docker host's lookup", d)
	}
	if _, err := g.dialContext(ctx, "tcp", "203.0.113.9:2375"); !errors.Is(err, ErrDockerUnconfirmed) {
		t.Errorf("the Docker port while its lookup hangs: %v, want ErrDockerUnconfirmed", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("the refusal took %v, past the attempt", d)
	}
}

// SPEC 8.12: an attempt's time bounds its dials too, though net/http dials
// apart from the request: no dial starts after the attempt ends, none
// outlasts it, and at most eight addresses are tried.
func TestAttemptBoundsItsDials(t *testing.T) {
	n, _, _ := newTest(t, testKey)
	g := newGuard()
	g.headStart = 30 * time.Millisecond
	var addrs []netip.Addr
	for i := 1; i <= 20; i++ {
		addrs = append(addrs, netip.AddrFrom4([4]byte{203, 0, 113, byte(i)}))
	}
	g.lookup = func(context.Context, string) ([]netip.Addr, error) { return addrs, nil }
	var mu sync.Mutex
	var starts []time.Time
	var active atomic.Int32
	g.dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		mu.Lock()
		starts = append(starts, time.Now())
		mu.Unlock()
		active.Add(1)
		defer active.Add(-1)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(3 * time.Second):
			return nil, errNoConnect
		}
	}
	n.guard, n.transport = g, g.transport()
	n.timeout = 150 * time.Millisecond
	raw := "https://black-hole.example/hook"
	start := time.Now()
	retry, problem := n.attempt(context.Background(), target{raw: raw}, request{url: raw, contentType: "application/json", body: []byte("{}")})
	if !retry || problem == "" {
		t.Errorf("attempt: retry %v, problem %q", retry, problem)
	}
	end := start.Add(n.timeout)
	deadline := time.Now().Add(time.Second)
	for active.Load() > 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if a := active.Load(); a > 0 {
		t.Errorf("%d dials still wait a second after the attempt ended", a)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(starts) > 8 {
		t.Errorf("%d addresses were dialled, want at most 8", len(starts))
	}
	for i, s := range starts {
		if s.After(end.Add(20 * time.Millisecond)) {
			t.Errorf("dial %d started %v after the attempt ended", i+1, s.Sub(end))
		}
	}
}

// SPEC 8.12: a name with many addresses that all fail at once has only
// its first eight dialled.
func TestDialTriesEightAddresses(t *testing.T) {
	g := newGuard()
	var addrs []netip.Addr
	for i := 1; i <= 20; i++ {
		addrs = append(addrs, netip.AddrFrom4([4]byte{203, 0, 113, byte(i)}))
	}
	g.lookup = func(context.Context, string) ([]netip.Addr, error) { return addrs, nil }
	var dials atomic.Int32
	g.dial = func(context.Context, string, string) (net.Conn, error) {
		dials.Add(1)
		return nil, errNoConnect
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := g.dialContext(ctx, "tcp", "many.example:443"); !errors.Is(err, errNoConnect) {
		t.Errorf("dial: %v, want errNoConnect", err)
	}
	if d := dials.Load(); d != 8 {
		t.Errorf("%d addresses were dialled, want 8", d)
	}
}

// SPEC 8.12: a slower dial that connects after another has won is closed,
// so its connection does not stay open.
func TestRaceClosesALateConnection(t *testing.T) {
	g := newGuard()
	g.headStart = 10 * time.Millisecond
	late := make(chan struct{})
	peerSawClose := make(chan struct{})
	g.dial = func(_ context.Context, _, address string) (net.Conn, error) {
		c, peer := net.Pipe()
		if address == "203.0.113.1:443" {
			<-late
			go func() {
				if _, err := peer.Read(make([]byte, 1)); err != nil {
					close(peerSawClose)
				}
			}()
		}
		return c, nil
	}
	aps := []netip.AddrPort{netip.MustParseAddrPort("203.0.113.1:443"), netip.MustParseAddrPort("203.0.113.2:443")}
	conn, err := g.race(context.Background(), "tcp", aps)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	close(late)
	select {
	case <-peerSawClose:
	case <-time.After(time.Second):
		t.Error("the late connection was left open")
	}
}

// SPEC 8.11, 14.10: a host name that is not ASCII is refused when saved:
// it is looked up in its ASCII form when connecting, which the save-time
// check could not see. Pushover's fixed host is checked like any other.
func TestSaveRefusesNonASCIINamesAndChecksPushover(t *testing.T) {
	n, _, _ := newTest(t, testKey)
	ctx := context.Background()
	// U+212A, the Kelvin sign, lowercases to an ASCII k.
	for _, raw := range []string{"https://bücher.example/hook", "https://xn--bcher-kva.example/%C3%BC", "http://%C3%BC.example/hook", "https://\u212aiwi.example/hook"} {
		_, err := n.Add(ctx, Setup{Preset: Generic, URL: secret.New(raw), Events: allEvents(), Lang: "en"}, "todd")
		if strings.Contains(raw, "xn--") {
			if err != nil {
				t.Errorf("%s: %v, want it saved", raw, err)
			}
			continue
		}
		if !errors.Is(err, ErrURLRefused) {
			t.Errorf("%s: %v, want ErrURLRefused", raw, err)
		}
		if _, err := CheckURL(Generic, raw); !errors.Is(err, ErrURLRefused) {
			t.Errorf("CheckURL %s: %v, want ErrURLRefused", raw, err)
		}
		if err := n.CheckWritten(raw); !errors.Is(err, ErrURLRefused) {
			t.Errorf("CheckWritten %s: %v, want ErrURLRefused", raw, err)
		}
	}
	keys := Setup{Preset: Pushover, AppToken: secret.New("tok123"), UserKey: secret.New("usr456"), Events: allEvents(), Lang: "en"}
	f := &fakeNet{names: map[string][]string{PushoverHost: {"127.0.0.1"}}}
	f.install(n.guard)
	if _, err := n.Add(ctx, keys, "todd"); !errors.Is(err, ErrURLRefused) {
		t.Errorf("Pushover whose host stands for loopback: %v, want ErrURLRefused", err)
	}
	f.names[PushoverHost] = []string{"203.0.113.9"}
	if _, err := n.Add(ctx, keys, "todd"); err != nil {
		t.Errorf("Pushover: %v", err)
	}
}
