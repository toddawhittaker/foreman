package web

import (
	"fmt"
	"html/template"
	"slices"
)

// emptyThings are the things an empty state can draw (DESIGN 7.3), each with
// its icon in messages.css.
var emptyThings = []string{"snapshots", "worlds", "mods", "saves", "deleted", "players", "console", "settings", "notify", "chat"}

// Empty is the empty partial's input: what is missing, the sentence that names
// the next step (a string or HTML), and an id for scripts, if any.
type Empty struct {
	Thing string
	Text  any
	ID    string
}

// emptyState makes the empty partial's input:
// {{template "empty" (empty "worlds" (t "worlds.empty"))}}, with an optional id last.
func emptyState(thing string, text any, id ...string) (Empty, error) {
	if !slices.Contains(emptyThings, thing) {
		return Empty{}, fmt.Errorf("empty state: no drawing for %q", thing)
	}
	if len(id) > 1 {
		return Empty{}, fmt.Errorf("empty state: one id at most, got %d", len(id))
	}
	e := Empty{Thing: thing, Text: text}
	if len(id) == 1 {
		e.ID = id[0]
	}
	return e, nil
}

// messageWords are the locale keys of each message kind's bold word
// (DESIGN 7.3).
var messageWords = map[string]string{
	"error":   "common.error.label",
	"warning": "common.label.warning",
	"success": "common.label.done",
	"note":    "common.label.note",
}

// messageWord is the locale key of a message kind's word.
func messageWord(kind string) (string, error) {
	key, ok := messageWords[kind]
	if !ok {
		return "", fmt.Errorf("message: no kind %q", kind)
	}
	return key, nil
}

// Message is the input of the message partials: its kind, its lead
// paragraph's body (a string or HTML; nil when the box writes its own lead),
// and the box's own attributes.
type Message struct {
	Kind string
	Body any
	// ID names the box for a script, a link or a test.
	ID string
	// Class adds a page's own classes after the kind's.
	Class string
	// Focus makes the box a focus target (tabindex="-1"), and Autofocus
	// gives it focus on load (SPEC 17.9).
	Focus     bool
	Autofocus bool
	// Role is "alert" for an error that appears after an action without a
	// page load (DESIGN 7.3).
	Role   string
	Hidden bool
	// Flip is the box's data-flip key, for the list motion script.
	Flip string
	// Hook is the box's data-hook, for a script that fills or shows it.
	Hook string
}

// message makes the message partials' input, with any attributes as name
// and value pairs after the body. focus, autofocus and hidden take any value
// and read it as {{if}} would, so a condition such as (and .A .B) passes as is:
// {{template "message" (message "note" (t "x.note"))}}, or
// {{template "message-open" (message "error" (msg .Error) "id" "x-error" "focus" true)}}.
func message(kind string, body any, pairs ...any) (Message, error) {
	if _, err := messageWord(kind); err != nil {
		return Message{}, err
	}
	m := Message{Kind: kind, Body: body}
	if len(pairs)%2 != 0 {
		return m, fmt.Errorf("message: %d arguments after the body, want name and value pairs", len(pairs))
	}
	for i := 0; i+1 < len(pairs); i += 2 {
		name, _ := pairs[i].(string)
		value := pairs[i+1]
		var ok bool
		switch name {
		case "id":
			m.ID, ok = value.(string)
		case "class":
			m.Class, ok = value.(string)
		case "focus":
			m.Focus, ok = template.IsTrue(value)
		case "autofocus":
			m.Autofocus, ok = template.IsTrue(value)
		case "role":
			m.Role, ok = value.(string)
		case "hidden":
			m.Hidden, ok = template.IsTrue(value)
		case "flip":
			m.Flip, ok = value.(string)
		case "hook":
			m.Hook, ok = value.(string)
		default:
			return m, fmt.Errorf("message: no attribute %v", pairs[i])
		}
		if !ok {
			return m, fmt.Errorf("message: %s is a %T", name, value)
		}
	}
	if m.Autofocus && !m.Focus {
		return m, fmt.Errorf("message: autofocus needs focus, so the box can hold it")
	}
	return m, nil
}

// workingWords is the working partial's words. The bar alone says nothing,
// and under reduced motion it stands still, so the words are required
// (DESIGN 7.6).
func workingWords(words any) (any, error) {
	if words == nil || fmt.Sprint(words) == "" {
		return nil, fmt.Errorf("working bar: no words")
	}
	return words, nil
}

// FormFoot is the form-foot partial's input. Submit is the primary button's
// words; Cancel, when set, is where Cancel leads. Back, when it has a path,
// leads the bar as a guided step's Back (SPEC 5.6). Note comes next; with
// Status it is a live region a script fills, so it may start empty.
// DraftDrop marks Cancel as the link that drops the form's kept draft
// (settingsdraft.js). Second, when set, is a plain submit button just before
// the primary, posting to SecondAction when that is set.
type FormFoot struct {
	Back         FlowLink
	Note         any
	NoteID       string
	Status       bool
	Cancel       string
	CancelText   string
	DraftDrop    bool
	Second       string
	SecondID     string
	SecondAction string
	Submit       string
	SubmitID     string
}

// formFoot makes the form-foot partial's input from name and value pairs:
// {{template "form-foot" (formFoot "submit" (t "x.save") "cancel" .BackPath "cancelText" (t "worlds.cancel"))}}.
func formFoot(pairs ...any) (FormFoot, error) {
	var f FormFoot
	if len(pairs)%2 != 0 {
		return f, fmt.Errorf("form foot: %d arguments, want name and value pairs", len(pairs))
	}
	for i := 0; i+1 < len(pairs); i += 2 {
		name, _ := pairs[i].(string)
		value := pairs[i+1]
		var ok bool
		switch name {
		case "back":
			f.Back, ok = value.(FlowLink)
		case "note":
			f.Note, ok = value, true
		case "noteID":
			f.NoteID, ok = value.(string)
		case "status":
			f.Status, ok = value.(bool)
		case "cancel":
			f.Cancel, ok = value.(string)
		case "cancelText":
			f.CancelText, ok = value.(string)
		case "draftDrop":
			f.DraftDrop, ok = value.(bool)
		case "second":
			f.Second, ok = value.(string)
		case "secondID":
			f.SecondID, ok = value.(string)
		case "secondAction":
			f.SecondAction, ok = value.(string)
		case "submit":
			f.Submit, ok = value.(string)
		case "submitID":
			f.SubmitID, ok = value.(string)
		default:
			return f, fmt.Errorf("form foot: no field %v", pairs[i])
		}
		if !ok {
			return f, fmt.Errorf("form foot: %s is a %T", name, value)
		}
	}
	if f.Submit == "" {
		return f, fmt.Errorf("form foot: no submit words")
	}
	if f.Status && f.NoteID == "" {
		return f, fmt.Errorf("form foot: a status note needs a noteID for the script that fills it")
	}
	if (f.Cancel == "") != (f.CancelText == "") {
		return f, fmt.Errorf("form foot: cancel and cancelText go together")
	}
	if f.DraftDrop && f.Cancel == "" {
		return f, fmt.Errorf("form foot: draftDrop marks Cancel, and there is none")
	}
	if f.Second == "" && (f.SecondID != "" || f.SecondAction != "") {
		return f, fmt.Errorf("form foot: secondID and secondAction mark the second button, and there is none")
	}
	return f, nil
}
