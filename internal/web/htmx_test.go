package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Only the World page's activity block is the poll; any other htmx request,
// such as a form swapping <main> in place, is not.
func TestActivityPoll(t *testing.T) {
	for _, c := range []struct {
		name    string
		headers map[string]string
		want    bool
	}{
		{"plain load", nil, false},
		{"the poll", map[string]string{"HX-Request": "true", "HX-Trigger": worldActivityID}, true},
		{"a form swap", map[string]string{"HX-Request": "true", "HX-Trigger": "rename-submit"}, false},
		{"htmx with no trigger id", map[string]string{"HX-Request": "true"}, false},
		{"a trigger id without htmx", map[string]string{"HX-Trigger": worldActivityID}, false},
	} {
		r := httptest.NewRequest(http.MethodGet, "/worlds/base", nil)
		for k, v := range c.headers {
			r.Header.Set(k, v)
		}
		if got := activityPoll(r); got != c.want {
			t.Errorf("%s: activityPoll = %v, want %v", c.name, got, c.want)
		}
	}
}

// The World page's poll names the element activityPoll looks for.
func TestWorldActivityPollID(t *testing.T) {
	src, err := templateFS.ReadFile("templates/world.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), `<div id="`+worldActivityID+`"{{if .Working}} hx-get=`) {
		t.Errorf("world.html has no polling element with id %q", worldActivityID)
	}
}

// A form swapped in place follows its redirect with an htmx request; that
// answer is the whole page, with the players of the save, and never asks
// for a refresh. Only the activity block's poll gets the refresh.
func TestWorldPageInPlaceAnswer(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	id, _ := hn.worlds.Create(context.Background(), "Base", "2.0.72", true)
	swap := hn.get("/worlds/"+id+"?renamed=Base", withCookie(c), withHeader("HX-Request", "true"))
	if swap.Header().Get("HX-Refresh") != "" {
		t.Error("an in-place answer asked for a refresh")
	}
	body := swap.Body.String()
	for _, want := range []string{`id="save-players"`, `id="main"`, "Renamed to Base."} {
		if !strings.Contains(body, want) {
			t.Errorf("an in-place answer lacks %q", want)
		}
	}
	poll := hn.get("/worlds/"+id, withCookie(c), withHeader("HX-Request", "true"), withHeader("HX-Trigger", worldActivityID))
	if poll.Header().Get("HX-Refresh") != "true" {
		t.Error("the poll after the action ended did not ask for a refresh")
	}
	if strings.Contains(poll.Body.String(), `id="save-players"`) {
		t.Error("the poll read the players of the save")
	}
}

// Only the review page's own fix and remove links redraw the plan; a form
// swapping <main> in place that lands on the page wants all of it.
func TestPlanRedraw(t *testing.T) {
	for _, c := range []struct {
		name    string
		headers map[string]string
		want    bool
	}{
		{"plain load", nil, false},
		{"a redraw of the plan", map[string]string{"HX-Request": "true", "HX-Target": modPlanID}, true},
		{"an in-place upload", map[string]string{"HX-Request": "true", "HX-Target": "main"}, false},
		{"htmx with no target", map[string]string{"HX-Request": "true"}, false},
		{"a target without htmx", map[string]string{"HX-Target": modPlanID}, false},
	} {
		r := httptest.NewRequest(http.MethodGet, "/worlds/base/mods/plan", nil)
		for k, v := range c.headers {
			r.Header.Set(k, v)
		}
		if got := planRedraw(r); got != c.want {
			t.Errorf("%s: planRedraw = %v, want %v", c.name, got, c.want)
		}
	}
}

// Every link that redraws the plan with a GET targets the element
// planRedraw looks for.
func TestPlanRedrawTarget(t *testing.T) {
	src, err := templateFS.ReadFile("templates/modplan.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(src)
	if !strings.Contains(page, `<div id="`+modPlanID+`"`) {
		t.Errorf("modplan.html has no element with id %q", modPlanID)
	}
	if !strings.Contains(page, `hx-target="#`+modPlanID+`"`) {
		t.Errorf("modplan.html redraws nothing into #%s", modPlanID)
	}
}
