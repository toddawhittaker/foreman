package web

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/toddawhittaker/foreman/internal/notify"
	"github.com/toddawhittaker/foreman/internal/secret"
	"github.com/toddawhittaker/foreman/internal/store"
)

// hookToken is the secret part of a test address: no page, log line or
// audit entry may hold it (SPEC 14.8).
const hookToken = "hook-token-SECRET-4417" //nolint:gosec // a made-up address part, to prove it never leaks

var hookURL = "https://discord.com/api/webhooks/123/" + hookToken

// offlineResolver finds no name, so a webhook saved in a test asks no real
// name server.
func offlineResolver(_ context.Context, host string) ([]netip.Addr, error) {
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

// notifyHarness is a harness whose handler has a notifier built as main
// builds it, from the environment's secret key.
type notifyHarness struct {
	*harness
	n *notify.Notifier
}

func newNotifyHarness(t *testing.T, env map[string]string) *notifyHarness {
	t.Helper()
	hn := newHarness(t, env)
	n, err := notify.New(hn.store, hn.cfg.SecretKey, hn.slog)
	if err != nil {
		t.Fatal(err)
	}
	n.UseResolver(offlineResolver)
	h, err := NewHandler(Deps{Config: hn.cfg, Store: hn.store, Worlds: hn.worlds, Game: hn.game, Notifier: n, Log: hn.slog, Now: hn.clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	hn.h = h
	return &notifyHarness{harness: hn, n: n}
}

func hookForm(preset, raw string, events ...string) url.Values {
	if events == nil {
		for _, e := range notify.Events {
			events = append(events, string(e))
		}
	}
	return url.Values{"preset": {preset}, "url": {raw}, "events": events, "lang": {"en"}}
}

// webhookRevision is the webhook's revision as an editor opening it now
// reads it.
func webhookRevision(t *testing.T, n *notify.Notifier, id int64) int64 {
	t.Helper()
	w, err := n.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return w.Revision
}

// postEdit posts an edit of the webhook as its form, opened just now,
// would: with the revision it was drawn from.
func (nh *notifyHarness) postEdit(id int64, form url.Values, mods ...func(*http.Request)) *httptest.ResponseRecorder {
	nh.t.Helper()
	form.Set("revision", strconv.FormatInt(webhookRevision(nh.t, nh.n, id), 10))
	return nh.post(webhookPath(id), form, mods...)
}

// wantNoAddress fails when the page, the log or the audit log holds the token.
func (nh *notifyHarness) wantNoAddress(where, body string) {
	nh.t.Helper()
	if strings.Contains(body, hookToken) {
		nh.t.Errorf("%s shows the address", where)
	}
	if strings.Contains(nh.logs.String(), hookToken) {
		nh.t.Errorf("the log holds the address after %s", where)
	}
	list, _ := nh.store.ListAudit(context.Background(), store.AuditFilter{Limit: 100})
	for _, e := range list {
		if strings.Contains(e.Detail, hookToken) {
			nh.t.Errorf("an audit entry holds the address after %s", where)
		}
	}
}

var (
	reTokenEventChecked = regexp.MustCompile(`id="webhook-event-token-expiring"[^>]*checked`)
	reValueAttr         = regexp.MustCompile(`<input id="webhook-url"[^>]*value=`)
)

// eventsOtherThan is every event id but the ones named, as a browser posts
// the boxes still ticked.
func eventsOtherThan(skip ...notify.Event) []string {
	var out []string
next:
	for _, e := range notify.Events {
		for _, s := range skip {
			if e == s {
				continue next
			}
		}
		out = append(out, string(e))
	}
	return out
}

func TestNotificationsNeedSignIn(t *testing.T) {
	nh := newNotifyHarness(t, map[string]string{"FOREMAN_SECRET_KEY": acctKey})
	for _, p := range []string{PathNotifications, PathNotifications + "/new", PathNotifications + "/1", PathNotifications + "/1/delete"} {
		nh.wantRedirect(nh.get(p), PathSetup)
	}
	nh.wantRedirect(nh.post(PathNotifications+"/new", hookForm("discord", hookURL)), PathSetup)
	if list, _ := nh.n.List(context.Background()); len(list) != 0 {
		t.Errorf("a signed-out post added %v", list)
	}
}

// DESIGN 8.16: without the key the page is a note and a link, no form.
func TestNotificationsWithoutKey(t *testing.T) {
	nh := newNotifyHarness(t, nil)
	c := nh.signIn()
	body := nh.get(PathNotifications, withCookie(c)).Body.String()
	if !strings.Contains(body, "<code>FOREMAN_SECRET_KEY</code>") || !strings.Contains(body, `id="act-back"`) {
		t.Errorf("no note\n%s", body)
	}
	if strings.Contains(body, "act-webhook-add") || strings.Contains(body, "<form method=\"post\" action=\"/settings/notifications") {
		t.Errorf("the page offers a form\n%s", body)
	}
	nh.wantRedirect(nh.get(PathNotifications+"/new", withCookie(c)), PathNotifications)
	nh.wantRedirect(nh.post(PathNotifications+"/new", hookForm("discord", hookURL), withCookie(c)), PathNotifications)
	nh.wantNoAddress("a post without a key", "")
}

// SPEC 8.10, 8.11, 14.8: add, list, edit and delete. Only the preset and
// host are ever shown, every change is audited, and none holds the address.
func TestWebhookLifecycle(t *testing.T) {
	nh := newNotifyHarness(t, map[string]string{"FOREMAN_SECRET_KEY": acctKey})
	c := nh.signIn()
	ctx := context.Background()

	body := nh.get(PathNotifications, withCookie(c)).Body.String()
	if !strings.Contains(body, `id="notify-empty"`) || !strings.Contains(body, `id="act-webhook-add"`) {
		t.Errorf("empty list\n%s", body)
	}
	// The form defaults to Discord, every event and the admin's language.
	form := nh.get(PathNotifications+"/new", withCookie(c), withHeader("Accept-Language", "de")).Body.String()
	if !strings.Contains(form, `value="discord" id="preset-discord" checked`) || strings.Count(form, `name="events"`) != len(notify.Events) {
		t.Errorf("form defaults\n%s", form)
	}
	if strings.Count(form, "checked") != 1+len(notify.Events)-1 || reTokenEventChecked.MatchString(form) {
		t.Errorf("want Discord and every event but the token reminder checked\n%s", form)
	}
	if !strings.Contains(form, `<option value="de" lang="de" selected>`) {
		t.Errorf("the language is not the admin's\n%s", form)
	}

	rec := nh.post(PathNotifications+"/new", hookForm("discord", hookURL), withCookie(c))
	nh.wantRedirect(rec, PathNotifications+"?done=added&host=discord.com&preset=discord")
	list, _ := nh.n.List(ctx)
	if len(list) != 1 || list[0].Host != "discord.com" || !list[0].AllOn() {
		t.Fatalf("stored %+v", list)
	}
	id := list[0].ID
	if got := nh.audits(AuditWebhookAdd); len(got) != 1 || got[0] != "alice  webhook 1: discord, discord.com" {
		t.Errorf("audit %q", got)
	}

	body = nh.get(PathNotifications+"?done=added&host=discord.com&preset=discord", withCookie(c)).Body.String()
	for _, want := range []string{
		"Added the Discord webhook to discord.com.", "1 webhook gets messages.", "All events",
		`<span class="ident" translate="no">discord.com</span>`, "Edit the Discord webhook to discord.com", "Delete the Discord webhook to discord.com",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("list lacks %q\n%s", want, body)
		}
	}
	nh.wantNoAddress("the list", body)

	// The edit form never holds the address; leaving it empty keeps it.
	edit := nh.get(webhookPath(id), withCookie(c)).Body.String()
	if reValueAttr.MatchString(edit) || !strings.Contains(edit, "The address is kept: Discord, discord.com.") {
		t.Errorf("edit form\n%s", edit)
	}
	nh.wantNoAddress("the edit form", edit)
	f := hookForm("discord", "", "crash", "low-disk")
	f.Set("lang", "fr")
	nh.wantRedirect(nh.postEdit(id, f, withCookie(c)), PathNotifications+"?done=saved&host=discord.com&preset=discord")
	got, _ := nh.n.Get(ctx, id)
	if got.Lang != "fr" || got.AllOn() || !got.On(notify.Crash) || !got.On(notify.LowDisk) || got.On(notify.Start) {
		t.Errorf("after edit %+v", got)
	}
	body = nh.get(PathNotifications, withCookie(c)).Body.String()
	if !strings.Contains(body, `<ul class="chips inline-row" role="list"><li>Crash</li><li>Low disk</li></ul>`) || !strings.Contains(body, `<dd lang="fr">Français</dd>`) {
		t.Errorf("list after edit\n%s", body)
	}
	if got := nh.audits(AuditWebhookChange); len(got) != 1 {
		t.Errorf("audit %q", got)
	}

	// Delete asks first, then removes it.
	confirm := nh.get(webhookPath(id)+"/delete", withCookie(c)).Body.String()
	for _, want := range []string{"Delete the Discord webhook to discord.com?", "Stop sending messages to it.", "Delete webhook", "Cancel, keep the webhook"} {
		if !strings.Contains(confirm, want) {
			t.Errorf("confirm lacks %q", want)
		}
	}
	nh.wantRedirect(nh.post(webhookPath(id)+"/delete", url.Values{}, withCookie(c)), PathNotifications+"?done=deleted&host=discord.com&preset=discord")
	if list, _ := nh.n.List(ctx); len(list) != 0 {
		t.Errorf("after delete %+v", list)
	}
	if got := nh.audits(AuditWebhookDelete); len(got) != 1 {
		t.Errorf("audit %q", got)
	}
	if rec := nh.get(webhookPath(id), withCookie(c)); rec.Code != http.StatusNotFound {
		t.Errorf("deleted webhook: %d", rec.Code)
	}
	nh.wantNoAddress("the whole run", "")
}

// DESIGN 8.16: a refused form names what to fix without echoing the
// address, and the field comes back empty.
func TestWebhookFormRefusals(t *testing.T) {
	nh := newNotifyHarness(t, map[string]string{"FOREMAN_SECRET_KEY": acctKey})
	c := nh.signIn()
	for _, tc := range []struct {
		form url.Values
		want string
	}{
		{hookForm("discord", ""), "Enter the webhook address."},
		{hookForm("discord", "ftp://discord.com/api/webhooks/1/"+hookToken), "Enter an address that starts with https:// or http://."},
		{hookForm("discord", "https://example.com/"+hookToken), "Enter a Discord webhook address."},
		{hookForm("ntfy", "https://ntfy.sh/"), "Enter the address of an ntfy topic"},
		{hookForm("generic", "https://u:"+hookToken+"@example.com/"), "without a user name or password"},
		{hookForm("generic", "https://example.com/a b"+hookToken), "Enter a whole web address"},
		{hookForm("generic", "https://example.com/"+strings.Repeat("a", 3000)+hookToken), "at most 2,048 characters"},
		{hookForm("discord", hookURL, "nonsense"), "Choose at least one event."},
		{hookForm("carrier-pigeon", hookURL), "Choose a service."},
	} {
		rec := nh.post(PathNotifications+"/new", tc.form, withCookie(c))
		body := rec.Body.String()
		if rec.Code != http.StatusBadRequest || !strings.Contains(body, tc.want) || !strings.Contains(body, `id="error-summary"`) {
			t.Errorf("%v: %d, want %q\n%s", tc.form, rec.Code, tc.want, body)
		}
		if reValueAttr.MatchString(body) {
			t.Errorf("%v: the address came back in the field", tc.form)
		}
		nh.wantNoAddress("a refused form", body)
	}
	// A good address refused for another field must be typed again.
	body := nh.post(PathNotifications+"/new", hookForm("discord", hookURL, "nonsense"), withCookie(c)).Body.String()
	if !strings.Contains(body, "Type the address again.") {
		t.Errorf("no retype message\n%s", body)
	}
	f := hookForm("discord", hookURL)
	f.Set("lang", "xx")
	if body := nh.post(PathNotifications+"/new", f, withCookie(c)).Body.String(); !strings.Contains(body, "Choose a language from the list.") {
		t.Errorf("bad language\n%s", body)
	}
	if list, _ := nh.n.List(context.Background()); len(list) != 0 {
		t.Errorf("a refused form stored %v", list)
	}
	if got := nh.audits(AuditWebhookAdd); len(got) != 0 {
		t.Errorf("a refused form was audited: %q", got)
	}
}

// Changing the service on the edit page needs the address again, since
// it is checked against the service.
func TestWebhookEditPresetNeedsAddress(t *testing.T) {
	nh := newNotifyHarness(t, map[string]string{"FOREMAN_SECRET_KEY": acctKey})
	c := nh.signIn()
	nh.post(PathNotifications+"/new", hookForm("discord", hookURL), withCookie(c))
	rec := nh.postEdit(1, hookForm("ntfy", ""), withCookie(c))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Type the address again to change the service.") {
		t.Errorf("%d\n%s", rec.Code, rec.Body)
	}
	nh.wantRedirect(nh.postEdit(1, hookForm("ntfy", "https://ntfy.sh/"+hookToken), withCookie(c)), PathNotifications+"?done=saved&host=ntfy.sh&preset=ntfy")
	nh.wantNoAddress("an edit", "")
}

func TestWebhookUnknownIDs(t *testing.T) {
	nh := newNotifyHarness(t, map[string]string{"FOREMAN_SECRET_KEY": acctKey})
	c := nh.signIn()
	for _, p := range []string{"/9", "/0", "/-1", "/abc", "/9/delete"} {
		if rec := nh.get(PathNotifications+p, withCookie(c)); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d", p, rec.Code)
		}
	}
	if rec := nh.post(PathNotifications+"/9/delete", url.Values{}, withCookie(c)); rec.Code != http.StatusNotFound {
		t.Errorf("POST delete: %d", rec.Code)
	}
}

// A Done message only names a known preset and a plain host.
func TestWebhookDoneIgnoresOddLinks(t *testing.T) {
	for _, q := range []string{"done=added&preset=evil&host=x.com", "done=added&preset=discord&host=<b>", "done=other&preset=discord&host=x.com"} {
		v, _ := url.ParseQuery(q)
		if m := webhookDone(v); !m.IsZero() {
			t.Errorf("%s: %v", q, m)
		}
	}
}

// SPEC 8.11: http:// is allowed, and the form says it is unencrypted.
func TestWebhookPlainHTTP(t *testing.T) {
	nh := newNotifyHarness(t, map[string]string{"FOREMAN_SECRET_KEY": acctKey})
	c := nh.signIn()
	add := nh.get(PathNotifications+"/new", withCookie(c)).Body.String()
	if !strings.Contains(add, `<p class="hint" id="webhook-url-plain" hidden>Messages to an http:// address are sent unencrypted.</p>`) ||
		!strings.Contains(add, "notifyurl") {
		t.Errorf("the add form lacks the hidden note and its script\n%s", add)
	}
	nh.wantRedirect(nh.post(PathNotifications+"/new", hookForm("ntfy", "http://ntfy.lan:8080/"+hookToken), withCookie(c)),
		PathNotifications+"?done=added&host=ntfy.lan&preset=ntfy")
	edit := nh.get(webhookPath(1), withCookie(c)).Body.String()
	if !strings.Contains(edit, `<p class="hint" id="webhook-url-plain">Messages`) || !strings.Contains(edit, `aria-describedby="webhook-url-hint webhook-url-plain"`) {
		t.Errorf("the edit page of an http:// webhook does not show the note\n%s", edit)
	}
	nh.wantNoAddress("an http:// webhook", edit)
}

// ADR 0013: after the secret key changes, the list says the address cannot
// be read instead of showing the webhook as working, and an edit must type
// the address again.
func TestWebhookUnreadableAfterKeyChange(t *testing.T) {
	nh := newNotifyHarness(t, map[string]string{"FOREMAN_SECRET_KEY": acctKey})
	c := nh.signIn()
	nh.post(PathNotifications+"/new", hookForm("discord", hookURL), withCookie(c))

	other, err := notify.New(nh.store, loadConfig(t, map[string]string{"FOREMAN_SECRET_KEY": acctOtherKey}).SecretKey, nh.slog)
	if err != nil {
		t.Fatal(err)
	}
	other.UseResolver(offlineResolver)
	h, err := NewHandler(Deps{Config: nh.cfg, Store: nh.store, Worlds: nh.worlds, Game: nh.game, Notifier: other, Log: nh.slog, Now: nh.clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	nh.h = h

	body := nh.get(PathNotifications, withCookie(c)).Body.String()
	for _, want := range []string{`id="webhook-1-unreadable"`, "Foreman cannot read this webhook’s address", "0 webhooks get messages."} {
		if !strings.Contains(body, want) {
			t.Errorf("list lacks %q\n%s", want, body)
		}
	}
	edit := nh.get(webhookPath(1), withCookie(c)).Body.String()
	if !strings.Contains(edit, "The stored address cannot be read.") || !strings.Contains(edit, `type="url" required`) || strings.Contains(edit, "The address is kept") {
		t.Errorf("edit page\n%s", edit)
	}
	rec := nh.postEdit(1, hookForm("discord", ""), withCookie(c))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Enter the webhook address.") {
		t.Errorf("an edit kept an unreadable address: %d", rec.Code)
	}
	nh.wantRedirect(nh.postEdit(1, hookForm("discord", hookURL), withCookie(c)), PathNotifications+"?done=saved&host=discord.com&preset=discord")
	if body := nh.get(PathNotifications, withCookie(c)).Body.String(); strings.Contains(body, `id="webhook-1-unreadable"`) || !strings.Contains(body, "1 webhook gets messages.") {
		t.Errorf("still unreadable after typing it again\n%s", body)
	}
	nh.wantNoAddress("a key change", "")
}

// SPEC 8.10: the token reminder is off for a new webhook, and ticking it is
// the admin's choice. A webhook made with the form's defaults is not sent
// it and does not list it.
func TestTokenExpiringIsOffForANewWebhook(t *testing.T) {
	nh := newNotifyHarness(t, map[string]string{"FOREMAN_SECRET_KEY": acctKey})
	c := nh.signIn()
	ctx := context.Background()
	form := hookForm("discord", hookURL, eventsOtherThan(notify.TokenExpiring)...)
	nh.wantRedirect(nh.post(PathNotifications+"/new", form, withCookie(c)), PathNotifications+"?done=added&host=discord.com&preset=discord")
	list, _ := nh.n.List(ctx)
	if len(list) != 1 || list[0].On(notify.TokenExpiring) || !list[0].On(notify.Start) || list[0].AllOn() {
		t.Fatalf("stored %+v", list)
	}
	body := nh.get(PathNotifications, withCookie(c)).Body.String()
	if strings.Contains(body, "All events") || strings.Contains(body, "<li>Token expiring</li>") || !strings.Contains(body, "<li>Low disk</li>") {
		t.Errorf("the list shows the wrong events\n%s", body)
	}
	// Ticking it turns it on, and unticking it turns it off again.
	on := hookForm("discord", "", eventsOtherThan()...)
	nh.wantRedirect(nh.postEdit(list[0].ID, on, withCookie(c)), PathNotifications+"?done=saved&host=discord.com&preset=discord")
	if got, _ := nh.n.Get(ctx, list[0].ID); !got.On(notify.TokenExpiring) || !got.AllOn() {
		t.Errorf("after ticking %+v", got)
	}
	body = nh.get(PathNotifications, withCookie(c)).Body.String()
	if !strings.Contains(body, "All events") {
		t.Errorf("a webhook with every event on is not shown so\n%s", body)
	}
}

// A webhook stored with the reminder in its off-list, as migration 0010
// leaves every existing one, keeps it off when an admin saves the page
// without touching that box (SPEC 8.10).
func TestMigratedWebhookKeepsTokenExpiringOff(t *testing.T) {
	nh := newNotifyHarness(t, map[string]string{"FOREMAN_SECRET_KEY": acctKey})
	c := nh.signIn()
	ctx := context.Background()
	on := map[notify.Event]bool{}
	for _, e := range notify.Events {
		on[e] = e != notify.TokenExpiring && e != notify.PlayerJoin
	}
	hook, err := nh.n.Add(ctx, notify.Setup{Preset: notify.Discord, URL: secret.New(hookURL), Events: on, Lang: "en"}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	edit := nh.get(webhookPath(hook.ID), withCookie(c)).Body.String()
	if reTokenEventChecked.MatchString(edit) || !strings.Contains(edit, `id="webhook-event-token-expiring"`) {
		t.Errorf("the edit form ticks the reminder\n%s", edit)
	}
	// The browser posts the boxes left ticked, and not the address.
	f := hookForm("discord", "", eventsOtherThan(notify.TokenExpiring, notify.PlayerJoin)...)
	f.Set("lang", "de")
	nh.wantRedirect(nh.postEdit(hook.ID, f, withCookie(c)), PathNotifications+"?done=saved&host=discord.com&preset=discord")
	got, _ := nh.n.Get(ctx, hook.ID)
	if got.On(notify.TokenExpiring) || got.On(notify.PlayerJoin) || !got.On(notify.Crash) || got.Lang != "de" {
		t.Errorf("after the save %+v", got)
	}
}

// Made-up Pushover keys: no page, log line or audit entry may hold them (SPEC 14.8).
const (
	pushToken = "pushTOKENsecret4417aaaaaaaaaaa" //nolint:gosec // made up, to prove it never leaks
	pushUser  = "pushUSERsecret9921bbbbbbbbbbbb" //nolint:gosec // made up, to prove it never leaks
)

func (nh *notifyHarness) wantNoKeys(where, body string) {
	nh.t.Helper()
	for _, k := range []string{pushToken, pushUser} {
		if strings.Contains(body, k) || strings.Contains(nh.logs.String(), k) {
			nh.t.Errorf("%s or the log holds a Pushover key", where)
		}
	}
	list, _ := nh.store.ListAudit(context.Background(), store.AuditFilter{Limit: 100})
	for _, e := range list {
		if strings.Contains(e.Detail, pushToken) || strings.Contains(e.Detail, pushUser) {
			nh.t.Errorf("an audit entry holds a Pushover key after %s", where)
		}
	}
}

// SPEC 8.11, 14.8: a Pushover webhook takes two keys in place of an
// address; the keys are never shown again, and an empty key field on the
// edit page keeps that key.
func TestWebhookPushover(t *testing.T) {
	nh := newNotifyHarness(t, map[string]string{"FOREMAN_SECRET_KEY": acctKey})
	c := nh.signIn()
	ctx := context.Background()

	form := nh.get(PathNotifications+"/new", withCookie(c)).Body.String()
	for _, want := range []string{`id="preset-pushover"`, `name="app_token" type="password"`, `name="user_key" type="password"`, "api.pushover.net"} {
		if !strings.Contains(form, want) {
			t.Errorf("form lacks %q", want)
		}
	}
	// One key missing: refused, and the given key must be typed again.
	f := hookForm("pushover", "")
	f.Set("app_token", pushToken)
	rec := nh.post(PathNotifications+"/new", f, withCookie(c))
	body := rec.Body.String()
	if rec.Code != http.StatusBadRequest || !strings.Contains(body, `id="webhook-user-key-error"`) || !strings.Contains(body, `id="webhook-app-token-error"`) {
		t.Errorf("one key: %d\n%s", rec.Code, body)
	}
	nh.wantNoKeys("a refused form", body)

	f.Set("user_key", pushUser)
	nh.wantRedirect(nh.post(PathNotifications+"/new", f, withCookie(c)), PathNotifications+"?done=added&host=api.pushover.net&preset=pushover")
	list, _ := nh.n.List(ctx)
	if len(list) != 1 || list[0].Preset != notify.Pushover || list[0].Host != notify.PushoverHost {
		t.Fatalf("stored %+v", list)
	}
	id := list[0].ID
	if got := nh.audits(AuditWebhookAdd); len(got) != 1 || got[0] != "alice  webhook 1: pushover, api.pushover.net" {
		t.Errorf("audit %q", got)
	}
	nh.wantNoKeys("the list", nh.get(PathNotifications, withCookie(c)).Body.String())

	edit := nh.get(webhookPath(id), withCookie(c)).Body.String()
	if !strings.Contains(edit, "The keys are kept.") || strings.Contains(edit, `name="app_token" type="password" value`) {
		t.Errorf("edit form\n%s", edit)
	}
	nh.wantNoKeys("the edit form", edit)

	// Empty keys keep both; a change of events alone saves.
	f = hookForm("pushover", "", "crash")
	nh.wantRedirect(nh.postEdit(id, f, withCookie(c)), PathNotifications+"?done=saved&host=api.pushover.net&preset=pushover")
	// Only a new user key: the token is kept.
	f.Set("user_key", "otherUSER77")
	nh.wantRedirect(nh.postEdit(id, f, withCookie(c)), PathNotifications+"?done=saved&host=api.pushover.net&preset=pushover")
	got, _ := nh.n.Get(ctx, id)
	if got.Unreadable || got.On(notify.Start) || !got.On(notify.Crash) {
		t.Errorf("after edits %+v", got)
	}
	nh.wantNoKeys("the edits", "")
}

// SPEC 14.10: the add and edit forms refuse an address on Foreman's own
// machine, a link-local address or the Docker connection, saying why and
// without echoing it; a private address is saved.
func TestWebhookFormRefusesUnreachableAddresses(t *testing.T) {
	nh := newNotifyHarness(t, map[string]string{"FOREMAN_SECRET_KEY": acctKey})
	nh.n.RefuseDocker("tcp://docker-proxy:2375")
	c := nh.signIn()
	ctx := context.Background()
	const want = "Webhooks may not reach Foreman&#39;s own machine (localhost), a link-local address such as 169.254.169.254, or the Docker connection Foreman uses."
	for _, raw := range []string{
		"http://docker-proxy:2375/containers/x/restart?" + hookToken,
		"http://127.0.0.1:8080/" + hookToken,
		"http://localhost/" + hookToken,
		"http://169.254.169.254/" + hookToken,
	} {
		rec := nh.post(PathNotifications+"/new", hookForm("generic", raw), withCookie(c))
		body := rec.Body.String()
		if rec.Code != http.StatusBadRequest || !strings.Contains(body, want) {
			t.Errorf("%s: %d\n%s", raw, rec.Code, body)
		}
		if reValueAttr.MatchString(body) {
			t.Errorf("%s: the address came back in the field", raw)
		}
		nh.wantNoAddress("a refused form", body)
	}
	if list, _ := nh.n.List(ctx); len(list) != 0 || len(nh.audits(AuditWebhookAdd)) != 0 {
		t.Fatalf("a refused address was stored or audited: %+v", list)
	}
	nh.wantRedirect(nh.post(PathNotifications+"/new", hookForm("generic", "http://192.168.1.20:8080/"+hookToken), withCookie(c)),
		PathNotifications+"?done=added&host=192.168.1.20&preset=generic")
	list, _ := nh.n.List(ctx)
	if len(list) != 1 {
		t.Fatalf("the private address was not stored: %+v", list)
	}
	rec := nh.postEdit(list[0].ID, hookForm("generic", "http://docker-proxy:2375/"+hookToken), withCookie(c))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), want) {
		t.Errorf("edit: %d\n%s", rec.Code, rec.Body.String())
	}
	if got, _ := nh.n.Get(ctx, list[0].ID); got.Host != "192.168.1.20" {
		t.Errorf("the edit saved a refused address: %+v", got)
	}
}

// SPEC 8.11, 14.10: a name that already stands for this machine is refused
// by the form when saved, as an address written out is.
func TestWebhookFormRefusesNameOfRefusedAddress(t *testing.T) {
	nh := newNotifyHarness(t, map[string]string{"FOREMAN_SECRET_KEY": acctKey})
	nh.n.UseResolver(func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "rebind.example" {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		}
		return offlineResolver(context.Background(), host)
	})
	c := nh.signIn()
	rec := nh.post(PathNotifications+"/new", hookForm("generic", "https://rebind.example/"+hookToken), withCookie(c))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Webhooks may not reach") {
		t.Errorf("%d\n%s", rec.Code, rec.Body.String())
	}
	nh.wantNoAddress("a refused form", rec.Body.String())
	if list, _ := nh.n.List(context.Background()); len(list) != 0 {
		t.Fatalf("stored %+v", list)
	}
}

// SPEC 8.11: the form looks the address's name up once per save, so a slow
// name server holds the page up once.
func TestWebhookFormLooksUpOnce(t *testing.T) {
	nh := newNotifyHarness(t, map[string]string{"FOREMAN_SECRET_KEY": acctKey})
	var calls atomic.Int32
	nh.n.UseResolver(func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "count.example" {
			calls.Add(1)
			return []netip.Addr{netip.MustParseAddr("203.0.113.9")}, nil
		}
		return offlineResolver(context.Background(), host)
	})
	c := nh.signIn()
	if rec := nh.post(PathNotifications+"/new", hookForm("generic", "https://count.example/a"), withCookie(c)); rec.Code != http.StatusSeeOther {
		t.Fatalf("add: %d\n%s", rec.Code, rec.Body.String())
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("the add looked the name up %d times, want 1", n)
	}
	list, _ := nh.n.List(context.Background())
	if len(list) != 1 {
		t.Fatalf("stored %+v", list)
	}
	calls.Store(0)
	if rec := nh.postEdit(list[0].ID, hookForm("generic", "https://count.example/b"), withCookie(c)); rec.Code != http.StatusSeeOther {
		t.Fatalf("edit: %d\n%s", rec.Code, rec.Body.String())
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("the edit looked the name up %d times, want 1", n)
	}
}

var reRevision = regexp.MustCompile(`<input type="hidden" name="revision" value="(\d+)">`)

// SPEC 8.10: an edit form opened on a webhook that was then deleted must not
// overwrite a new webhook that reused its id. SQLite frees the top id, so the
// new row has the same id as the old one.
func TestWebhookEditFormOfADeletedWebhookIsRefusedAfterIDReuse(t *testing.T) {
	nh := newNotifyHarness(t, map[string]string{"FOREMAN_SECRET_KEY": acctKey})
	c := nh.signIn()
	ctx := context.Background()
	nh.post(PathNotifications+"/new", hookForm("discord", hookURL), withCookie(c))
	list, _ := nh.n.List(ctx)
	id := list[0].ID
	m := reRevision.FindStringSubmatch(nh.get(webhookPath(id), withCookie(c)).Body.String())
	if m == nil {
		t.Fatal("the edit form holds no revision")
	}
	opened := m[1]
	if err := nh.n.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	nh.post(PathNotifications+"/new", hookForm("ntfy", "https://ntfy.sh/"+hookToken), withCookie(c))
	list, _ = nh.n.List(ctx)
	if len(list) != 1 || list[0].ID != id {
		t.Fatalf("the new webhook did not reuse id %d: %+v", id, list)
	}
	stale := hookForm("generic", "https://hooks.example.org/"+hookToken, "crash")
	stale.Set("revision", opened)
	if rec := nh.post(webhookPath(id), stale, withCookie(c)); rec.Code != http.StatusConflict {
		t.Errorf("a stale form posted to the reused id: status %d, want 409", rec.Code)
	}
	got, _ := nh.n.Get(ctx, id)
	if got.Preset != notify.Ntfy || got.Host != "ntfy.sh" {
		t.Errorf("the new webhook was overwritten: %+v", got)
	}
}

// SPEC 8.10: two admins open the same webhook's edit form and both save a
// new address. The first is saved; the second is refused with a 409 that
// says the webhook changed since it was opened and shows the current
// values, and the first address stays.
func TestWebhookEditFromAnOlderFormIsRefused(t *testing.T) {
	nh := newNotifyHarness(t, map[string]string{"FOREMAN_SECRET_KEY": acctKey})
	c := nh.signIn()
	ctx := context.Background()
	nh.post(PathNotifications+"/new", hookForm("discord", hookURL), withCookie(c))
	list, _ := nh.n.List(ctx)
	id := list[0].ID
	opened := func() string {
		m := reRevision.FindStringSubmatch(nh.get(webhookPath(id), withCookie(c)).Body.String())
		if m == nil {
			t.Fatal("the edit form holds no revision")
		}
		return m[1]
	}
	ann, bob := opened(), opened()
	first := hookForm("ntfy", "https://ntfy.sh/"+hookToken)
	first.Set("revision", ann)
	nh.wantRedirect(nh.post(webhookPath(id), first, withCookie(c)), PathNotifications+"?done=saved&host=ntfy.sh&preset=ntfy")

	second := hookForm("generic", "https://hooks.example.org/"+hookToken, "crash")
	second.Set("revision", bob)
	rec := nh.post(webhookPath(id), second, withCookie(c))
	body := rec.Body.String()
	if rec.Code != http.StatusConflict || !strings.Contains(body, "This webhook changed since you opened this page, so nothing was saved.") {
		t.Fatalf("second save: status %d\n%s", rec.Code, body)
	}
	if !strings.Contains(body, "The address is kept: ntfy, ntfy.sh.") || !strings.Contains(body, `value="ntfy" id="preset-ntfy" checked`) ||
		!strings.Contains(body, `value="start" id="webhook-event-start" checked`) {
		t.Errorf("the refusal does not show the current values\n%s", body)
	}
	if m := reRevision.FindStringSubmatch(body); m == nil || m[1] != opened() {
		t.Errorf("the refusal's form is not drawn from the current revision")
	}
	nh.wantNoAddress("the refusal", body)
	got, _ := nh.n.Get(ctx, id)
	if got.Preset != notify.Ntfy || got.Host != "ntfy.sh" || !got.AllOn() {
		t.Errorf("after the race: %+v, want the first edit kept", got)
	}
	if n := len(nh.audits(AuditWebhookChange)); n != 1 {
		t.Errorf("%d change audits, want 1", n)
	}

	// A post that names no revision is refused the same way.
	if rec := nh.post(webhookPath(id), hookForm("ntfy", ""), withCookie(c)); rec.Code != http.StatusConflict {
		t.Errorf("a post without a revision: status %d, want 409", rec.Code)
	}
}

// A crafted link cannot put made-up Done text on the list: "added" and
// "saved" need a listed webhook with that preset and host, and "deleted"
// needs the signed-in user's last webhook deletion to have been that one.
func TestWebhookDoneRefusesCraftedLinks(t *testing.T) {
	nh := newNotifyHarness(t, map[string]string{"FOREMAN_SECRET_KEY": acctKey})
	c := nh.signIn()
	for _, d := range []string{"added", "saved", "deleted"} {
		body := nh.get(PathNotifications+"?done="+d+"&preset=discord&host=discord.com", withCookie(c)).Body.String()
		if strings.Contains(body, "webhook to discord.com.") {
			t.Errorf("done=%s with no such webhook shows a message", d)
		}
	}

	nh.wantRedirect(nh.post(PathNotifications+"/new", hookForm("discord", "https://discord.com/api/webhooks/1/"+hookToken), withCookie(c)),
		PathNotifications+"?done=added&host=discord.com&preset=discord")
	list, _ := nh.n.List(context.Background())
	if len(list) != 1 {
		t.Fatalf("webhooks %+v", list)
	}
	for _, d := range []string{"added", "saved"} {
		body := nh.get(PathNotifications+"?done="+d+"&preset=discord&host=discord.com", withCookie(c)).Body.String()
		if !strings.Contains(body, "the Discord webhook to discord.com.") {
			t.Errorf("done=%s for a listed webhook shows no message", d)
		}
	}
	if body := nh.get(PathNotifications+"?done=deleted&preset=discord&host=discord.com", withCookie(c)).Body.String(); strings.Contains(body, "Deleted the Discord webhook") {
		t.Error("done=deleted for a webhook still listed shows a message")
	}
	if body := nh.get(PathNotifications+"?done=added&preset=ntfy&host=discord.com", withCookie(c)).Body.String(); strings.Contains(body, "webhook to discord.com.") {
		t.Error("done=added names a preset the listed webhook does not have")
	}

	nh.post(webhookPath(list[0].ID)+"/delete", url.Values{}, withCookie(c))
	if body := nh.get(PathNotifications+"?done=deleted&preset=discord&host=discord.com", withCookie(c)).Body.String(); !strings.Contains(body, "Deleted the Discord webhook to discord.com.") {
		t.Error("done=deleted after a real deletion shows no message")
	}
	if body := nh.get(PathNotifications+"?done=deleted&preset=discord&host=other.com", withCookie(c)).Body.String(); strings.Contains(body, "webhook to other.com.") {
		t.Error("done=deleted names a host that was not deleted")
	}
}
