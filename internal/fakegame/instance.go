package fakegame

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/docker/dockertest"
	"github.com/toddawhittaker/foreman/internal/gameenv"
	"github.com/toddawhittaker/foreman/internal/rcon/rcontest"
	"github.com/toddawhittaker/foreman/internal/world"
)

// instance is one run of the game process inside a container. Docker's
// restart policy makes a new instance for the same container.
type instance struct {
	g        *Game
	id, name string
	ip       string // where RCON listens: the container's own address, or the bind address in a shared namespace
	shared   string // the container whose namespace this game joined, "" for its own
	bind     string // the RCON endpoint a shared-namespace game was told to bind
	save     string // file name of the save the container loads
	password string
	root     string // the world folder mounted at /factorio, "" when none is
	v        *version

	mu          sync.Mutex
	dead        bool
	networkLost bool // the shared namespace no longer has a working network
	inGame      bool
	players     []string
	flags       listFlags
	bans        []banEntry // the lists are in memory; flags say which are also files
	admins      []string
	// whitelist is loaded from its file only with --use-server-whitelist.
	whitelist []string
	base      float64   // elapsed seconds on the last line written...
	baseAt    time.Time // ...and when it was written
	rcon      *rconServer
	proxy     net.Listener
	conns     map[net.Conn]struct{}
	wg        sync.WaitGroup
}

// rconServer is an rcontest server and the cleanups it registered.
type rconServer struct {
	tb  *tb
	srv *rcontest.Server
}

// boot runs the game for a container that Docker has just started.
func (g *Game) boot(id string) {
	g.mu.Lock()
	operatorContainer := id == g.sidecar || id == g.selfID
	g.mu.Unlock()
	if operatorContainer {
		return
	}
	c, ok := g.daemon.Container(id)
	if !ok || c.Status != "running" {
		return
	}
	if _, isPreview := c.Spec.Labels[gameenv.LabelPreview]; isPreview {
		g.bootPreview(c)
		return
	}
	if err := createSave(c); err != nil {
		g.report(err.Error())
		g.daemon.Exit(id, 1, false)
		return
	}
	in := &instance{
		g: g, id: id, name: c.Name, v: versionFor(c.Spec.Image),
		save: saveName(c.Spec), password: rconPassword(c), root: factorioRoot(c),
		baseAt: time.Now(), conns: map[net.Conn]struct{}{},
	}
	if holder, joined := sidecarHolder(c); joined {
		in.shared = holder
		// An unreadable endpoint leaves in.ip empty and fails the bind later.
		in.bind = envValue(c.Spec.Env, gameenv.RCONBind)
		in.ip = rconHost(in.bind)
	}
	g.mu.Lock()
	if g.closed || g.insts[id] != nil {
		g.mu.Unlock()
		return
	}
	if in.shared == "" {
		in.ip = g.addrLocked(id)
	}
	g.insts[id] = in
	if b := g.behave[c.Name]; b.crashLoopNext {
		b.crashLoop, b.crashLoopNext = true, false
		g.behave[c.Name] = b
	}
	loops := g.behave[c.Name].crashLoop
	oom := g.behave[c.Name].oom
	if !loops {
		delete(g.backoff, id)
	}
	g.mu.Unlock()

	if loops {
		in.emit(in.v.failed, failedSave)
		g.died(in, in.v.failExit, false)
		return
	}
	if oom {
		// The log just stops; the game writes nothing about memory.
		in.emit(in.v.oom, runSave)
		g.died(in, 137, true)
		return
	}
	in.flags = listFlagsFor(c)
	if in.flags.whitelist != "" && !in.flags.useList {
		in.emit(in.v.head[:find(in.v.head, 0, "Factorio initialised")+1], runSave)
		in.emit(in.v.whitelistFail, runSave)
		g.died(in, 1, false)
		return
	}
	in.loadLists()
	in.emit(in.v.head, runSave)
	if g.cfg.LoadDelay <= 0 {
		in.finishLoad()
		return
	}
	g.after(g.cfg.LoadDelay, in.finishLoad)
}

// bootPreview runs a preview container: the game draws the pictures and
// exits, as --generate-map-preview does, with no server and no restart.
func (g *Game) bootPreview(c dockertest.Container) {
	g.mu.Lock()
	mode := g.preview
	g.mu.Unlock()
	switch mode {
	case PreviewHangs:
		return
	case PreviewSlow:
		// A container removed meanwhile draws nothing, so its folder is not made again.
		g.after(PreviewSlowDelay, func() {
			if g.hasContainer(c.ID) {
				g.finishPreview(c)
			}
		})
		return
	case PreviewFails:
		g.daemon.EmitLog(c.ID, docker.Stderr, "Error Util.cpp:81: the fake game was told to fail")
		g.daemon.Exit(c.ID, 1, false)
		return
	case PreviewLongLine:
		g.daemon.EmitLog(c.ID, docker.Stderr, "Error Util.cpp:81: the fake game could not read /opt/factorio/data/"+strings.Repeat("a-folder-name-with-no-break/", 8)+"file.dat")
		g.daemon.Exit(c.ID, 1, false)
		return
	case PreviewOOM:
		g.daemon.EmitLog(c.ID, docker.Stderr, "Killed")
		g.daemon.Exit(c.ID, 137, true)
		return
	case PreviewModCrash:
		if envValue(c.Spec.Env, gameenv.PreviewKind) == gameenv.KindModSettings {
			g.crashMod(c)
			return
		}
	case PreviewModConflict:
		g.conflictMods(c)
		return
	case PreviewNoPatches:
		if envValue(c.Spec.Env, gameenv.PreviewKind) == gameenv.KindResources {
			g.endPreview(c, writeResources(c, false))
			return
		}
	case PreviewMapCut:
		if envValue(c.Spec.Env, gameenv.PreviewKind) == gameenv.KindFactoryMap {
			g.endPreview(c, fakeFactoryMapCut(c))
			return
		}
	}
	g.finishPreview(c)
}

// crashMod ends a mod settings run as the game does when a mod's script
// fails in the data stage, in the words of the 2.1.24 capture
// run-mod-lua-error.log: the error names the mod and a path in it, and the
// game exits 1 (SPEC 5.6, 8.7).
func (g *Game) crashMod(c dockertest.Container) {
	mod := firstWorldMod(c)
	g.daemon.EmitLog(c.ID, docker.Stderr, `   0.263 Error Util.cpp:81: Failed to load mod "`+mod+`": __`+mod+`__/data.lua:1: the fake mod was told to fail`)
	g.daemon.EmitLog(c.ID, docker.Stdout, "Goodbye")
	g.daemon.Exit(c.ID, 1, false)
}

// conflictMods ends a preview run as the game does when one mod removed a
// technology another needs, in the real game's words for it, and exits 1.
func (g *Game) conflictMods(c dockertest.Container) {
	mod := firstWorldMod(c)
	g.daemon.EmitLog(c.ID, docker.Stderr, "   0.675 Error Util.cpp:81: Error in assignID: technology with name 'fake-base' does not exist. It was removed by "+mod+".")
	g.daemon.EmitLog(c.ID, docker.Stderr, "At ROOT.technology.fake-needed.prerequisites[1]")
	g.daemon.EmitLog(c.ID, docker.Stdout, "Goodbye")
	g.daemon.Exit(c.ID, 1, false)
}

// firstWorldMod is the first enabled mod of the run's mods that is neither
// the game's own nor Foreman's, or "base" when there is none.
func firstWorldMod(c dockertest.Container) string {
	if dir := mountSource(c, gameenv.PreviewMount); dir != "" {
		for _, m := range enabledMods(dir) {
			if !slices.Contains([]string{"base", "space-age", "quality", "elevated-rails"}, m) && !strings.HasPrefix(m, "foreman-") {
				return m
			}
		}
	}
	return "base"
}

// PreviewSlowDelay is how long a PreviewSlow container runs before it draws.
const PreviewSlowDelay = 500 * time.Millisecond

// finishPreview makes what the preview container is for, and exits.
func (g *Game) finishPreview(c dockertest.Container) {
	g.endPreview(c, makePreview(c))
}

// endPreview exits the container with 0, or with 1 when making its output
// failed.
func (g *Game) endPreview(c dockertest.Container, err error) {
	if err != nil {
		g.report(err.Error())
		g.daemon.Exit(c.ID, 1, false)
		return
	}
	g.daemon.Exit(c.ID, 0, false)
}

// hasContainer reports whether the fake Docker still holds the container.
func (g *Game) hasContainer(id string) bool {
	for _, c := range g.daemon.Containers() {
		if c.ID == id {
			return true
		}
	}
	return false
}

// finishLoad is the rest of a start: the game opens RCON and reaches InGame.
func (in *instance) finishLoad() {
	if err := in.startRCON(); err != nil {
		in.g.report(err.Error())
		return
	}
	in.emit(in.v.tail, runSave)
	in.mu.Lock()
	if !in.dead {
		in.inGame = true
	}
	in.mu.Unlock()
}

// died ends a game that exited by itself and, under a restart policy that
// asks for it, schedules the restart.
func (g *Game) died(in *instance, code int, oom bool) {
	g.drop(in)
	g.daemon.Exit(in.id, code, oom)
	g.scheduleRestart(in.id)
}

// drop forgets an instance and stops everything it served.
func (g *Game) drop(in *instance) {
	g.mu.Lock()
	if g.insts[in.id] == in {
		delete(g.insts, in.id)
	}
	g.mu.Unlock()
	in.shutdown()
}

// scheduleRestart follows unless-stopped (and always): a container that
// exited without a stop or kill through the API starts again after a delay
// that doubles each time.
func (g *Game) scheduleRestart(id string) {
	c, ok := g.daemon.Container(id)
	if !ok {
		return
	}
	if p := c.Spec.HostConfig.RestartPolicy.Name; p != "unless-stopped" && p != "always" {
		return
	}
	g.mu.Lock()
	if g.closed || g.manual[id] {
		g.mu.Unlock()
		return
	}
	delay := g.backoff[id]
	if delay == 0 {
		delay = firstBackoff
	}
	g.backoff[id] = min(2*delay, maxBackoff)
	g.mu.Unlock()
	g.daemon.WillRestart(id)

	g.after(delay, func() { g.restart(id) })
}

// restart is Docker's restart policy starting an exited container again,
// unless HoldRestarts holds it back until it is turned off.
func (g *Game) restart(id string) {
	g.mu.Lock()
	c, ok := g.daemon.Container(id)
	again := ok && c.Status == "restarting" && !g.manual[id] && !g.closed
	if b := g.behave[c.Name]; again && b.holdRestart {
		b.held = id
		g.behave[c.Name] = b
		again = false
	}
	if again {
		g.daemon.Restart(id)
	}
	g.mu.Unlock()
	if again {
		g.boot(id)
	}
}

// shutdown ends the instance: it stops RCON and waits for its goroutines.
// It does not touch the container's state in the daemon.
func (in *instance) shutdown() {
	in.mu.Lock()
	in.dead = true
	proxy, rcon := in.proxy, in.rcon
	in.proxy, in.rcon = nil, nil
	conns := slices.Collect(maps.Keys(in.conns))
	in.mu.Unlock()

	if proxy != nil {
		_ = proxy.Close()
	}
	for _, c := range conns {
		_ = c.Close()
	}
	if rcon != nil {
		rcon.tb.runCleanups()
	}
	in.wg.Wait()
}

// emit writes transcript lines to the container's log, with elapsed
// seconds that never run backwards. saveFrom is the save name the
// transcript used, replaced by the one this container loads.
func (in *instance) emit(lines []line, saveFrom string) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.dead || len(lines) == 0 {
		return
	}
	offset := max(0, in.elapsedLocked()-lines[0].elapsed)
	for _, l := range lines {
		in.writeLocked(l.format(l.elapsed+offset), saveFrom)
		in.base, in.baseAt = l.elapsed+offset, time.Now()
	}
}

// emitText writes one line that the game prints without the elapsed field,
// such as a chat or join line.
func (in *instance) emitText(text string) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if !in.dead {
		in.writeLocked(text, "")
	}
}

func (in *instance) elapsedLocked() float64 { return in.base + time.Since(in.baseAt).Seconds() }

func (in *instance) writeLocked(text, saveFrom string) {
	if saveFrom != "" {
		text = strings.ReplaceAll(text, "/factorio/saves/"+saveFrom, "/factorio/saves/"+in.save)
	}
	in.g.daemon.EmitLog(in.id, docker.Stdout, text)
}

// startRCON opens the RCON port on the container's address. A forwarder
// sits in front of an rcontest server, because rcontest only listens on
// 127.0.0.1.
func (in *instance) startRCON() error {
	in.mu.Lock()
	unavailable := in.dead || in.networkLost
	in.mu.Unlock()
	if unavailable {
		return nil
	}
	addr := net.JoinHostPort(in.ip, rconPort)
	if in.shared != "" {
		// A game in a shared namespace listens on the endpoint it was told
		// to, and nowhere else; one that cannot bind it exits.
		addr = in.bind
		if why := in.bindFails(); why != "" {
			in.bindFailed(why)
			return nil
		}
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		if in.shared != "" {
			in.bindFailed(err.Error())
			return nil
		}
		return fmt.Errorf("RCON for %s cannot listen on %s: %w", in.name, in.ip, err)
	}
	in.g.mu.Lock()
	refuse := in.g.behave[in.name].rconRefuse
	in.g.mu.Unlock()
	rcon := in.newRCON(refuse)

	in.mu.Lock()
	if in.dead || in.networkLost {
		in.mu.Unlock()
		_ = ln.Close()
		rcon.tb.runCleanups()
		return nil
	}
	in.proxy, in.rcon = ln, rcon
	in.wg.Add(1)
	in.mu.Unlock()
	go in.forward(ln)
	return nil
}

func (in *instance) newRCON(refuse bool) *rconServer {
	b := &tb{report: in.g.report}
	return &rconServer{tb: b, srv: rcontest.Start(b, rcontest.Config{
		Password: in.password, RefuseLogin: refuse, Reply: in.reply,
	})}
}

// setRefuse swaps the RCON server for one that accepts or refuses logins.
// Open connections are dropped, as they would be if the game restarted its
// RCON.
func (in *instance) setRefuse(refuse bool) {
	next := in.newRCON(refuse)
	in.mu.Lock()
	old := in.rcon
	if in.dead || old == nil {
		in.mu.Unlock()
		next.tb.runCleanups()
		return
	}
	in.rcon = next
	in.mu.Unlock()
	old.tb.runCleanups()
}

// forward accepts RCON connections and passes each to the current server.
func (in *instance) forward(ln net.Listener) {
	defer in.wg.Done()
	for {
		client, err := ln.Accept()
		if err != nil {
			return
		}
		in.mu.Lock()
		if in.dead || in.rcon == nil {
			in.mu.Unlock()
			_ = client.Close()
			return
		}
		target := in.rcon.srv.Addr()
		in.conns[client] = struct{}{}
		in.wg.Add(1)
		in.mu.Unlock()
		go in.pipe(client, target)
	}
}

var connAddr = regexp.MustCompile(`\(\{[^}]*\}\)`)

func (in *instance) pipe(client net.Conn, target string) {
	defer in.wg.Done()
	defer func() {
		in.mu.Lock()
		delete(in.conns, client)
		in.mu.Unlock()
	}()
	server, err := net.Dial("tcp", target)
	if err != nil {
		_ = client.Close()
		return
	}
	conn := in.v.conn
	conn.text = connAddr.ReplaceAllString(conn.text, "({"+client.RemoteAddr().String()+"})")
	in.emit([]line{conn}, "")

	closeBoth := func() { _ = client.Close(); _ = server.Close() }
	done := make(chan struct{})
	go func() {
		// The first packet a client sends is its login (internal/rcon).
		buf := make([]byte, 4096)
		n, err := client.Read(buf)
		if n > 0 {
			in.g.mu.Lock()
			in.g.logins[in.name]++
			in.g.mu.Unlock()
			if _, werr := server.Write(buf[:n]); werr != nil {
				err = werr
			}
		}
		if err == nil {
			_, _ = io.Copy(server, client)
		}
		closeBoth()
		close(done)
	}()
	_, _ = io.Copy(client, server)
	closeBoth()
	<-done
}

// saveName finds the save a container is told to load: the last argument
// that ends in .zip.
func saveName(spec docker.ContainerSpec) string {
	for _, arg := range slices.Backward(spec.Cmd) {
		if strings.HasSuffix(arg, ".zip") {
			return path.Base(arg)
		}
	}
	return "save.zip"
}

// factorioRoot is the world folder mounted at /factorio, or "".
func factorioRoot(c dockertest.Container) string {
	for _, m := range c.Mounts {
		if m.Destination == "/factorio" {
			return m.Source
		}
	}
	return ""
}

// gamePassword is the game_password in the world's server settings, as the
// real game answers /config get password; "" when there is none.
func (in *instance) gamePassword() string {
	if in.root == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(in.root, world.ConfigDir, "server-settings.json"))
	if err != nil {
		return ""
	}
	var s struct {
		GamePassword string `json:"game_password"`
	}
	if json.Unmarshal(b, &s) != nil {
		return ""
	}
	return s.GamePassword
}

// rconPassword reads the password the container's command would read from
// the world's file. A missing file gives the empty password.
func rconPassword(c dockertest.Container) string {
	for _, m := range c.Mounts {
		if m.Destination == "/factorio" {
			b, err := os.ReadFile(filepath.Join(m.Source, world.RCONPasswordFile))
			if err != nil {
				return ""
			}
			return strings.TrimRight(string(b), "\n")
		}
	}
	return ""
}
