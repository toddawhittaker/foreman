package web

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/toddawhittaker/foreman/internal/factorioaccount"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/notify"
	"github.com/toddawhittaker/foreman/internal/schedule"
)

// The Foreman-wide settings tools (SPEC 21.7): the restart schedule (7.12),
// webhooks (8.10, 8.11), the factorio.com account (9.11) and the public mods
// page (9.16). Each calls the code its page calls. A webhook's address and
// the account's username and token go in and never come back (SPEC 14.8).

func (s *server) addForemanTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "foreman_settings", Annotations: readOnly,
		Description: "Show Foreman's own settings: the restart schedule, the webhooks (preset, host, language and events, never the address), " +
			"where the factorio.com account comes from (never its username or token) and whether the public mods page is on."}, s.mcpForemanSettings)
	mcp.AddTool(srv, &mcp.Tool{Name: "set_restart_schedule", Annotations: oneStep,
		Description: fmt.Sprintf("Set the restart schedule, as Foreman's Restart schedule page does. time is HH:MM, zone an IANA zone such as UTC or Europe/London, "+
			"days the weekdays it runs on in that zone, as English names such as monday (at least one), "+
			"limit_hours how long a restart may wait for players to leave, 0 to %d. A field left out keeps its saved value. "+
			"With enabled false the other fields are ignored and the schedule is off.", schedule.MaxLimitHours)}, s.mcpSetSchedule)
	mcp.AddTool(srv, &mcp.Tool{Name: "add_webhook", Annotations: twoStep,
		Description: "Add a webhook that Foreman sends its events to, in two calls: the first returns a preview and a confirm_code and adds nothing; " +
			"call again with the same arguments and the code to add it. url is the address; it is kept sealed and never shown again, so no tool returns it. " +
			"An address on Foreman's own machine, a link-local address or Foreman's Docker connection is refused. " +
			"For preset pushover, give app_token and user_key from pushover.net instead of url; they are kept and never returned the same way. " +
			"preset is " + presetList() + "; events lists " + eventList() + " and defaults to the ones the Notifications page starts with; lang is a language tag such as en, default en."}, s.mcpAddWebhook)
	mcp.AddTool(srv, &mcp.Tool{Name: "change_webhook", Annotations: twoStep,
		Description: "Change a webhook. Leave url out to keep its stored address, and the change is made in one call. " +
			"A new url replaces it and is never shown again; it takes two calls: the first returns a preview and a confirm_code and changes nothing; " +
			"call again with the same arguments and the code to save it. An address on Foreman's own machine, a link-local address or Foreman's Docker connection is refused. " +
			"For pushover, app_token and user_key each keep their stored value when left out; giving either, or changing a webhook to pushover, takes the same two calls. " +
			"A preset, events or lang left out keeps its saved value. webhook_id is from foreman_settings."}, s.mcpChangeWebhook)
	mcp.AddTool(srv, &mcp.Tool{Name: "delete_webhook", Annotations: twoStep,
		Description: "Delete a webhook, in two calls: the first returns a preview and a confirm_code and changes nothing; " +
			"call again with the same arguments and the code to delete it. The address cannot be recovered, so adding it again needs it."}, s.mcpDeleteWebhook)
	mcp.AddTool(srv, &mcp.Tool{Name: "set_factorio_account", Annotations: oneStep,
		Description: "Store the factorio.com username and token Foreman uses to download mods, replacing any stored account. " +
			"Both are write-only: nothing is returned, and foreman_settings shows only where the account comes from. " +
			"Refused when the account is set by environment variables or FOREMAN_SECRET_KEY is not set."}, s.mcpSetAccount)
	mcp.AddTool(srv, &mcp.Tool{Name: "remove_factorio_account", Annotations: oneStep,
		Description: "Remove the stored factorio.com account. An account set by environment variables cannot be removed here."}, s.mcpRemoveAccount)
	mcp.AddTool(srv, &mcp.Tool{Name: "set_public_mods", Annotations: oneStep,
		Description: "Turn the public mods page on or off, as Foreman's Public mods setting does."}, s.mcpSetPublicMods)
	mcp.AddTool(srv, &mcp.Tool{Name: "set_foreman_settings", Annotations: twoStep,
		Description: "Change the settings on Foreman's General page, in two calls: the first returns a preview and a confirm_code and changes nothing; " +
			"call again with the same arguments and the code to save them. An argument left out keeps its value. " +
			"The preview shows each change from its old to its new value, how many automatic snapshots across how many worlds the new retention will remove " +
			"(each world drops its extras at its next automatic snapshot; nothing is deleted when the setting is saved), and how many audit entries the next hourly sweep will delete. " +
			"If a setting changed after the preview, nothing is saved and a fresh preview and code are returned." + worldNameNote}, s.mcpSetSettings)
}

// presetList and eventList name the choices a webhook tool accepts.
func presetList() string {
	names := make([]string, len(notify.Presets))
	for i, p := range notify.Presets {
		names[i] = string(p)
	}
	return strings.Join(names, ", ")
}

func eventList() string {
	names := make([]string, len(notify.Events))
	for i, e := range notify.Events {
		names[i] = string(e)
	}
	return strings.Join(names, ", ")
}

type mcpScheduleOut struct {
	// Configured is false until a schedule was first saved; the fields then
	// hold the defaults a new schedule starts with.
	Configured bool   `json:"configured"`
	Enabled    bool   `json:"enabled"`
	Time       string `json:"time"`
	Zone       string `json:"zone"`
	LimitHours int    `json:"limit_hours"`
	// Days are the weekdays it runs on, as lower-case English names.
	Days []string `json:"days"`
	// NextRestart is when the next scheduled restart that will run falls,
	// or "" when the schedule is off.
	NextRestart string `json:"next_restart,omitempty"`
	// SkippedRestart is the restart before it that an admin chose to skip,
	// or "".
	SkippedRestart string `json:"skipped_restart,omitempty"`
}

// mcpWebhook is a webhook as a result shows it: never its address.
type mcpWebhook struct {
	ID       int64    `json:"id"`
	Preset   string   `json:"preset"`
	Host     string   `json:"host"`
	Language string   `json:"language"`
	Events   []string `json:"events"`
	// Unreadable: the stored address cannot be opened, so nothing is sent
	// until change_webhook gives it again. Plain: the address is http://.
	Unreadable bool `json:"unreadable"`
	Plain      bool `json:"plain_http"`
}

func mcpWebhookOf(w notify.Webhook) mcpWebhook {
	out := mcpWebhook{ID: w.ID, Preset: string(w.Preset), Host: w.Host, Language: string(w.Lang), Events: []string{}, Unreadable: w.Unreadable, Plain: w.Plain}
	for _, e := range w.OnEvents() {
		out.Events = append(out.Events, string(e))
	}
	return out
}

type mcpForemanOut struct {
	// RestartSchedule is left out when this mode has no scheduler.
	RestartSchedule *mcpScheduleOut `json:"restart_schedule,omitempty"`
	Webhooks        struct {
		// CanStore is false without FOREMAN_SECRET_KEY, which webhook
		// addresses are sealed with.
		CanStore bool         `json:"can_store"`
		Hooks    []mcpWebhook `json:"hooks"`
	} `json:"webhooks"`
	FactorioAccount struct {
		// Source is environment, stored, unreadable (stored but cannot be
		// opened) or none.
		Source   string `json:"source"`
		CanStore bool   `json:"can_store"`
	} `json:"factorio_account"`
	PublicMods bool `json:"public_mods"`
	// General holds the settings of the General page (SPEC 13.1).
	General mcpGeneralOut `json:"general"`
}

// accountSource names where the account comes from.
func accountSource(src factorioaccount.Source) string {
	switch src {
	case factorioaccount.Env:
		return "environment"
	case factorioaccount.Stored:
		return "stored"
	case factorioaccount.Unreadable:
		return "unreadable"
	}
	return "none"
}

// scheduleOut is the saved schedule as a result shows it.
func (s *server) scheduleOut() mcpScheduleOut {
	r, found := s.scheduler.Settings()
	out := mcpScheduleOut{Configured: found, Enabled: r.Enabled, Time: clockText(r.Minute), Zone: r.Zone, LimitHours: r.LimitHours, Days: []string{}}
	for _, d := range weekOrder {
		if r.Days&(1<<d) != 0 {
			out.Days = append(out.Days, strings.ToLower(d.String()))
		}
	}
	if r.Enabled {
		st := s.scheduler.State()
		out.NextRestart = mcpTime(st.Next)
		if !st.SkipNext.IsZero() {
			out.SkippedRestart = mcpTime(st.SkipNext)
		}
	}
	return out
}

var errNoScheduler = errors.New("the restart schedule is not available in this mode")

func (s *server) mcpForemanSettings(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, mcpForemanOut, error) {
	var out mcpForemanOut
	if s.scheduler != nil {
		sched := s.scheduleOut()
		out.RestartSchedule = &sched
	}
	out.Webhooks.CanStore = s.notifier.CanStore()
	out.Webhooks.Hooks = []mcpWebhook{}
	hooks, err := s.notifier.List(ctx)
	if err != nil {
		return nil, out, s.mcpFail("list the webhooks", err)
	}
	for _, h := range hooks {
		out.Webhooks.Hooks = append(out.Webhooks.Hooks, mcpWebhookOf(h))
	}
	acct, err := s.accountState(ctx)
	if err != nil {
		return nil, out, s.mcpFail("read the factorio.com account", err)
	}
	out.FactorioAccount.Source, out.FactorioAccount.CanStore = accountSource(acct.Source), acct.CanStore
	out.PublicMods = s.publicModsOn(ctx)
	out.General = s.mcpGeneral(ctx)
	return mcpText("Foreman has %d webhooks; the factorio.com account is %s; the public mods page is %s.",
		len(hooks), out.FactorioAccount.Source, onOff(out.PublicMods)), out, nil
}

func onOff(on bool) string {
	if on {
		return settingOn
	}
	return settingOff
}

type mcpScheduleIn struct {
	Enabled    bool     `json:"enabled" jsonschema:"whether Foreman restarts the world on its schedule"`
	Days       []string `json:"days,omitempty" jsonschema:"the weekdays it runs on, such as monday and thursday"`
	Time       string   `json:"time,omitempty" jsonschema:"the time of day, HH:MM, 24 hours"`
	Zone       string   `json:"zone,omitempty" jsonschema:"the time zone, UTC or an IANA name such as Europe/London"`
	LimitHours *int     `json:"limit_hours,omitempty" jsonschema:"hours a restart may wait for players to leave"`
}

// weekdayNamed is the day of the week an English name such as Monday names,
// in any case.
func weekdayNamed(name string) (time.Weekday, bool) {
	for _, d := range weekOrder {
		if strings.EqualFold(strings.TrimSpace(name), d.String()) {
			return d, true
		}
	}
	return 0, false
}

func (s *server) mcpSetSchedule(ctx context.Context, req *mcp.CallToolRequest, in mcpScheduleIn) (*mcp.CallToolResult, mcpScheduleOut, error) {
	if s.scheduler == nil {
		return nil, mcpScheduleOut{}, errNoScheduler
	}
	// A field left out keeps its saved value, or the default of a schedule
	// never saved.
	cur := s.schedulePage()
	form := scheduleIn{Enabled: in.Enabled, Clock: cur.Clock, Zone: cur.Zone, Limit: cur.Limit}
	if in.Time != "" {
		form.Clock = in.Time
	}
	if in.Zone != "" {
		form.Zone = in.Zone
	}
	if in.LimitHours != nil {
		form.Limit = strconv.Itoa(*in.LimitHours)
	}
	if in.Days != nil {
		form.HasDays = true
		for _, name := range in.Days {
			d, ok := weekdayNamed(name)
			if !ok {
				// A name dropped would save a schedule other than the one asked for.
				return nil, mcpScheduleOut{}, fmt.Errorf("days holds %q, which is not a day of the week; use English names such as monday", name)
			}
			form.Days = append(form.Days, strconv.Itoa(int(d)))
		}
	}
	p, err := s.saveSchedule(ctx, mcpActor(req), form)
	if err != nil {
		return nil, mcpScheduleOut{}, s.mcpFail("save the restart schedule", err)
	}
	if p.hasErrors() {
		return nil, mcpScheduleOut{}, mcpProblems("the restart schedule was not saved", p.Problems())
	}
	out := s.scheduleOut()
	if !out.Enabled {
		return mcpText("The restart schedule is off."), out, nil
	}
	r, _ := s.scheduler.Settings()
	return mcpText("Foreman restarts the world %s at %s %s, waiting up to %d hours for players to leave.", daysText(r.Days), out.Time, out.Zone, out.LimitHours), out, nil
}

// errNoWebhookKey is the refusal when no webhook can be stored.
var errNoWebhookKey = errors.New("webhooks cannot be stored because FOREMAN_SECRET_KEY is not set; the operator guide says how to set it")

type mcpAddWebhookIn struct {
	mcpConfirmIn
	Preset   string   `json:"preset" jsonschema:"discord, ntfy, pushover or generic"`
	URL      string   `json:"url,omitempty" jsonschema:"the address to send to, required except for pushover; kept sealed and never returned"`
	AppToken string   `json:"app_token,omitempty" jsonschema:"pushover only: the application's API token, required; kept sealed and never returned"`
	UserKey  string   `json:"user_key,omitempty" jsonschema:"pushover only: the user or group key, required; kept sealed and never returned"`
	Events   []string `json:"events,omitempty" jsonschema:"the events to send; the Notifications page's defaults when left out"`
	Lang     string   `json:"lang,omitempty" jsonschema:"the language of the messages, a tag such as en; en when left out"`
}

type mcpChangeWebhookIn struct {
	mcpConfirmIn
	WebhookID int64    `json:"webhook_id" jsonschema:"the webhook's id from foreman_settings"`
	Preset    string   `json:"preset,omitempty" jsonschema:"discord, ntfy, pushover or generic; the saved one when left out"`
	URL       string   `json:"url,omitempty" jsonschema:"a new address, kept sealed and never returned; the stored address is kept when left out"`
	AppToken  string   `json:"app_token,omitempty" jsonschema:"pushover only: a new application token, kept sealed and never returned; the stored one is kept when left out"`
	UserKey   string   `json:"user_key,omitempty" jsonschema:"pushover only: a new user key, kept sealed and never returned; the stored one is kept when left out"`
	Events    []string `json:"events,omitempty" jsonschema:"the events to send; the saved ones when left out"`
	Lang      string   `json:"lang,omitempty" jsonschema:"the language of the messages; the saved one when left out"`
}

// mcpEvents reads event names; any name that is not an event is refused
// without being repeated.
func mcpEvents(names []string) (map[notify.Event]bool, error) {
	on := map[notify.Event]bool{}
	for _, n := range names {
		e := notify.Event(n)
		if !e.Known() {
			return nil, fmt.Errorf("events holds a name that is not an event; the events are %s", eventList())
		}
		on[e] = true
	}
	return on, nil
}

// mcpAddWebhookOut is add_webhook's answer; Webhook is set once it is added.
type mcpAddWebhookOut struct {
	mcpPreview
	Webhook *mcpWebhook `json:"webhook,omitempty"`
}

// webhookSendWill is what saving a webhook address will do, in English. No
// page asks to confirm it; the tool does because an AI client can be steered
// by game chat to point a webhook anywhere (SPEC 14.12).
func webhookSendWill(st notify.Setup, host string) []string {
	names := make([]string, 0, len(st.Events))
	for _, e := range notify.Events {
		if st.Events[e] {
			names = append(names, string(e))
		}
	}
	will := []string{fmt.Sprintf("Send these events to %s from now on: %s.", host, strings.Join(names, ", "))}
	if u, err := url.Parse(st.URL.Reveal()); err == nil && strings.EqualFold(u.Scheme, "http") {
		will = append(will, inEnglish(i18n.M("notify.url.plain")))
	}
	return will
}

// webhookHost is the host a setup sends to, the one part of its address a
// result may show (SPEC 14.8).
func webhookHost(st notify.Setup) string {
	if st.Preset == notify.Pushover {
		return notify.PushoverHost
	}
	host, _ := notify.CheckURL(st.Preset, st.URL.Reveal())
	return host
}

// previewHook is checkHook plus the lookup Add or Update would make, so a
// preview refuses a name that stands for a refused address before any code
// (SPEC 14.10). A confirm leaves the lookup to Add or Update, so a save makes
// one.
func (s *server) previewHook(ctx context.Context, st notify.Setup, kept *notify.Webhook) WebhookFormPage {
	p := s.checkHook(st, kept)
	if p.hasErrors() || st.Preset == notify.Pushover || st.URL.Reveal() == "" {
		return p
	}
	if err := s.notifier.CheckTarget(ctx, st.URL.Reveal()); err != nil {
		p.URLError = urlProblem(err)
	}
	return p
}

func (s *server) mcpAddWebhook(ctx context.Context, req *mcp.CallToolRequest, in mcpAddWebhookIn) (*mcp.CallToolResult, mcpAddWebhookOut, error) {
	// A code is spent before any check, so a refused call spends it too.
	call, err := s.spendIfCode(req, in)
	if err != nil {
		return nil, mcpAddWebhookOut{}, err
	}
	if !s.notifier.CanStore() {
		return nil, mcpAddWebhookOut{}, errNoWebhookKey
	}
	on := defaultEvents()
	if in.Events != nil {
		if on, err = mcpEvents(in.Events); err != nil {
			return nil, mcpAddWebhookOut{}, err
		}
	}
	lang := i18n.Locale(in.Lang)
	if in.Lang == "" {
		lang = i18n.English
	}
	st := newSetup(notify.Preset(in.Preset), in.URL, in.AppToken, in.UserKey, on, lang)
	// Nothing stored can move a new webhook's preview, so its seen state is
	// empty and a confirm never finds it moved.
	return runTwoStep(s, req, in, call, twoStepTool[mcpAddWebhookOut]{
		before: func() error {
			if p := s.previewHook(ctx, st, nil); p.hasErrors() {
				return mcpProblems("the webhook was not added", p.Problems())
			}
			return nil
		},
		preview: func(pv mcpPreview) (*mcp.CallToolResult, mcpAddWebhookOut, error) {
			host := webhookHost(st)
			pv.Will = webhookSendWill(st, host)
			return mcpText("Nothing has changed yet. Call add_webhook again with the same arguments and confirm_code to add a %s webhook to %s.", st.Preset, host),
				mcpAddWebhookOut{mcpPreview: pv}, nil
		},
		act: func() (*mcp.CallToolResult, mcpAddWebhookOut, error) {
			hook, p, err := s.addWebhook(ctx, mcpActor(req), st)
			if err != nil {
				return nil, mcpAddWebhookOut{}, s.mcpFail("add the webhook", err)
			}
			if p.hasErrors() {
				return nil, mcpAddWebhookOut{}, mcpProblems("the webhook was not added", p.Problems())
			}
			view := mcpWebhookOf(hook)
			return mcpText("Webhook %d was added: %s, %s.", hook.ID, hook.Preset, hook.Host), mcpAddWebhookOut{mcpPreview: mcpPreview{Done: true}, Webhook: &view}, nil
		},
	})
}

// errNoWebhookID is the refusal for a webhook id that names no webhook.
func errNoWebhookID(id int64) error {
	return fmt.Errorf("no webhook has the id %d; foreman_settings lists them", id)
}

// mcpWebhookNamed finds the webhook a call names.
func (s *server) mcpWebhookNamed(ctx context.Context, id int64) (notify.Webhook, error) {
	if !s.notifier.CanStore() {
		return notify.Webhook{}, errNoWebhookKey
	}
	hook, err := s.notifier.Get(ctx, id)
	if errors.Is(err, notify.ErrNoWebhook) {
		return notify.Webhook{}, errNoWebhookID(id)
	}
	if err != nil {
		return notify.Webhook{}, s.mcpFail("read the webhook", err)
	}
	return hook, nil
}

// mcpChangeWebhookOut is change_webhook's answer: the webhook as stored, and
// once changed, as saved.
type mcpChangeWebhookOut struct {
	mcpPreview
	Webhook mcpWebhook `json:"webhook"`
}

// webhookSeen is the state of a webhook a preview shows; any change to the
// stored webhook makes the preview stale, a new address on the same host
// included, so a confirm cannot overwrite a newer edit. The stamp is a
// digest, never the address.
func webhookSeen(hook notify.Webhook) string {
	return fmt.Sprintf("%d %s %s %s %v %v %v %s", hook.ID, hook.Preset, hook.Host, hook.Lang, hook.OnEvents(), hook.Unreadable, hook.Plain, hook.Stamp)
}

func (s *server) mcpChangeWebhook(ctx context.Context, req *mcp.CallToolRequest, in mcpChangeWebhookIn) (*mcp.CallToolResult, mcpChangeWebhookOut, error) {
	// A code is spent before any check, so a refused call spends it too.
	call, err := s.spendIfCode(req, in)
	if err != nil {
		return nil, mcpChangeWebhookOut{}, err
	}
	hook, err := s.mcpWebhookNamed(ctx, in.WebhookID)
	if err != nil {
		return nil, mcpChangeWebhookOut{}, err
	}
	on := hookEvents(hook)
	if in.Events != nil {
		if on, err = mcpEvents(in.Events); err != nil {
			return nil, mcpChangeWebhookOut{}, err
		}
	}
	st := newSetup(hook.Preset, in.URL, in.AppToken, in.UserKey, on, hook.Lang)
	if in.Preset != "" {
		st.Preset = notify.Preset(in.Preset)
	}
	if in.Lang != "" {
		st.Lang = i18n.Locale(in.Lang)
	}
	seen := webhookSeen(hook)
	act := func() (*mcp.CallToolResult, mcpChangeWebhookOut, error) {
		saved, p, err := s.changeWebhook(ctx, mcpActor(req), hook, st)
		if errors.Is(err, notify.ErrNoWebhook) {
			return nil, mcpChangeWebhookOut{}, errNoWebhookID(in.WebhookID)
		}
		if errors.Is(err, notify.ErrWebhookChanged) {
			return nil, mcpChangeWebhookOut{}, fmt.Errorf("webhook %d changed while it was being saved, so nothing was saved; call change_webhook again", hook.ID)
		}
		if err != nil {
			return nil, mcpChangeWebhookOut{}, s.mcpFail("save the webhook", err)
		}
		if p.hasErrors() {
			return nil, mcpChangeWebhookOut{}, mcpProblems("the webhook was not changed", p.Problems())
		}
		return mcpText("Webhook %d was saved: %s, %s.", saved.ID, saved.Preset, saved.Host),
			mcpChangeWebhookOut{mcpPreview: mcpPreview{Done: true}, Webhook: mcpWebhookOf(saved)}, nil
	}
	// A new destination is what an AI client steered by chat would change,
	// so only that takes the confirm: a new address, a new Pushover key, or
	// a change to Pushover with its keys, as Update decides (SPEC 14.12,
	// 21.8). A code is still checked against the stored webhook, whatever
	// the preset is now: a preset changed since the preview can turn
	// arguments the preview ignored into what is saved.
	if !st.ChangesAddress() {
		if call.confirming && call.moved(seen) {
			return nil, mcpChangeWebhookOut{}, fmt.Errorf("webhook %d changed since the preview, so nothing was saved; call change_webhook again", hook.ID)
		}
		return act()
	}
	return runTwoStep(s, req, in, call, twoStepTool[mcpChangeWebhookOut]{
		seen: seen,
		before: func() error {
			if p := s.previewHook(ctx, st, &hook); p.hasErrors() {
				return mcpProblems("the webhook was not changed", p.Problems())
			}
			return nil
		},
		preview: func(pv mcpPreview) (*mcp.CallToolResult, mcpChangeWebhookOut, error) {
			host := webhookHost(st)
			pv.Will = webhookSendWill(st, host)
			if st.Preset == notify.Pushover {
				// The keys are write-only, so the preview says only that they change.
				pv.Will = append(pv.Will, "Replace the Pushover application token or user key given; neither is shown, and a key left out keeps its stored value.")
			}
			return mcpText("Nothing has changed yet. Call change_webhook again with the same arguments and confirm_code to send webhook %d to %s.", hook.ID, host),
				mcpChangeWebhookOut{mcpPreview: pv, Webhook: mcpWebhookOf(hook)}, nil
		},
		moved: fmt.Sprintf("Webhook %d changed since the preview, so nothing was saved. Here is a fresh preview and code.", hook.ID),
		act:   act,
	})
}

type mcpDeleteWebhookIn struct {
	mcpConfirmIn
	WebhookID int64 `json:"webhook_id" jsonschema:"the webhook's id from foreman_settings"`
}

type mcpDeleteWebhookOut struct {
	mcpPreview
	Webhook mcpWebhook `json:"webhook"`
}

func (s *server) mcpDeleteWebhook(ctx context.Context, req *mcp.CallToolRequest, in mcpDeleteWebhookIn) (*mcp.CallToolResult, mcpDeleteWebhookOut, error) {
	// A code is spent before any check, so a refused call spends it too.
	call, err := s.spendIfCode(req, in)
	if err != nil {
		return nil, mcpDeleteWebhookOut{}, err
	}
	hook, err := s.mcpWebhookNamed(ctx, in.WebhookID)
	if err != nil {
		return nil, mcpDeleteWebhookOut{}, err
	}
	out := mcpDeleteWebhookOut{Webhook: mcpWebhookOf(hook)}
	seen := webhookSeen(hook)
	return runTwoStep(s, req, in, call, twoStepTool[mcpDeleteWebhookOut]{
		seen: seen,
		preview: func(p mcpPreview) (*mcp.CallToolResult, mcpDeleteWebhookOut, error) {
			p.Will = inEnglishAll(WebhookDeletePage{}.Will())
			out.mcpPreview = p
			return mcpText("Nothing has changed yet. Call delete_webhook again with the same arguments and confirm_code to delete webhook %d (%s, %s).", hook.ID, hook.Preset, hook.Host), out, nil
		},
		moved: fmt.Sprintf("Webhook %d changed since the preview, so nothing was deleted. Here is a fresh preview and code.", hook.ID),
		act: func() (*mcp.CallToolResult, mcpDeleteWebhookOut, error) {
			if err := s.deleteWebhook(ctx, mcpActor(req), hook); err != nil {
				if errors.Is(err, notify.ErrNoWebhook) {
					return nil, mcpDeleteWebhookOut{}, errNoWebhookID(in.WebhookID)
				}
				return nil, mcpDeleteWebhookOut{}, s.mcpFail("delete the webhook", err)
			}
			out.Done = true
			return mcpText("Webhook %d (%s, %s) was deleted.", hook.ID, hook.Preset, hook.Host), out, nil
		},
	})
}

type mcpAccountIn struct {
	Username string `json:"username" jsonschema:"the factorio.com username; write-only"`
	Token    string `json:"token" jsonschema:"the factorio.com token; write-only"`
}

// mcpAccountOut says only where the account stands, never what it is.
type mcpAccountOut struct {
	Source string `json:"source"`
}

// mcpAccountRefusal words a page's refusal in English: the page's own
// problems or its error, never the values sent.
func mcpAccountRefusal(what string, p AccountPage) error {
	if ps := p.Problems(); len(ps) > 0 {
		return mcpProblems(what, ps)
	}
	return fmt.Errorf("%s: %s", what, inEnglish(p.Error))
}

func (s *server) mcpSetAccount(ctx context.Context, req *mcp.CallToolRequest, in mcpAccountIn) (*mcp.CallToolResult, mcpAccountOut, error) {
	p, err := s.setAccount(ctx, mcpActor(req), in.Username, in.Token)
	if err != nil {
		return nil, mcpAccountOut{}, s.mcpFail("store the factorio.com account", err)
	}
	if p.hasErrors() {
		return nil, mcpAccountOut{}, mcpAccountRefusal("the factorio.com account was not stored", p)
	}
	if p.Unchecked {
		return mcpText("The factorio.com account was stored, but factorio.com could not be asked whether it works; the next mod download will tell."),
			mcpAccountOut{Source: accountSource(factorioaccount.Stored)}, nil
	}
	return mcpText("The factorio.com account was stored."), mcpAccountOut{Source: accountSource(factorioaccount.Stored)}, nil
}

func (s *server) mcpRemoveAccount(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, mcpAccountOut, error) {
	removed, p, err := s.removeAccountBy(ctx, mcpActor(req))
	if err != nil {
		return nil, mcpAccountOut{}, s.mcpFail("remove the factorio.com account", err)
	}
	if p.hasErrors() {
		return nil, mcpAccountOut{}, mcpAccountRefusal("the factorio.com account was not removed", p)
	}
	if !removed {
		// Nothing stored: the account is from the environment, or there is none.
		return mcpText("No account is stored here, so nothing was removed."), mcpAccountOut{Source: accountSource(p.Source)}, nil
	}
	return mcpText("The stored factorio.com account was removed."), mcpAccountOut{Source: accountSource(factorioaccount.None)}, nil
}

type mcpPublicModsIn struct {
	On bool `json:"on" jsonschema:"true to turn the public mods page on, false to turn it off"`
}

type mcpPublicModsOut struct {
	On bool `json:"on"`
}

func (s *server) mcpSetPublicMods(ctx context.Context, req *mcp.CallToolRequest, in mcpPublicModsIn) (*mcp.CallToolResult, mcpPublicModsOut, error) {
	v := PublicModsOff
	if in.On {
		v = PublicModsOn
	}
	if err := s.setPublicModsBy(ctx, mcpActor(req), v); err != nil {
		return nil, mcpPublicModsOut{}, s.mcpFail("save the public mods setting", err)
	}
	return mcpText("The public mods page is %s.", onOff(in.On)), mcpPublicModsOut(in), nil
}

// mcpGeneralOut is every General-page setting, under the names
// set_foreman_settings takes.
type mcpGeneralOut struct {
	SnapshotRetention    int  `json:"snapshot_retention"`
	StopCountdownSeconds int  `json:"stop_countdown_seconds"`
	AuditRetentionDays   int  `json:"audit_retention_days"`
	SaveUploadMB         int  `json:"save_upload_mb"`
	ModUploadMB          int  `json:"mod_upload_mb"`
	UpdateCheck          bool `json:"update_check"`
	WikiIcons            bool `json:"wiki_icons"`
}

func (s *server) mcpGeneral(ctx context.Context) mcpGeneralOut {
	return mcpGeneralOf(s.generalValues(ctx), s.generalSwitchValues(ctx))
}

// generalSwitchValues reads every General switch by Key.
func (s *server) generalSwitchValues(ctx context.Context) map[string]bool {
	out := make(map[string]bool, len(generalSwitches))
	for _, d := range generalSwitches {
		out[d.Key] = s.readBool(ctx, d)
	}
	return out
}

func mcpGeneralOf(v map[string]int, sw map[string]bool) mcpGeneralOut {
	return mcpGeneralOut{
		SnapshotRetention:    v[settingSnapshotRetention.Key],
		StopCountdownSeconds: v[settingStopCountdown.Key],
		AuditRetentionDays:   v[settingAuditRetention.Key],
		SaveUploadMB:         v[settingSaveUpload.Key],
		ModUploadMB:          v[settingModUpload.Key],
		UpdateCheck:          sw[settingUpdateCheck.Key],
		WikiIcons:            sw[settingWikiIcons.Key],
	}
}

type mcpSetSettingsIn struct {
	mcpConfirmIn
	SnapshotRetention    *int  `json:"snapshot_retention,omitempty" jsonschema:"automatic snapshots kept per world, 1 to 100"`
	StopCountdownSeconds *int  `json:"stop_countdown_seconds,omitempty" jsonschema:"the default stop countdown in seconds, 0 to 600; 0 means no warning"`
	AuditRetentionDays   *int  `json:"audit_retention_days,omitempty" jsonschema:"days the audit log keeps an entry, 7 to 3650"`
	SaveUploadMB         *int  `json:"save_upload_mb,omitempty" jsonschema:"the largest save upload in MB, 100 to 8192"`
	ModUploadMB          *int  `json:"mod_upload_mb,omitempty" jsonschema:"the largest mod upload in MB, 10 to 2048"`
	UpdateCheck          *bool `json:"update_check,omitempty" jsonschema:"whether Foreman checks GitHub every 6 hours for a newer Foreman release"`
	WikiIcons            *bool `json:"wiki_icons,omitempty" jsonschema:"whether pages show the game's icons in mod text, loaded by each viewer's browser from wiki.factorio.com"`
}

// mcpGeneralChange is one setting a call changes. From and To are numbers,
// or true and false for a switch.
type mcpGeneralChange struct {
	Setting string `json:"setting"`
	From    any    `json:"from"`
	To      any    `json:"to"`
}

type mcpSetSettingsOut struct {
	mcpPreview
	Changes []mcpGeneralChange `json:"changes"`
	// Settings holds the values after the change; on a preview, the values
	// the call would save.
	Settings mcpGeneralOut `json:"settings"`
	// SnapshotsToRemove and WorldsAffected are what the retention in
	// Settings removes, each world at its next automatic snapshot.
	// AuditEntriesToDelete is what the next hourly sweep deletes.
	SnapshotsToRemove    int `json:"snapshots_to_remove"`
	WorldsAffected       int `json:"worlds_affected"`
	AuditEntriesToDelete int `json:"audit_entries_to_delete"`
}

// generalSeen is the state a preview shows: every current value.
func generalSeen(v map[string]int, sw map[string]bool) string {
	var parts []string
	for _, d := range generalSettings {
		parts = append(parts, fmt.Sprintf("%s=%d", d.Key, v[d.Key]))
	}
	for _, d := range generalSwitches {
		parts = append(parts, fmt.Sprintf("%s=%t", d.Key, sw[d.Key]))
	}
	return strings.Join(parts, " ")
}

// trimWill is the General confirm page's trim lines in English, or none
// when no snapshot goes, as the page then is not shown.
func trimWill(trim trimCount) []string {
	if trim.Snapshots == 0 {
		return nil
	}
	var will []string
	for _, l := range trimLines(trim) {
		will = append(will, l.English())
	}
	return will
}

func (s *server) mcpSetSettings(ctx context.Context, req *mcp.CallToolRequest, in mcpSetSettingsIn) (*mcp.CallToolResult, mcpSetSettingsOut, error) {
	// A code is spent before any check, so a refused call spends it too.
	call, err := s.spendIfCode(req, in)
	if err != nil {
		return nil, mcpSetSettingsOut{}, err
	}
	asked := map[string]*int{
		settingSnapshotRetention.Key: in.SnapshotRetention, settingStopCountdown.Key: in.StopCountdownSeconds,
		settingAuditRetention.Key: in.AuditRetentionDays, settingSaveUpload.Key: in.SaveUploadMB, settingModUpload.Key: in.ModUploadMB,
	}
	current := s.generalValues(ctx)
	want := maps.Clone(current)
	var changes []mcpGeneralChange
	for _, d := range generalSettings {
		n := asked[d.Key]
		if n == nil {
			continue
		}
		if !d.valid(*n) {
			return nil, mcpSetSettingsOut{}, fmt.Errorf("%s must be a whole number from %d to %d", d.Key, d.Min, d.Max)
		}
		if *n != current[d.Key] {
			want[d.Key] = *n
			changes = append(changes, mcpGeneralChange{Setting: d.Key, From: current[d.Key], To: *n})
		}
	}
	askedSwitch := map[string]*bool{settingUpdateCheck.Key: in.UpdateCheck, settingWikiIcons.Key: in.WikiIcons}
	currentSw := s.generalSwitchValues(ctx)
	wantSw := maps.Clone(currentSw)
	for _, d := range generalSwitches {
		if on := askedSwitch[d.Key]; on != nil && *on != currentSw[d.Key] {
			wantSw[d.Key] = *on
			changes = append(changes, mcpGeneralChange{Setting: d.Key, From: currentSw[d.Key], To: *on})
		}
	}
	out := mcpSetSettingsOut{Changes: changes, Settings: mcpGeneralOf(want, wantSw)}
	if len(changes) == 0 {
		out.Changes = []mcpGeneralChange{}
		return mcpText("Nothing to change: every setting already has the value asked for, or none was named. Nothing was saved."), out, nil
	}
	trim, err := s.trimCount(ctx, want[settingSnapshotRetention.Key], want[settingAuditRetention.Key])
	if err != nil {
		return nil, mcpSetSettingsOut{}, s.mcpFail("count what the new settings remove", err)
	}
	out.SnapshotsToRemove, out.WorldsAffected, out.AuditEntriesToDelete = trim.Snapshots, trim.Worlds, trim.AuditEntries
	seen := generalSeen(current, currentSw)
	return runTwoStep(s, req, in, call, twoStepTool[mcpSetSettingsOut]{
		seen: seen,
		preview: func(p mcpPreview) (*mcp.CallToolResult, mcpSetSettingsOut, error) {
			p.Will = append(trimWill(trim), fmt.Sprintf("Audit entries the next hourly sweep deletes: %d.", trim.AuditEntries))
			out.mcpPreview = p
			return mcpText("Nothing has changed yet. Call set_foreman_settings again with the same arguments and confirm_code to save %d changed setting(s).", len(changes)), out, nil
		},
		moved: "A setting changed since the preview, so nothing was saved. Here is a fresh preview and code.",
		act: func() (*mcp.CallToolResult, mcpSetSettingsOut, error) {
			if err := s.saveGeneral(ctx, mcpActor(req), want, wantSw); err != nil {
				return nil, mcpSetSettingsOut{}, s.mcpFail("save the settings", err)
			}
			out.Done = true
			return mcpText("Saved %d setting(s).", len(changes)), out, nil
		},
	})
}
