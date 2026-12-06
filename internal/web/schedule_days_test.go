package web

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"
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
	// A post without the day boxes, as from a tool, keeps the saved days.
	hn.post(PathSchedule, scheduleForm(true, "05:00", "UTC", "1"), withCookie(c))
	if r, _ := sc.Settings(); r.Days != 1<<time.Saturday || r.Minute != 5*60 {
		t.Errorf("after a post without days: %+v", r)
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
		`id="act-schedule-unskip">Undo skip</button>`,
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

	// The undo from the Server page goes back there.
	hn.wantRedirect(hn.post(PathScheduleUndoSkip, url.Values{"back": {"server"}}, withCookie(c)), PathServer)
	if st := sc.State(); !st.SkipNext.IsZero() || !st.Next.Equal(skipped) {
		t.Errorf("after undo: %+v", st)
	}
	if got := hn.audits(AuditScheduleUndoSkip); len(got) != 1 || got[0] != "alice  the restart at 2026-11-03 04:00 UTC" {
		t.Errorf("audit %q", got)
	}

	// So does a skip from there; a save then clears it.
	hn.wantRedirect(hn.post(PathScheduleSkip, url.Values{"back": {"server"}}, withCookie(c)), PathServer)
	hn.post(PathSchedule, scheduleForm(true, "04:00", "UTC", "2"), withCookie(c))
	if st := sc.State(); !st.SkipNext.IsZero() {
		t.Errorf("a save kept the skip: %+v", st)
	}
	if got := hn.audits(AuditScheduleSet); len(got) != 2 {
		t.Errorf("saves audited %q", got)
	}
}

// A skip with no restart scheduled, or once it is due, changes nothing and
// says so.
func TestScheduleSkipWithNothingToSkip(t *testing.T) {
	hn, _ := newScheduleHarness(t)
	c := hn.signIn()
	hn.wantRedirect(hn.post(PathScheduleSkip, url.Values{"back": {"server"}}, withCookie(c)), PathSchedule+"?done=late")
	body := hn.get(PathSchedule+"?done=late", withCookie(c)).Body.String()
	if !strings.Contains(body, "That restart is already due, so its skip can no longer be changed.") {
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
	wantNone(t, "no undo", html, "act-schedule-unskip")

	skipped := liveOpsCase(func(p *ServerPage) {
		p.Schedule.SkipNext = p.Schedule.Next
		p.Schedule.Next = p.Schedule.Next.AddDate(0, 0, 1)
	})
	html = fragmentHTML(t, skipped, "server-schedule")
	wantAll(t, "the skip", html, `<time datetime="2026-11-13T11:00:00Z" data-age>`,
		`id="schedule-skip-note">The restart at <time datetime="2026-11-12T11:00:00Z"`, `action="/settings/restart-schedule/undo-skip"`,
		`id="act-schedule-unskip">Undo skip</button>`)
	wantNone(t, "no skip button", html, "act-schedule-skip\"")

	stopped := skipped
	stopped.Status.State = "stopped"
	wantNone(t, "a stopped game", fragmentHTML(t, stopped, "server-schedule"), "act-schedule-unskip", "act-schedule-skip")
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
