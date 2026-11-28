package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // lets TZ=America/... work in the minimal restic image

	"github.com/abdullahmardini/homelab-backup/internal/backup"
	"github.com/abdullahmardini/homelab-backup/internal/web"
)

const httpShutdownTimeout = 10 * time.Second

func serve(ctx context.Context, srv *http.Server) error {
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	select {
	case err := <-errc:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
		return nil
	}
}

func run(ctx context.Context, cfg config, log *slog.Logger) error {
	svc := backup.NewService(backup.Restic{Binary: cfg.ResticBinary}, cfg.Backup, log)
	if err := svc.EnsureRepo(ctx); err != nil {
		return err
	}

	srv := &http.Server{Addr: cfg.ListenAddr, Handler: web.NewHandler(svc, log), ReadHeaderTimeout: httpShutdownTimeout}
	go svc.RunSchedule(ctx, cfg.Schedule)
	log.Info("listening", "addr", cfg.ListenAddr, "schedule", fmt.Sprintf("%02d:%02d", cfg.Schedule.Hour, cfg.Schedule.Minute))

	serveErr := serve(ctx, srv)

	log.Info("shutting down", "grace", cfg.ShutdownTimeout.String())
	graceCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	svc.Shutdown(graceCtx)

	httpCtx, cancelHTTP := context.WithTimeout(context.Background(), httpShutdownTimeout)
	defer cancelHTTP()
	if err := srv.Shutdown(httpCtx); err != nil {
		log.Error("http shutdown", "error", err)
	}
	return serveErr
}

func main() {
	flags := flag.NewFlagSet("homelab-backup", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.Usage = func() {}
	err := flags.Parse(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		fmt.Print(usageText)
		return
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err != nil {
		log.Error("bad arguments", "error", err)
		os.Exit(2)
	}

	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		log.Error("invalid configuration", "error", err)
		fmt.Fprint(os.Stderr, usageText)
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := run(ctx, cfg, log); err != nil {
		log.Error("fatal", "error", err)
		os.Exit(1)
	}
}
