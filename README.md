# homelab-backup

Small Go service that runs [restic](https://restic.net) backups to Backblaze B2 on a daily schedule. Built to run as a plain Kubernetes Deployment instead of a CronJob: one long-lived pod with structured JSON logs, a status endpoint and a manual trigger, so a failed backup is visible without hunting for finished Job pods.

It shells out to the `restic` CLI (`--json`); the container image is based on the official `restic/restic` image.

## Behaviour

- On startup: `restic cat config`; if the repository does not exist (exit code 10), `restic init`.
- Once a day at `BACKUP_SCHEDULE` (local time) runs `restic backup --json <paths>`. One run at a time.
- SIGTERM: stop accepting runs, let a running backup finish for up to `SHUTDOWN_TIMEOUT`, then kill restic.
- Lock caveat: if the B2 key cannot delete files, restic may fail to remove its lock after the snapshot is saved. Such a run is recorded as ok with a `warning` field. Not worked around yet; stale locks may need `restic unlock` or a key with delete permission.

## Configuration

| Variable | Default | Meaning |
| --- | --- | --- |
| `RESTIC_REPOSITORY` | required | `s3:s3.us-west-004.backblazeb2.com/<bucket>` or `b2:<bucket>:<path>` |
| `BACKUP_PATHS` | required | comma-separated paths to back up |
| `BACKUP_EXCLUDES` | none | comma-separated restic exclude patterns |
| `BACKUP_SCHEDULE` | `02:30` | daily local time, `HH:MM` 24h (set `TZ` for non-UTC) |
| `LISTEN_ADDR` | `:8080` | HTTP listen address |
| `SHUTDOWN_TIMEOUT` | `5m` | grace for a running backup after SIGTERM (Go duration); keep the pod's `terminationGracePeriodSeconds` above it |
| `RESTIC_BINARY` | `restic` | restic executable |

Credentials are passed through to restic untouched and never logged: `RESTIC_PASSWORD_FILE`, `B2_ACCOUNT_ID` / `B2_ACCOUNT_KEY` (for `b2:`), `AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY` (for `s3:`).

`homelab-backup --help` prints the same list.

## Endpoints

- `GET /healthz`: 200 while the process is up.
- `GET /status`: JSON with `state` (`idle`/`running`), `last_run` (start, end, duration, ok, snapshot id, bytes added, files new/changed, error, warning, stderr tail), `last_success`, `next_run`, `runs_total`.
- `POST /run`: 202 starts a run now; 409 if one is running; 503 while shutting down.
- `GET /metrics`: Prometheus text: `homelab_backup_last_success_timestamp_seconds`, `homelab_backup_last_run_duration_seconds`, `homelab_backup_last_run_ok`, `homelab_backup_last_run_bytes_added`, `homelab_backup_runs_total{result="ok|failed"}`.

## Run locally

```sh
go test ./...
RESTIC_REPOSITORY=/tmp/repo RESTIC_PASSWORD_FILE=/tmp/pw BACKUP_PATHS=$HOME/notes go run .
curl -XPOST localhost:8080/run; curl localhost:8080/status
```

Container: `podman build -t homelab-backup -f Containerfile .`

## Image

`.github/workflows/publish.yml` runs `go vet` and `go test`, then pushes `ghcr.io/abdullahmardini/homelab-backup` on every push to `main` (tag `sha-<short>`) and on `v*` tags (tag as pushed, e.g. `v0.1.0`).
