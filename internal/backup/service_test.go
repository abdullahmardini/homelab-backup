package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const summaryLine = `{"message_type":"summary","files_new":3,"files_changed":2,"files_unmodified":10,"data_added":2048,"total_bytes_processed":4096,"total_duration":1.5,"snapshot_id":"abc123"}`

// writeFakeRestic writes a shell script standing in for restic. The body runs
// with $1 as the restic subcommand; every call is appended to calls.log.
func writeFakeRestic(t *testing.T, body string) (binary, callsLog string) {
	t.Helper()
	dir := t.TempDir()
	callsLog = filepath.Join(dir, "calls.log")
	script := fmt.Sprintf("#!/bin/sh\necho \"$@\" >> %q\n%s\n", callsLog, body)
	binary = filepath.Join(dir, "restic")
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake restic: %v", err)
	}
	return binary, callsLog
}

func newTestService(binary string) *Service {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := Config{Paths: []string{"/data"}, Excludes: []string{"*.tmp"}}
	return NewService(Restic{Binary: binary}, cfg, log)
}

func runToCompletion(t *testing.T, s *Service) RunResult {
	t.Helper()
	if err := s.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	s.runs.Wait()
	last := s.Status().LastRun
	if last == nil {
		t.Fatal("no last run recorded")
	}
	return *last
}

func readCalls(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read calls: %v", err)
	}
	return string(data)
}

func TestEnsureRepoInitsWhenMissing(t *testing.T) {
	bin, calls := writeFakeRestic(t, `case "$1" in cat) exit 10;; esac`)
	if err := newTestService(bin).EnsureRepo(context.Background()); err != nil {
		t.Fatalf("EnsureRepo: %v", err)
	}
	if got := readCalls(t, calls); !strings.Contains(got, "init") {
		t.Errorf("init not called; calls:\n%s", got)
	}
}

func TestEnsureRepoSkipsInitWhenPresent(t *testing.T) {
	bin, calls := writeFakeRestic(t, `exit 0`)
	if err := newTestService(bin).EnsureRepo(context.Background()); err != nil {
		t.Fatalf("EnsureRepo: %v", err)
	}
	if got := readCalls(t, calls); strings.Contains(got, "init") {
		t.Errorf("init called on existing repo; calls:\n%s", got)
	}
}

func TestEnsureRepoFailsOnOtherErrors(t *testing.T) {
	bin, calls := writeFakeRestic(t, `echo "Fatal: wrong password" >&2; exit 12`)
	err := newTestService(bin).EnsureRepo(context.Background())
	if err == nil || !strings.Contains(err.Error(), "wrong password") {
		t.Fatalf("err = %v, want error carrying stderr", err)
	}
	if got := readCalls(t, calls); strings.Contains(got, "init") {
		t.Errorf("init must not run when the check fails for another reason; calls:\n%s", got)
	}
}

func TestEnsureRepoInitFailure(t *testing.T) {
	bin, _ := writeFakeRestic(t, `case "$1" in cat) exit 10;; init) echo "denied" >&2; exit 1;; esac`)
	err := newTestService(bin).EnsureRepo(context.Background())
	if err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("err = %v, want init failure with output", err)
	}
}

func TestBackupSuccessParsesSummary(t *testing.T) {
	bin, calls := writeFakeRestic(t, fmt.Sprintf(`echo '{"message_type":"status","percent_done":0.5}'
echo 'not json'
echo '%s'`, summaryLine))
	s := newTestService(bin)

	got := runToCompletion(t, s)

	if !got.OK || got.SnapshotID != "abc123" || got.FilesNew != 3 || got.FilesChanged != 2 || got.BytesAdded != 2048 || got.BytesProcessed != 4096 {
		t.Errorf("unexpected result: %+v", got)
	}
	if args := readCalls(t, calls); !strings.Contains(args, "backup --json --exclude *.tmp /data") {
		t.Errorf("unexpected args: %s", args)
	}
	st := s.Status()
	if st.State != StateIdle || st.LastSuccess == nil || st.RunsTotal[ResultOK] != 1 {
		t.Errorf("unexpected status: %+v", st)
	}
}

func TestBackupFailureCapturesStderr(t *testing.T) {
	bin, _ := writeFakeRestic(t, `echo "Fatal: unable to open repo" >&2; exit 1`)
	s := newTestService(bin)

	got := runToCompletion(t, s)

	if got.OK || got.Error == "" {
		t.Errorf("want failed run with error, got %+v", got)
	}
	if len(got.StderrTail) != 1 || got.StderrTail[0] != "Fatal: unable to open repo" {
		t.Errorf("stderr tail = %v", got.StderrTail)
	}
	st := s.Status()
	if st.LastSuccess != nil || st.RunsTotal[ResultFailed] != 1 {
		t.Errorf("unexpected status: %+v", st)
	}
}

func TestBackupStderrTailKeepsLastLines(t *testing.T) {
	bin, _ := writeFakeRestic(t, `i=1; while [ $i -le 80 ]; do echo "line $i" >&2; i=$((i+1)); done; exit 1`)

	got := runToCompletion(t, newTestService(bin))

	if len(got.StderrTail) != stderrTailLines {
		t.Fatalf("tail length = %d, want %d", len(got.StderrTail), stderrTailLines)
	}
	if got.StderrTail[len(got.StderrTail)-1] != "line 80" || got.StderrTail[0] != "line 31" {
		t.Errorf("wrong window: first=%q last=%q", got.StderrTail[0], got.StderrTail[len(got.StderrTail)-1])
	}
}

func TestBackupWithoutSummaryFails(t *testing.T) {
	bin, _ := writeFakeRestic(t, `echo '{"message_type":"status"}'`)

	got := runToCompletion(t, newTestService(bin))

	if got.OK || !strings.Contains(got.Error, "summary") {
		t.Errorf("want failure mentioning summary, got %+v", got)
	}
}

func TestBackupLockRemovalFailureIsWarning(t *testing.T) {
	bin, _ := writeFakeRestic(t, fmt.Sprintf(`echo '%s'
echo "error while unlocking: Delete: 403 not authorized" >&2
exit 1`, summaryLine))

	got := runToCompletion(t, newTestService(bin))

	if !got.OK || got.Warning == "" || got.SnapshotID != "abc123" {
		t.Errorf("want ok run with warning, got %+v", got)
	}
}

func TestBackupNonzeroExitWithSummaryButOtherErrorFails(t *testing.T) {
	bin, _ := writeFakeRestic(t, fmt.Sprintf(`echo '%s'
echo "Warning: at least one source file could not be read" >&2
exit 3`, summaryLine))

	got := runToCompletion(t, newTestService(bin))

	if got.OK {
		t.Errorf("incomplete snapshot must not be ok: %+v", got)
	}
}

func TestStartIsSingleFlight(t *testing.T) {
	release := filepath.Join(t.TempDir(), "release")
	bin, _ := writeFakeRestic(t, fmt.Sprintf(`while [ ! -f %q ]; do sleep 0.05; done
echo '%s'`, release, summaryLine))
	s := newTestService(bin)

	if err := s.Start(); err != nil {
		t.Fatalf("first Start: %v", err)
	}
	if err := s.Start(); !errors.Is(err, ErrBusy) {
		t.Errorf("second Start err = %v, want ErrBusy", err)
	}
	if st := s.Status(); st.State != StateRunning {
		t.Errorf("state = %s, want running", st.State)
	}
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	s.runs.Wait()
	if err := s.Start(); err != nil {
		t.Errorf("Start after completion: %v", err)
	}
	s.runs.Wait()
}

func TestShutdownRefusesNewRunsAndWaitsForRunning(t *testing.T) {
	release := filepath.Join(t.TempDir(), "release")
	bin, _ := writeFakeRestic(t, fmt.Sprintf(`while [ ! -f %q ]; do sleep 0.05; done
echo '%s'`, release, summaryLine))
	s := newTestService(bin)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(200 * time.Millisecond)
		_ = os.WriteFile(release, nil, 0o644)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s.Shutdown(ctx)

	if last := s.Status().LastRun; last == nil || !last.OK {
		t.Errorf("running backup should have finished ok, got %+v", last)
	}
	if err := s.Start(); !errors.Is(err, ErrStopping) {
		t.Errorf("Start after Shutdown err = %v, want ErrStopping", err)
	}
}

func TestShutdownKillsAfterGracePeriod(t *testing.T) {
	bin, _ := writeFakeRestic(t, `exec sleep 30`)
	s := newTestService(bin)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	s.Shutdown(ctx)

	if last := s.Status().LastRun; last == nil || last.OK {
		t.Errorf("killed backup should be recorded as failed, got %+v", last)
	}
}
