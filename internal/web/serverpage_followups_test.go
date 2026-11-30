package web

import (
	"bufio"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/world"
)

// adminListUnreadableText is what the players panel says of an admin list
// it cannot read.
const adminListUnreadableText = "Foreman cannot read the admin list, server-adminlist.json, so Make admin and Remove admin are not offered. The details are in Foreman&#39;s log."

// SPEC 8.2, 8.3: an admin list the page cannot parse is logged, and the
// players panel says it cannot be read, rather than drop Make admin and
// Remove admin without a word.
func TestUnreadableAdminListIsLoggedAndSaid(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.startRunning()
	g.join(id, "alice")
	g.writeConfig(id, world.ServerAdminListFile, `{"not": "a list"}`)
	body := g.waitPage("alice")
	g.wantContains("server page", body, adminListUnreadableText)
	g.wantMissing("server page", body, ">Make admin<", ">Remove admin<")
	// The note describes each of the player's actions for a screen reader
	// (SPEC 17), not an unnamed group, which would be read as a bare
	// "grouping".
	described := regexp.MustCompile(`<(?:button|a) [^>]*aria-describedby="server-players-adminlist"`).FindAllString(body, -1)
	if n := strings.Count(body, `aria-describedby="server-players-adminlist"`); n < 2 || len(described) != n {
		t.Errorf("%d of %d descriptions are on the player's actions:\n%s", len(described), n, body)
	}
	g.wantMissing("server page", body, `role="group" aria-describedby="server-players-adminlist"`)
	if logs := g.logs.String(); !strings.Contains(logs, world.ServerAdminListFile) {
		t.Errorf("the unreadable admin list was not logged:\n%s", logs)
	}

	// A list that reads again brings the buttons back and drops the note.
	g.writeConfig(id, world.ServerAdminListFile, `[]`)
	body = g.get(PathServer)
	g.wantContains("server page", body, ">Make admin<")
	g.wantMissing("server page", body, adminListUnreadableText, "server-players-adminlist")
}

// SPEC 16.3: renaming the active world shows the new name on an open
// Server page, without a reload.
func TestRenameShowsOnAnOpenServerPage(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	resp, r := g.eventsAfterRegions(t, id)
	defer func() { _ = resp.Body.Close() }()
	// The pages the stream serves name the world in the crumb's current
	// step, which the stream replaces by its id.
	for _, path := range []string{PathServer, PathConsole, PathChat} {
		if page := g.get(path); !strings.Contains(page, `<span aria-current="page" id="crumb-current">Base</span>`) {
			t.Errorf("%s: the crumb's world name has no id to replace:\n%s", path, page)
		}
	}
	rep := g.post(worldPath(id)+"/rename", url.Values{"name": {"Renamed base"}})
	if rep.StatusCode != http.StatusSeeOther {
		t.Fatalf("rename: %d\n%s", rep.StatusCode, rep.body)
	}
	done := make(chan string, 1)
	go func() {
		for {
			name, data, err := readEvent(t, r)
			if err != nil {
				close(done)
				return
			}
			// The crumb's world name travels with the heading, so the
			// Server, Console and Chat pages all show the new name.
			if name == "facts" && strings.Contains(data, `<span id="server-title" hx-swap-oob="innerHTML">Renamed base`) &&
				strings.Contains(data, `<span id="crumb-current" hx-swap-oob="innerHTML">Renamed base</span>`) {
				done <- data
				return
			}
		}
	}()
	select {
	case _, ok := <-done:
		if !ok {
			t.Fatal("the stream ended before it showed the new name")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the open Server page never showed the new name")
	}
}

// SPEC 7, 7.3, 17.9: every refused start, restart, switch, update and mod
// change is headed as refused and shows the step list of what ran, the
// check that refused it, with the refusal in it, whether or not the
// controller began an operation first.
func TestEveryRefusalListsWhatRan(t *testing.T) {
	refusal := game.Refusal(&game.PrecheckError{Check: world.PreCheck{Problems: []world.Problem{{Text: "The save is from a newer game."}}}})
	for _, c := range []struct {
		action, heading string
		edit            func(*ServerPage)
	}{
		{game.AuditStart, "Start refused", func(p *ServerPage) {
			p.Status.Operation = &game.Operation{Action: game.AuditStart, Done: true, Error: refusal.Error(), Steps: []game.Step{
				{Name: game.StepCheck, State: game.StepFailed}, {Name: game.StepImage, State: game.StepSkipped},
			}}
		}},
		{game.AuditStart, "Start refused", func(*ServerPage) {}},
		{game.AuditRestart, "Restart refused", func(p *ServerPage) {
			// The last operation that ran, long before the refusal.
			p.Status.Operation = &game.Operation{Action: game.AuditStart, Done: true, Steps: []game.Step{{Name: game.StepCheck, State: game.StepDone}}}
		}},
		{game.AuditSwitch, "Switch from Base to Second refused", func(p *ServerPage) {
			p.World.Name = "Base"
			p.Result.Target, p.Result.From = "second", "base"
			p.WorldNames = map[string]string{"base": "Base", "second": "Second"}
		}},
		{game.AuditUpdate, "Update refused", func(p *ServerPage) { p.Result.Version = "2.1.25" }},
		{game.AuditMods, "Mod change refused", func(*ServerPage) {}},
	} {
		p := serverCase(game.StateRunning, func(p *ServerPage) {
			p.Result, p.HaveResult = actionResult{Action: c.action, Err: refusal, At: scheduleNow}, true
			c.edit(p)
		})
		html := controlHTML(t, p)
		if n := strings.Count(html, `class="op-heading"`); n != 1 || !strings.Contains(html, `<h2 class="op-heading">`+c.heading+`</h2>`) {
			t.Errorf("%s: %d step lists, want one titled %q:\n%s", c.action, n, c.heading, html)
		}
		i := strings.Index(html, `<ol class="steps"`)
		if i < 0 {
			continue
		}
		steps := html[i:]
		steps = steps[:strings.Index(steps, "</ol>")]
		if !strings.Contains(steps, "Refused</span> <span class=\"step-name\">Check the world") || !strings.Contains(steps, "The save is from a newer game.") {
			t.Errorf("%s: the list lacks the refused check with the refusal in it:\n%s", c.action, steps)
		}
		if strings.Contains(steps, "Skipped") || strings.Count(steps, "<li") != 1 {
			t.Errorf("%s: the list shows steps that never ran:\n%s", c.action, steps)
		}
	}
}

// SPEC 16.3: a rename made after a stream read its world, and before it
// began to listen, still reaches the page. The stream listens before it
// reads the world, so the rename wakes it, instead of waiting for something
// else to. The rename runs where a stream's opening read has ended
// (streamOpenRead), the gap between the read and the listening.
func TestRenameBetweenTheStreamsReadAndItsListening(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	var once sync.Once
	old := streamOpenRead
	streamOpenRead = func() {
		once.Do(func() {
			if rep := g.post(worldPath(id)+"/rename", url.Values{"name": {"Renamed base"}}); rep.StatusCode != http.StatusSeeOther {
				t.Errorf("rename: %d\n%s", rep.StatusCode, rep.body)
			}
		})
	}
	t.Cleanup(func() { streamOpenRead = old })
	resp := g.openEvents(id, true)
	defer func() { _ = resp.Body.Close() }()
	r := bufio.NewReader(resp.Body)
	done := make(chan bool, 1)
	go func() {
		for {
			name, data, err := readEvent(t, r)
			if err != nil {
				done <- false
				return
			}
			if name == "facts" && strings.Contains(data, `<span id="server-title" hx-swap-oob="innerHTML">Renamed base`) {
				done <- true
				return
			}
		}
	}()
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("the stream ended before it showed the new name")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a rename between the stream's read and its listening never showed")
	}
}
