package web

import (
	"context"
	"encoding/json"
	"html"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/factorioaccount"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/notify"
	"github.com/toddawhittaker/foreman/internal/schedule"
	"github.com/toddawhittaker/foreman/internal/secret"
	"github.com/toddawhittaker/foreman/internal/store"
)

// foremanRig is a live server with a notifier, a scheduler and an account
// service, and an admin token named Claude connected over MCP.
type foremanRig struct {
	*liveServer
	cs  *mcp.ClientSession
	n   *notify.Notifier
	sc  *schedule.Scheduler
	svc *factorioaccount.Service
}

// foremanSecrets are the values no result, error, log line or audit entry
// may hold (SPEC 14.8).
var foremanSecrets = []string{hookToken, "webhooks/123", acctUser, acctToken}

func newForemanRig(t *testing.T, env map[string]string) *foremanRig {
	t.Helper()
	hn := newHarness(t, env)
	n, err := notify.New(hn.store, hn.cfg.SecretKey, hn.slog)
	if err != nil {
		t.Fatal(err)
	}
	n.UseResolver(offlineResolver)
	sc, err := schedule.New(context.Background(), schedule.Config{
		Game: noGame{}, Store: hn.store, Now: hn.clock.Now, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Active: func(context.Context) (string, string, bool, error) { return "", "", false, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := factorioaccount.New(factorioaccount.Account{Username: hn.cfg.FactorioUsername, Token: hn.cfg.FactorioToken}, hn.cfg.SecretKey, hn.store)
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(Deps{Config: hn.cfg, Store: hn.store, Worlds: hn.worlds, Game: hn.game, Notifier: n, Scheduler: sc, Account: svc, Log: hn.slog, Now: hn.clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	hn.h = h
	ls := newLiveServerFor(t, hn)
	hn.signIn()
	u, _, err := hn.store.UserByUsername(context.Background(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	turnMCPOn(t, hn)
	secretValue, _ := apiToken(t, hn, u, "Claude", auth.ScopeAdmin)
	return &foremanRig{liveServer: ls, cs: mcpConnect(t, ls.url, secretValue), n: n, sc: sc, svc: svc}
}

// keyed is the environment that lets webhooks and an account be stored.
var keyed = map[string]string{"FOREMAN_SECRET_KEY": acctKey}

func (r *foremanRig) auditRows(action string) []store.AuditEntry {
	r.t.Helper()
	list, err := r.store.ListAudit(context.Background(), store.AuditFilter{Limit: 500})
	if err != nil {
		r.t.Fatal(err)
	}
	var out []store.AuditEntry
	for _, e := range list {
		if e.Action == action {
			out = append(out, e)
		}
	}
	return out
}

// publicOn reads the public mods setting.
func (r *foremanRig) publicOn() bool {
	v, found, err := r.store.AppSetting(context.Background(), SettingPublicMods)
	if err != nil {
		r.t.Fatal(err)
	}
	return found && v == PublicModsOn
}

// auditCount is every audit row, to show a call changed nothing.
func (r *foremanRig) auditCount() int {
	r.t.Helper()
	list, err := r.store.ListAudit(context.Background(), store.AuditFilter{Limit: 1000})
	if err != nil {
		r.t.Fatal(err)
	}
	return len(list)
}

// wantNoSecrets fails when text, the log or any audit entry holds a secret.
func (r *foremanRig) wantNoSecrets(where, text string) {
	r.t.Helper()
	list, err := r.store.ListAudit(context.Background(), store.AuditFilter{Limit: 1000})
	if err != nil {
		r.t.Fatal(err)
	}
	var audit strings.Builder
	for _, e := range list {
		audit.WriteString(e.Detail + "\n")
	}
	for _, v := range foremanSecrets {
		if strings.Contains(text, v) {
			r.t.Errorf("%s holds %q", where, v)
		}
		if strings.Contains(r.logs.String(), v) {
			r.t.Errorf("the log holds %q after %s", v, where)
		}
		if strings.Contains(audit.String(), v) {
			r.t.Errorf("the audit log holds %q after %s", v, where)
		}
	}
}

// run calls a tool and checks neither its result nor its error holds a secret.
func (r *foremanRig) run(t *testing.T, name string, args map[string]any) (*mcp.CallToolResult, map[string]any) {
	t.Helper()
	res, out := call(t, r.cs, name, args)
	r.wantNoSecrets(name, resultText(res)+asJSON(out))
	return res, out
}

func hookArgs(raw string) map[string]any {
	return map[string]any{"preset": "discord", "url": raw, "lang": "en"}
}

// SPEC 21.8, 21.7, 14.12: the webhook tools that save an address or delete
// a webhook, and set_foreman_settings, are two-step; every other
// Foreman-wide tool carries an explicit false destructive hint.
func TestMCPForemanToolsAnnotations(t *testing.T) {
	r := newForemanRig(t, keyed)
	tools, err := r.cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"foreman_settings": false, "set_restart_schedule": false, "add_webhook": true, "change_webhook": true,
		"delete_webhook": true, "set_factorio_account": false, "remove_factorio_account": false, "set_public_mods": false, "set_foreman_settings": true}
	seen := 0
	for _, tl := range tools.Tools {
		two, ok := want[tl.Name]
		if !ok {
			continue
		}
		seen++
		if tl.Name == "foreman_settings" {
			// A read tool: read-only says it changes nothing.
			if tl.Annotations == nil || !tl.Annotations.ReadOnlyHint {
				t.Errorf("foreman_settings: annotations %+v, want read-only", tl.Annotations)
			}
			continue
		}
		if tl.Annotations == nil || tl.Annotations.DestructiveHint == nil || *tl.Annotations.DestructiveHint != two {
			t.Errorf("%s: annotations %+v, want destructive %v", tl.Name, tl.Annotations, two)
		}
	}
	if seen != len(want) {
		t.Errorf("found %d of %d Foreman-wide tools", seen, len(want))
	}
}

// SPEC 21.7, 14.8: the settings tool shows the schedule, each webhook's
// preset and host, where the account comes from and the public mods page,
// and never an address, a username or a token.
func TestMCPForemanSettings(t *testing.T) {
	r := newForemanRig(t, keyed)
	ctx := context.Background()
	if _, err := r.n.Add(ctx, notify.Setup{Preset: notify.Discord, URL: secret.New(hookURL), Events: defaultEvents(), Lang: "en"}, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.Set(ctx, factorioaccount.Account{Username: secret.New(acctUser), Token: secret.New(acctToken)}, "alice"); err != nil {
		t.Fatal(err)
	}
	res, out := r.run(t, "foreman_settings", map[string]any{})
	if res.IsError {
		t.Fatalf("foreman_settings: %s", resultText(res))
	}
	text := asJSON(out)
	for _, want := range []string{`"configured":false`, `"time":"04:00"`, `"zone":"UTC"`, `"host":"discord.com"`, `"preset":"discord"`, `"can_store":true`, `"source":"stored"`, `"public_mods":false`} {
		if !strings.Contains(text, want) {
			t.Errorf("settings lack %s: %s", want, text)
		}
	}
	if strings.Contains(text, "url") || strings.Contains(text, "username") || strings.Contains(text, "token") {
		t.Errorf("settings name an address, a username or a token: %s", text)
	}
}

func TestMCPForemanSettingsWithoutKey(t *testing.T) {
	r := newForemanRig(t, nil)
	_, out := r.run(t, "foreman_settings", map[string]any{})
	if text := asJSON(out); !strings.Contains(text, `"source":"none"`) || !strings.Contains(text, `"can_store":false`) || strings.Contains(text, `"can_store":true`) {
		t.Errorf("settings: %s", text)
	}
}

// SPEC 7.12, 12.9: the schedule is saved and refused as its page does, and
// audited with the token's name.
func TestMCPSetRestartSchedule(t *testing.T) {
	r := newForemanRig(t, nil)
	res, out := r.run(t, "set_restart_schedule", map[string]any{"enabled": true, "time": "03:30", "zone": "Europe/London", "limit_hours": 2})
	if res.IsError || out["enabled"] != true || out["time"] != "03:30" || out["zone"] != "Europe/London" || out["limit_hours"] != float64(2) || out["next_restart"] == "" {
		t.Fatalf("set: %s %s", resultText(res), asJSON(out))
	}
	saved, found := r.sc.Settings()
	if !found || !saved.Enabled || saved.Minute != 210 || saved.Zone != "Europe/London" || saved.LimitHours != 2 || saved.UpdatedBy != "alice" {
		t.Errorf("saved %+v", saved)
	}
	rows := r.auditRows(AuditScheduleSet)
	if len(rows) != 1 || rows[0].TokenName != "Claude" || rows[0].Username != "alice" || rows[0].Detail != "every day at 03:30 Europe/London, waiting up to 2 h" {
		t.Errorf("audit %+v", rows)
	}

	// A field left out keeps its saved value.
	res, out = r.run(t, "set_restart_schedule", map[string]any{"enabled": true, "time": "05:00"})
	if res.IsError || out["time"] != "05:00" || out["zone"] != "Europe/London" || out["limit_hours"] != float64(2) {
		t.Errorf("a partial change: %s %s", resultText(res), asJSON(out))
	}
	// Off ignores the other fields, as the page does.
	res, out = r.run(t, "set_restart_schedule", map[string]any{"enabled": false, "time": "nonsense"})
	if res.IsError || out["enabled"] != false || out["time"] != "05:00" || out["next_restart"] != nil {
		t.Errorf("off: %s %s", resultText(res), asJSON(out))
	}
	if rows := r.auditRows(AuditScheduleSet); len(rows) != 3 || rows[0].Detail != "off" {
		t.Errorf("audit after off %+v", rows)
	}
}

// SPEC 7.12: each refusal is the page's.
func TestMCPSetRestartScheduleRefusals(t *testing.T) {
	r := newForemanRig(t, nil)
	for name, tc := range map[string]struct {
		args map[string]any
		want string
	}{
		"time":  {map[string]any{"enabled": true, "time": "25:00"}, "time"},
		"zone":  {map[string]any{"enabled": true, "zone": "Mars/Base"}, "zone"},
		"limit": {map[string]any{"enabled": true, "limit_hours": 13}, "12"},
		"minus": {map[string]any{"enabled": true, "limit_hours": -1}, "12"},
	} {
		before := r.auditCount()
		res, _ := r.run(t, "set_restart_schedule", tc.args)
		if !res.IsError || !strings.Contains(resultText(res), tc.want) || !strings.Contains(resultText(res), "was not saved") {
			t.Errorf("%s: %s", name, resultText(res))
		}
		if _, found := r.sc.Settings(); found || r.auditCount() != before {
			t.Errorf("%s: a refused schedule was saved or audited", name)
		}
	}
}

// SPEC 8.10, 12.9: a webhook is added, changed and refused as its page
// does; its address goes in and never comes out, and the audit names the
// token.
func TestMCPWebhookAddAndChange(t *testing.T) {
	r := newForemanRig(t, keyed)
	_, res, out := confirmCall(t, r.cs, "add_webhook", map[string]any{"preset": "discord", "url": hookURL, "events": []string{"start", "stop"}, "lang": "de"})
	r.wantNoSecrets("add_webhook", resultText(res)+asJSON(out))
	hook, _ := out["webhook"].(map[string]any)
	if res.IsError || hook == nil || hook["host"] != "discord.com" || hook["language"] != "de" || asJSON(hook["events"]) != `["start","stop"]` || hook["unreadable"] != false {
		t.Fatalf("add: %s %s", resultText(res), asJSON(out))
	}
	list, _ := r.n.List(context.Background())
	if len(list) != 1 || list[0].Host != "discord.com" {
		t.Fatalf("stored %+v", list)
	}
	id := list[0].ID
	rows := r.auditRows(AuditWebhookAdd)
	if len(rows) != 1 || rows[0].TokenName != "Claude" || rows[0].Username != "alice" || rows[0].Detail != "webhook 1: discord, discord.com" {
		t.Errorf("add audit %+v", rows)
	}

	// A change without an address keeps the stored one; left-out fields keep.
	res, out = r.run(t, "change_webhook", map[string]any{"webhook_id": id, "events": []string{"crash"}})
	hook, _ = out["webhook"].(map[string]any)
	if res.IsError || hook == nil || asJSON(hook["events"]) != `["crash"]` || hook["language"] != "de" || hook["unreadable"] != false {
		t.Fatalf("change: %s %s", resultText(res), asJSON(out))
	}
	rows = r.auditRows(AuditWebhookChange)
	if len(rows) != 1 || rows[0].TokenName != "Claude" || rows[0].Detail != "webhook 1: discord, discord.com" {
		t.Errorf("change audit %+v", rows)
	}
	// A new address of another host replaces the stored one.
	_, res, out = confirmCall(t, r.cs, "change_webhook", map[string]any{"webhook_id": id, "url": "https://discord.com/api/webhooks/456/other-token-9921"})
	if res.IsError || out["done"] != true {
		t.Errorf("new address: %s %s", resultText(res), asJSON(out))
	}
	// withKey, checkSetup: the page's reasons.
	for name, tc := range map[string]struct {
		tool string
		args map[string]any
		want string
	}{
		"unknown preset":       {"add_webhook", map[string]any{"preset": "slack", "url": hookURL}, "Choose a service"},
		"no address":           {"add_webhook", map[string]any{"preset": "discord"}, "address"},
		"wrong scheme":         {"add_webhook", map[string]any{"preset": "discord", "url": "ftp://discord.com/api/webhooks/1/x"}, "address"},
		"not discord":          {"add_webhook", map[string]any{"preset": "discord", "url": "https://example.com/hook-" + hookToken}, "Discord"},
		"no events":            {"add_webhook", map[string]any{"preset": "discord", "url": hookURL, "events": []string{}}, "event"},
		"unknown event":        {"add_webhook", map[string]any{"preset": "discord", "url": hookURL, "events": []string{"nope"}}, "not an event"},
		"unknown lang":         {"add_webhook", map[string]any{"preset": "discord", "url": hookURL, "lang": "xx"}, "anguage"},
		"preset needs address": {"change_webhook", map[string]any{"webhook_id": id, "preset": "ntfy"}, "address"},
		"unknown id":           {"change_webhook", map[string]any{"webhook_id": 99}, "no webhook has the id 99"},
	} {
		before := r.auditCount()
		res, _ := r.run(t, tc.tool, tc.args)
		if !res.IsError || !strings.Contains(resultText(res), tc.want) {
			t.Errorf("%s: %s", name, resultText(res))
		}
		if got, _ := r.n.List(context.Background()); len(got) != 1 || r.auditCount() != before {
			t.Errorf("%s: a refused call stored or audited something", name)
		}
	}
}

// SPEC 8.10: without a secret key nothing is stored, as the page says.
func TestMCPWebhookNeedsKey(t *testing.T) {
	r := newForemanRig(t, nil)
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"add_webhook", hookArgs(hookURL)},
		{"change_webhook", map[string]any{"webhook_id": 1}},
		{"delete_webhook", map[string]any{"webhook_id": 1}},
	} {
		res, _ := r.run(t, tc.tool, tc.args)
		if !res.IsError || !strings.Contains(resultText(res), "FOREMAN_SECRET_KEY") {
			t.Errorf("%s: %s", tc.tool, resultText(res))
		}
	}
}

// SPEC 21.8: delete_webhook's first call changes nothing; the second, with
// the code, deletes and audits it under the token.
func TestMCPDeleteWebhookTwoSteps(t *testing.T) {
	r := newForemanRig(t, keyed)
	ctx := context.Background()
	hook, err := r.n.Add(ctx, notify.Setup{Preset: notify.Discord, URL: secret.New(hookURL), Events: defaultEvents(), Lang: "en"}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"webhook_id": hook.ID}
	before := r.auditCount()
	res, out := r.run(t, "delete_webhook", args)
	if res.IsError || out["done"] != false || out["confirm_code"] == "" || len(out["will"].([]any)) != 2 || !strings.Contains(asJSON(out["will"]), "Stop sending messages to it.") {
		t.Fatalf("preview: %s %s", resultText(res), asJSON(out))
	}
	if list, _ := r.n.List(ctx); len(list) != 1 || r.auditCount() != before {
		t.Fatal("the preview deleted the webhook or wrote an audit row")
	}
	// A code is for these arguments only.
	code, _ := out["confirm_code"].(string)
	res, _ = r.run(t, "delete_webhook", map[string]any{"webhook_id": hook.ID + 1, "confirm_code": code})
	if !res.IsError {
		t.Error("a code was accepted for another webhook")
	}
	if list, _ := r.n.List(ctx); len(list) != 1 {
		t.Fatal("a refused confirm deleted the webhook")
	}

	_, res2, done := confirmCall(t, r.cs, "delete_webhook", args)
	r.wantNoSecrets("delete_webhook", resultText(res2)+asJSON(done))
	if res2.IsError || done["done"] != true {
		t.Fatalf("confirm: %s %s", resultText(res2), asJSON(done))
	}
	if list, _ := r.n.List(ctx); len(list) != 0 {
		t.Errorf("webhook still stored: %+v", list)
	}
	rows := r.auditRows(AuditWebhookDelete)
	if len(rows) != 1 || rows[0].TokenName != "Claude" || rows[0].Username != "alice" || rows[0].Detail != "webhook 1: discord, discord.com" {
		t.Errorf("delete audit %+v", rows)
	}
	// Gone, so the page's refusal.
	if res, _ := r.run(t, "delete_webhook", args); !res.IsError || !strings.Contains(resultText(res), "no webhook has the id") {
		t.Errorf("a second delete: %s", resultText(res))
	}
}

// SPEC 21.8: a webhook that changed since the preview is not
// deleted; the call returns a fresh preview and code.
func TestMCPDeleteWebhookMovedState(t *testing.T) {
	r := newForemanRig(t, keyed)
	ctx := context.Background()
	hook, err := r.n.Add(ctx, notify.Setup{Preset: notify.Discord, URL: secret.New(hookURL), Events: defaultEvents(), Lang: "en"}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"webhook_id": hook.ID}
	code := askCode(t, r.cs, "delete_webhook", args)
	if _, err := r.n.Update(ctx, hook.ID, webhookRevision(t, r.n, hook.ID), notify.Setup{Preset: notify.Discord, Events: map[notify.Event]bool{notify.Start: true}, Lang: "en"}, "alice"); err != nil {
		t.Fatal(err)
	}
	res, out := r.run(t, "delete_webhook", withCode(args, code))
	fresh, _ := out["confirm_code"].(string)
	if !res.IsError || out["done"] != false || fresh == "" || fresh == code {
		t.Fatalf("moved: %s %s", resultText(res), asJSON(out))
	}
	if list, _ := r.n.List(ctx); len(list) != 1 {
		t.Fatal("a moved preview deleted the webhook")
	}
	res, out = r.run(t, "delete_webhook", withCode(args, fresh))
	if res.IsError || out["done"] != true {
		t.Errorf("the fresh code: %s %s", resultText(res), asJSON(out))
	}
}

// Preview parity (epic plan): each sentence the preview gives is on the
// page the UI shows, rendered in English from the same page struct.
func TestMCPDeleteWebhookPreviewMatchesThePage(t *testing.T) {
	r := newForemanRig(t, keyed)
	hook, err := r.n.Add(context.Background(), notify.Setup{Preset: notify.Discord, URL: secret.New(hookURL), Events: defaultEvents(), Lang: "en"}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	_, out := r.run(t, "delete_webhook", map[string]any{"webhook_id": hook.ID})
	will, _ := out["will"].([]any)
	var page strings.Builder
	p := WebhookDeletePage{Hook: webhookView(i18n.English, hook)}
	tpl, err := newTestRenderer(t).template(i18n.English, p)
	if err != nil {
		t.Fatal(err)
	}
	if err := tpl.ExecuteTemplate(&page, "content", view{Page: p}); err != nil {
		t.Fatal(err)
	}
	text := html.UnescapeString(page.String())
	if len(will) == 0 {
		t.Fatal("the preview says nothing will happen")
	}
	for _, w := range will {
		if !strings.Contains(text, w.(string)) {
			t.Errorf("the page lacks the preview's sentence %q\n%s", w, text)
		}
	}
}

// SPEC 9.11, 14.8: the account is stored write-only and audited without its
// values; nothing it was given comes back.
func TestMCPFactorioAccount(t *testing.T) {
	r := newForemanRig(t, keyed)
	res, out := r.run(t, "set_factorio_account", map[string]any{"username": acctUser, "token": acctToken})
	if res.IsError || asJSON(out) != `{"source":"stored"}` || resultText(res) != "The factorio.com account was stored." {
		t.Fatalf("set: %s %s", resultText(res), asJSON(out))
	}
	acct, src, meta, err := r.svc.Get(context.Background())
	if err != nil || src != factorioaccount.Stored || acct.Username.Reveal() != acctUser || acct.Token.Reveal() != acctToken || meta.UpdatedBy != "alice" {
		t.Errorf("stored %v %v %+v", src, err, meta)
	}
	rows := r.auditRows(AuditAccountSet)
	if len(rows) != 1 || rows[0].TokenName != "Claude" || rows[0].Username != "alice" || rows[0].Detail != "" {
		t.Errorf("set audit %+v", rows)
	}
	_, out = r.run(t, "foreman_settings", map[string]any{})
	if !strings.Contains(asJSON(out), `"source":"stored"`) {
		t.Errorf("settings: %s", asJSON(out))
	}

	res, out = r.run(t, "remove_factorio_account", map[string]any{})
	if res.IsError || asJSON(out) != `{"source":"none"}` {
		t.Fatalf("remove: %s %s", resultText(res), asJSON(out))
	}
	if _, src, _, _ := r.svc.Get(context.Background()); src != factorioaccount.None {
		t.Errorf("source after remove: %v", src)
	}
	rows = r.auditRows(AuditAccountRemove)
	if len(rows) != 1 || rows[0].TokenName != "Claude" || rows[0].Detail != "" {
		t.Errorf("remove audit %+v", rows)
	}
	// Nothing stored: nothing removed and nothing audited.
	res, out = r.run(t, "remove_factorio_account", map[string]any{})
	if res.IsError || asJSON(out) != `{"source":"none"}` || !strings.Contains(resultText(res), "nothing was removed") || len(r.auditRows(AuditAccountRemove)) != 1 {
		t.Errorf("a second remove: %s %s", resultText(res), asJSON(out))
	}
}

// SPEC 9.11: the account page's refusals, and no value echoed in any.
func TestMCPFactorioAccountRefusals(t *testing.T) {
	r := newForemanRig(t, keyed)
	for name, tc := range map[string]struct {
		args map[string]any
		want string
	}{
		"no username": {map[string]any{"username": "", "token": acctToken}, "username"},
		"no token":    {map[string]any{"username": acctUser, "token": " "}, "token"},
		"control":     {map[string]any{"username": acctUser + "\n", "token": acctToken + "\x00"}, "control"},
		"too long":    {map[string]any{"username": strings.Repeat("u", 300) + acctUser, "token": acctToken}, "256"},
	} {
		before := r.auditCount()
		res, out := r.run(t, "set_factorio_account", tc.args)
		if !res.IsError || !strings.Contains(strings.ToLower(resultText(res)), tc.want) || out != nil {
			t.Errorf("%s: %s %v", name, resultText(res), out)
		}
		if _, src, _, _ := r.svc.Get(context.Background()); src != factorioaccount.None || r.auditCount() != before {
			t.Errorf("%s: a refused account was stored or audited", name)
		}
	}

	// Without a key nothing can be stored.
	r = newForemanRig(t, nil)
	res, _ := r.run(t, "set_factorio_account", map[string]any{"username": acctUser, "token": acctToken})
	if !res.IsError || !strings.Contains(resultText(res), "no secret key") || len(r.auditRows(AuditAccountSet)) != 0 {
		t.Errorf("no key: %s", resultText(res))
	}
}

// SPEC 9.11: an account set by the environment cannot be replaced or removed.
func TestMCPFactorioAccountFromEnvironment(t *testing.T) {
	r := newForemanRig(t, map[string]string{"FOREMAN_SECRET_KEY": acctKey, "FOREMAN_FACTORIO_USERNAME": acctUser, "FOREMAN_FACTORIO_TOKEN": acctToken})
	res, out := r.run(t, "set_factorio_account", map[string]any{"username": "other-user", "token": "other-token"})
	if !res.IsError || !strings.Contains(resultText(res), "environment") || strings.Contains(resultText(res)+asJSON(out), "other-") {
		t.Errorf("set over the environment: %s", resultText(res))
	}
	res, out = r.run(t, "remove_factorio_account", map[string]any{})
	if res.IsError || asJSON(out) != `{"source":"environment"}` || !strings.Contains(resultText(res), "nothing was removed") {
		t.Errorf("remove over the environment: %s %s", resultText(res), asJSON(out))
	}
	_, out = r.run(t, "foreman_settings", map[string]any{})
	if !strings.Contains(asJSON(out), `"source":"environment"`) {
		t.Errorf("settings: %s", asJSON(out))
	}
	if len(r.auditRows(AuditAccountSet))+len(r.auditRows(AuditAccountRemove)) != 0 {
		t.Error("a refused account change was audited")
	}
}

// SPEC 9.16, 12.9: the public mods page is switched and audited under the
// token's name.
func TestMCPSetPublicMods(t *testing.T) {
	r := newForemanRig(t, nil)
	res, out := r.run(t, "set_public_mods", map[string]any{"on": true})
	if res.IsError || out["on"] != true || !r.publicOn() {
		t.Fatalf("on: %s %s", resultText(res), asJSON(out))
	}
	rows := r.auditRows(AuditPublicModsSet)
	if len(rows) != 1 || rows[0].TokenName != "Claude" || rows[0].Username != "alice" || rows[0].Detail != PublicModsOn {
		t.Errorf("audit %+v", rows)
	}
	_, out = r.run(t, "foreman_settings", map[string]any{})
	if !strings.Contains(asJSON(out), `"public_mods":true`) {
		t.Errorf("settings: %s", asJSON(out))
	}
	res, out = r.run(t, "set_public_mods", map[string]any{"on": false})
	if res.IsError || out["on"] != false || r.publicOn() {
		t.Errorf("off: %s %s", resultText(res), asJSON(out))
	}
	if rows := r.auditRows(AuditPublicModsSet); len(rows) != 2 || rows[0].Detail != PublicModsOff {
		t.Errorf("audit after off %+v", rows)
	}
}

// SPEC 14.19: a delete_webhook confirm refused because the webhook is gone
// still spends its code.
func TestMCPDeleteWebhookGoneStillSpendsCode(t *testing.T) {
	r := newForemanRig(t, keyed)
	ctx := context.Background()
	hook, err := r.n.Add(ctx, notify.Setup{Preset: notify.Discord, URL: secret.New(hookURL), Events: defaultEvents(), Lang: "en"}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"webhook_id": hook.ID}
	code := askCode(t, r.cs, "delete_webhook", args)
	if err := r.n.Delete(ctx, hook.ID); err != nil {
		t.Fatal(err)
	}
	if res, _ := r.run(t, "delete_webhook", withCode(args, code)); !res.IsError || strings.Contains(resultText(res), errConfirmRefused.Error()) {
		t.Fatalf("confirm for a gone webhook: %s", resultText(res))
	}
	if res, _ := r.run(t, "delete_webhook", withCode(args, code)); !res.IsError || !strings.Contains(resultText(res), errConfirmRefused.Error()) {
		t.Errorf("the code was not spent: %s", resultText(res))
	}
}

// SPEC 21.7, 14.8: add_webhook and change_webhook take Pushover's two
// keys, and no answer, log line or audit entry holds either.
func TestMCPWebhookPushover(t *testing.T) {
	r := newForemanRig(t, keyed)
	const tok, usr, newUsr = "mcpTOKENsecret4417", "mcpUSERsecret9921", "newUSER5" //nolint:gosec // made up, to prove they never leak
	check := func(where string, res *mcp.CallToolResult, out map[string]any) {
		t.Helper()
		for _, k := range []string{tok, usr, newUsr} {
			if strings.Contains(resultText(res), k) || strings.Contains(asJSON(out), k) || strings.Contains(r.logs.String(), k) {
				t.Errorf("%s: a key leaked", where)
			}
		}
		all, _ := r.store.ListAudit(context.Background(), store.AuditFilter{Limit: 500})
		for _, row := range all {
			if strings.Contains(row.Detail, tok) || strings.Contains(row.Detail, usr) {
				t.Errorf("%s: an audit entry holds a key", where)
			}
		}
	}
	res, out := r.run(t, "add_webhook", map[string]any{"preset": "pushover", "app_token": tok})
	if !res.IsError {
		t.Errorf("one key was accepted: %s", resultText(res))
	}
	check("refused add", res, out)
	addArgs := map[string]any{"preset": "pushover", "app_token": tok, "user_key": usr}
	res, preview := r.run(t, "add_webhook", addArgs)
	check("add preview", res, preview)
	code, _ := preview[confirmCodeKey].(string)
	res, out = r.run(t, "add_webhook", withCode(addArgs, code))
	hook, _ := out["webhook"].(map[string]any)
	if res.IsError || hook == nil || hook["preset"] != "pushover" || hook["host"] != "api.pushover.net" {
		t.Fatalf("add: %s %s", resultText(res), asJSON(out))
	}
	check("add", res, out)
	id := hook["id"]
	changeArgs := map[string]any{"webhook_id": id, "user_key": newUsr}
	res, out = r.run(t, "change_webhook", changeArgs)
	if res.IsError || out["done"] != false || out[confirmCodeKey] == nil {
		t.Errorf("change preview: %s %s", resultText(res), asJSON(out))
	}
	check("change preview", res, out)
	code, _ = out[confirmCodeKey].(string)
	res, out = r.run(t, "change_webhook", withCode(changeArgs, code))
	if res.IsError || out["done"] != true {
		t.Errorf("change: %s %s", resultText(res), asJSON(out))
	}
	check("change", res, out)
	res, out = r.run(t, "foreman_settings", map[string]any{})
	check("settings", res, out)
}

// SPEC 14.10, 14.12: an AI client steered by game chat cannot point a
// webhook at Foreman's own machine, a link-local address or the Docker
// connection: the first call refuses it with the page's reason, before any
// code, and nothing is stored or audited. Private addresses stay allowed.
func TestMCPWebhookRefusesUnreachableAddresses(t *testing.T) {
	r := newForemanRig(t, keyed)
	r.n.RefuseDocker("tcp://docker-proxy:2375")
	ctx := context.Background()
	hook, err := r.n.Add(ctx, notify.Setup{Preset: notify.Discord, URL: secret.New(hookURL), Events: defaultEvents(), Lang: "en"}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	want := inEnglish(i18n.M("notify.url.refused"))
	for _, raw := range []string{
		"http://docker-proxy:2375/containers/abc/restart",
		"http://127.0.0.1:2375/containers/abc/restart",
		"http://localhost/hook",
		"http://[::1]/hook",
		"http://169.254.169.254/latest/meta-data",
		"http://0.0.0.0/hook",
	} {
		before := r.auditCount()
		for _, c := range []struct {
			tool string
			args map[string]any
		}{
			{"add_webhook", map[string]any{"preset": "generic", "url": raw}},
			{"change_webhook", map[string]any{"webhook_id": hook.ID, "preset": "generic", "url": raw}},
		} {
			res, out := r.run(t, c.tool, c.args)
			if !res.IsError || !strings.Contains(resultText(res), want) || out[confirmCodeKey] != nil {
				t.Errorf("%s %s: %s %s", c.tool, raw, resultText(res), asJSON(out))
			}
			if strings.Contains(resultText(res), raw) {
				t.Errorf("%s: the refusal repeats the address", c.tool)
			}
		}
		list, _ := r.n.List(ctx)
		if len(list) != 1 || list[0].Host != "discord.com" || r.auditCount() != before {
			t.Errorf("%s: a refused address was stored or audited: %+v", raw, list)
		}
	}
	for _, raw := range []string{"http://192.168.1.20:8080/alerts", "http://10.0.0.5/hook", "http://[fd00::5]/hook", "http://docker-proxy:8080/hook"} {
		if _, res, out := confirmCall(t, r.cs, "add_webhook", map[string]any{"preset": "generic", "url": raw}); res.IsError || out["done"] != true {
			t.Errorf("%s: %s %s", raw, resultText(res), asJSON(out))
		}
	}
}

// SPEC 21.8, 14.19: add_webhook's first call adds nothing and says where
// the events will go; only the code from that call, once, for the same
// arguments, adds it.
func TestMCPAddWebhookTwoSteps(t *testing.T) {
	r := newForemanRig(t, keyed)
	ctx := context.Background()
	args := map[string]any{"preset": "generic", "url": "http://hooks.example.org/" + hookToken, "events": []string{"start", "crash"}}
	before := r.auditCount()
	res, out := r.run(t, "add_webhook", args)
	code, _ := out[confirmCodeKey].(string)
	will := asJSON(out["will"])
	if res.IsError || out["done"] != false || code == "" || out["webhook"] != nil ||
		!strings.Contains(will, "Send these events to hooks.example.org from now on: start, crash.") || !strings.Contains(will, "unencrypted") {
		t.Fatalf("preview: %s %s", resultText(res), asJSON(out))
	}
	if list, _ := r.n.List(ctx); len(list) != 0 || r.auditCount() != before {
		t.Fatal("the preview added the webhook or wrote an audit row")
	}
	refused := func(name string, args map[string]any) {
		t.Helper()
		res, _ := r.run(t, "add_webhook", args)
		if !res.IsError || resultText(res) != errConfirmRefused.Error() {
			t.Errorf("%s: %s", name, resultText(res))
		}
		if list, _ := r.n.List(ctx); len(list) != 0 || r.auditCount() != before {
			t.Fatalf("%s: a refused code added the webhook", name)
		}
	}
	refused("a wrong code", withCode(args, "not-a-code"))
	other := maps.Clone(args)
	other["url"] = "http://elsewhere.example.org/x"
	refused("the code for other arguments", withCode(other, code))
	// That refusal spent the code.
	refused("a spent code", withCode(args, code))

	code = askCode(t, r.cs, "add_webhook", args)
	res, out = r.run(t, "add_webhook", withCode(args, code))
	hook, _ := out["webhook"].(map[string]any)
	if res.IsError || out["done"] != true || hook == nil || hook["host"] != "hooks.example.org" || out[confirmCodeKey] != nil {
		t.Fatalf("confirm: %s %s", resultText(res), asJSON(out))
	}
	refused2, _ := r.run(t, "add_webhook", withCode(args, code))
	if !refused2.IsError || resultText(refused2) != errConfirmRefused.Error() {
		t.Errorf("a reused code: %s", resultText(refused2))
	}
	if list, _ := r.n.List(ctx); len(list) != 1 || len(r.auditRows(AuditWebhookAdd)) != 1 {
		t.Errorf("want one webhook and one audit row: %+v", list)
	}
}

// SPEC 21.8, 14.12: change_webhook takes the confirm only for a new
// address; the preview keeps the stored address, and a webhook that
// changed since gets a fresh preview. Other changes stay one call.
func TestMCPChangeWebhookTwoSteps(t *testing.T) {
	r := newForemanRig(t, keyed)
	ctx := context.Background()
	hook, err := r.n.Add(ctx, notify.Setup{Preset: notify.Discord, URL: secret.New(hookURL), Events: defaultEvents(), Lang: "en"}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"webhook_id": hook.ID, "preset": "ntfy", "url": "https://ntfy.example.org/alerts"}
	before := r.auditCount()
	res, out := r.run(t, "change_webhook", args)
	code, _ := out[confirmCodeKey].(string)
	if res.IsError || out["done"] != false || code == "" || !strings.Contains(asJSON(out["will"]), "ntfy.example.org") {
		t.Fatalf("preview: %s %s", resultText(res), asJSON(out))
	}
	if list, _ := r.n.List(ctx); len(list) != 1 || list[0].Host != "discord.com" || r.auditCount() != before {
		t.Fatalf("the preview changed the webhook: %+v", list)
	}
	if res, _ := r.run(t, "change_webhook", withCode(args, "not-a-code")); !res.IsError || resultText(res) != errConfirmRefused.Error() {
		t.Errorf("a wrong code: %s", resultText(res))
	}
	// A change made after the preview makes it stale.
	if _, err := r.n.Update(ctx, hook.ID, webhookRevision(t, r.n, hook.ID), notify.Setup{Preset: notify.Discord, Events: map[notify.Event]bool{notify.Start: true}, Lang: "en"}, "alice"); err != nil {
		t.Fatal(err)
	}
	res, out = r.run(t, "change_webhook", withCode(args, code))
	fresh, _ := out[confirmCodeKey].(string)
	if !res.IsError || out["done"] != false || fresh == "" || fresh == code {
		t.Fatalf("moved: %s %s", resultText(res), asJSON(out))
	}
	if list, _ := r.n.List(ctx); list[0].Host != "discord.com" {
		t.Fatal("a moved preview saved the address")
	}
	res, out = r.run(t, "change_webhook", withCode(args, fresh))
	if res.IsError || out["done"] != true {
		t.Fatalf("the fresh code: %s %s", resultText(res), asJSON(out))
	}
	if list, _ := r.n.List(ctx); list[0].Host != "ntfy.example.org" || len(r.auditRows(AuditWebhookChange)) != 1 {
		t.Errorf("not saved: %+v", list)
	}
	// Events only: one call, done.
	res, out = r.run(t, "change_webhook", map[string]any{"webhook_id": hook.ID, "events": []string{"stop"}})
	if res.IsError || out["done"] != true || out[confirmCodeKey] != nil {
		t.Errorf("events only: %s %s", resultText(res), asJSON(out))
	}
}

// SPEC 21.8, 14.12: a change_webhook code is refused once the stored
// address changed after its preview, even on the same host, so the confirm
// cannot overwrite a newer edit such as a rotated token.
func TestMCPChangeWebhookAddressMovedSameHost(t *testing.T) {
	r := newForemanRig(t, keyed)
	ctx := context.Background()
	hook, err := r.n.Add(ctx, notify.Setup{Preset: notify.Generic, URL: secret.New("https://hooks.example.org/first-" + hookToken), Events: defaultEvents(), Lang: "en"}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"webhook_id": hook.ID, "url": "https://hooks.example.org/from-chat"}
	code := askCode(t, r.cs, "change_webhook", args)
	if _, err := r.n.Update(ctx, hook.ID, webhookRevision(t, r.n, hook.ID), notify.Setup{Preset: notify.Generic, URL: secret.New("https://hooks.example.org/rotated-" + hookToken), Events: defaultEvents(), Lang: "en"}, "alice"); err != nil {
		t.Fatal(err)
	}
	rotated, err := r.store.Webhook(ctx, hook.ID)
	if err != nil {
		t.Fatal(err)
	}
	res, out := r.run(t, "change_webhook", withCode(args, code))
	fresh, _ := out[confirmCodeKey].(string)
	if !res.IsError || out["done"] != false || fresh == "" || fresh == code {
		t.Fatalf("moved: %s %s", resultText(res), asJSON(out))
	}
	after, err := r.store.Webhook(ctx, hook.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(after.URL) != string(rotated.URL) {
		t.Error("a stale code overwrote the newer address")
	}
}

// SPEC 8.11, 14.12: add_webhook refuses a name that already stands for a
// refused address on its first call, before any code.
func TestMCPWebhookRefusesNameOfRefusedAddress(t *testing.T) {
	r := newForemanRig(t, keyed)
	r.n.UseResolver(func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "metadata.example" {
			return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
		}
		return offlineResolver(context.Background(), host)
	})
	res, out := r.run(t, "add_webhook", map[string]any{"preset": "generic", "url": "http://metadata.example/latest/meta-data"})
	if !res.IsError || !strings.Contains(resultText(res), inEnglish(i18n.M("notify.url.refused"))) || out[confirmCodeKey] != nil {
		t.Errorf("%s %s", resultText(res), asJSON(out))
	}
	if list, _ := r.n.List(context.Background()); len(list) != 0 {
		t.Fatalf("stored %+v", list)
	}
}

// SPEC 21.8, 14.12: a change_webhook code is refused when the webhook
// changed after its preview, even when it is now a Pushover webhook: the
// keys the preview ignored are not saved.
func TestMCPChangeWebhookMovedToPushover(t *testing.T) {
	r := newForemanRig(t, keyed)
	ctx := context.Background()
	hook, err := r.n.Add(ctx, notify.Setup{Preset: notify.Generic, URL: secret.New("https://hooks.example.org/first-" + hookToken), Events: defaultEvents(), Lang: "en"}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"webhook_id": hook.ID, "url": "https://hooks.example.org/from-chat", "app_token": "chatTOKEN77", "user_key": "chatUSER88"}
	code := askCode(t, r.cs, "change_webhook", args)
	if _, err := r.n.Update(ctx, hook.ID, webhookRevision(t, r.n, hook.ID), notify.Setup{Preset: notify.Pushover, AppToken: secret.New("adminTOKEN1"), UserKey: secret.New("adminUSER2"), Events: defaultEvents(), Lang: "en"}, "alice"); err != nil {
		t.Fatal(err)
	}
	switched, err := r.store.Webhook(ctx, hook.ID)
	if err != nil {
		t.Fatal(err)
	}
	res, out := r.run(t, "change_webhook", withCode(args, code))
	if !res.IsError || out["done"] == true {
		t.Errorf("a stale code was taken: %s %s", resultText(res), asJSON(out))
	}
	after, err := r.store.Webhook(ctx, hook.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(after.URL) != string(switched.URL) {
		t.Error("a stale code saved the keys its preview ignored")
	}
}

// SPEC 8.11: a confirmed add_webhook or change_webhook looks the address's
// name up once, so a slow name server holds the call up once.
func TestMCPWebhookConfirmLooksUpOnce(t *testing.T) {
	r := newForemanRig(t, keyed)
	var calls atomic.Int32
	r.n.UseResolver(func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "count.example" {
			calls.Add(1)
			return []netip.Addr{netip.MustParseAddr("203.0.113.9")}, nil
		}
		return offlineResolver(context.Background(), host)
	})
	args := map[string]any{"preset": "generic", "url": "https://count.example/a"}
	code := askCode(t, r.cs, "add_webhook", args)
	calls.Store(0)
	res, out := r.run(t, "add_webhook", withCode(args, code))
	hook, _ := out["webhook"].(map[string]any)
	if res.IsError || hook == nil {
		t.Fatalf("add: %s %s", resultText(res), asJSON(out))
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("the confirmed add looked the name up %d times, want 1", n)
	}
	change := map[string]any{"webhook_id": hook["id"], "url": "https://count.example/b"}
	code = askCode(t, r.cs, "change_webhook", change)
	calls.Store(0)
	if res, out := r.run(t, "change_webhook", withCode(change, code)); res.IsError || out["done"] != true {
		t.Fatalf("change: %s %s", resultText(res), asJSON(out))
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("the confirmed change looked the name up %d times, want 1", n)
	}
}

// SPEC 14.12, 21.8, 23.6: a new Pushover key, or a change to Pushover,
// changes where events go, so it takes the confirm, over MCP and REST: the
// first call changes neither the stored webhook nor the audit log, and the
// code saves it once. A change of events or language alone takes one call.
func TestMCPWebhookPushoverKeysTakeTheConfirm(t *testing.T) {
	r := newForemanRig(t, keyed)
	ctx := context.Background()
	const tok, usr = "mcpTOKENsecret4417", "mcpUSERsecret9921" //nolint:gosec // made up, to prove they never leak
	push, err := r.n.Add(ctx, notify.Setup{Preset: notify.Pushover, AppToken: secret.New(tok), UserKey: secret.New(usr), Events: defaultEvents(), Lang: "en"}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	disc, err := r.n.Add(ctx, notify.Setup{Preset: notify.Discord, URL: secret.New(hookURL), Events: defaultEvents(), Lang: "en"}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	apiOnFor(t, r.harness)
	u, _, _ := r.store.UserByUsername(ctx, "alice")
	restSecret, _ := apiToken(t, r.harness, u, "Script", auth.ScopeAdmin)
	rest := func(args map[string]any) (int, apiAnswer) {
		b, _ := json.Marshal(args)
		rec := apiReq(r.harness, http.MethodPost, toolPath("change_webhook"), string(b), bearer(restSecret))
		return rec.Code, decodeAnswer(t, rec)
	}
	stored := func(id int64) notify.Webhook {
		h, err := r.n.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	for _, c := range []struct {
		name string
		id   int64
		args map[string]any
	}{
		{"new user key", push.ID, map[string]any{"user_key": "otherUSER77"}},
		{"new application token", push.ID, map[string]any{"app_token": "otherTOKEN77"}},
		{"to pushover", disc.ID, map[string]any{"preset": "pushover", "app_token": "convTOKEN88", "user_key": "convUSER88"}}, //nolint:gosec // made up, to prove they never leak
	} {
		for _, transport := range []string{"mcp", "rest"} {
			args := map[string]any{"webhook_id": c.id}
			for k, v := range c.args {
				args[k] = v
			}
			before, audits := stored(c.id), r.auditCount()
			var code string
			if transport == "mcp" {
				res, out := r.run(t, "change_webhook", args)
				if res.IsError || out["done"] != false || !strings.Contains(asJSON(out["will"]), "api.pushover.net") {
					t.Fatalf("%s over %s: the first call did not preview: %s %s", c.name, transport, resultText(res), asJSON(out))
				}
				code, _ = out[confirmCodeKey].(string)
			} else {
				status, a := rest(args)
				if status != http.StatusOK || a.Result["done"] != false {
					t.Fatalf("%s over %s: the first call did not preview: %d %+v", c.name, transport, status, a)
				}
				code, _ = a.Result[confirmCodeKey].(string)
			}
			if after := stored(c.id); after.Revision != before.Revision || r.auditCount() != audits || code == "" {
				t.Fatalf("%s over %s: the preview changed something: revision %d to %d, audits %d to %d", c.name, transport, before.Revision, after.Revision, audits, r.auditCount())
			}
			args[confirmCodeKey] = code
			if transport == "mcp" {
				if res, out := r.run(t, "change_webhook", args); res.IsError || out["done"] != true {
					t.Fatalf("%s over %s: confirm: %s %s", c.name, transport, resultText(res), asJSON(out))
				}
			} else if status, a := rest(args); status != http.StatusOK || a.Result["done"] != true {
				t.Fatalf("%s over %s: confirm: %d %+v", c.name, transport, status, a)
			}
			if after := stored(c.id); after.Revision != before.Revision+1 || after.Preset != notify.Pushover {
				t.Errorf("%s over %s: confirm saved revision %d, preset %s", c.name, transport, after.Revision, after.Preset)
			}
		}
	}
	// Events or language alone keep the destination, so one call saves them.
	before := stored(push.ID)
	res, out := r.run(t, "change_webhook", map[string]any{"webhook_id": push.ID, "events": []string{"crash"}, "lang": "de"})
	if res.IsError || out["done"] != true || stored(push.ID).Revision != before.Revision+1 {
		t.Errorf("events and language: %s %s", resultText(res), asJSON(out))
	}
	r.wantNoSecrets("pushover keys", resultText(res))
}
