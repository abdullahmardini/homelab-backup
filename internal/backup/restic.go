package backup

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

const (
	// restic documents exit code 10 as "repository does not exist".
	exitCodeNoRepo = 10

	stderrTailLines = 50
	maxJSONLineSize = 1 << 20
	// Bounds how long Wait blocks on stdout/stderr after a kill.
	killWaitDelay = 5 * time.Second

	messageTypeSummary = "summary"
)

// Restic wraps the restic CLI. The environment is inherited, so restic reads
// its own credentials and RESTIC_REPOSITORY.
type Restic struct {
	Binary string
}

type BackupOptions struct {
	Paths    []string
	Excludes []string
}

// Summary is restic's final `summary` message of `backup --json`.
type Summary struct {
	SnapshotID          string  `json:"snapshot_id"`
	FilesNew            int     `json:"files_new"`
	FilesChanged        int     `json:"files_changed"`
	FilesUnmodified     int     `json:"files_unmodified"`
	DataAdded           int64   `json:"data_added"`
	TotalBytesProcessed int64   `json:"total_bytes_processed"`
	TotalDuration       float64 `json:"total_duration"`
}

// BackupResult is filled even when Backup returns an error, so callers can
// still show the stderr tail.
type BackupResult struct {
	Summary    Summary
	Warning    string
	StderrTail []string
}

// lockRemovalFailed is the one place that string-matches restic's output.
// B2 keys without delete permission make restic fail to remove its lock
// after the snapshot is already saved.
func lockRemovalFailed(stderr string) bool {
	s := strings.ToLower(stderr)
	return strings.Contains(s, "while unlocking") || strings.Contains(s, "remove lock")
}

func tailLines(text string, n int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// parseSummary returns the summary from one stdout line; ok is false for any
// other message type or non-JSON line.
func parseSummary(line []byte) (Summary, bool) {
	var head struct {
		MessageType string `json:"message_type"`
	}
	if err := json.Unmarshal(line, &head); err != nil || head.MessageType != messageTypeSummary {
		return Summary{}, false
	}
	var s Summary
	if err := json.Unmarshal(line, &s); err != nil {
		return Summary{}, false
	}
	return s, true
}

func (r Restic) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, r.Binary, args...)
	cmd.WaitDelay = killWaitDelay
	return cmd
}

func (r Restic) RepoExists(ctx context.Context) (bool, error) {
	cmd := r.command(ctx, "cat", "config")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == exitCodeNoRepo {
		return false, nil
	}
	return false, fmt.Errorf("restic cat config: %w: %s", err, strings.TrimSpace(stderr.String()))
}

func (r Restic) Init(ctx context.Context) error {
	out, err := r.command(ctx, "init").CombinedOutput()
	if err != nil {
		return fmt.Errorf("restic init: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (r Restic) Backup(ctx context.Context, opts BackupOptions) (BackupResult, error) {
	args := []string{"backup", "--json"}
	for _, pattern := range opts.Excludes {
		args = append(args, "--exclude", pattern)
	}
	args = append(args, opts.Paths...)

	cmd := r.command(ctx, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return BackupResult{}, fmt.Errorf("restic backup stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return BackupResult{}, fmt.Errorf("start restic backup: %w", err)
	}

	summary, found := readSummary(stdout)
	waitErr := cmd.Wait()

	result := BackupResult{Summary: summary, StderrTail: tailLines(stderr.String(), stderrTailLines)}
	if waitErr == nil && found {
		return result, nil
	}
	if waitErr == nil {
		return result, errors.New("restic backup finished without a summary message")
	}
	if found && lockRemovalFailed(stderr.String()) {
		result.Warning = "snapshot saved but restic could not remove its lock"
		return result, nil
	}
	return result, fmt.Errorf("restic backup: %w", waitErr)
}

// readSummary drains stdout to EOF so restic never blocks on a full pipe.
func readSummary(stdout io.Reader) (Summary, bool) {
	var summary Summary
	found := false
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(nil, maxJSONLineSize)
	for scanner.Scan() {
		if s, ok := parseSummary(scanner.Bytes()); ok {
			summary, found = s, true
		}
	}
	_, _ = io.Copy(io.Discard, stdout)
	return summary, found
}
