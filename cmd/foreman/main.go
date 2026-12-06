// Command foreman runs the Foreman web app.
//
//	foreman [serve]       serve the web app (the default)
//	foreman healthcheck   exit 0 when the local server answers its health path
//	foreman reset-password <username>
//	                      set a user's new password, read as one line from
//	                      standard input, and end their sessions
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/config"
	"github.com/toddawhittaker/foreman/internal/datadir"
	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/factorioaccount"
	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/modportal"
	"github.com/toddawhittaker/foreman/internal/notify"
	"github.com/toddawhittaker/foreman/internal/releases"
	"github.com/toddawhittaker/foreman/internal/schedule"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/telemetry"
	"github.com/toddawhittaker/foreman/internal/updatecheck"
	"github.com/toddawhittaker/foreman/internal/version"
	"github.com/toddawhittaker/foreman/internal/web"
	"github.com/toddawhittaker/foreman/internal/world"
)

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "serve":
		cfg, err := config.Load(os.LookupEnv)
		if err != nil {
			fmt.Fprintf(os.Stderr, "foreman: the configuration has problems:\n%v\n", err)
			os.Exit(2)
		}
		slog.SetDefault(slog.New(telemetry.NewLogHandler(os.Stdout, cfg.LogFormat == config.LogText, &slog.HandlerOptions{Level: slog.LevelInfo})))
		build := version.Get()
		telemetry.SetBuild(build.Version, build.Commit, time.Now())
		if err := serve(cfg); err != nil {
			slog.Error("foreman stopped", "error", err)
			os.Exit(1)
		}
	case "healthcheck":
		if err := healthcheck(listenAddr()); err != nil {
			fmt.Fprintln(os.Stderr, "foreman:", err)
			os.Exit(1)
		}
	case "reset-password":
		if len(os.Args) != 3 {
			fmt.Fprintln(os.Stderr, resetPasswordUsage)
			os.Exit(2)
		}
		if err := resetPasswordCommand(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, "foreman:", err)
			os.Exit(1)
		}
		fmt.Printf("The password of %s is changed, and their sessions are ended.\n", os.Args[2])
	default:
		fmt.Fprintf(os.Stderr, "foreman: unknown command %q; use serve, healthcheck or reset-password\n", cmd)
		os.Exit(1)
	}
}

const resetPasswordUsage = `usage: foreman reset-password <username>

Reads the new password as one line from standard input and never prints it.
For example, from the host:

  docker exec -i foreman foreman reset-password alice < new-password.txt

The password needs at least 12 characters. Only a user who signs in with a
password can be reset. The user's sessions end, and the change is recorded
in the audit log as password-change by system.`

// resetPasswordCommand opens the database in the data directory and resets
// the user's password (SPEC 12.12).
func resetPasswordCommand(username string) error {
	dataDir := os.Getenv("FOREMAN_DATA_DIR")
	if dataDir == "" {
		dataDir = config.DefaultDataDir
	}
	ctx := context.Background()
	st, err := store.Open(ctx, datadir.Database(dataDir))
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	return resetPassword(ctx, st, username, os.Stdin, time.Now())
}

// resetPassword reads one line from in as username's new password, stores
// its hash, ends the user's sessions and records password-change by
// system. A user without a password is refused: a password would let a
// proxy or single sign-on user past the proxy or identity provider.
func resetPassword(ctx context.Context, st *store.Store, username string, in io.Reader, now time.Time) error {
	u, found, err := st.UserByUsername(ctx, username)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("there is no user named %q", username)
	}
	if u.PasswordHash == "" {
		return fmt.Errorf("%s signs in through the proxy or single sign-on, so has no password to reset", u.Username)
	}
	// One byte past the longest password, so a longer one is refused, not cut.
	line, err := bufio.NewReader(io.LimitReader(in, auth.MaxPasswordBytes+2)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read the new password: %w", err)
	}
	password := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	if password == "" {
		return errors.New("no password was given on standard input")
	}
	hash, err := auth.Hash(password)
	if err != nil {
		return err
	}
	if err := st.SetPasswordEndSessions(ctx, u.ID, hash); err != nil {
		return err
	}
	if err := st.AddAudit(ctx, store.AuditEntry{Time: now, Username: "system", Action: web.AuditPasswordChange, Detail: u.Username}); err != nil {
		return fmt.Errorf("the password was changed, but the audit entry was not recorded: %w", err)
	}
	return nil
}

func listenAddr() string {
	if v := os.Getenv("FOREMAN_LISTEN"); v != "" {
		return v
	}
	return config.DefaultListen
}

// serve starts in a fixed order: data directory check, host path, database,
// world recovery, game recovery, the game monitor, then the server. It
// stops in the reverse order.
func serve(cfg *config.Config) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := datadir.Probe(cfg.DataDir, cfg.GameUID, cfg.GameGID); err != nil {
		return err
	}
	hostname, _ := os.Hostname()
	// Making the client contacts nothing, so an unreachable Docker never
	// stops Foreman from serving pages.
	dockerClient, err := docker.New(cfg.DockerHost)
	if err != nil {
		return err
	}
	hostDir, err := datadir.HostDir(ctx, cfg.DataDir, cfg.HostDataDir, dockerClient, datadir.MountinfoPath, hostname)
	if err != nil {
		return err
	}
	slog.Info("data directory", "container_path", cfg.DataDir, "host_path", hostDir)
	hostImports := datadir.HostImports(ctx, cfg.DataDir, hostDir, dockerClient, datadir.MountinfoPath, hostname)
	st, err := store.Open(ctx, datadir.Database(cfg.DataDir))
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	worlds, err := world.NewManager(world.Dirs{
		Worlds:    datadir.Worlds(cfg.DataDir),
		Snapshots: datadir.Snapshots(cfg.DataDir),
		Imports:   datadir.Imports(cfg.DataDir),
	}, st, nil)
	if err != nil {
		return err
	}
	// Recovery finishes before the first request, so no page sees half-done work.
	if err := worlds.Recover(slog.Default()); err != nil {
		return err
	}

	games, err := game.New(gameConfig(cfg, dockerClient, worlds, st, hostDir, docker.SelfID(docker.MountinfoPath, hostname)))
	if err != nil {
		return err
	}
	// Recovery reports what a stop left part way and never starts or stops
	// a game (SPEC 3.8). It finishes before the monitor and the first request.
	if err := games.Recover(ctx); err != nil {
		return fmt.Errorf("foreman could not recover from its last stop, so it did not start: %w", err)
	}
	// The monitor writes to the store, so it stops before the store closes.
	// Stopping it leaves every game running (SPEC 3.8).
	defer startWorker(context.Background(), games.Run)()

	portalAccount, err := factorioaccount.New(factorioaccount.Account{Username: cfg.FactorioUsername, Token: cfg.FactorioToken}, cfg.SecretKey, st)
	if err == nil {
		portalAccount.UseChecker(factorioaccount.NewChecker())
	}
	if err != nil {
		return err
	}
	// The notifier reads the store, so it stops before the store closes.
	// Events still queued then are not sent (SPEC 8.12).
	notifier, err := notify.New(st, cfg.SecretKey, slog.Default())
	if err != nil {
		return err
	}
	notifier.RefuseDocker(cfg.DockerHost)
	defer startWorker(context.Background(), notifier.Run)()
	games.SetNotifier(notifier)
	// The schedule uses the controller, the notifier and the store, so it
	// stops first; a restart it began ends before Run returns.
	scheduler, err := schedule.New(ctx, schedule.Config{Game: games, Store: st, Active: activeWorld(st, worlds), Notifier: notifier, Log: slog.Default()})
	if err != nil {
		return err
	}
	defer startWorker(context.Background(), scheduler.Run)()
	favorites, err := world.NewFavorites(datadir.Favorites(cfg.DataDir), worlds, time.Now)
	if err != nil {
		return err
	}
	// The check reads the switch from the store, so it stops before the
	// store closes (SPEC 14.10).
	gameReleases := releases.New()
	updates := updatecheck.New(version.Get().Version, web.UpdateCheckEnabled(st), slog.Default())
	updates.WatchGame(gameReleases)
	defer startWorker(context.Background(), updates.Run)()
	handler, err := web.NewHandler(web.Deps{Updates: updates, Config: cfg, Store: st, Worlds: worlds, Favorites: favorites, Game: games, Releases: gameReleases, Previewer: games, Account: portalAccount, Portal: modportal.New(), Notifier: notifier, Scheduler: scheduler, HostDataDir: hostDir, HostImportDir: hostImports, Log: slog.Default()})
	if err != nil {
		return err
	}
	// Live pages and actions in flight end before the monitor stops.
	defer handler.Close()
	srv := web.NewHTTPServer(cfg.Listen, handler)

	// The sweepers use the store, so they must stop before the store closes.
	defer startWorker(ctx, func(ctx context.Context) { handler.Sweep(ctx, cfg.SessionIdle) })()
	// Token reminders go out once at start, so one that came due while
	// Foreman was down is not missed (SPEC 8.10).
	defer startWorker(ctx, func(ctx context.Context) {
		web.RemindTokens(ctx, auth.NewAPITokens(st, time.Now), notifier, slog.Default())
	})()

	ln, err := listen(cfg.Listen)
	if err != nil {
		return err
	}
	return serveHTTP(ctx, srv, ln, handler.Close)
}

// shutdownLimit is how long serveHTTP waits for requests to end once it stops.
const shutdownLimit = 10 * time.Second

// serveHTTP runs srv on ln until ctx ends, then shuts it down (SPEC 14.3).
// closeLive ends the live pages, which never finish on their own. The
// server then stops taking requests and the ones still running, such as a
// map preview with its helper container, have their contexts cancelled, as
// if their browsers had left. serveHTTP waits up to shutdownLimit for them
// to return, so their clean-up runs while the store and Docker are there.
func serveHTTP(ctx context.Context, srv *http.Server, ln net.Listener, closeLive func()) error {
	requests, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()
	srv.BaseContext = func(net.Listener) context.Context { return requests }
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	closeLive()
	shutdown, cancel := context.WithTimeout(context.Background(), shutdownLimit)
	defer cancel()
	stopped := make(chan error, 1)
	// Shutdown closes the listener first; the running requests are
	// cancelled once it has begun, then it waits for them.
	go func() { stopped <- srv.Shutdown(shutdown) }()
	cancelRequests()
	if err := <-stopped; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// startWorker runs work in its own goroutine under a child of parent. The
// returned stop cancels that context and waits for work to return; each
// worker's stop is deferred, so workers stop in the reverse of their start.
func startWorker(parent context.Context, work func(context.Context)) (stop func()) {
	ctx, cancel := context.WithCancel(parent)
	var wg sync.WaitGroup
	wg.Go(func() { work(ctx) })
	return func() { cancel(); wg.Wait() }
}

// listen binds before it logs, so the logged address is the real one even for
// port 0, and the e2e harness reads its port from that line.
func listen(addr string) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	slog.Info("listening", "addr", ln.Addr().String())
	return ln, nil
}

// activeWorld names the active world for the restart schedule.
func activeWorld(st *store.Store, worlds *world.Manager) schedule.ActiveWorld {
	return func(ctx context.Context) (string, string, bool, error) {
		id, ok, err := st.ActiveWorld(ctx)
		if err != nil || !ok {
			return "", "", false, err
		}
		w, err := worlds.Get(ctx, id)
		if err != nil {
			return "", "", false, err
		}
		return id, w.Name, true, nil
	}
}

// gameConfig fills the controller's settings.
func gameConfig(cfg *config.Config, d *docker.Client, worlds *world.Manager, st *store.Store, hostDir, selfID string) game.Config {
	return game.Config{
		Docker: d, Worlds: worlds, Audit: st, Switches: st,
		HostDataDir: hostDir, GameUID: cfg.GameUID, GameGID: cfg.GameGID,
		Network: cfg.GameNetwork, NetworkContainer: cfg.GameNetworkContainer,
		DockerHost: cfg.DockerHost, TrustedProxies: cfg.TrustedProxies,
		SelfID: selfID, Log: slog.Default(),
	}
}

// healthcheck exists because the runtime image has no shell or curl (STACK 10).
func healthcheck(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + web.HealthPath)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health check returned %s", resp.Status)
	}
	return nil
}
