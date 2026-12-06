package game

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// SPEC 8.5: the server's line is the captured one (testdata README, "Chat");
// the client's line was not captured, so it is read in the same way.
func TestParseChat(t *testing.T) {
	cases := []struct {
		name string
		line string
		want ChatLine
		ok   bool
	}{
		{"server", "2026-11-12 14:59:13 [CHAT] <server>: hello from rcon",
			ChatLine{Time: time.Date(2026, 11, 12, 14, 59, 13, 0, time.UTC), Text: "hello from rcon", Server: true}, true},
		{"client", "2026-11-12 15:00:00 [CHAT] alice: is anyone near the oil field?",
			ChatLine{Time: time.Date(2026, 11, 12, 15, 0, 0, 0, time.UTC), Name: "alice", Text: "is anyone near the oil field?"}, true},
		{"docker time wins", "2026-11-12T14:59:13.765716503Z 2026-11-12 14:59:13 [CHAT] bob: hi",
			ChatLine{Time: time.Date(2026, 11, 12, 14, 59, 13, 765716503, time.UTC), Name: "bob", Text: "hi"}, true},
		{"text with a colon", "2026-11-12 15:00:00 [CHAT] alice: ratio: 3: 1", ChatLine{Time: time.Date(2026, 11, 12, 15, 0, 0, 0, time.UTC), Name: "alice", Text: "ratio: 3: 1"}, true},
		{"empty text", "2026-11-12 15:00:00 [CHAT] alice: ", ChatLine{Time: time.Date(2026, 11, 12, 15, 0, 0, 0, time.UTC), Name: "alice"}, true},
		{"carriage return", "2026-11-12 15:00:00 [CHAT] alice: hi\r", ChatLine{Time: time.Date(2026, 11, 12, 15, 0, 0, 0, time.UTC), Name: "alice", Text: "hi"}, true},
		{"a join is not chat", "2026-11-12 15:00:00 [JOIN] alice joined the game", ChatLine{}, false},
		{"no speaker", "2026-11-12 15:00:00 [CHAT] just words", ChatLine{}, false},
		{"tag inside a log line", "  12.345 Info Foo.cpp:1: 2026-11-12 15:00:00 [CHAT] alice: x", ChatLine{}, false},
		{"command log", "2026-11-12 14:59:13 [COMMAND] <server> (command): /c 1", ChatLine{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := ParseChat(c.line)
			if ok != c.ok || got != c.want {
				t.Errorf("ParseChat(%q) = %+v, %v; want %+v, %v", c.line, got, ok, c.want, c.ok)
			}
		})
	}
}

// The captured log holds the server's chat lines among everything else.
func TestParseChatLinesFromTheCapturedLog(t *testing.T) {
	got := parseChatLines(transcript(t, "2.1.24", "run-players.log"), 0)
	if len(got) == 0 {
		t.Fatal("no chat in the captured log")
	}
	for _, c := range got {
		if !c.Server || c.Text == "" {
			t.Errorf("chat line %+v: want a server line with text", c)
		}
	}
	if !slices.ContainsFunc(got, func(c ChatLine) bool { return c.Text == "hello from rcon" }) {
		t.Errorf("the RCON line is missing: %+v", got)
	}
}

func TestParseChatLinesKeepsTheLast200(t *testing.T) {
	var lines []string
	for i := range ChatHistoryLines + 25 {
		lines = append(lines, "2026-11-12 15:00:00 [CHAT] alice: m"+string(rune('a'+i%26))+strings.Repeat("x", i))
		lines = append(lines, "2026-11-12 15:00:00 [JOIN] bob joined the game")
	}
	got := parseChatLines(lines, 0)
	if len(got) != ChatHistoryLines {
		t.Fatalf("%d lines, want %d", len(got), ChatHistoryLines)
	}
	if want := strings.Repeat("x", 25); !strings.HasSuffix(got[0].Text, want) || len(got[0].Text) != 25+2 {
		t.Errorf("the oldest kept line is %q; want the 26th", got[0].Text)
	}
}

// SPEC 8.5 and the plan's invariants: what a message may be.
func TestCheckChat(t *testing.T) {
	cases := []struct {
		name string
		text string
		want error
	}{
		{"plain", "hello", nil},
		{"one character", "x", nil},
		{"500 characters", strings.Repeat("x", MaxChatRunes), nil},
		{"500 multibyte characters", strings.Repeat("é", MaxChatRunes), nil},
		{"slash inside", "see a/b and /c", nil},
		{"501 characters", strings.Repeat("x", MaxChatRunes+1), ErrChatTooLong},
		{"empty", "", ErrChatEmpty},
		{"blank", "  \t ", ErrChatEmpty},
		{"NUL", "a\x00b", ErrChatNUL},
		{"LF", "a\nb", ErrChatLines},
		{"CR", "a\rb", ErrChatLines},
		{"CRLF at the end", "a\r\n", ErrChatLines},
		{"line separator", "a b", ErrChatLines},
		{"tab", "a\tb", ErrChatControl},
		{"escape", "a\x1b[31mb", ErrChatControl},
		{"backspace", "a\bb", ErrChatControl},
		{"C1 control", "a\u009bb", ErrChatControl},
		{"slash", "/c game.print(1)", ErrChatCommand},
		{"slash alone", "/", ErrChatCommand},
		{"one space then slash (captured: the game runs it)", " /c rcon.print(1)", ErrChatCommand},
		{"three spaces then slash", "   /c rcon.print(1)", ErrChatCommand},
		{"tab then slash", "\t/c 1", ErrChatControl},
		{"no-break space then slash", " /c 1", ErrChatCommand},
		{"zero-width space then slash", "\u200b /c 1", ErrChatCommand},
		{"control character then slash", "\x07/c 1", ErrChatControl},
		{"byte order mark then slash", "\ufeff/c 1", ErrChatCommand},
		{"ideographic space then slash", "\u3000/c 1", ErrChatCommand},
		{"byte order mark after spaces then slash", " \ufeff /c 1", ErrChatCommand},
		// A paragraph separator is a line break first, which is refused too.
		{"paragraph separator then slash", "\u2029/c 1", ErrChatLines},
		{"too long and a slash", "/" + strings.Repeat("x", MaxChatRunes), ErrChatTooLong},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := CheckChat(c.text); !errors.Is(got, c.want) {
				t.Errorf("CheckChat(%q) = %v, want %v", c.text, got, c.want)
			}
		})
	}
}

func chatAudit(r *rig) []string {
	var out []string
	for _, e := range r.audit.list() {
		if e.Action == AuditChat {
			out = append(out, e.Detail)
		}
	}
	return out
}

// SPEC 8.5: a message is audited, then said by the server.
func TestSendChatIsAuditedAndSaid(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Chatty")
	r.start(id)
	if err := r.c.SendChat(context.Background(), id, admin, "welcome, all"); err != nil {
		t.Fatal(err)
	}
	if got := chatAudit(r); !slices.Equal(got, []string{"welcome, all"}) {
		t.Errorf("audit = %q", got)
	}
	if !slices.Contains(r.commands(id), "welcome, all") {
		t.Errorf("the game was sent %q", r.commands(id))
	}
	eventually(t, func() bool {
		return slices.ContainsFunc(r.c.ChatLines(id), func(c ChatLine) bool { return c.Server && c.Text == "welcome, all" })
	}, "the server's chat line in the history")
}

// The plan's invariant: a message that starts with "/" is never sent, never
// escaped, and not recorded as sent. The fake strips leading spaces and runs
// the command, as the real game did.
func TestSendChatNeverRunsACommand(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Commands")
	r.start(id)
	before := len(r.commands(id))
	for _, msg := range []string{"/c rcon.print('ran')", " /c rcon.print('ran')", "   /c rcon.print('ran')", "\u200b/c rcon.print('ran')"} {
		if err := r.c.SendChat(context.Background(), id, admin, msg); !errors.Is(err, ErrChatCommand) {
			t.Errorf("SendChat(%q) = %v, want ErrChatCommand", msg, err)
		}
	}
	// Other blanks the game might strip are refused too, whichever way.
	for _, msg := range []string{"\t/c rcon.print('ran')", "\ufeff/c rcon.print('ran')", "\u3000/c rcon.print('ran')", "\u2029/c rcon.print('ran')", "\u2028 /c rcon.print('ran')"} {
		if err := r.c.SendChat(context.Background(), id, admin, msg); err == nil {
			t.Errorf("SendChat(%q) was accepted", msg)
		}
	}
	if got := chatSent(r, id, before); len(got) != 0 {
		t.Errorf("the game was sent %q", got)
	}
	if got := chatAudit(r); len(got) != 0 {
		t.Errorf("a refused message was audited as sent: %q", got)
	}
}

func TestSendChatRefusesOtherBadMessagesWithoutSending(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Bad")
	r.start(id)
	before := len(r.commands(id))
	for _, msg := range []string{"", "  ", "a\nb", "a\rb", "a\x00b", strings.Repeat("x", MaxChatRunes+1)} {
		if err := r.c.SendChat(context.Background(), id, admin, msg); err == nil {
			t.Errorf("SendChat(%.20q) was accepted", msg)
		}
	}
	if got := chatSent(r, id, before); len(got) != 0 || len(chatAudit(r)) != 0 {
		t.Errorf("something was sent or audited: %q, %q", got, chatAudit(r))
	}
}

// chatSent is what the game was sent after the first before commands,
// leaving out the readings' own /time and /players online: a new run is read
// at once, on its own goroutine, so that reading can land at any moment
// during a test (SPEC 24.7).
func chatSent(r *rig, id string, before int) []string {
	var out []string
	for _, cmd := range r.commands(id)[before:] {
		if cmd != "/time" && cmd != "/players online" {
			out = append(out, cmd)
		}
	}
	return out
}

// SPEC 12.9, the plan's invariant: if the audit fails, nothing is sent.
func TestSendChatIsNotSentWhenTheAuditFails(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Audit")
	r.start(id)
	before := len(r.commands(id))
	r.audit.setFail(true)
	if err := r.c.SendChat(context.Background(), id, admin, "hello"); err == nil {
		t.Fatal("SendChat succeeded without an audit entry")
	}
	if got := chatSent(r, id, before); len(got) != 0 {
		t.Errorf("the game was sent %q", got)
	}
}

func TestSendChatNeedsARunningGame(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Stopped")
	if err := r.c.SendChat(context.Background(), id, admin, "hello"); !errors.Is(err, ErrNotRunning) {
		t.Errorf("SendChat = %v, want ErrNotRunning", err)
	}
	if got := chatAudit(r); len(got) != 0 {
		t.Errorf("audited: %q", got)
	}
}

// SPEC 14.8: a password typed into a message does not reach the audit log.
func TestSendChatRedactsKnownPasswordsInTheAudit(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Chat secret")
	r.writeFile(id, "config/server-settings.json", []byte(`{"game_password":"hunter2-game"}`))
	r.start(id)
	if err := r.c.SendChat(context.Background(), id, admin, "the password is hunter2-game"); err != nil {
		t.Fatal(err)
	}
	if got := chatAudit(r); len(got) != 1 || strings.Contains(got[0], "hunter2-game") {
		t.Errorf("audit = %q", got)
	}
}

// A client's line, injected through the fake, is in the history, and a
// watcher sees it as a log line to parse.
func TestChatLinesFromAClient(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Clients")
	r.start(id)
	if err := r.game.Join(ContainerName(id), "alice"); err != nil {
		t.Fatal(err)
	}
	if err := r.game.Chat(ContainerName(id), "alice", "anyone near the oil?"); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool {
		return slices.ContainsFunc(r.c.ChatLines(id), func(c ChatLine) bool { return c.Name == "alice" && c.Text == "anyone near the oil?" && !c.Server })
	}, "alice's chat line in the history")
}

// A chat line's number is its place in the log, the same in the history and
// in the feed after it, so a reader can ask for those after the last it saw.
func TestChatLinesAreNumbered(t *testing.T) {
	first := parseChatLines([]string{"x", "2026-11-12 15:00:00 [CHAT] a: one", "y", "2026-11-12 15:00:00 [CHAT] a: two"}, 10)
	if len(first) != 2 || first[0].Seq != 11 || first[1].Seq != 13 {
		t.Errorf("parseChatLines = %+v", first)
	}

	r := newRig(t, rigOptions{})
	id := r.newWorld("Numbers")
	r.start(id)
	if err := r.game.Join(ContainerName(id), "alice"); err != nil {
		t.Fatal(err)
	}
	if err := r.game.Chat(ContainerName(id), "alice", "one"); err != nil {
		t.Fatal(err)
	}
	var history []ChatLine
	eventually(t, func() bool { history = r.c.ChatLines(id); return len(history) == 1 }, "the first chat line")

	_, feed, stop := r.c.WatchChat(id)
	defer stop()
	next := feed.Next()
	if next <= history[0].Seq {
		t.Fatalf("the feed starts at %d, before the history's line %d", next, history[0].Seq)
	}
	if err := r.game.Join(ContainerName(id), "bob"); err != nil {
		t.Fatal(err)
	}
	if err := r.game.Chat(ContainerName(id), "bob", "two"); err != nil {
		t.Fatal(err)
	}
	timeout := time.After(10 * time.Second)
	for {
		select {
		case up := <-feed.Updates:
			c, ok := feed.Line(up)
			if !ok {
				continue
			}
			if c.Text != "two" || c.Seq <= history[0].Seq {
				t.Errorf("fed %+v after history %+v", c, history[0])
			}
			if got := r.c.ChatLines(id); len(got) != 2 || got[1].Seq != c.Seq {
				t.Errorf("history %+v disagrees with the feed's %d", got, c.Seq)
			}
			return
		case <-timeout:
			t.Fatal("no chat line in the feed")
		}
	}
}
