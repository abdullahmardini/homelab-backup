package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/abdullahmardini/homelab-backup/internal/backup"
)

const (
	envRepository      = "RESTIC_REPOSITORY"
	envPaths           = "BACKUP_PATHS"
	envExcludes        = "BACKUP_EXCLUDES"
	envSchedule        = "BACKUP_SCHEDULE"
	envListenAddr      = "LISTEN_ADDR"
	envShutdownTimeout = "SHUTDOWN_TIMEOUT"
	envResticBinary    = "RESTIC_BINARY"

	defaultSchedule        = "02:30"
	defaultListenAddr      = ":8080"
	defaultShutdownTimeout = 5 * time.Minute
	defaultResticBinary    = "restic"
)

const usageText = `homelab-backup runs restic backups to a remote repository on a daily schedule.

Environment variables:
  RESTIC_REPOSITORY   (required) restic repository, e.g. s3:s3.us-west-004.backblazeb2.com/<bucket>
                      or b2:<bucket>:<path>
  BACKUP_PATHS        (required) comma-separated paths to back up
  BACKUP_EXCLUDES     comma-separated restic exclude patterns (default: none)
  BACKUP_SCHEDULE     daily local time as HH:MM, 24h (default: 02:30)
  LISTEN_ADDR         HTTP listen address (default: :8080)
  SHUTDOWN_TIMEOUT    how long a running backup may finish after SIGTERM, Go duration
                      (default: 5m); keep the pod's terminationGracePeriodSeconds above it
  RESTIC_BINARY       restic executable (default: restic)

Credentials are read by restic itself and passed through untouched:
  RESTIC_PASSWORD_FILE (or RESTIC_PASSWORD)
  B2_ACCOUNT_ID / B2_ACCOUNT_KEY            for b2: repositories
  AWS_ACCESS_KEY_ID / AWS_SECRET_ACCESS_KEY for s3: repositories

Endpoints: GET /healthz, GET /status, GET /metrics, POST /run
`

type config struct {
	Backup          backup.Config
	Schedule        backup.Schedule
	ListenAddr      string
	ShutdownTimeout time.Duration
	ResticBinary    string
}

func splitList(s string) []string {
	var out []string
	for _, item := range strings.Split(s, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func valueOr(getenv func(string) string, key, fallback string) string {
	if v := getenv(key); v != "" {
		return v
	}
	return fallback
}

func loadConfig(getenv func(string) string) (config, error) {
	if getenv(envRepository) == "" {
		return config{}, fmt.Errorf("%s is required", envRepository)
	}
	paths := splitList(getenv(envPaths))
	if len(paths) == 0 {
		return config{}, fmt.Errorf("%s is required", envPaths)
	}
	schedule, err := backup.ParseSchedule(valueOr(getenv, envSchedule, defaultSchedule))
	if err != nil {
		return config{}, fmt.Errorf("%s: %w", envSchedule, err)
	}
	timeout := defaultShutdownTimeout
	if raw := getenv(envShutdownTimeout); raw != "" {
		timeout, err = time.ParseDuration(raw)
		if err != nil {
			return config{}, fmt.Errorf("%s: %w", envShutdownTimeout, err)
		}
	}
	if timeout <= 0 {
		return config{}, errors.New(envShutdownTimeout + " must be positive")
	}
	return config{
		Backup:          backup.Config{Paths: paths, Excludes: splitList(getenv(envExcludes))},
		Schedule:        schedule,
		ListenAddr:      valueOr(getenv, envListenAddr, defaultListenAddr),
		ShutdownTimeout: timeout,
		ResticBinary:    valueOr(getenv, envResticBinary, defaultResticBinary),
	}, nil
}
