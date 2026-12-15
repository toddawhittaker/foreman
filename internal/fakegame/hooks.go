package fakegame

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/toddawhittaker/foreman/internal/gameenv"
)

// The hooks act on a container by name, because Foreman makes a new
// container for every start. Those that set a behaviour (crash loop, RCON
// refusal, hanging save) keep it across containers of that name.

// running returns the live game in the named container.
func (g *Game) running(name string) (*instance, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, in := range g.insts {
		if in.name == name {
			return in, nil
		}
	}
	return nil, fmt.Errorf("no game is running in a container named %q", name)
}

// Crash makes the game in the named container exit by itself, as a crash or
// the out-of-memory killer would. Docker's restart policy then applies.
func (g *Game) Crash(name string, exitCode int, oom bool) error {
	in, err := g.running(name)
	if err != nil {
		return err
	}
	g.died(in, exitCode, oom)
	return nil
}

// ModCrash makes a mod's script fail in the running game in the named
// container, as a control-stage error does: the game logs the error the
// way the 2.1.24 capture run-mod-runtime-error-ingame.log does, naming the
// mod by title and its event by name, and exits 1. title is the mod's
// title, its name when "". Docker's restart policy then applies.
func (g *Game) ModCrash(name, mod, title string) error {
	if mod == "" || strings.ContainsAny(mod+title, "\r\n\x00()") {
		return errors.New("a mod crash needs a mod name, and a name and title on one line without brackets")
	}
	if title == "" {
		title = mod
	}
	in, err := g.running(name)
	if err != nil {
		return err
	}
	in.mu.Lock()
	at := fmt.Sprintf("%8.3f", in.elapsedLocked())
	in.mu.Unlock()
	fatal := "The mod " + title + " (1.0.0) caused a non-recoverable error."
	trace := []string{
		"Please report this error to the mod author.",
		"",
		"Error while running event " + mod + "::on_nth_tick(60)",
		"__" + mod + "__/control.lua:1: the fake mod was told to fail",
		"stack traceback:",
		"\t[C]: in function 'error'",
		"\t__" + mod + "__/control.lua:1: in function <__" + mod + "__/control.lua:1>",
	}
	lines := append([]string{at + " Error MainLoop.cpp:1505: Exception at tick 0: " + fatal}, trace...)
	lines = append(lines, at+` Error ServerMultiplayerManager.cpp:85: MultiplayerManager failed: "`+fatal)
	lines = append(lines, trace...)
	lines[len(lines)-1] += `"`
	lines = append(lines,
		at+" Info ServerMultiplayerManager.cpp:809: updateTick(0) changing state from(InGame) to(Failed)",
		at+" Quitting: multiplayer error.",
		at+" Goodbye")
	for _, l := range lines {
		in.emitText(l)
	}
	g.died(in, 1, false)
	return nil
}

// SetCrashLoop makes every start of the named container fail to load its
// save (the failure in the 1d transcripts), so Docker's restart policy
// restarts it again and again. Turning it on also crashes a running game.
// Turning it off lets the next restart load normally.
func (g *Game) SetCrashLoop(name string, on bool) {
	g.mu.Lock()
	b := g.behave[name]
	b.crashLoop = on
	if !on {
		b.crashLoopNext = false
	}
	g.behave[name] = b
	g.mu.Unlock()
	if !on {
		return
	}
	if in, err := g.running(name); err == nil {
		g.died(in, 1, false)
	}
}

// SetCrashLoopFromNextStart arms the crash loop for the next start of the
// named container, and leaves a game that is running now alone. It is how a
// test makes the restart after a change fail, without turning the loop on
// while the old game is still up. SetCrashLoop(name, false) turns it off.
func (g *Game) SetCrashLoopFromNextStart(name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	b := g.behave[name]
	b.crashLoopNext = true
	g.behave[name] = b
}

// Join adds a player to the game, with the line the game logs. The log
// format has not been seen on a real server yet.
func (g *Game) Join(name, player string) error {
	return g.movePlayer(name, player, true)
}

// JoinAfterNextOnlineAsk makes player join the named game just after it
// answers the next /players online, so a test can have a player join
// between two looks at who is on without depending on timing.
func (g *Game) JoinAfterNextOnlineAsk(name, player string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	b := g.behave[name]
	b.joinAfterAsk = player
	g.behave[name] = b
}

// joinAfterAsk joins the player JoinAfterNextOnlineAsk named, once.
func (in *instance) joinAfterAsk() {
	in.g.mu.Lock()
	b := in.g.behave[in.name]
	player := b.joinAfterAsk
	b.joinAfterAsk = ""
	in.g.behave[in.name] = b
	in.g.mu.Unlock()
	if player != "" {
		_ = in.g.movePlayer(in.name, player, true)
	}
}

// Leave removes a player.
func (g *Game) Leave(name, player string) error {
	return g.movePlayer(name, player, false)
}

func (g *Game) movePlayer(name, player string, join bool) error {
	if player == "" {
		return errors.New("a player needs a name")
	}
	in, err := g.running(name)
	if err != nil {
		return err
	}
	in.mu.Lock()
	if !in.inGame {
		in.mu.Unlock()
		return fmt.Errorf("the game in %q has not reached InGame", name)
	}
	present := slices.Contains(in.players, player)
	switch {
	case join && present:
		in.mu.Unlock()
		return fmt.Errorf("%s is already on", player)
	case !join && !present:
		in.mu.Unlock()
		return fmt.Errorf("%s is not on", player)
	case join:
		in.players = append(in.players, player)
	default:
		in.players = slices.DeleteFunc(in.players, func(p string) bool { return p == player })
	}
	in.mu.Unlock()

	what := "left"
	tag := "LEAVE"
	if join {
		what, tag = "joined", "JOIN"
	}
	in.emitText(fmt.Sprintf("%s [%s] %s %s the game", time.Now().UTC().Format("2006-01-02 15:04:05"), tag, player, what))
	return nil
}

// Chat makes a player who is on say text, with the [CHAT] line the server
// prints. The line's format was not captured from a client: no headless
// server can join as one. It is the captured server line with the player's
// name in place of <server>.
func (g *Game) Chat(name, player, text string) error {
	if player == "" || text == "" || strings.ContainsAny(text, "\r\n\x00") {
		return errors.New("chat needs a player and one line of text")
	}
	in, err := g.running(name)
	if err != nil {
		return err
	}
	in.mu.Lock()
	on := slices.Contains(in.players, player)
	in.mu.Unlock()
	if !on {
		return fmt.Errorf("%s is not on", player)
	}
	in.emitText(stamp("[CHAT] " + player + ": " + text))
	return nil
}

// maxChatMany bounds one ChatMany call, so a typo cannot fill the game's log.
const maxChatMany = 5000

// ChatMany makes a player who is on say count lines, text0 to text<count-1>,
// in one call. A test that needs a long log uses it instead of count
// separate Chat calls.
func (g *Game) ChatMany(name, player, text string, count int) error {
	if count < 1 || count > maxChatMany {
		return fmt.Errorf("chat-many needs a count from 1 to %d", maxChatMany)
	}
	for i := 0; i < count; i++ {
		if err := g.Chat(name, player, fmt.Sprintf("%s%d", text, i)); err != nil {
			return err
		}
	}
	return nil
}

// SetOOM makes every start of the named container end as the out-of-memory
// killer ends it: the log stops while mods load, and the container exits 137
// with OOMKilled set. Docker's restart policy then applies. Turning it on
// kills a running game the same way; turning it off lets the next start load.
func (g *Game) SetOOM(name string, on bool) {
	g.mu.Lock()
	b := g.behave[name]
	b.oom = on
	g.behave[name] = b
	g.mu.Unlock()
	if !on {
		return
	}
	if in, err := g.running(name); err == nil {
		g.died(in, 137, true)
	}
}

// HoldRestarts keeps Docker's restart policy from starting the named
// container again after its game exits, as a slow restart would, so a
// test decides whether a look at the exit comes before the restart.
// Turning it off makes a restart that was held back now.
func (g *Game) HoldRestarts(name string, on bool) {
	g.mu.Lock()
	b := g.behave[name]
	b.holdRestart = on
	held := b.held
	if !on {
		b.held = ""
	}
	g.behave[name] = b
	g.mu.Unlock()
	if !on && held != "" {
		g.restart(held)
	}
}

// FailStartPortInUse makes the next start of the named container fail as
// Docker does when the host port is taken (see dockertest.PortInUseMessage).
func (g *Game) FailStartPortInUse(name, hostPort string) {
	g.daemon.FailStartPortInUse(name, hostPort)
}

// SetRCONRefuse makes RCON refuse every login, now and in later containers
// of that name, or accept them again.
func (g *Game) SetRCONRefuse(name string, on bool) {
	g.mu.Lock()
	b := g.behave[name]
	b.rconRefuse = on
	g.behave[name] = b
	g.mu.Unlock()
	if in, err := g.running(name); err == nil {
		in.setRefuse(on)
	}
}

// DropRCON closes the open RCON connections of the game in the named
// container, as a broken network would, and leaves its RCON listening: a
// client must connect, and log in, again.
func (g *Game) DropRCON(name string) error {
	in, err := g.running(name)
	if err != nil {
		return err
	}
	in.mu.Lock()
	conns := make([]net.Conn, 0, len(in.conns))
	for c := range in.conns {
		conns = append(conns, c)
	}
	in.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
	return nil
}

// SetSaveHangs makes /server-save answer as usual but never log that the
// save finished.
func (g *Game) SetSaveHangs(name string, on bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	b := g.behave[name]
	b.saveHangs = on
	g.behave[name] = b
}

// SetBlankTime makes /time in the named container answer with an empty
// line, as a real game does on a map that has not yet run a second.
func (g *Game) SetBlankTime(name string, on bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	b := g.behave[name]
	b.blankTime = on
	g.behave[name] = b
}

// PreviewMode is how the fake game's preview containers end.
type PreviewMode string

// The modes of SetPreviewMode.
const (
	PreviewOK    PreviewMode = "ok"   // draw the pictures and exit 0
	PreviewFails PreviewMode = "fail" // exit 1 without drawing
	PreviewHangs PreviewMode = "hang" // keep running until killed
	PreviewSlow  PreviewMode = "slow" // draw and exit 0 after PreviewSlowDelay
	// PreviewOOM is the out-of-memory killer ending the container: exit 137
	// with OOMKilled, without drawing.
	PreviewOOM PreviewMode = "oom"
	// PreviewNoPatches is PreviewOK, but a resource count finds no patches,
	// as on a planet whose resources are tiles.
	PreviewNoPatches PreviewMode = "no-patches"
	// PreviewModCrash is PreviewOK, but a mod settings run fails in the
	// script of the world's first enabled mod that is not the game's own,
	// as a mod that crashes in its data stage does (issue 965).
	PreviewModCrash PreviewMode = "mod-crash"
	// PreviewModConflict makes every preview run fail as a data-stage clash
	// between mods does: the world's first enabled mod that is not the
	// game's own removed a technology another mod needs (SPEC 8.7).
	PreviewModConflict PreviewMode = "mod-conflict"
	// PreviewLongLine makes every preview run fail with an error line that
	// names no mod and holds a long word with no break in it, as a path
	// can be, for the pages' narrowest width (SPEC 17.4).
	PreviewLongLine PreviewMode = "long-line"
	// PreviewMapCut is PreviewOK, but a factory map run writes what the helper
	// mod writes when its limits are reached: a surface drawn partway and
	// charted surfaces left off the map (SPEC 5.16).
	PreviewMapCut PreviewMode = "map-cut"
)

// SetPreviewMode sets how later preview containers end (SPEC 5.6). The
// default is PreviewOK.
func (g *Game) SetPreviewMode(mode PreviewMode) error {
	switch mode {
	case PreviewOK, PreviewFails, PreviewHangs, PreviewSlow, PreviewOOM, PreviewNoPatches, PreviewModCrash, PreviewModConflict, PreviewLongLine, PreviewMapCut:
	default:
		return fmt.Errorf("a preview mode is %q, %q, %q, %q, %q, %q, %q, %q, %q or %q",
			PreviewOK, PreviewFails, PreviewHangs, PreviewSlow, PreviewOOM, PreviewNoPatches, PreviewModCrash, PreviewModConflict, PreviewLongLine, PreviewMapCut)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.preview = mode
	return nil
}

// SetImage makes an image present or missing.
func (g *Game) SetImage(ref string, present bool) {
	if present {
		g.daemon.AddImage(ref)
	} else {
		g.daemon.RemoveImage(ref)
	}
}

// FailPull makes every pull of ref fail: with message inside the reply, the
// way a registry error comes, or, when message is "", as a tag the registry
// does not have (SPEC 10.3).
func (g *Game) FailPull(ref, message string) {
	if message == "" {
		g.daemon.FailPullNotFound(ref)
		return
	}
	g.daemon.FailPull(ref, message)
}

// HoldPulls makes every pull wait before it ends, as a large download
// does, until it is called again with false.
func (g *Game) HoldPulls(on bool) { g.daemon.HoldPulls(on) }

// ContainerState is what State reports about one container.
type ContainerState struct {
	Name         string   `json:"name"`
	ID           string   `json:"id"`
	Image        string   `json:"image"`
	Status       string   `json:"status"` // created, running or exited
	ExitCode     int      `json:"exit_code"`
	RestartCount int      `json:"restart_count"`
	IP           string   `json:"ip"` // where RCON listens, while running
	Players      []string `json:"players"`
	Commands     []string `json:"commands"` // RCON commands received, over all containers of this name
	// RCONLogins counts the RCON connections on which a client sent
	// anything, over all containers of this name. An RCON client's first
	// packet is its login, so this is the login attempts, refused ones too:
	// a test can tell that no password was sent.
	RCONLogins int  `json:"rcon_logins"`
	CrashLoop  bool `json:"crash_loop"`
	RCONRefuse bool `json:"rcon_refuse"`
	SaveHangs  bool `json:"save_hangs"`
	OOM        bool `json:"oom"`
	// AchievementsDisabled is true once a Lua console command has run in this
	// world (the first one only warns).
	AchievementsDisabled bool `json:"achievements_disabled"`
}

// State is the whole fake, for tests to read.
type State struct {
	Containers []ContainerState `json:"containers"`
	// Sidecar is the seeded VPN sidecar (Config.Sidecar), null without one.
	// Containers leaves it out, as it leaves out the self container.
	Sidecar *SidecarState `json:"sidecar"`
	Calls   []string      `json:"calls"` // every Docker call received, as "METHOD /path"
	// GameCreates names every create asked for of a game server container,
	// in order: Calls less the one-off containers (gameenv.LabelPreview),
	// such as a read of a save's players.
	GameCreates []string `json:"game_creates"`
}

// State returns a snapshot.
func (g *Game) State() State {
	out := State{Containers: []ContainerState{}, Calls: []string{}, GameCreates: []string{}, Sidecar: g.sidecarState()}
	for _, c := range g.daemon.Containers() {
		if c.ID == g.selfID || (out.Sidecar != nil && c.ID == out.Sidecar.ID) {
			continue
		}
		cs := ContainerState{
			Name: c.Name, ID: c.ID, Image: c.Spec.Image, Status: c.Status,
			ExitCode: c.ExitCode, RestartCount: c.RestartCount,
			Players: []string{}, Commands: []string{},
		}
		g.mu.Lock()
		b := g.behave[c.Name]
		cs.CrashLoop, cs.RCONRefuse, cs.SaveHangs = b.crashLoop, b.rconRefuse, b.saveHangs
		cs.OOM, cs.AchievementsDisabled = b.oom, b.luaCommands >= 2
		cs.Commands = append(cs.Commands, g.commands[c.Name]...)
		cs.RCONLogins = g.logins[c.Name]
		in := g.insts[c.ID]
		if in != nil {
			cs.IP = in.ip
		}
		g.mu.Unlock()
		if in != nil {
			in.mu.Lock()
			cs.Players = append(cs.Players, in.players...)
			in.mu.Unlock()
		}
		out.Containers = append(out.Containers, cs)
	}
	for _, c := range g.daemon.Calls() {
		out.Calls = append(out.Calls, c.Method+" "+c.Path)
	}
	for _, c := range g.daemon.Creates() {
		if _, oneOff := c.Spec.Labels[gameenv.LabelPreview]; !oneOff {
			out.GameCreates = append(out.GameCreates, c.Name)
		}
	}
	return out
}

// hookRequest is the JSON body of every hook call. Each hook reads the
// fields it needs.
type hookRequest struct {
	Name   string `json:"name"`   // container name
	Player string `json:"player"` // join, leave
	Ref    string `json:"ref"`    // image: the full reference
	Code   int    `json:"code"`   // crash: exit code, 1 when left out
	OOM    bool   `json:"oom"`    // crash: the out-of-memory killer did it
	On     bool   `json:"on"`     // crash-loop, rcon-refuse, save-hangs, blank-time, image, pull-hold
	Mode   string `json:"mode"`   // preview-mode
	Text   string `json:"text"`   // chat; pull-fail: the daemon's message
	Count  int    `json:"count"`  // chat-many: how many lines, text0 and up
	Port   string `json:"port"`   // port-in-use: the host port that is taken; sidecar-port: the one published, "" for none
	Mod    string `json:"mod"`    // mod-crash: the mod's name
	Title  string `json:"title"`  // mod-crash: the mod's title, its name when left out
}

// HookHandler serves the test hooks over HTTP. Every hook is a POST with a
// JSON body (hookRequest) and answers 204, or 400 with {"error": "..."}.
// GET /state answers with State.
//
//	POST /crash         name, code, oom
//	POST /mod-crash     name, mod, title (a mod's script fails in the running game)
//	POST /crash-loop    name, on
//	POST /hold-restarts name, on (a crashed game stays down until turned off)
//	POST /join          name, player
//	POST /leave         name, player
//	POST /rcon-refuse   name, on
//	POST /save-hangs    name, on
//	POST /blank-time    name, on (/time answers with an empty line)
//	POST /image         ref, on (the image is present)
//	POST /pull-fail     ref, text (each pull fails with it; "" fails as a missing tag)
//	POST /pull-hold     on (each pull waits until turned off)
//	POST /chat          name, player, text
//	POST /chat-many     name, player, text (a prefix), count
//	POST /oom           name, on
//	POST /port-in-use   name, port (the next start of that name fails)
//	POST /preview-mode  mode ("ok", "fail", "hang", "slow", "oom", "no-patches", "mod-crash", "mod-conflict", "long-line" or "map-cut")
//	POST /save-players  tick, players, drop_mod, raw; or reset (see SetSavePlayers)
//	POST /sidecar-port  port (publish 34197/udp on it; "" stops publishing)
//	POST /sidecar-restart  (the sidecar restarts; shared games' RCON stops)
func (g *Game) HookHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /state", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(g.State())
	})
	hook := func(path string, do func(hookRequest) error) {
		mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
			var req hookRequest
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
			dec.DisallowUnknownFields()
			err := dec.Decode(&req)
			if err == nil {
				err = do(req)
			}
			if err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}
	hook("/crash", func(q hookRequest) error {
		if q.Code == 0 {
			q.Code = 1
		}
		return g.Crash(q.Name, q.Code, q.OOM)
	})
	hook("/mod-crash", func(q hookRequest) error { return g.ModCrash(q.Name, q.Mod, q.Title) })
	hook("/crash-loop", func(q hookRequest) error { g.SetCrashLoop(q.Name, q.On); return nil })
	hook("/hold-restarts", func(q hookRequest) error { g.HoldRestarts(q.Name, q.On); return nil })
	hook("/join", func(q hookRequest) error { return g.Join(q.Name, q.Player) })
	hook("/leave", func(q hookRequest) error { return g.Leave(q.Name, q.Player) })
	hook("/chat", func(q hookRequest) error { return g.Chat(q.Name, q.Player, q.Text) })
	hook("/chat-many", func(q hookRequest) error { return g.ChatMany(q.Name, q.Player, q.Text, q.Count) })
	hook("/oom", func(q hookRequest) error { g.SetOOM(q.Name, q.On); return nil })
	hook("/port-in-use", func(q hookRequest) error {
		if q.Name == "" || q.Port == "" {
			return errors.New("a port-in-use failure needs a name and a port")
		}
		g.FailStartPortInUse(q.Name, q.Port)
		return nil
	})
	hook("/rcon-refuse", func(q hookRequest) error { g.SetRCONRefuse(q.Name, q.On); return nil })
	hook("/save-hangs", func(q hookRequest) error { g.SetSaveHangs(q.Name, q.On); return nil })
	hook("/blank-time", func(q hookRequest) error { g.SetBlankTime(q.Name, q.On); return nil })
	hook("/sidecar-port", func(q hookRequest) error { return g.SetSidecarPort(q.Port) })
	hook("/sidecar-restart", func(hookRequest) error { return g.RestartSidecar() })
	hook("/preview-mode", func(q hookRequest) error { return g.SetPreviewMode(PreviewMode(q.Mode)) })
	mux.Handle("POST /save-players", savePlayersHook())
	hook("/pull-fail", func(q hookRequest) error {
		if q.Ref == "" {
			return errors.New("a failed pull needs a ref")
		}
		g.FailPull(q.Ref, q.Text)
		return nil
	})
	hook("/pull-hold", func(q hookRequest) error { g.HoldPulls(q.On); return nil })
	hook("/image", func(q hookRequest) error {
		if q.Ref == "" {
			return errors.New("an image needs a ref")
		}
		g.SetImage(q.Ref, q.On)
		return nil
	})
	return mux
}
