package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/abdullahmardini/homelab-backup/internal/backup"
)

type Backups interface {
	Status() backup.Status
	Start() error
}

type handler struct {
	backups Backups
	log     *slog.Logger
}

func unixSeconds(t *time.Time) int64 {
	if t == nil {
		return 0
	}
	return t.Unix()
}

func boolGauge(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (h handler) writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		h.log.Error("write json response", "error", err)
	}
}

func writeMetrics(w io.Writer, st backup.Status) {
	var lastDuration float64
	var lastOK int
	var bytesAdded int64
	if st.LastRun != nil {
		lastDuration = st.LastRun.DurationSeconds
		lastOK = boolGauge(st.LastRun.OK)
		bytesAdded = st.LastRun.BytesAdded
	}
	fmt.Fprintf(w, "# HELP homelab_backup_last_success_timestamp_seconds Unix time of the last successful run, 0 if none.\n")
	fmt.Fprintf(w, "# TYPE homelab_backup_last_success_timestamp_seconds gauge\n")
	fmt.Fprintf(w, "homelab_backup_last_success_timestamp_seconds %d\n", unixSeconds(st.LastSuccess))
	fmt.Fprintf(w, "# HELP homelab_backup_last_run_duration_seconds Duration of the last run.\n")
	fmt.Fprintf(w, "# TYPE homelab_backup_last_run_duration_seconds gauge\n")
	fmt.Fprintf(w, "homelab_backup_last_run_duration_seconds %g\n", lastDuration)
	fmt.Fprintf(w, "# HELP homelab_backup_last_run_ok 1 if the last run succeeded, else 0.\n")
	fmt.Fprintf(w, "# TYPE homelab_backup_last_run_ok gauge\n")
	fmt.Fprintf(w, "homelab_backup_last_run_ok %d\n", lastOK)
	fmt.Fprintf(w, "# HELP homelab_backup_last_run_bytes_added Bytes added to the repository by the last run.\n")
	fmt.Fprintf(w, "# TYPE homelab_backup_last_run_bytes_added gauge\n")
	fmt.Fprintf(w, "homelab_backup_last_run_bytes_added %d\n", bytesAdded)
	fmt.Fprintf(w, "# HELP homelab_backup_runs_total Completed runs by result.\n")
	fmt.Fprintf(w, "# TYPE homelab_backup_runs_total counter\n")
	for _, result := range []string{backup.ResultOK, backup.ResultFailed} {
		fmt.Fprintf(w, "homelab_backup_runs_total{result=%q} %d\n", result, st.RunsTotal[result])
	}
}

func (h handler) healthz(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "ok\n")
}

func (h handler) status(w http.ResponseWriter, _ *http.Request) {
	h.writeJSON(w, http.StatusOK, h.backups.Status())
}

func (h handler) metrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	writeMetrics(w, h.backups.Status())
}

func (h handler) run(w http.ResponseWriter, _ *http.Request) {
	err := h.backups.Start()
	switch {
	case err == nil:
		h.log.Info("manual backup requested")
		h.writeJSON(w, http.StatusAccepted, map[string]string{"result": "started"})
	case errors.Is(err, backup.ErrBusy):
		h.writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, backup.ErrStopping):
		h.writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
	default:
		h.log.Error("start manual backup", "error", err)
		h.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
}

func NewHandler(backups Backups, log *slog.Logger) http.Handler {
	h := handler{backups: backups, log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("GET /status", h.status)
	mux.HandleFunc("GET /metrics", h.metrics)
	mux.HandleFunc("POST /run", h.run)
	return mux
}
