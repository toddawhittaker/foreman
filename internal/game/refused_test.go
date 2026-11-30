package game

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/docker/dockertest"
	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 12.9, 17.9: every error an action audits as refused is a refusal to
// IsRefusal, so the page words it as one; faults are not.
func TestIsRefusalIsTheAuditedRefusalList(t *testing.T) {
	refusals := []error{
		&refusalError{&PrecheckError{}}, errArchived(), world.ErrModsChanged, ErrNoModFetcher,
		ErrSwitchSame, ErrSwitchNotActive, ErrSwitchNoTarget, ErrSwitchTargetRunning,
		ErrSwitchNoActive, ErrSwitchUnreadable, ErrSwitchNewer, ErrSwitchBusy,
		world.ErrVersionUnsupported, world.ErrVersionNotNewer,
		// A world written by a newer Foreman, refused by the check before an
		// action begins.
		Refusal(world.ErrNewerFormat),
		// A game the stop would refuse, found by the check before an update
		// or mod change begins.
		stopRefusal(ErrPaused), stopRefusal(ErrRCONUnreachable), stopRefusal(ErrNotReady), stopRefusal(ErrForeign),
	}
	for _, err := range refusals {
		if !IsRefusal(err) || !IsRefusal(fmt.Errorf("wrapped: %w", err)) {
			t.Errorf("IsRefusal(%v) is false", err)
		}
	}
	faults := []error{
		ErrSwitchUnsettled, ErrSwitchUnavailable, ErrImageMissing, ErrStartFailed, ErrSaveTimeout,
		&ImageDownloadError{Image: "x:1", Err: errors.New("down")}, errors.New("disk full"),
		// The same errors from the stop inside an action are that action
		// failing, as is a fault the check before it meets.
		ErrPaused, ErrRCONUnreachable, ErrNotReady, ErrForeign, stopRefusal(errors.New("daemon down")),
		// The pre-start check after an action has changed something, such
		// as a mod change's, is that action failing (SPEC 17.9).
		&PrecheckError{},
		// A world a newer Foreman wrote, found inside an action (SPEC 5.1).
		world.ErrNewerFormat,
	}
	for _, r := range []error{ErrPaused, ErrRCONUnreachable, ErrNotReady, ErrForeign} {
		if !errors.Is(stopRefusal(r), r) {
			t.Errorf("stopRefusal(%v) hides the error from errors.Is", r)
		}
	}
	for _, err := range faults {
		if IsRefusal(err) {
			t.Errorf("IsRefusal(%v) is true", err)
		}
	}
}

// SPEC 12.9: a Docker fault in an update's checks is not a refusal: it is
// audited as the update itself, which then failed.
func TestUpdateCheckFaultIsNotARefusal(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.versionWorld("Fault", "2.0.77", "2.0.77-no-space-age.zip")
	r.game.SetImage(ImageRef("2.1.24"), true)
	before := len(r.audit.list())
	r.game.Daemon().SetFailure(500, "daemon down")
	err := r.c.Update(context.Background(), id, "2.1.24", admin, StopOptions{}, StartOptions{})
	r.game.Daemon().SetFailure(0, "")
	if err == nil || IsRefusal(err) {
		t.Fatalf("got %v, want a Docker fault", err)
	}
	added := r.audit.list()[before:]
	if len(added) != 1 || added[0].Action != AuditUpdate {
		t.Errorf("audit entries %+v, want one plain update", added)
	}
}

// SPEC 12.9: a fault in a switch's checks, such as Docker failing, is not a
// refusal: it is audited as the switch itself, which then failed.
func TestSwitchCheckFaultIsNotARefusal(t *testing.T) {
	v := newInvRig(t, "Alpha", "Beta")
	a, b := v.ids[0], v.ids[1]
	v.start(a)
	before := len(v.audit.list())
	v.game.Daemon().SetFailure(500, "daemon down")
	err := v.c.Switch(context.Background(), a, b, admin, StopOptions{}, StartOptions{}, true)
	v.game.Daemon().SetFailure(0, "")
	if err == nil || IsRefusal(err) {
		t.Fatalf("got %v, want a Docker fault", err)
	}
	added := v.audit.list()[before:]
	if len(added) != 1 || added[0].Action != AuditSwitch {
		t.Errorf("audit entries %+v, want one plain switch", added)
	}
}

// SPEC 12.9: an action made through an API token records the token's name in
// its audit entry.
func TestAuditEntryNamesTheAPIToken(t *testing.T) {
	r := newRig(t, rigOptions{})
	id, err := r.worlds.Create(context.Background(), "Empty", "2.1.24", false)
	if err != nil {
		t.Fatal(err)
	}
	by := Actor{UserID: 7, Username: "alice", Token: "bot"}
	if err := r.c.Start(context.Background(), id, by, StartOptions{}); err == nil {
		t.Fatal("a world with no save was not refused")
	}
	entries := r.audit.list()
	if len(entries) == 0 {
		t.Fatal("no audit entry")
	}
	if e := entries[len(entries)-1]; e.TokenName != "bot" || e.Username != "alice" {
		t.Errorf("audit entry %+v, want token name bot and user alice", e)
	}
}

// SPEC 12.9: a start or restart the checks refuse is recorded as a refusal,
// with the reason, in one audit entry and one log line, and never as the
// action itself.
func TestRefusalIsAuditedAndLoggedWithReason(t *testing.T) {
	for _, action := range []string{AuditStart, AuditRestart} {
		t.Run(action, func(t *testing.T) {
			var logs lockedBuffer
			r := newRig(t, rigOptions{logs: &logs})
			id, err := r.worlds.Create(context.Background(), "Empty", "2.1.24", false)
			if err != nil {
				t.Fatal(err)
			}
			before := len(r.audit.list())
			switch action {
			case AuditStart:
				err = r.c.Start(context.Background(), id, admin, StartOptions{})
			default:
				err = r.c.Restart(context.Background(), id, admin, StopOptions{}, StartOptions{})
			}
			if err == nil {
				t.Fatal("a world with no save was not refused")
			}
			added := r.audit.list()[before:]
			if len(added) != 1 {
				t.Fatalf("audit entries %+v, want one", added)
			}
			if e := added[0]; e.Action != action+"-refused" || e.WorldID != id || e.Detail != err.Error() || e.Username != admin.Username {
				t.Errorf("audit entry %+v, want %s-refused with the reason %q", e, action, err)
			}
			if n := strings.Count(logs.String(), action+" refused"); n != 1 {
				t.Errorf("%d log lines name the refusal, want 1:\n%s", n, logs.String())
			}
			if !strings.Contains(logs.String(), "reason=") {
				t.Errorf("the log line does not give the reason:\n%s", logs.String())
			}
		})
	}
}

// SPEC 12.9: when a check fails and its audit entry cannot be written
// either, only the audit fault is returned, so the check's own error goes
// to the log rather than being lost.
func TestCheckFaultIsLoggedWhenItsAuditFails(t *testing.T) {
	var logs lockedBuffer
	r := newRig(t, rigOptions{logs: &logs})
	id := r.newWorld("Unaudited check")
	r.audit.setFail(true)
	err := r.c.checkFailed(context.Background(), admin, AuditStart, id, "", errors.New("the disk is on fire"))
	if err == nil || !strings.Contains(err.Error(), "the database is gone") {
		t.Fatalf("got %v, want the audit fault", err)
	}
	got := logs.String()
	if !strings.Contains(got, "a check before the action failed, and so did its audit entry") || !strings.Contains(got, "the disk is on fire") {
		t.Errorf("log %q, want the check's own error", got)
	}
}

// SPEC 7.6, 17.9: a stop that cannot reach RCON is the stop failing, not a
// refusal: the page says it failed, as the audit log's plain stop does.
func TestStopWithoutRCONIsNotARefusal(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Deaf")
	r.start(id)
	r.game.SetRCONRefuse(ContainerName(id), true)
	before := len(r.audit.list())
	err := r.c.Stop(context.Background(), id, admin, StopOptions{})
	if !errors.Is(err, ErrRCONUnreachable) || IsRefusal(err) {
		t.Fatalf("got %v (refusal %t), want ErrRCONUnreachable as a failure", err, IsRefusal(err))
	}
	if added := r.audit.list()[before:]; len(added) != 1 || added[0].Action != AuditStop {
		t.Errorf("audit entries %+v, want one plain stop", added)
	}
}

// SPEC 10.3, 12.9: RCON failing at the stop after the download is the
// update failing, not a refusal: the check before it began passed.
func TestUpdateRCONFailureAfterTheDownloadIsNotARefusal(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.versionWorld("Drop", "2.0.77", "2.0.77-no-space-age.zip")
	r.game.SetImage(ImageRef("2.1.24"), false)
	r.start(id)
	if err := r.game.Join(ContainerName(id), "dana"); err != nil {
		t.Fatal(err)
	}
	before := len(r.audit.list())
	done := make(chan error, 1)
	go func() {
		done <- r.c.Update(context.Background(), id, "2.1.24", admin, StopOptions{Countdown: 2 * time.Second}, StartOptions{})
	}()
	eventually(t, func() bool { _, ok := r.c.Status(id).Operation.CountdownEnds(); return ok }, "the countdown")
	r.game.SetRCONRefuse(ContainerName(id), true)
	if err := r.game.DropRCON(ContainerName(id)); err != nil {
		t.Fatal(err)
	}
	err := <-done
	if !errors.Is(err, ErrRCONUnreachable) || IsRefusal(err) {
		t.Fatalf("Update = %v (refusal %t), want ErrRCONUnreachable as a failure", err, IsRefusal(err))
	}
	if got := stepState(r.c.Status(id).Operation, StepDownload); got != StepDone {
		t.Errorf("download step %s, want done", got)
	}
	if added := r.audit.list()[before:]; len(added) != 1 || added[0].Action != AuditUpdate {
		t.Errorf("audit entries %+v, want one plain update", added)
	}
	r.game.SetRCONRefuse(ContainerName(id), false)
}

// SPEC 4.3, 12.9: a container Foreman did not make, under the world's
// container name, refuses the update before it begins.
func TestUpdateRefusesAForeignContainer(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.versionWorld("Foreign", "2.0.77", "2.0.77-no-space-age.zip")
	r.game.SetImage(ImageRef("2.1.24"), true)
	r.game.Daemon().Seed(dockertest.Container{Name: ContainerName(id), Status: "running"})
	before := len(r.audit.list())
	err := r.c.Update(context.Background(), id, "2.1.24", admin, StopOptions{}, StartOptions{})
	if !errors.Is(err, ErrForeign) || !IsRefusal(err) {
		t.Fatalf("Update = %v (refusal %t), want ErrForeign as a refusal", err, IsRefusal(err))
	}
	if added := r.audit.list()[before:]; len(added) != 1 || added[0].Action != AuditUpdateRefused {
		t.Errorf("audit entries %+v, want one %s", added, AuditUpdateRefused)
	}
	if v := r.metaVersion(id); v != "2.0.77" {
		t.Errorf("world at %s", v)
	}
}

// SPEC 9.4, 12.9: a Docker fault in the check a mod change makes of the stop
// is not a refusal: it is audited as the mod change, which then failed.
func TestApplyModsStopCheckFaultIsNotARefusal(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Fault")
	op := r.modOp(id, "no change")
	r.game.Daemon().SetFailure(500, "daemon down")
	err := r.applyMods(id, op)
	r.game.Daemon().SetFailure(0, "")
	if err == nil || IsRefusal(err) {
		t.Fatalf("got %v, want a Docker fault", err)
	}
	if done, refused := r.modAudit(); len(done) != 1 || len(refused) != 0 {
		t.Errorf("audit entries %v, refused %v, want one plain mod change", done, refused)
	}
}

// SPEC 7.4, 12.9, 17.9: the pre-start check of a start runs before anything
// is done, so its problems are a refusal, audited as one.
func TestStartPrecheckIsARefusal(t *testing.T) {
	r := newRig(t, rigOptions{})
	id, err := r.worlds.Create(context.Background(), "Empty", "2.1.24", false)
	if err != nil {
		t.Fatal(err)
	}
	before := len(r.audit.list())
	err = r.c.Start(context.Background(), id, admin, StartOptions{})
	if _, ok := errors.AsType[*PrecheckError](err); !ok || !IsRefusal(err) {
		t.Fatalf("Start = %v (refusal %t), want a *PrecheckError as a refusal", err, IsRefusal(err))
	}
	if added := r.audit.list()[before:]; len(added) != 1 || added[0].Action != AuditStartRefused {
		t.Errorf("audit entries %+v, want one %s", added, AuditStartRefused)
	}
}

// SPEC 7.4, 9.4, 17.9: the pre-start check after a mod change has stopped
// the game, taken the snapshot and applied the mods is the change failing,
// not a refusal, as the audit log's plain mods entry says.
func TestModsCheckAfterTheChangeIsAFailure(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Bad mod")
	r.start(id)
	f := newFetcher()
	dl := r.offer(f, "oldline", "1.0.0", "1.1") // made for another game line
	r.c.SetModFetcher(f)
	err := r.applyMods(id, r.modOp(id, "install oldline", dl))
	if _, ok := errors.AsType[*PrecheckError](err); !ok || IsRefusal(err) {
		t.Fatalf("ApplyMods = %v (refusal %t), want a *PrecheckError as a failure", err, IsRefusal(err))
	}
	if done, refused := r.modAudit(); len(done) != 1 || len(refused) != 0 {
		t.Errorf("audit done %v refused %v, want one plain mods entry", done, refused)
	}
}

// SPEC 4.3, 7.8, 12.9: a container Foreman did not make, under the name of
// the world a switch goes to, refuses the switch before it begins.
func TestSwitchRefusesAForeignContainerAtItsDestination(t *testing.T) {
	v := newInvRig(t, "Alpha", "Beta")
	a, b := v.ids[0], v.ids[1]
	v.start(a)
	v.game.Daemon().Seed(dockertest.Container{Name: ContainerName(b), Status: "exited"})
	before := len(v.audit.list())
	err := v.c.Switch(context.Background(), a, b, admin, StopOptions{}, StartOptions{}, true)
	if !errors.Is(err, ErrForeign) || !IsRefusal(err) {
		t.Fatalf("Switch = %v (refusal %t), want ErrForeign as a refusal", err, IsRefusal(err))
	}
	if added := v.audit.list()[before:]; len(added) != 1 || added[0].Action != AuditSwitchRefused {
		t.Errorf("audit entries %+v, want one %s", added, AuditSwitchRefused)
	}
	if st := v.c.Status(a).State; st != StateRunning {
		t.Errorf("Alpha is %s after the refusal, want running", st)
	}
}

// SPEC 5.1, 10.3, 12.9: Foreman never chooses to change a world a newer
// Foreman wrote, so an update of one still running is refused before its
// stop: the game keeps running and is never asked to save.
func TestUpdateRefusesANewerFormatWorldBeforeTheStop(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.versionWorld("Newer", "2.0.77", "2.0.77-no-space-age.zip")
	r.game.SetImage(ImageRef("2.1.24"), true)
	r.start(id)
	r.writeFile(id, world.MetaFile, []byte(`{"format_version": 99, "name": "Newer", "game_version": "2.0.77"}`))
	before := len(r.audit.list())
	err := r.c.Update(context.Background(), id, "2.1.24", admin, StopOptions{}, StartOptions{})
	if !errors.Is(err, world.ErrNewerFormat) || !IsRefusal(err) {
		t.Fatalf("Update = %v (refusal %t), want ErrNewerFormat as a refusal", err, IsRefusal(err))
	}
	if added := r.audit.list()[before:]; len(added) != 1 || added[0].Action != AuditUpdateRefused {
		t.Errorf("audit entries %+v, want one %s", added, AuditUpdateRefused)
	}
	if slices.Contains(r.commands(id), "/server-save") {
		t.Error("the game was asked to save before the refusal")
	}
	if cs := r.container(id); cs.Status != "running" {
		t.Errorf("the game is %q after the refusal, want running", cs.Status)
	}
}

// SPEC 5.1, 10.4: a rollback of a running world a newer Foreman wrote is
// refused before anything is done: no audit entry, as there is no refused
// rollback to record, and the game keeps running, never asked to save.
func TestRollbackRefusesANewerFormatWorldBeforeTheStop(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.versionWorld("Newer", "2.0.77", "2.0.77-no-space-age.zip")
	r.game.SetImage(ImageRef("2.1.24"), true)
	r.start(id)
	if err := r.c.Update(context.Background(), id, "2.1.24", admin, StopOptions{}, StartOptions{}); err != nil {
		t.Fatal(err)
	}
	r.writeFile(id, world.MetaFile, []byte(`{"format_version": 99, "name": "Newer", "game_version": "2.1.24"}`))
	before, saves := len(r.audit.list()), countOf(r.commands(id), "/server-save")
	_, err := r.c.Rollback(context.Background(), id, admin, StopOptions{})
	if !errors.Is(err, world.ErrNewerFormat) || !IsRefusal(err) {
		t.Fatalf("Rollback = %v (refusal %t), want ErrNewerFormat as a refusal", err, IsRefusal(err))
	}
	if added := r.audit.list()[before:]; len(added) != 0 {
		t.Errorf("audit entries %+v, want none", added)
	}
	if n := countOf(r.commands(id), "/server-save"); n != saves {
		t.Errorf("the game was asked to save %d times before the refusal", n-saves)
	}
	if cs := r.container(id); cs.Status != "running" {
		t.Errorf("the game is %q after the refusal, want running", cs.Status)
	}
}
