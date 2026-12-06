package web

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/schedule"
)

// scheduleFormDays is scheduleForm with the day boxes, as the page posts it;
// days are time.Weekday numbers.
func scheduleFormDays(on bool, clock, zone, limit string, days ...string) url.Values {
	f := scheduleForm(on, clock, zone, limit)
	f.Set("days_shown", "1")
	f["days"] = days
	return f
}

// SPEC 7.12: the days ticked are saved and audited, the next restart is on
// one of them, and the page shows them ticked. The harness clock is Monday
// 2 November 2026, 12:00 UTC.
func TestScheduleSavesDays(t *testing.T) {
	hn, sc := newScheduleHarness(t)
	c := hn.signIn()
	hn.wantRedirect(hn.post(PathSchedule, scheduleFormDays(true, "04:30", "UTC", "1", "1", "4"), withCookie(c)), PathSchedule+"?done=saved")
	r, _ := sc.Settings()
	if r.Days != 1<<time.Monday|1<<time.Thursday {
		t.Fatalf("days = %07b, want Monday and Thursday", r.Days)
	}
	if got, want := sc.State().Next, time.Date(2026, 11, 5, 4, 30, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("next = %v, want Thursday %v", got, want)
	}
	if got := hn.audits(AuditScheduleSet); len(got) != 1 || got[0] != "alice  on Mon, Thu at 04:30 UTC, waiting up to 1 h" {
		t.Errorf("audit %q", got)
	}
	body := hn.get(PathSchedule, withCookie(c)).Body.String()
	for _, want := range []string{
		"Foreman restarts the active world at 04:30 (", "on the days ticked below. Next restart:",
		`<legend class="required">Days</legend>`,
		`id="schedule-day-1" name="days" value="1" checked> Monday`,
		`id="schedule-day-2" name="days" value="2"> Tuesday`,
		`id="schedule-day-4" name="days" value="4" checked> Thursday`,
		`id="schedule-day-0" name="days" value="0"> Sunday`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q\n%s", want, body)
		}
	}
	// A new schedule offers all seven.
	hn2, _ := newScheduleHarness(t)
	body = hn2.get(PathSchedule, withCookie(hn2.signIn())).Body.String()
	if strings.Count(body, `name="days" value=`) != 7 || strings.Count(body, `checked> `) < 7 {
		t.Errorf("a new schedule does not offer every day ticked\n%s", body)
	}
}

// SPEC 7.12: a save that would leave no day ticked is refused, and nothing
// is saved; while the schedule is off, the saved days are kept.
func TestScheduleRefusesNoDay(t *testing.T) {
	hn, sc := newScheduleHarness(t)
	c := hn.signIn()
	rec := hn.post(PathSchedule, scheduleFormDays(true, "04:00", "UTC", "1"), withCookie(c))
	body := rec.Body.String()
	if rec.Code != 400 || !strings.Contains(body, "Tick at least one day.") || !strings.Contains(body, `href="#schedule-day-1"`) ||
		!strings.Contains(body, `id="schedule-days-error"`) {
		t.Errorf("status %d\n%s", rec.Code, body)
	}
	if _, found := sc.Settings(); found {
		t.Error("a schedule with no day was saved")
	}
	hn.post(PathSchedule, scheduleFormDays(true, "04:00", "UTC", "1", "6"), withCookie(c))
	hn.wantRedirect(hn.post(PathSchedule, scheduleFormDays(false, "04:00", "UTC", "1"), withCookie(c)), PathSchedule+"?done=saved")
	if r, _ := sc.Settings(); r.Enabled || r.Days != 1<<time.Saturday {
		t.Errorf("after turning off with no day: %+v", r)
	}
}

// A post without days_shown, as from an older form or a tool, keeps the
// saved days, even with day values in it; the other fields still save.
func TestSchedulePostWithoutDaysKeepsThem(t *testing.T) {
	hn, sc := newScheduleHarness(t)
	c := hn.signIn()
	hn.wantRedirect(hn.post(PathSchedule, scheduleFormDays(true, "04:00", "UTC", "1", "1", "4"), withCookie(c)), PathSchedule+"?done=saved")
	f := scheduleForm(true, "05:00", "UTC", "2")
	f["days"] = []string{"0"}
	hn.wantRedirect(hn.post(PathSchedule, f, withCookie(c)), PathSchedule+"?done=saved")
	if r, _ := sc.Settings(); r.Days != 1<<time.Monday|1<<time.Thursday || r.Minute != 5*60 || r.LimitHours != 2 {
		t.Errorf("after a post without days_shown: %+v", r)
	}
	if got := hn.audits(AuditScheduleSet); len(got) != 2 || !strings.Contains(got[0], "on Mon, Thu at 05:00 UTC") {
		t.Errorf("audit %q", got)
	}
}

// SPEC 7.12: Skip next restart and its undo, from the schedule page and from
// the Server page, each audited; a save clears the skip.
func TestScheduleSkipAndUndo(t *testing.T) {
	hn, sc := newScheduleHarness(t)
	c := hn.signIn()
	hn.post(PathSchedule, scheduleForm(true, "04:00", "UTC", "1"), withCookie(c))
	body := hn.get(PathSchedule, withCookie(c)).Body.String()
	if !strings.Contains(body, `action="/settings/restart-schedule/skip"`) || !strings.Contains(body, `id="act-schedule-skip">Skip next restart</button>`) {
		t.Errorf("no skip button\n%s", body)
	}

	hn.wantRedirect(hn.post(PathScheduleSkip, url.Values{}, withCookie(c)), PathSchedule+"?done=skipped")
	skipped, next := time.Date(2026, 11, 3, 4, 0, 0, 0, time.UTC), time.Date(2026, 11, 4, 4, 0, 0, 0, time.UTC)
	if st := sc.State(); !st.SkipNext.Equal(skipped) || !st.Next.Equal(next) {
		t.Fatalf("state = %+v", st)
	}
	if got := hn.audits(AuditScheduleSkip); len(got) != 1 || got[0] != "alice  the restart at 2026-11-03 04:00 UTC" {
		t.Errorf("audit %q", got)
	}
	body = hn.get(PathSchedule+"?done=skipped", withCookie(c)).Body.String()
	for _, want := range []string{
		"<span data-toast-text>Skipped the restart at", `id="schedule-skip-note">The restart at <time datetime="2026-11-03T04:00:00Z"`,
		`so the next one is <time datetime="2026-11-04T04:00:00Z"`, `action="/settings/restart-schedule/undo-skip"`,
		`id="act-schedule-skip">Undo skip</button>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q\n%s", want, body)
		}
	}
	// A second skip changes nothing and is not audited again.
	hn.post(PathScheduleSkip, url.Values{}, withCookie(c))
	if got := hn.audits(AuditScheduleSkip); len(got) != 1 {
		t.Errorf("a second skip was audited: %q", got)
	}

	// The undo from the Server page goes back there, with its toast.
	hn.wantRedirect(hn.post(PathScheduleUndoSkip, url.Values{"back": {"server"}}, withCookie(c)), PathServer+"?done=unskipped")
	if st := sc.State(); !st.SkipNext.IsZero() || !st.Next.Equal(skipped) {
		t.Errorf("after undo: %+v", st)
	}
	if got := hn.audits(AuditScheduleUndoSkip); len(got) != 1 || got[0] != "alice  the restart at 2026-11-03 04:00 UTC" {
		t.Errorf("audit %q", got)
	}

	// So does a skip from there; a save then clears it.
	hn.wantRedirect(hn.post(PathScheduleSkip, url.Values{"back": {"server"}}, withCookie(c)), PathServer+"?done=skipped")
	hn.post(PathSchedule, scheduleForm(true, "04:00", "UTC", "2"), withCookie(c))
	if st := sc.State(); !st.SkipNext.IsZero() {
		t.Errorf("a save kept the skip: %+v", st)
	}
	if got := hn.audits(AuditScheduleSet); len(got) != 2 {
		t.Errorf("saves audited %q", got)
	}
}

// A skip with no restart scheduled changes nothing and says so, on the page
// it came from.
func TestScheduleSkipWithNothingToSkip(t *testing.T) {
	hn, _ := newScheduleHarness(t)
	c := hn.signIn()
	hn.wantRedirect(hn.post(PathScheduleSkip, url.Values{"back": {"server"}}, withCookie(c)), PathServer+"?done=none")
	hn.wantRedirect(hn.post(PathScheduleSkip, url.Values{}, withCookie(c)), PathSchedule+"?done=none")
	body := hn.get(PathSchedule+"?done=none", withCookie(c)).Body.String()
	if !strings.Contains(body, "No restart is scheduled, so there is none to skip.") {
		t.Errorf("no refusal toast\n%s", body)
	}
	if strings.Contains(body, `id="act-schedule-skip"`) {
		t.Error("an off schedule offers a skip")
	}
	if got := hn.audits(AuditScheduleSkip); len(got) != 0 {
		t.Errorf("a refused skip was audited: %q", got)
	}
	// Undo with nothing skipped changes nothing.
	hn.wantRedirect(hn.post(PathScheduleUndoSkip, url.Values{}, withCookie(c)), PathSchedule+"?done=unskipped")
	if got := hn.audits(AuditScheduleUndoSkip); len(got) != 0 {
		t.Errorf("an empty undo was audited: %q", got)
	}
}

func TestScheduleSkipNeedsSignIn(t *testing.T) {
	hn, sc := newScheduleHarness(t)
	c := hn.signIn()
	hn.post(PathSchedule, scheduleForm(true, "04:00", "UTC", "1"), withCookie(c))
	hn.wantRedirect(hn.post(PathScheduleSkip, url.Values{}), PathSignIn)
	if !sc.State().SkipNext.IsZero() {
		t.Error("a signed-out post skipped the restart")
	}
}

// The Server page beside the next restart: Skip next restart, or while one
// is skipped, the skip and its undo (SPEC 7.12).
func TestServerPageSkipNextRestart(t *testing.T) {
	p := liveOpsCase(func(*ServerPage) {})
	html := fragmentHTML(t, p, "server-schedule")
	wantAll(t, "the skip button", html, `action="/settings/restart-schedule/skip"`, `name="back" value="server"`,
		`id="act-schedule-skip">Skip next restart</button>`)
	wantNone(t, "no undo", html, "Undo skip")

	skipped := liveOpsCase(func(p *ServerPage) {
		p.Schedule.SkipNext = p.Schedule.Next
		p.Schedule.Next = p.Schedule.Next.AddDate(0, 0, 1)
	})
	html = fragmentHTML(t, skipped, "server-schedule")
	wantAll(t, "the skip", html, `<time datetime="2026-11-13T11:00:00Z" data-age>`,
		`id="schedule-skip-note">The restart at <time datetime="2026-11-12T11:00:00Z"`, `action="/settings/restart-schedule/undo-skip"`,
		`id="act-schedule-skip">Undo skip</button>`)
	wantNone(t, "no skip button", html, "Skip next restart")

	stopped := skipped
	stopped.Status.State = "stopped"
	wantNone(t, "a stopped game", fragmentHTML(t, stopped, "server-schedule"), "act-schedule-skip")

	// While a restart waits or counts down, a skip would reach the one after
	// it, so none is offered.
	for _, ph := range []schedule.Phase{schedule.PhaseWaiting, schedule.PhaseCountdown} {
		under := liveOpsCase(func(p *ServerPage) { p.Schedule.Phase = ph; p.Schedule.WorldID = p.World.ID })
		html = fragmentHTML(t, under, "server-schedule")
		wantAll(t, "the next restart", html, `id="act-schedule"`)
		wantNone(t, string(ph), html, "act-schedule-skip")
	}
}

// SPEC 7.12, 17.9: a skip or its undo says what it did on the page it came
// from, the Server page as well as the schedule page.
func TestScheduleSkipToasts(t *testing.T) {
	skipped, next := time.Date(2026, 11, 3, 4, 0, 0, 0, time.UTC), time.Date(2026, 11, 4, 4, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		done          string
		skipped, next time.Time
		key           string
		err           bool
	}{
		{scheduleDoneSkipped, skipped, next, "schedule.skip.done", false},
		{scheduleDoneUndone, time.Time{}, skipped, "schedule.done.next", false},
		{scheduleDoneTooLate, time.Time{}, next, "schedule.skip.late", true},
		{scheduleDoneNone, time.Time{}, time.Time{}, "schedule.skip.none", true},
	} {
		got := scheduleSkipToasts(c.done, c.skipped, c.next)
		if len(got) != 1 || got[0].Text.Key != c.key || got[0].Error != c.err || got[0].DropParams() != "done" {
			t.Errorf("%s: %+v", c.done, got)
		}
	}
	// A done that no longer matches the state, or none, draws nothing.
	for _, c := range []struct {
		done          string
		skipped, next time.Time
	}{{scheduleDoneSkipped, time.Time{}, next}, {scheduleDoneUndone, skipped, next}, {"", time.Time{}, next}, {"saved", time.Time{}, next}} {
		if got := scheduleSkipToasts(c.done, c.skipped, c.next); got != nil {
			t.Errorf("%q: %+v", c.done, got)
		}
	}
	page := ServerPage{HasWorld: true, ScheduleDone: scheduleSkipToasts(scheduleDoneSkipped, skipped, next)}
	if got := page.toasts(); len(got) != 1 || got[0].Text.Key != "schedule.skip.done" {
		t.Errorf("Server page toasts %+v", got)
	}
}

// SPEC 7.12: the schedule page offers no skip while a restart waits or
// counts down.
func TestSchedulePageHidesSkipWhileUnderWay(t *testing.T) {
	p := SchedulePage{On: true, Next: time.Date(2026, 11, 4, 4, 0, 0, 0, time.UTC), Days: dayOptions(127)}
	if html := pageHTML(t, p); !strings.Contains(html, "Skip next restart") {
		t.Errorf("no skip between restarts\n%s", html)
	}
	p.UnderWay = true
	if html := pageHTML(t, p); strings.Contains(html, "act-schedule-skip") {
		t.Errorf("a skip while a restart is under way\n%s", html)
	}
}

// SPEC 7.12, 21.7: the tool sets the days and refuses none, as the page
// does, and shows a skipped restart.
func TestMCPRestartScheduleDays(t *testing.T) {
	r := newForemanRig(t, nil)
	res, out := r.run(t, "set_restart_schedule", map[string]any{"enabled": true, "time": "04:00", "zone": "UTC", "days": []string{"Monday", "thursday"}})
	if res.IsError || asJSON(out["days"]) != `["monday","thursday"]` {
		t.Fatalf("set: %s %s", resultText(res), asJSON(out))
	}
	if !strings.Contains(resultText(res), "on Mon, Thu at 04:00 UTC") {
		t.Errorf("text %q", resultText(res))
	}
	res, _ = r.run(t, "set_restart_schedule", map[string]any{"enabled": true, "days": []string{}})
	if !res.IsError || !strings.Contains(resultText(res), "Tick at least one day.") {
		t.Errorf("no day: %s", resultText(res))
	}
	// A name that is not a day is refused and named, never dropped.
	res, _ = r.run(t, "set_restart_schedule", map[string]any{"enabled": true, "days": []string{"monday", "Funday"}})
	if !res.IsError || !strings.Contains(resultText(res), `"Funday"`) {
		t.Errorf("unknown day: %s", resultText(res))
	}
	if saved, _ := r.sc.Settings(); saved.Days != 1<<time.Monday|1<<time.Thursday {
		t.Errorf("a refused call changed the days: %+v", saved)
	}
	if _, _, err := r.sc.SkipNext(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, out = r.run(t, "foreman_settings", map[string]any{})
	sched, _ := out["restart_schedule"].(map[string]any)
	if sched["skipped_restart"] == nil || sched["skipped_restart"] == sched["next_restart"] {
		t.Errorf("settings: %s", asJSON(out))
	}
}
