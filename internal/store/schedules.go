package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// AllDays is the weekday set with every day in it, the days of a new
// schedule and of one saved before days could be chosen.
const AllDays = 1<<7 - 1

// RestartSchedule is the one restart schedule (SPEC 7.12).
type RestartSchedule struct {
	Enabled bool
	// Minute is minutes after midnight in Zone.
	Minute int
	Zone   string
	// Days is the set of weekdays it runs on in Zone: bit n is
	// time.Weekday n, so Sunday is bit 0.
	Days       int
	LimitHours int
	UpdatedAt  time.Time
	UpdatedBy  string
	// SkipAt is the set time of the one restart an admin chose to skip,
	// zero when none is. Saving the schedule clears it.
	SkipAt time.Time
}

// RestartSchedule returns the schedule; found is false when none was ever
// saved.
func (s *Store) RestartSchedule(ctx context.Context) (_ RestartSchedule, found bool, err error) {
	var r RestartSchedule
	var updated, skip int64
	err = s.db.QueryRowContext(ctx,
		"SELECT enabled, minute, zone, weekdays, limit_hours, updated_at, updated_by, skip_at FROM restart_schedule WHERE id = 1").
		Scan(&r.Enabled, &r.Minute, &r.Zone, &r.Days, &r.LimitHours, &updated, &r.UpdatedBy, &skip)
	if errors.Is(err, sql.ErrNoRows) {
		return RestartSchedule{}, false, nil
	}
	if err != nil {
		return RestartSchedule{}, false, fmt.Errorf("read restart schedule: %w", err)
	}
	r.UpdatedAt = time.Unix(updated, 0).UTC()
	if skip != 0 {
		r.SkipAt = time.Unix(skip, 0).UTC()
	}
	return r, true, nil
}

// SetRestartSchedule saves the schedule and clears any skipped restart.
// r.UpdatedAt and r.SkipAt are ignored.
func (s *Store) SetRestartSchedule(ctx context.Context, r RestartSchedule, now time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO restart_schedule (id, enabled, minute, zone, weekdays, limit_hours, updated_at, updated_by, skip_at)
		 VALUES (1, ?, ?, ?, ?, ?, ?, ?, 0)
		 ON CONFLICT (id) DO UPDATE SET enabled = excluded.enabled, minute = excluded.minute, zone = excluded.zone,
		   weekdays = excluded.weekdays, limit_hours = excluded.limit_hours, updated_at = excluded.updated_at,
		   updated_by = excluded.updated_by, skip_at = 0`,
		r.Enabled, r.Minute, r.Zone, r.Days, r.LimitHours, now.Unix(), r.UpdatedBy)
	if err != nil {
		return fmt.Errorf("save restart schedule: %w", err)
	}
	return nil
}

// SetRestartSkip marks the restart set for at as skipped. It changes
// nothing when no schedule was ever saved.
func (s *Store) SetRestartSkip(ctx context.Context, at time.Time) error {
	if _, err := s.db.ExecContext(ctx, "UPDATE restart_schedule SET skip_at = ? WHERE id = 1", at.Unix()); err != nil {
		return fmt.Errorf("save the skipped restart: %w", err)
	}
	return nil
}

// ClearRestartSkip clears the skipped restart if it is still the one set
// for at, so a clear that races a newer skip leaves the newer one.
func (s *Store) ClearRestartSkip(ctx context.Context, at time.Time) error {
	if _, err := s.db.ExecContext(ctx, "UPDATE restart_schedule SET skip_at = 0 WHERE id = 1 AND skip_at = ?", at.Unix()); err != nil {
		return fmt.Errorf("clear the skipped restart: %w", err)
	}
	return nil
}
