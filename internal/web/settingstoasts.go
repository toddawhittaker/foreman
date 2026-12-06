package web

import (
	"time"

	"github.com/toddawhittaker/foreman/internal/i18n"
)

// The Settings area's result messages are toasts, so a page that comes back
// after a save shows its plates and fields where they were (DESIGN 6,
// "Toasts"). Field errors stay at their fields.

func (p GeneralPage) toasts() []Toast {
	if !p.Saved {
		return nil
	}
	// The trim counts stay in the page, in plain text, after the toast closes.
	return doneToast(i18n.M("general.done"))
}

// scheduleSkipToasts is the toast a skip or its undo leaves, on the schedule
// page or the Server page, from its done parameter and where the schedule
// stands now (SPEC 7.12, 17.9).
func scheduleSkipToasts(done string, skipped, next time.Time) []Toast {
	switch {
	case done == scheduleDoneTooLate:
		return []Toast{{Error: true, Text: i18n.M("schedule.skip.late"), Drop: doneParams}}
	case done == scheduleDoneNone:
		return []Toast{{Error: true, Text: i18n.M("schedule.skip.none"), Drop: doneParams}}
	case done == scheduleDoneSkipped && !skipped.IsZero():
		return doneToast(i18n.M("schedule.skip.done", "skipped", momentUTC(skipped), "next", momentUTC(next)))
	case done == scheduleDoneUndone && skipped.IsZero() && !next.IsZero():
		return doneToast(i18n.M("schedule.done.next", "next", momentUTC(next)))
	}
	return nil
}

func (p SchedulePage) toasts() []Toast {
	switch {
	case p.Done != "":
		return scheduleSkipToasts(p.Done, p.SkipNext, p.Next)
	case !p.Saved:
		return nil
	case p.On:
		return doneToast(i18n.M("schedule.done.next", "next", momentUTC(p.Next)))
	default:
		return doneToast(i18n.M("schedule.done.off"))
	}
}

func (p NotificationsPage) toasts() []Toast { return doneToast(p.Done, "done", "preset", "host") }

func (p PublicModsSettingsPage) toasts() []Toast {
	switch p.Done {
	case "on":
		return doneToast(i18n.M("publicmods.settings.done.on"))
	case "off":
		return doneToast(i18n.M("publicmods.settings.done.off"))
	}
	return nil
}

func (p APITokensPage) toasts() []Toast {
	drop := []string{"done", "name"}
	switch p.Done {
	case "":
		return nil
	case "revoked":
		return doneToast(i18n.M("apitokens.done.revoked", "name", p.DoneName), drop...)
	case "mcp-on":
		return doneToast(i18n.M("apitokens.done.mcp_on"), drop...)
	case "mcp-off":
		return doneToast(i18n.M("apitokens.done.mcp_off"), drop...)
	case "api-on":
		return doneToast(i18n.M("apitokens.done.api_on"), drop...)
	default:
		return doneToast(i18n.M("apitokens.done.api_off"), drop...)
	}
}

func (p UsersPage) toasts() []Toast {
	var out []Toast
	switch p.Done {
	case "deleted":
		out = doneToast(i18n.M("users.done.deleted"))
	case userDoneRenamed:
		out = doneToast(i18n.M("users.done.renamed"))
	case userDoneBlocked:
		out = doneToast(i18n.M("users.done.blocked"))
	case userDoneUnblocked:
		out = doneToast(i18n.M("users.done.unblocked"))
	case "":
	default:
		out = doneToast(i18n.M("users.done.password"))
	}
	return withErrorToast(out, p.Error)
}

func (p AccountPage) toasts() []Toast { return withErrorToast(doneToast(p.Done), p.Error) }
