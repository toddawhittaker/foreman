package web

import (
	"net/url"
	"strings"

	"github.com/toddawhittaker/foreman/internal/i18n"
)

// Toast is a result message that floats over the page and takes no room
// (DESIGN 6, "Toasts"). A success closes itself; an error stays until closed.
// Field errors stay inline at their field instead.
type Toast struct {
	// Error marks a failed action; otherwise the toast says it was done.
	Error bool
	Text  i18n.Msg
	// Key names the result the toast is about, so a page shows it once
	// (DESIGN 6, "Toasts"); "" for a toast drawn with its answer only.
	Key string
	// Drop names the address parameters that produced the toast, such as
	// "renamed" after a redirect. toast.js takes them out of the address
	// once the toast is shown, so a reload or Back does not show it again.
	Drop []string
	// Said marks a toast a live update read out in its own sentence, so
	// toast.js does not read it again (DESIGN 7.5).
	Said bool
}

// DropParams is Drop as the toast's data-drop attribute.
func (t Toast) DropParams() string { return strings.Join(t.Drop, " ") }

// doneParams are the address parameters a page's success comes from by
// default; toast.js drops them, so a reload shows the toast no more (DESIGN 6,
// "Toasts").
var doneParams = []string{"done"}

// doneToast is a one-toast list for a success, or nothing. drop names the
// address parameters it came from, "done" when none are given.
func doneToast(text i18n.Msg, drop ...string) []Toast {
	if text.IsZero() {
		return nil
	}
	if len(drop) == 0 {
		drop = doneParams
	}
	return []Toast{{Text: text, Drop: drop}}
}

// withErrorToast adds an error toast that sums up a refused action.
func withErrorToast(toasts []Toast, text i18n.Msg) []Toast {
	if text.IsZero() {
		return toasts
	}
	return append(toasts, Toast{Error: true, Text: text})
}

// errorToast is the one error a confirmation or form page sums up, if any.
func errorToast(m i18n.Msg) []Toast {
	if m.IsZero() {
		return nil
	}
	return []Toast{{Error: true, Text: m}}
}

// toastKeys are the keys of ts.
func toastKeys(ts []Toast) []string {
	keys := make([]string, 0, len(ts))
	for _, t := range ts {
		keys = append(keys, t.Key)
	}
	return keys
}

// Toasts are the page's result messages, from pages that have any, after
// a banner Renew's, which any page can show. A page whose htmx answers carry
// its toasts too has them as an exported method.
func (v view) Toasts() []Toast {
	var out []Toast
	// Renewed names only a working token of the user's own
	// (dropSpoofedRenewed), so a crafted link shows no made-up text.
	if v.Renewed != "" {
		out = append(out, Toast{Text: i18n.M("apitokens.done.renewed", "name", v.Renewed), Drop: []string{"done", "name"}})
	}
	switch p := v.Page.(type) {
	case interface{ toasts() []Toast }:
		out = append(out, p.toasts()...)
	case interface{ Toasts() []Toast }:
		out = append(out, p.Toasts()...)
	}
	return out
}

// SwapFailed is the toast for a form swapped in place that got no page back:
// the request failed, or its answer was not a page. Whether the change was
// made is unknown, so it is never sent again.
func (v view) SwapFailed() Toast {
	return Toast{Error: true, Text: i18n.M("common.swap.failed"), Key: "swap-failed"}
}

// SwapBusy is the toast for a press of a form swapped in place that is not
// sent, because another such form's post is still running.
func (v view) SwapBusy() Toast {
	return Toast{Error: true, Text: i18n.M("common.swap.busy"), Key: "swap-busy"}
}

// SwapWaited is the toast for a plain post whose page has not come after
// two minutes in a browser that cannot tell a stopped load from a slow
// answer: its button is ready again, but the change may still be running.
func (v view) SwapWaited() Toast {
	return Toast{Error: true, Text: i18n.M("common.swap.waited"), Key: "swap-waited"}
}

// toasts: a refused sign-in is summed up over the form, which stays as it was
// (SPEC 12.4).
func (p SignInPage) toasts() []Toast {
	switch {
	case p.RateLimited:
		return []Toast{{Error: true, Text: p.RateLimitMessage()}}
	case p.Busy:
		return []Toast{{Error: true, Text: i18n.M("accounts.signin.busy")}}
	}
	return nil
}

// withoutToastResults is addr, a page's own address, without the result
// parameters its toasts came from, so the account menu's forms, which go
// back to addr, never show a toast again (DESIGN 6, "Toasts"). Every other
// parameter stays; an address with nothing to drop is returned as it is.
func withoutToastResults(addr string, toasts []Toast) string {
	if addr == "" {
		return addr
	}
	u, err := url.Parse(addr)
	if err != nil {
		return addr
	}
	q := u.Query()
	changed := false
	for _, t := range toasts {
		for _, n := range t.Drop {
			if q.Has(n) {
				q.Del(n)
				changed = true
			}
		}
	}
	if !changed {
		return addr
	}
	u.RawQuery = q.Encode()
	return u.String()
}
