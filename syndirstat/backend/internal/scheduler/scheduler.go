package scheduler

import (
	"context"
	"log"
	"sync"
	"time"

	"syndirstat/internal/db"
	"syndirstat/internal/models"
)

// RunFunc executes a scan + persistence pipeline for targetPath.
type RunFunc func(targetPath string) error

// Scheduler manages recurring background scans backed by SQLite.
type Scheduler struct {
	db            *db.Database
	isBusy        func() bool
	runScan       RunFunc
	checkInterval time.Duration

	mu      sync.Mutex
	running bool
}

// New constructs a Scheduler with a default 30-second check cadence.
func New(database *db.Database, isBusy func() bool, runScan RunFunc) *Scheduler {
	return &Scheduler{
		db:            database,
		isBusy:        isBusy,
		runScan:       runScan,
		checkInterval: 30 * time.Second,
	}
}

// ComputeNextRun returns the next scheduled run time strictly after `from`.
func ComputeNextRun(s models.ScanSchedule, from time.Time) time.Time {
	loc := from.Location()
	hour := clamp(s.Hour, 0, 23)
	minute := clamp(s.Minute, 0, 59)
	weekday := time.Weekday(clamp(s.Weekday, 0, 6))

	switch s.Frequency {
	case "hourly":
		cand := time.Date(from.Year(), from.Month(), from.Day(), from.Hour(), minute, 0, 0, loc)
		if !cand.After(from) {
			cand = cand.Add(time.Hour)
		}
		return cand
	case "weekly":
		daysAhead := (int(weekday) - int(from.Weekday()) + 7) % 7
		cand := time.Date(from.Year(), from.Month(), from.Day()+daysAhead, hour, minute, 0, 0, loc)
		if !cand.After(from) {
			cand = cand.AddDate(0, 0, 7)
		}
		return cand
	default: // "daily"
		cand := time.Date(from.Year(), from.Month(), from.Day(), hour, minute, 0, 0, loc)
		if !cand.After(from) {
			cand = cand.AddDate(0, 0, 1)
		}
		return cand
	}
}

// Start launches the background polling loop until ctx is cancelled.
func (s *Scheduler) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(s.checkInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				s.Tick(now)
			}
		}
	}()
}

// Tick evaluates all enabled schedules and launches at most one overdue scan.
func (s *Scheduler) Tick(now time.Time) {
	if s.db == nil || s.runScan == nil {
		return
	}
	if s.isBusy != nil && s.isBusy() {
		return
	}

	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	schedules, err := s.db.ListSchedules()
	if err != nil {
		log.Printf("[Scheduler] Failed listing schedules: %v", err)
		return
	}

	for i := range schedules {
		sched := schedules[i]
		if !sched.Enabled {
			continue
		}
		if sched.NextRunAt == nil {
			next := ComputeNextRun(sched, now)
			sched.NextRunAt = &next
			_ = s.db.SaveSchedule(&sched)
			continue
		}
		if !now.Before(*sched.NextRunAt) {
			s.executeSchedule(sched)
			return // Run at most one scheduled scan per tick
		}
	}
}

// TriggerNow runs a schedule immediately in a background goroutine.
func (s *Scheduler) TriggerNow(id string) error {
	sched, err := s.db.GetSchedule(id)
	if err != nil {
		return err
	}
	go s.executeSchedule(*sched)
	return nil
}

func (s *Scheduler) executeSchedule(sched models.ScanSchedule) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	s.running = true
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}()

	now := time.Now()
	sched.LastStatus = "running"
	sched.LastError = ""
	_ = s.db.SaveSchedule(&sched)

	err := s.runScan(sched.Path)
	finished := time.Now()

	// Re-read before saving so edits, pauses, or deletions made while the scan ran are preserved.
	current, getErr := s.db.GetSchedule(sched.ID)
	if getErr != nil || current == nil {
		return
	}
	current.LastRunAt = &finished
	if current.Enabled {
		next := ComputeNextRun(*current, finished)
		current.NextRunAt = &next
	} else {
		current.NextRunAt = nil
	}

	if err != nil {
		current.LastStatus = "error"
		current.LastError = err.Error()
		log.Printf("[Scheduler] Scheduled scan for %s failed: %v", sched.Path, err)
	} else {
		current.LastStatus = "ok"
		current.LastError = ""
		log.Printf("[Scheduler] Scheduled scan for %s completed (started %s)", sched.Path, now.Format(time.RFC3339))
	}
	_ = s.db.SaveSchedule(current)
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
