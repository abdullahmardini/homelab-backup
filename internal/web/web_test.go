package web

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/abdullahmardini/homelab-backup/internal/backup"
)

type fakeBackups struct {
	status   backup.Status
	startErr error
	started  int
}

func (f *fakeBackups) Status() backup.Status { return f.status }

func (f *fakeBackups) Start() error {
	f.started++
	return f.startErr
}

func do(t *testing.T, f *fakeBackups, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	h := NewHandler(f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func TestHealthz(t *testing.T) {
	if rec := do(t, &fakeBackups{}, http.MethodGet, "/healthz"); rec.Code != http.StatusOK {
		t.Errorf("code = %d", rec.Code)
	}
}

func TestStatusJSON(t *testing.T) {
	end := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	f := &fakeBackups{status: backup.Status{
		State:   backup.StateIdle,
		LastRun: &backup.RunResult{End: end, OK: false, Error: "boom", StderrTail: []string{"Fatal: x"}},
	}}

	rec := do(t, f, http.MethodGet, "/status")

	body := rec.Body.String()
	for _, want := range []string{`"state":"idle"`, `"error":"boom"`, `"stderr_tail":["Fatal: x"]`, `"next_run":null`} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %s:\n%s", want, body)
		}
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type = %s", ct)
	}
}

func TestRunAccepted(t *testing.T) {
	f := &fakeBackups{}
	if rec := do(t, f, http.MethodPost, "/run"); rec.Code != http.StatusAccepted || f.started != 1 {
		t.Errorf("code = %d, started = %d", rec.Code, f.started)
	}
}

func TestRunConflictWhenBusy(t *testing.T) {
	f := &fakeBackups{startErr: backup.ErrBusy}
	if rec := do(t, f, http.MethodPost, "/run"); rec.Code != http.StatusConflict {
		t.Errorf("code = %d, want 409", rec.Code)
	}
}

func TestRunUnavailableWhenStopping(t *testing.T) {
	f := &fakeBackups{startErr: backup.ErrStopping}
	if rec := do(t, f, http.MethodPost, "/run"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("code = %d, want 503", rec.Code)
	}
}

func TestRunUnexpectedError(t *testing.T) {
	f := &fakeBackups{startErr: errors.New("weird")}
	if rec := do(t, f, http.MethodPost, "/run"); rec.Code != http.StatusInternalServerError {
		t.Errorf("code = %d, want 500", rec.Code)
	}
}

func TestRunRejectsGet(t *testing.T) {
	f := &fakeBackups{}
	if rec := do(t, f, http.MethodGet, "/run"); rec.Code != http.StatusMethodNotAllowed || f.started != 0 {
		t.Errorf("code = %d, started = %d", rec.Code, f.started)
	}
}

func TestMetrics(t *testing.T) {
	end := time.Unix(1700000000, 0)
	f := &fakeBackups{status: backup.Status{
		LastRun:     &backup.RunResult{OK: true, DurationSeconds: 12.5, BytesAdded: 2048},
		LastSuccess: &end,
		RunsTotal:   map[string]int{backup.ResultOK: 3, backup.ResultFailed: 1},
	}}

	body := do(t, f, http.MethodGet, "/metrics").Body.String()

	for _, want := range []string{
		"homelab_backup_last_success_timestamp_seconds 1700000000\n",
		"homelab_backup_last_run_duration_seconds 12.5\n",
		"homelab_backup_last_run_ok 1\n",
		"homelab_backup_last_run_bytes_added 2048\n",
		`homelab_backup_runs_total{result="ok"} 3`,
		`homelab_backup_runs_total{result="failed"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %q:\n%s", want, body)
		}
	}
}

func TestMetricsBeforeFirstRun(t *testing.T) {
	body := do(t, &fakeBackups{}, http.MethodGet, "/metrics").Body.String()
	for _, want := range []string{"last_run_ok 0\n", "last_success_timestamp_seconds 0\n", `runs_total{result="ok"} 0`} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %q:\n%s", want, body)
		}
	}
}
