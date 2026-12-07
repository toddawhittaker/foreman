package game

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/toddawhittaker/foreman/internal/world"
)

// stepsOf names each step of op with its state.
func stepsOf(op *Operation) []string {
	var out []string
	if op == nil {
		return nil
	}
	for _, s := range op.Steps {
		out = append(out, s.Name+":"+string(s.State))
	}
	return out
}

// SPEC 7.3, 7.4, 12.9: a start's step list and audit order. The check is
// its first step; the network and the pre-start check run in it, the
// audit entry is written once both pass, and only then are the save's
// players read and the start anyway snapshot taken. A refusal shows the
// check step failed and is audited as start-refused; an audit entry that
// cannot be written ends the start in its check step, with no snapshot
// and no container.
func TestStartStepsAndAuditOrder(t *testing.T) {
	ctx := context.Background()
	broken := func(r *rig, id string) {
		r.writeFile(id, filepath.Join(world.SavesDir, "broken.zip"), []byte("not a zip"))
	}
	// seen is the go-ahead for the problems a start without it refuses.
	seen := func(r *rig, id string) StartOptions {
		pe, ok := errors.AsType[*PrecheckError](r.c.Start(ctx, id, admin, StartOptions{}))
		if !ok {
			r.t.Fatal("the start was not refused by its check")
		}
		return StartOptions{Anyway: true, Seen: AnywayFingerprint(pe.Check, false)}
	}
	launched := []string{StepImage + ":done", StepCreate + ":done", StepStartContainer + ":done", StepLoad + ":done", StepRCON + ":done"}
	unlaunched := []string{StepImage + ":skipped", StepCreate + ":skipped", StepStartContainer + ":skipped", StepLoad + ":skipped", StepRCON + ":skipped"}

	t.Run("start", func(t *testing.T) {
		r := newRig(t, rigOptions{})
		id := r.newWorld("Steps start")
		if err := r.c.Start(ctx, id, admin, StartOptions{}); err != nil {
			t.Fatal(err)
		}
		want := append([]string{StepCheck + ":done"}, launched...)
		if got := stepsOf(r.c.Status(id).Operation); !slices.Equal(got, want) {
			t.Errorf("steps %v, want %v", got, want)
		}
		if got := r.actions(); !slices.Equal(got, []string{AuditStart}) {
			t.Errorf("audit %v, want [%s]", got, AuditStart)
		}
	})

	t.Run("start anyway", func(t *testing.T) {
		r := newRig(t, rigOptions{})
		id := r.newWorld("Steps anyway")
		broken(r, id)
		if err := r.c.Start(ctx, id, admin, seen(r, id)); err != nil {
			t.Fatal(err)
		}
		want := append([]string{StepCheck + ":done", StepSnapshot + ":done"}, launched...)
		if got := stepsOf(r.c.Status(id).Operation); !slices.Equal(got, want) {
			t.Errorf("steps %v, want %v", got, want)
		}
		if got := r.actions(); !slices.Equal(got, []string{AuditStartRefused, AuditStart}) {
			t.Errorf("audit %v, want [%s %s]", got, AuditStartRefused, AuditStart)
		}
	})

	t.Run("refused", func(t *testing.T) {
		r := newRig(t, rigOptions{})
		id := r.newWorld("Steps refused")
		broken(r, id)
		if err := r.c.Start(ctx, id, admin, StartOptions{}); !IsRefusal(err) {
			t.Fatalf("start = %v, want a refusal", err)
		}
		want := append([]string{StepCheck + ":failed"}, unlaunched...)
		if got := stepsOf(r.c.Status(id).Operation); !slices.Equal(got, want) {
			t.Errorf("steps %v, want %v", got, want)
		}
		if got := r.actions(); !slices.Equal(got, []string{AuditStartRefused}) {
			t.Errorf("audit %v, want [%s]", got, AuditStartRefused)
		}
	})

	t.Run("audit fails", func(t *testing.T) {
		r := newRig(t, rigOptions{})
		id := r.newWorld("Steps audit")
		broken(r, id)
		opts := seen(r, id)
		r.audit.mu.Lock()
		r.audit.fail = true
		r.audit.mu.Unlock()
		if err := r.c.Start(ctx, id, admin, opts); err == nil {
			t.Fatal("the start ran without its audit entry")
		}
		want := append([]string{StepCheck + ":failed", StepSnapshot + ":skipped"}, unlaunched...)
		if got := stepsOf(r.c.Status(id).Operation); !slices.Equal(got, want) {
			t.Errorf("steps %v, want %v", got, want)
		}
		if snaps, _ := r.worlds.Snapshots(id); len(snaps) != 0 {
			t.Errorf("snapshots %+v taken without the audit entry", snaps)
		}
		if n := len(r.calls("POST /containers/create")); n != 0 {
			t.Errorf("%d containers made without the audit entry", n)
		}
	})

	// A restart runs the same check after its stop, without the network
	// check or audit entry a start puts inside its check step.
	t.Run("restart", func(t *testing.T) {
		r := newRig(t, rigOptions{})
		id := r.newWorld("Steps restart")
		r.start(id)
		if err := r.c.Restart(ctx, id, admin, StopOptions{}, StartOptions{}); err != nil {
			t.Fatal(err)
		}
		want := append([]string{StepWarn + ":skipped", StepSave + ":done", StepStopContainer + ":done", StepCheck + ":done"}, launched...)
		if got := stepsOf(r.c.Status(id).Operation); !slices.Equal(got, want) {
			t.Errorf("steps %v, want %v", got, want)
		}
		if got := r.actions(); !slices.Equal(got, []string{AuditStart, AuditRestart}) {
			t.Errorf("audit %v, want [%s %s]", got, AuditStart, AuditRestart)
		}
	})
}
