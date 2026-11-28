package backup

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

var (
	ErrBusy     = errors.New("a backup is already running")
	ErrStopping = errors.New("shutting down, not accepting runs")
)

const (
	StateIdle    = "idle"
	StateRunning = "running"

	ResultOK     = "ok"
	ResultFailed = "failed"
)

type Config struct {
	Paths    []string
	Excludes []string
}

type RunResult struct {
	Start           time.Time `json:"start"`
	End             time.Time `json:"end"`
	DurationSeconds float64   `json:"duration_seconds"`
	OK              bool      `json:"ok"`
	SnapshotID      string    `json:"snapshot_id,omitempty"`
	BytesAdded      int64     `json:"bytes_added"`
	BytesProcessed  int64     `json:"bytes_processed"`
	FilesNew        int       `json:"files_new"`
	FilesChanged    int       `json:"files_changed"`
	Error           string    `json:"error,omitempty"`
	Warning         string    `json:"warning,omitempty"`
	StderrTail      []string  `json:"stderr_tail,omitempty"`
}

type Status struct {
	State       string         `json:"state"`
	LastRun     *RunResult     `json:"last_run"`
	LastSuccess *time.Time     `json:"last_success"`
	NextRun     *time.Time     `json:"next_run"`
	RunsTotal   map[string]int `json:"runs_total"`
}

// Service runs backups one at a time and remembers how they went.
type Service struct {
	restic Restic
	cfg    Config
	log    *slog.Logger

	// runCtx is separate from the process context so a SIGTERM lets a running
	// backup finish; Shutdown cancels it only after the grace period.
	runCtx     context.Context
	cancelRuns context.CancelFunc
	runs       sync.WaitGroup

	mu          sync.Mutex
	running     bool
	stopping    bool
	last        *RunResult
	lastSuccess *time.Time
	nextRun     *time.Time
	totals      map[string]int
}

func NewService(restic Restic, cfg Config, log *slog.Logger) *Service {
	runCtx, cancel := context.WithCancel(context.Background())
	return &Service{
		restic:     restic,
		cfg:        cfg,
		log:        log,
		runCtx:     runCtx,
		cancelRuns: cancel,
		totals:     map[string]int{ResultOK: 0, ResultFailed: 0},
	}
}

func newRunResult(start, end time.Time, res BackupResult, err error) RunResult {
	r := RunResult{
		Start:           start,
		End:             end,
		DurationSeconds: end.Sub(start).Seconds(),
		OK:              err == nil,
		SnapshotID:      res.Summary.SnapshotID,
		BytesAdded:      res.Summary.DataAdded,
		BytesProcessed:  res.Summary.TotalBytesProcessed,
		FilesNew:        res.Summary.FilesNew,
		FilesChanged:    res.Summary.FilesChanged,
		Warning:         res.Warning,
		StderrTail:      res.StderrTail,
	}
	if err != nil {
		r.Error = err.Error()
	}
	return r
}

func (s *Service) logRunEnd(r RunResult) {
	attrs := []any{
		"snapshot_id", r.SnapshotID,
		"files_new", r.FilesNew,
		"files_changed", r.FilesChanged,
		"bytes_added", r.BytesAdded,
		"bytes_processed", r.BytesProcessed,
		"duration_seconds", r.DurationSeconds,
	}
	if r.OK {
		if r.Warning != "" {
			attrs = append(attrs, "warning", r.Warning)
		}
		s.log.Info("backup finished", attrs...)
		return
	}
	attrs = append(attrs, "error", r.Error, "stderr_tail", r.StderrTail)
	s.log.Error("backup failed", attrs...)
}

func (s *Service) finish(r RunResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = false
	s.last = &r
	if r.OK {
		s.lastSuccess = &r.End
		s.totals[ResultOK]++
		return
	}
	s.totals[ResultFailed]++
}

func (s *Service) runOnce() {
	defer s.runs.Done()
	start := time.Now()
	s.log.Info("backup started", "paths", s.cfg.Paths, "excludes", s.cfg.Excludes)
	res, err := s.restic.Backup(s.runCtx, BackupOptions{Paths: s.cfg.Paths, Excludes: s.cfg.Excludes})
	r := newRunResult(start, time.Now(), res, err)
	s.logRunEnd(r)
	s.finish(r)
}

func (s *Service) setNextRun(t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextRun = &t
}

// EnsureRepo makes sure the restic repository exists, creating it if absent.
func (s *Service) EnsureRepo(ctx context.Context) error {
	exists, err := s.restic.RepoExists(ctx)
	if err != nil {
		return fmt.Errorf("check repository: %w", err)
	}
	if exists {
		s.log.Info("restic repository found")
		return nil
	}
	s.log.Info("restic repository missing, initializing")
	if err := s.restic.Init(ctx); err != nil {
		return fmt.Errorf("initialize repository: %w", err)
	}
	s.log.Info("restic repository initialized")
	return nil
}

// Start begins a backup in the background. It fails with ErrBusy if one is
// already running.
func (s *Service) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return ErrStopping
	}
	if s.running {
		return ErrBusy
	}
	s.running = true
	s.runs.Add(1)
	go s.runOnce()
	return nil
}

func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := StateIdle
	if s.running {
		state = StateRunning
	}
	totals := make(map[string]int, len(s.totals))
	for k, v := range s.totals {
		totals[k] = v
	}
	return Status{State: state, LastRun: s.last, LastSuccess: s.lastSuccess, NextRun: s.nextRun, RunsTotal: totals}
}

// RunSchedule blocks, starting a backup at each scheduled time until ctx ends.
func (s *Service) RunSchedule(ctx context.Context, sched Schedule) {
	for {
		next := sched.Next(time.Now())
		s.setNextRun(next)
		s.log.Info("next backup scheduled", "at", next)
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			if err := s.Start(); err != nil {
				s.log.Warn("scheduled backup skipped", "error", err)
			}
		}
	}
}

// Shutdown refuses new runs and waits for a running backup until ctx ends,
// then kills restic.
func (s *Service) Shutdown(ctx context.Context) {
	s.mu.Lock()
	s.stopping = true
	s.mu.Unlock()

	done := make(chan struct{})
	go func() {
		s.runs.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		s.log.Warn("grace period over, killing running backup")
		s.cancelRuns()
		<-done
	}
	s.cancelRuns()
}
