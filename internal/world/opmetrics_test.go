package world

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/toddawhittaker/foreman/internal/telemetry"
)

// opCounter reads how many times op ended with each result; the function it
// returns checks how much each rose since (SPEC 24.6).
func opCounter(t *testing.T, op telemetry.Op) func(ok, refused, failed float64) {
	t.Helper()
	read := func(r telemetry.Result) float64 {
		return telemetry.Read("foreman_operation_duration_seconds", map[string]string{"op": string(op), "result": string(r)})
	}
	o, r, f := read(telemetry.ResultOK), read(telemetry.ResultRefused), read(telemetry.ResultFailed)
	return func(ok, refused, failed float64) {
		t.Helper()
		got := [3]float64{read(telemetry.ResultOK) - o, read(telemetry.ResultRefused) - r, read(telemetry.ResultFailed) - f}
		if want := [3]float64{ok, refused, failed}; got != want {
			t.Errorf("%s ok, refused, failed rose by %v, want %v", op, got, want)
		}
	}
}

func TestSnapshotDurationsByResult(t *testing.T) {
	m, _ := newTestManager(t)
	id := seedWorld(t, m)
	check := opCounter(t, telemetry.OpSnapshot)

	if _, err := m.TakeSnapshot(id, "", "alice"); err != nil {
		t.Fatal(err)
	}
	// An automatic snapshot before a risky operation counts too.
	unlock, err := m.Lock(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AutoSnapshot(id, ReasonBeforeRestore, "", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.TakeSnapshot(id, "", "alice"); !errors.Is(err, ErrBusy) {
		t.Fatalf("busy world: %v", err)
	}
	unlock()
	if _, err := m.TakeSnapshot("nope-not-a-world", "", "alice"); err == nil {
		t.Fatal("a snapshot of no world succeeded")
	}
	check(2, 1, 1)
}

func TestSnapshotRefusedForSpaceCounts(t *testing.T) {
	m, _ := newTestManager(t)
	id := seedWorld(t, m)
	defer SetFreeBytesForTest(0)()
	check := opCounter(t, telemetry.OpSnapshot)
	if _, err := m.TakeSnapshot(id, "", "alice"); !errors.Is(err, ErrNoSpace) {
		t.Fatalf("err %v, want ErrNoSpace", err)
	}
	check(0, 1, 0)
}

func TestImportDurationsByResult(t *testing.T) {
	m, _ := newTestManager(t)
	ctx := context.Background()
	check := opCounter(t, telemetry.OpImport)

	temp := stageImport(t, m, importZip(t, goodWorldFile()))
	if _, err := m.ImportWorldFile(ctx, temp, "Imported", importLimits); err != nil {
		t.Fatal(err)
	}
	temp = stageImport(t, m, importZip(t, goodWorldFile()))
	if _, err := m.ImportWorldFile(ctx, temp, "imported", importLimits); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("name clash: %v", err)
	}
	if _, err := m.ImportFolder(ctx, "no-such-folder", "Other", "2.0.77", false); !errors.Is(err, ErrNoFolder) {
		t.Fatalf("missing folder: %v", err)
	}
	if _, err := m.ImportSave(ctx, "Other", "2.0.77", false, "a.zip", "not-a-temp"); err == nil || opRefused(err) {
		t.Fatalf("a bad temp name: %v, want a failure", err)
	}
	check(1, 2, 1)
}

func TestPurgeDurationsByResult(t *testing.T) {
	m, _ := newTestManager(t)
	seedWorld(t, m)
	id := seedSecond(t, m)
	deleteAt(t, m, id, "Second", t0, 0)
	check := opCounter(t, telemetry.OpPurge)
	ok := func(DeletedWorld) error { return nil }

	if err := m.DeleteForGood("nope", ok); !errors.Is(err, ErrNotDeleted) {
		t.Fatalf("not deleted: %v", err)
	}
	if err := m.DeleteForGood(id, func(DeletedWorld) error { return ErrWrongName }); !errors.Is(err, ErrWrongName) {
		t.Fatalf("a mistyped name: %v", err)
	}
	if err := m.DeleteForGood(id, func(DeletedWorld) error { return errors.New("stop") }); err == nil {
		t.Fatal("before's error did not stop the purge")
	}
	if err := m.DeleteForGood(id, ok); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(m.dirs.Snapshots, id)); err != nil {
		t.Fatalf("the id's folder must stay: %v", err)
	}
	check(1, 2, 1)
}
