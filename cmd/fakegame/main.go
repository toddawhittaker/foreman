// Command fakegame is a fake Docker host with a fake Factorio game inside,
// for the end-to-end tests. It is built by `make e2e` and is not part of the
// image. It serves the Docker API on a Unix socket in the folder given by
// -dir, serves the test hooks (internal/fakegame, HookHandler) on a loopback
// TCP port, and prints one line of JSON, {"socket": "...", "hook":
// "http://127.0.0.1:PORT"}, once both are ready. It stops on SIGINT or
// SIGTERM. -sidecar NAME (with -self-network) also seeds an operator's VPN
// sidecar on that network, publishing 34197/udp on -sidecar-port if given.
// -self-address sets the self container's address on -self-network, such as
// 127.0.0.2/8 to put the browser inside the game network's range.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/toddawhittaker/foreman/internal/fakegame"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "fakegame:", err)
		os.Exit(1)
	}
}

func run() error {
	dir := flag.String("dir", "", "existing folder for the Docker socket")
	images := flag.String("images", "", "comma-separated image references that are present at the start")
	loadDelay := flag.Duration("load-delay", 0, "time a start takes between loading the map and InGame")
	selfNetwork := flag.String("self-network", "", "seed a container for the one this runs in, on this network")
	selfAddress := flag.String("self-address", "", "the self container's address/prefix on the self network; empty for "+fakegame.SelfAddress)
	sidecar := flag.String("sidecar", "", "seed a running VPN sidecar of this name on the self network")
	sidecarPort := flag.String("sidecar-port", "", "host port the sidecar publishes 34197/udp on; empty publishes none")
	flag.Parse()
	if *dir == "" {
		return errors.New("-dir is required")
	}
	cfg := fakegame.Config{Dir: *dir, LoadDelay: *loadDelay, SelfNetwork: *selfNetwork,
		SelfAddress: *selfAddress, Sidecar: *sidecar, SidecarPort: *sidecarPort}
	if *images != "" {
		cfg.Images = strings.Split(*images, ",")
	}

	game, err := fakegame.Start(cfg)
	if err != nil {
		return err
	}
	defer game.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: game.HookHandler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	ready := map[string]string{"socket": game.Socket(), "hook": "http://" + ln.Addr().String()}
	if err := json.NewEncoder(os.Stdout).Encode(ready); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	return nil
}
