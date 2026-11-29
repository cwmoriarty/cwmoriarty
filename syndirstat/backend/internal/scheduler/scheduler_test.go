package scheduler

import (
	"sync/atomic"
	"testing"
	"time"

	"syndirstat/internal/db"
	"syndirstat/internal/models"
)

func TestComputeNextRun(t *testing.T) {
	base := time.Date(2026, 11, 24, 10, 15, 0, 0, time.UTC) // Tuesday

	hourly := models.ScanSchedule{Frequency: "hourly", Minute: 30}
	if got := ComputeNextRun(hourly, base); got.Hour() != 10 || got.Minute() != 30 {
		t.Errorf("hourly expected 10:30, got %v", got)
	}

	hourlyRoll := models.ScanSchedule{Frequency: "hourly", Minute: 10}
	if got := ComputeNextRun(hourlyRoll, base); got.Hour() != 11 || got.Minute() != 10 {
		t.Errorf("hourly rollover expected 11:10, got %v", got)
	}

	daily := models.ScanSchedule{Frequency: "daily", Hour: 3, Minute: 0}
	if got := ComputeNextRun(daily, base); got.Day() != 25 || got.Hour() != 3 {
		t.Errorf("daily expected Nov 25 03:00, got %v", got)
	}

	weekly := models.ScanSchedule{Frequency: "weekly", Weekday: int(time.Friday), Hour: 2, Minute: 30}
	if got := ComputeNextRun(weekly, base); got.Weekday() != time.Friday || got.Day() != 27 {
		t.Errorf("weekly expected Friday Nov 27, got %v", got)
	}
}

func TestSchedulerTickExecutesOverdue(t *testing.T) {
	database, err := db.NewDatabase(t.TempDir())
	if err != nil {
		t.Fatalf("NewDatabase failed: %v", err)
	}
	defer database.Close()

	past := time.Now().UTC().Add(-2 * time.Minute)
	sched := &models.ScanSchedule{
		Path:      t.TempDir(),
		Frequency: "daily",
		Hour:      3,
		Minute:    0,
		Enabled:   true,
		NextRunAt: &past,
	}
	if err := database.SaveSchedule(sched); err != nil {
		t.Fatalf("SaveSchedule failed: %v", err)
	}

	var ran atomic.Int32
	s := New(database, func() bool { return false }, func(path string) error {
		ran.Add(1)
		return nil
	})

	s.Tick(time.Now().UTC())

	if ran.Load() != 1 {
		t.Fatalf("expected overdue schedule to run once, got %d", ran.Load())
	}

	updated, err := database.GetSchedule(sched.ID)
	if err != nil {
		t.Fatalf("GetSchedule failed: %v", err)
	}
	if updated.LastStatus != "ok" || updated.LastRunAt == nil || updated.NextRunAt == nil {
		t.Errorf("expected updated schedule telemetry, got %+v", updated)
	}
	if !updated.NextRunAt.After(time.Now().UTC()) {
		t.Errorf("expected NextRunAt in future, got %v", updated.NextRunAt)
	}
}

func TestSchedulerPreservesEditsAndDeletionsDuringRun(t *testing.T) {
	database, err := db.NewDatabase(t.TempDir())
	if err != nil {
		t.Fatalf("NewDatabase failed: %v", err)
	}
	defer database.Close()

	past := time.Now().UTC().Add(-2 * time.Minute)
	toDelete := &models.ScanSchedule{
		Path:      t.TempDir(),
		Frequency: "daily",
		Hour:      2,
		Enabled:   true,
		NextRunAt: &past,
	}
	if err := database.SaveSchedule(toDelete); err != nil {
		t.Fatalf("SaveSchedule failed: %v", err)
	}

	sDel := New(database, func() bool { return false }, func(path string) error {
		_ = database.DeleteSchedule(toDelete.ID)
		return nil
	})
	sDel.Tick(time.Now().UTC())

	if list, _ := database.ListSchedules(); len(list) != 0 {
		t.Fatalf("deleted schedule was resurrected after run: %+v", list)
	}

	toPause := &models.ScanSchedule{
		Path:      t.TempDir(),
		Frequency: "daily",
		Hour:      4,
		Enabled:   true,
		NextRunAt: &past,
	}
	if err := database.SaveSchedule(toPause); err != nil {
		t.Fatalf("SaveSchedule failed: %v", err)
	}

	sPause := New(database, func() bool { return false }, func(path string) error {
		paused, _ := database.GetSchedule(toPause.ID)
		paused.Enabled = false
		_ = database.SaveSchedule(paused)
		return nil
	})
	sPause.Tick(time.Now().UTC())

	afterPause, err := database.GetSchedule(toPause.ID)
	if err != nil {
		t.Fatalf("GetSchedule failed: %v", err)
	}
	if afterPause.Enabled || afterPause.NextRunAt != nil || afterPause.LastStatus != "ok" {
		t.Fatalf("expected paused state to survive scan completion, got %+v", afterPause)
	}
}
