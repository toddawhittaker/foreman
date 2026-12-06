package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRestartSchedule(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if _, found, err := s.RestartSchedule(ctx); err != nil || found {
		t.Fatalf("empty store: found = %v, err = %v", found, err)
	}
	// Monday and Friday.
	want := RestartSchedule{Enabled: true, Minute: 4 * 60, Zone: "Europe/London", Days: 1<<1 | 1<<5, LimitHours: 1, UpdatedBy: "todd"}
	if err := s.SetRestartSchedule(ctx, want, t0); err != nil {
		t.Fatal(err)
	}
	got, found, err := s.RestartSchedule(ctx)
	want.UpdatedAt = t0
	if err != nil || !found || got != want {
		t.Fatalf("read back %+v, %v, %v; want %+v", got, found, err, want)
	}

	// Saving again replaces the one row.
	later := t0.Add(time.Hour)
	next := RestartSchedule{Enabled: false, Minute: 0, Zone: "UTC", Days: AllDays, LimitHours: 0, UpdatedBy: "ann"}
	if err := s.SetRestartSchedule(ctx, next, later); err != nil {
		t.Fatal(err)
	}
	got, _, _ = s.RestartSchedule(ctx)
	next.UpdatedAt = later
	if got != next {
		t.Errorf("after replace %+v, want %+v", got, next)
	}
}

func TestRestartScheduleRefusesOutOfRange(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	for _, r := range []RestartSchedule{
		{Minute: 1440, Zone: "UTC", Days: AllDays, LimitHours: 1},
		{Minute: -1, Zone: "UTC", Days: AllDays, LimitHours: 1},
		{Minute: 0, Zone: "UTC", Days: AllDays, LimitHours: 13},
		// No day, or a day that does not exist.
		{Minute: 0, Zone: "UTC", Days: 0, LimitHours: 1},
		{Minute: 0, Zone: "UTC", Days: 1 << 7, LimitHours: 1},
	} {
		if err := s.SetRestartSchedule(ctx, r, t0); err == nil {
			t.Errorf("saved %+v, want a refusal", r)
		}
	}
}

// SPEC 7.12: the skipped restart is stored, a clear for another time leaves
// it, and saving the schedule clears it.
func TestRestartSkip(t *testing.T) {
	s, path := openTemp(t)
	ctx := context.Background()
	at := t0.Add(24 * time.Hour)
	// No schedule: nothing to mark.
	if err := s.SetRestartSkip(ctx, at); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := s.RestartSchedule(ctx); found {
		t.Fatal("a skip made a schedule")
	}
	r := RestartSchedule{Enabled: true, Minute: 60, Zone: "UTC", Days: AllDays, LimitHours: 1, UpdatedBy: "todd"}
	if err := s.SetRestartSchedule(ctx, r, t0); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRestartSkip(ctx, at); err != nil {
		t.Fatal(err)
	}
	// It is read back after the store is opened again.
	_ = s.Close()
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if got, _, _ := s.RestartSchedule(ctx); !got.SkipAt.Equal(at) {
		t.Fatalf("skip = %v, want %v", got.SkipAt, at)
	}
	if err := s.ClearRestartSkip(ctx, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.RestartSchedule(ctx); !got.SkipAt.Equal(at) {
		t.Error("a clear for another time cleared the skip")
	}
	if err := s.ClearRestartSkip(ctx, at); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.RestartSchedule(ctx); !got.SkipAt.IsZero() {
		t.Errorf("skip = %v after its clear", got.SkipAt)
	}
	_ = s.SetRestartSkip(ctx, at)
	if err := s.SetRestartSchedule(ctx, r, t0); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.RestartSchedule(ctx); !got.SkipAt.IsZero() {
		t.Error("saving the schedule kept the skip")
	}
}

// SPEC 7.12: a schedule saved before days could be chosen runs every day,
// with nothing skipped.
func TestRestartScheduleDaysMigrationKeepsEveryDay(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", dsn(filepath.Join(t.TempDir(), "f.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ms, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	// Up to the migration that adds the days, whatever number it has.
	before := -1
	for i, m := range ms {
		if strings.HasSuffix(m.name, "_restart_schedule_days.sql") {
			before = i
		}
	}
	if before < 0 {
		t.Fatal("no restart schedule days migration")
	}
	if err := applyMigrations(ctx, db, ms[:before]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO restart_schedule (id, enabled, minute, zone, limit_hours, updated_at, updated_by)
		VALUES (1, 1, 240, 'Europe/London', 2, 5, 'ann')`); err != nil {
		t.Fatal(err)
	}
	if err := applyMigrations(ctx, db, ms); err != nil {
		t.Fatal(err)
	}
	got, found, err := (&Store{db: db}).RestartSchedule(ctx)
	if err != nil || !found || got.Days != AllDays || !got.SkipAt.IsZero() || got.Minute != 240 || got.Zone != "Europe/London" || got.LimitHours != 2 {
		t.Errorf("old schedule after the migration: %+v %v %v", got, found, err)
	}
}
