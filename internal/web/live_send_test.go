package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
)

// reEventName and reAnnounceSay read a live send's events back: which events
// went, in order, and what #announcer and a reload were told to say.
var (
	reEventName   = regexp.MustCompile(`(?m)^event: (\S+)$`)
	reAnnounceSay = regexp.MustCompile(`innerHTML:#announcer">([^<]*)</div>`)
	reMovedSay    = regexp.MustCompile(`(?m)^event: moved\ndata: (.*)$`)
)

// liveSendSummary is one send as the browser sees it: the events in order,
// then what was said and what a reload carries.
func liveSendSummary(body string) string {
	var names []string
	for _, m := range reEventName.FindAllStringSubmatch(body, -1) {
		names = append(names, m[1])
	}
	out := strings.Join(names, ",")
	if m := reAnnounceSay.FindStringSubmatch(body); m != nil {
		out += " | say: " + m[1]
	}
	if m := reMovedSay.FindStringSubmatch(body); m != nil {
		out += " | moved: " + m[1]
	}
	return out
}

// SPEC 16.3, DESIGN 6 and 7.5: what each send of a live stream writes and
// says, step by step, for the cases a stream meets.
func TestLiveSendTable(t *testing.T) {
	r := newTestRenderer(t)
	state := func(s game.State) ServerPage { return serverCase(s, func(*ServerPage) {}) }
	failedStart := serverCase(game.StateStopped, func(p *ServerPage) {
		p.Result, p.HaveResult = actionResult{Action: game.AuditStart, Err: game.ErrStartFailed, At: scheduleNow}, true
	})
	snap := serverCase(game.StateStopped, func(p *ServerPage) {
		p.Result, p.HaveResult = actionResult{Action: actionSnapshot, Taken: "Manual", At: scheduleNow}, true
	})
	snapRunning := serverCase(game.StateRunning, func(p *ServerPage) {
		p.Result, p.HaveResult = actionResult{Action: actionSnapshot, Taken: "Manual", At: scheduleNow}, true
	})
	players := func(names ...string) ServerPage {
		return serverCase(game.StateRunning, func(p *ServerPage) {
			p.PlayersKnown = true
			for _, n := range names {
				p.Players = append(p.Players, game.Player{Name: n, Duration: time.Minute})
			}
		})
	}
	// A running game whose players could not be read lists nobody, and
	// says nothing of who is online.
	unread := serverCase(game.StateRunning, func(p *ServerPage) { p.PlayersError = true })
	op := func(id uint64, done bool) ServerPage {
		return serverCase(game.StateRunning, func(p *ServerPage) {
			p.Status.Operation = &game.Operation{Action: game.AuditMods, Done: done, ID: id}
		})
	}
	moved := serverCase(game.StateStopped, func(p *ServerPage) {
		p.Status.Operation = &game.Operation{Action: game.AuditSwitch, Done: true, ID: 4, Switch: &game.SwitchInfo{From: "base", To: "bravo", Presented: true}}
		p.Result, p.HaveResult = actionResult{Action: game.AuditSwitch, At: scheduleNow}, true
	})
	for _, tc := range []struct {
		name  string
		setup func(*liveStream)
		pages []ServerPage
		want  []string
	}{
		{"state changes", nil, []ServerPage{state(game.StateStopped), state(game.StateStarting), state(game.StateStarting), state(game.StateRunning)}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps",
			"facts,players,control,announce | say: Server is now starting",
			"",
			"facts,players,control,announce | say: Server is now running",
		}},
		{"shown state differs", func(l *liveStream) { l.shown = game.StateStopped }, []ServerPage{state(game.StateRunning)}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps,announce | say: Server is now running",
		}},
		{"shown state same", func(l *liveStream) { l.shown = game.StateRunning }, []ServerPage{state(game.StateRunning)}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps",
		}},
		{"blocked start", nil, []ServerPage{state(game.StateRunning), state(game.StateCrashLooping)}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps",
			"facts,control,announce | say: Server is now crash-looping Start server is replaced by Try to start again, for after the world is fixed.",
		}},
		{"failed start", nil, []ServerPage{state(game.StateStopped), failedStart, failedStart}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps",
			"control,announce | say: Error: The game did not start.",
			"",
		}},
		{"failure the page lacks", func(l *liveStream) { l.failKnown = true }, []ServerPage{failedStart}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps,announce | say: Error: The game did not start.",
		}},
		{"failure the page shows", func(l *liveStream) { l.failKnown, l.shownFail = true, failedStart.failureKey() }, []ServerPage{failedStart}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps",
		}},
		{"toast", nil, []ServerPage{state(game.StateStopped), snap, snap}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps",
			"toast",
			"",
		}},
		// The players panel goes too: a stopped game's panel knows nobody is
		// on, a running one's not yet read does not, and the panel carries
		// which for the stream's address (SPEC 16.3).
		{"toast with a state", nil, []ServerPage{state(game.StateStopped), snapRunning}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps",
			"facts,players,control,toast,announce | say: Done: Foreman took the snapshot &#34;Manual&#34; of &lt;b&gt;nnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnn&lt;/b&gt;. Finished at 2026-11-12 04:00 UTC. Server is now running",
		}},
		{"players", nil, []ServerPage{players("alice"), players("alice", "bob"), players("bob")}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps",
			"facts,players,announce | say: bob joined.",
			"facts,players,announce | say: alice left.",
		}},
		// The first send reads out who joined or left since the page was
		// drawn, against the list the page names (SPEC 8.1, 16.3).
		{"join before the stream", func(l *liveStream) {
			l.shown, l.shownOnline, l.onlineKnown = game.StateRunning, []string{"alice"}, true
		}, []ServerPage{players("alice", "carol")}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps,announce | say: carol joined.",
		}},
		{"leave before the stream", func(l *liveStream) {
			l.shown, l.shownOnline, l.onlineKnown = game.StateRunning, []string{"alice", "carol"}, true
		}, []ServerPage{players("alice")}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps,announce | say: carol left.",
		}},
		{"join after a start the page did not show", func(l *liveStream) { l.shown, l.shownOnline, l.onlineKnown = game.StateStopped, nil, true }, []ServerPage{players("carol")}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps,announce | say: Server is now running carol joined.",
		}},
		{"page shows who is online", func(l *liveStream) {
			l.shown, l.shownOnline, l.onlineKnown = game.StateRunning, []string{"Alice"}, true
		}, []ServerPage{players("alice"), players("alice", "bob")}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps",
			"facts,players,announce | say: bob joined.",
		}},
		{"page names no list", func(l *liveStream) { l.shown = game.StateRunning }, []ServerPage{players("alice", "carol")}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps",
		}},
		{"stopped since the page", func(l *liveStream) {
			l.shown, l.shownOnline, l.onlineKnown = game.StateRunning, []string{"alice"}, true
		}, []ServerPage{state(game.StateStopped)}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps,announce | say: Server is now stopped",
		}},
		// A failed read of the players lists nobody, but nobody left: the
		// next good read says nothing either (SPEC 8.1, 16.3).
		{"players not read", nil, []ServerPage{players("alice", "bob"), unread, players("alice", "bob")}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps",
			"facts,players",
			"facts,players",
		}},
		{"players not read as the stream opens", func(l *liveStream) {
			l.shown, l.shownOnline, l.onlineKnown = game.StateRunning, []string{"alice"}, true
		}, []ServerPage{unread, players("alice")}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps",
			"facts,players",
		}},
		// One update can take the game from starting to running with a
		// player already on.
		{"join as the game starts", nil, []ServerPage{state(game.StateStarting), players("carol")}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps",
			"facts,players,control,announce | say: Server is now running carol joined.",
		}},
		// From a state that lists nobody without knowing, a running game's
		// players are not news.
		{"running after unknown", nil, []ServerPage{state(game.StateUnknown), players("carol")}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps",
			"facts,players,control,announce | say: Server is now running",
		}},
		{"operation ends", nil, []ServerPage{op(1, false), op(1, true), op(1, true), op(2, true)}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps",
			"control,mods",
			"",
			"mods",
		}},
		{"moved", nil, []ServerPage{state(game.StateStopped), moved, moved}, []string{
			"active,facts,playtime,saveplayers,loads,schedule,disk,players,control,snaps",
			"facts,mods,toast,moved | moved: bravo is now the active world. The worlds are switched.",
			"",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &liveStream{render: r, sent: map[string]string{}}
			if tc.setup != nil {
				tc.setup(l)
			}
			rec := httptest.NewRecorder()
			l.w, l.rc = rec, http.NewResponseController(rec)
			var got []string
			for _, p := range tc.pages {
				rec.Body.Reset()
				if err := l.send(p); err != nil {
					t.Fatal(err)
				}
				got = append(got, liveSendSummary(rec.Body.String()))
			}
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("sends:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}
