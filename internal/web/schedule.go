package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/notify"
	"github.com/toddawhittaker/foreman/internal/schedule"
	"github.com/toddawhittaker/foreman/internal/store"
)

// PathSchedule is the restart schedule page (SPEC 7.12, DESIGN 8.15).
const PathSchedule = "/settings/restart-schedule"

// The skip routes: skip the next scheduled restart, and undo that (SPEC 7.12).
const (
	PathScheduleSkip     = PathSchedule + "/skip"
	PathScheduleUndoSkip = PathSchedule + "/undo-skip"
)

// Audit actions of the restart schedule (SPEC 12.9).
const (
	AuditScheduleSet      = "restart-schedule-set"
	AuditScheduleSkip     = "restart-schedule-skip"
	AuditScheduleUndoSkip = "restart-schedule-undo-skip"
)

// The results the page reports after a save, a skip, an undo, a skip or
// undo that came too late, or a skip with no restart scheduled.
const (
	scheduleDoneSaved    = "saved"
	scheduleDoneSkipped  = "skipped"
	scheduleDoneUndone   = "unskipped"
	scheduleDoneTooLate  = "late"
	scheduleDoneNone     = "none"
	scheduleBackToServer = "server"
)

// weekOrder is the order the day boxes are offered in, Monday first.
var weekOrder = []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday, time.Sunday}

// dayNames are the day boxes' labels.
var dayNames = map[time.Weekday]i18n.Msg{
	time.Monday: i18n.M("schedule.days.mon"), time.Tuesday: i18n.M("schedule.days.tue"), time.Wednesday: i18n.M("schedule.days.wed"),
	time.Thursday: i18n.M("schedule.days.thu"), time.Friday: i18n.M("schedule.days.fri"), time.Saturday: i18n.M("schedule.days.sat"),
	time.Sunday: i18n.M("schedule.days.sun"),
}

// DayOption is one day's box in the days field.
type DayOption struct {
	// Value is the day's time.Weekday number.
	Value   int
	Label   i18n.Msg
	Checked bool
}

// clockField matches the time input's value, HH:MM.
var clockField = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)

// ZoneGroup is one region's time zones in the select.
type ZoneGroup struct {
	Region string
	Zones  []ZoneOption
}

// ZoneOption is one time zone in the select.
type ZoneOption struct {
	Name     string
	Selected bool
}

// SchedulePage is the restart schedule page. The field values are what the
// form shows: the saved schedule, or what was posted when it was refused.
type SchedulePage struct {
	// On is whether a saved schedule restarts the world; Next is when.
	On   bool
	Next time.Time
	// SavedClock and SavedZone are the saved schedule's time and zone, for
	// the state sentence.
	SavedClock string
	SavedZone  string
	// The form's fields.
	Enabled bool
	Clock   string
	Zone    string
	// Days are the day boxes; EveryDay is whether the saved schedule runs on
	// all seven, for the state sentence.
	Days     []DayOption
	EveryDay bool
	// SkipNext is the set time an admin chose to skip, zero when none is.
	SkipNext time.Time
	// UnderWay: a scheduled restart waits or counts down, so no skip is
	// offered (SPEC 7.12).
	UnderWay bool
	// UTCSelected and Regions are the zone select's options.
	UTCSelected bool
	Regions     []ZoneGroup
	Limit       string
	Saved       bool
	// Done is the result of a skip or an undo, or "".
	Done string
	// Fresh is whether no schedule was ever saved and the form shows the
	// defaults, so a script may preselect the viewer's own zone.
	Fresh bool

	ClockError i18n.Msg
	DaysError  i18n.Msg
	ZoneError  i18n.Msg
	LimitError i18n.Msg
}

func (SchedulePage) templateName() string { return "schedule" }
func (SchedulePage) navItem() string      { return generalPath() }
func (p SchedulePage) hasErrors() bool    { return len(p.Problems()) > 0 }

// Path is where the form posts.
func (SchedulePage) Path() string { return PathSchedule }

// MaxLimit is the longest wait, in hours.
func (SchedulePage) MaxLimit() int { return schedule.MaxLimitHours }

// WarningSeconds is the fixed warning before a scheduled restart.
func (SchedulePage) WarningSeconds() int { return int(schedule.Warning / time.Second) }

// UTC is the zone offered first.
func (SchedulePage) UTC() string { return schedule.UTC }

// Problems lists the form's errors in the order the fields appear.
func (p SchedulePage) Problems() []Problem {
	return problems(Problem{"schedule-time", p.ClockError}, Problem{"schedule-day-1", p.DaysError},
		Problem{"schedule-zone", p.ZoneError}, Problem{"schedule-limit", p.LimitError})
}

func (s *server) scheduleRoutes() {
	s.mux.HandleFunc("GET "+PathSchedule, s.requireUser(s.handleSchedule))
	s.mux.HandleFunc("POST "+PathSchedule, s.requireUser(s.handleScheduleSave))
	s.mux.HandleFunc("POST "+PathScheduleSkip, s.requireUser(s.handleScheduleSkip))
	s.mux.HandleFunc("POST "+PathScheduleUndoSkip, s.requireUser(s.handleScheduleUndoSkip))
}

// clockText writes minutes after midnight as HH:MM.
func clockText(minute int) string { return fmt.Sprintf("%02d:%02d", minute/60, minute%60) }

// dayOptions are the day boxes, with the days in set ticked.
func dayOptions(set int) []DayOption {
	out := make([]DayOption, len(weekOrder))
	for i, d := range weekOrder {
		out[i] = DayOption{Value: int(d), Label: dayNames[d], Checked: set&(1<<d) != 0}
	}
	return out
}

// daysText names the days in set for the audit log, which is in English.
func daysText(set int) string {
	if set == store.AllDays {
		return "every day"
	}
	var names []string
	for _, d := range weekOrder {
		if set&(1<<d) != 0 {
			names = append(names, d.String()[:3])
		}
	}
	return "on " + strings.Join(names, ", ")
}

// schedulePage is the page for the saved schedule.
func (s *server) schedulePage() SchedulePage {
	r, found := s.scheduler.Settings()
	st := s.scheduler.State()
	p := SchedulePage{
		On: r.Enabled, Next: st.Next, SkipNext: st.SkipNext, UnderWay: st.UnderWay(),
		SavedClock: clockText(r.Minute), SavedZone: r.Zone,
		Days: dayOptions(r.Days), EveryDay: r.Days == store.AllDays,
		// A new schedule's box starts ticked, so setting one is one save (DESIGN 8.15).
		Enabled: r.Enabled || !found, Clock: clockText(r.Minute), Zone: r.Zone, Limit: strconv.Itoa(r.LimitHours),
		Fresh: !found,
	}
	p.On = p.On && !p.Next.IsZero()
	return p
}

// withZones fills the zone select, grouped by region, with the page's zone
// selected. A refused zone selects none, so the page never shows UTC as
// chosen when it was not.
func (p SchedulePage) withZones() SchedulePage {
	p.UTCSelected = p.Zone == schedule.UTC
	var groups []ZoneGroup
	for _, z := range schedule.Zones()[1:] {
		region, _, _ := strings.Cut(z, "/")
		if len(groups) == 0 || groups[len(groups)-1].Region != region {
			groups = append(groups, ZoneGroup{Region: region})
		}
		g := &groups[len(groups)-1]
		g.Zones = append(g.Zones, ZoneOption{Name: z, Selected: z == p.Zone})
	}
	p.Regions = groups
	return p
}

func (s *server) handleSchedule(w http.ResponseWriter, r *http.Request, u store.User) {
	p := s.schedulePage()
	switch done := r.URL.Query().Get("done"); done {
	case scheduleDoneSaved:
		p.Saved = true
	case scheduleDoneSkipped, scheduleDoneUndone, scheduleDoneTooLate, scheduleDoneNone:
		p.Done = done
	}
	s.page(w, r, http.StatusOK, u.Username, p.withZones())
}

// parseClock reads HH:MM as minutes after midnight.
func parseClock(v string) (int, bool) {
	m := clockField.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return 0, false
	}
	h, _ := strconv.Atoi(m[1])
	mm, _ := strconv.Atoi(m[2])
	return h*60 + mm, true
}

// parseLimit reads a whole number of hours from 0 to the limit.
func parseLimit(v string) (int, bool) {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 2 || strings.Trim(v, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(v)
	return n, err == nil && n <= schedule.MaxLimitHours
}

// scheduleIn is the schedule form's fields as text. HasDays is whether the
// days were sent; a post without them, as from an older form or a tool that
// leaves them out, keeps the saved days.
type scheduleIn struct {
	Enabled            bool
	Clock, Zone, Limit string
	HasDays            bool
	Days               []string
}

// parseDays reads the ticked days' numbers as a weekday set; an unknown
// value is ignored.
func parseDays(vs []string) int {
	set := 0
	for _, v := range vs {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 && n < 7 {
			set |= 1 << n
		}
	}
	return set
}

// saveSchedule checks and saves the restart schedule and records it in the
// audit log under by. The page returned holds the form's problems when a
// field is refused, and nothing is saved then; the error is for a save that
// failed.
func (s *server) saveSchedule(ctx context.Context, by game.Actor, in scheduleIn) (SchedulePage, error) {
	saved, _ := s.scheduler.Settings()
	next := store.RestartSchedule{Enabled: in.Enabled, UpdatedBy: by.Username}
	p := s.schedulePage()
	p.Enabled = next.Enabled
	p.Clock, p.Zone, p.Limit = in.Clock, in.Zone, in.Limit
	// A refused form shows what was posted, never a zone chosen for the viewer.
	p.Fresh = false
	days := saved.Days
	if in.HasDays {
		days = parseDays(in.Days)
		p.Days = dayOptions(days)
	}
	daysOK := days != 0

	minute, clockOK := parseClock(p.Clock)
	zoneOK := schedule.ValidZone(p.Zone)
	limit, limitOK := parseLimit(p.Limit)
	if next.Enabled {
		if !clockOK {
			p.ClockError = i18n.M("schedule.time.error")
		}
		if !daysOK {
			p.DaysError = i18n.M("schedule.days.error")
		}
		if !zoneOK {
			p.ZoneError = i18n.M("schedule.zone.error")
		}
		if !limitOK {
			p.LimitError = i18n.M("schedule.limit.error", "max", schedule.MaxLimitHours)
		}
		if p.hasErrors() {
			return p, nil
		}
	}
	// While off the fields are ignored: one that does not parse keeps its
	// saved value, so turning the schedule on again is one tick.
	next.Minute, next.Zone, next.Days, next.LimitHours = saved.Minute, saved.Zone, saved.Days, saved.LimitHours
	if daysOK {
		next.Days = days
	}
	if clockOK {
		next.Minute = minute
	}
	if zoneOK {
		next.Zone = p.Zone
	}
	if limitOK {
		next.LimitHours = limit
	}
	if err := s.scheduler.Set(ctx, next); err != nil {
		return p, err
	}
	detail := "off"
	if next.Enabled {
		detail = fmt.Sprintf("%s at %s %s, waiting up to %d h", daysText(next.Days), clockText(next.Minute), next.Zone, next.LimitHours)
	}
	s.audit(ctx, by, AuditScheduleSet, "", detail)
	return p, nil
}

func (s *server) handleScheduleSave(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	p, err := s.saveSchedule(r.Context(), actor(u), scheduleIn{
		Enabled: r.PostFormValue("enabled") != "", Clock: r.PostFormValue("time"), Zone: r.PostFormValue("zone"), Limit: r.PostFormValue("limit_hours"),
		HasDays: r.PostFormValue("days_shown") != "", Days: r.PostForm["days"],
	})
	if err != nil {
		s.fail(w, r, "save the restart schedule", err)
		return
	}
	if p.hasErrors() {
		s.page(w, r, http.StatusBadRequest, u.Username, p.withZones())
		return
	}
	http.Redirect(w, r, PathSchedule+"?done="+scheduleDoneSaved, http.StatusSeeOther)
}

// handleScheduleSkip skips the next scheduled restart, from the Server page
// or the schedule page (SPEC 7.12).
func (s *server) handleScheduleSkip(w http.ResponseWriter, r *http.Request, u store.User) {
	s.skipOrUndo(w, r, u, s.scheduler.SkipNext, AuditScheduleSkip, scheduleDoneSkipped)
}

// handleScheduleUndoSkip runs the skipped restart after all.
func (s *server) handleScheduleUndoSkip(w http.ResponseWriter, r *http.Request, u store.User) {
	s.skipOrUndo(w, r, u, s.scheduler.UndoSkip, AuditScheduleUndoSkip, scheduleDoneUndone)
}

// skipOrUndo runs a skip or its undo, records it in the audit log, and goes
// back to the page it came from, which says what happened (SPEC 17.9). One
// that came too late, or with nothing to skip, changes nothing and says so.
func (s *server) skipOrUndo(w http.ResponseWriter, r *http.Request, u store.User,
	do func(context.Context) (time.Time, bool, error), action, done string) {
	if !s.readForm(w, r) {
		return
	}
	at, changed, err := do(r.Context())
	switch {
	case errors.Is(err, schedule.ErrTooLate):
		done = scheduleDoneTooLate
	case errors.Is(err, schedule.ErrNoRestart):
		done = scheduleDoneNone
	case err != nil:
		s.fail(w, r, "change the next restart", err)
		return
	case changed:
		s.audit(r.Context(), actor(u), action, "", "the restart at "+at.UTC().Format(notify.TimeLayout))
	}
	back := PathSchedule
	if r.PostFormValue("back") == scheduleBackToServer {
		back = PathServer
	}
	http.Redirect(w, r, back+"?done="+done, http.StatusSeeOther)
}

// scheduleSkipDone is the Server page's toast after a skip or its undo.
func (s *server) scheduleSkipDone(r *http.Request) []Toast {
	if s.scheduler == nil {
		return nil
	}
	st := s.scheduler.State()
	return scheduleSkipToasts(r.URL.Query().Get("done"), st.SkipNext, st.Next)
}
