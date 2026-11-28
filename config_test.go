package main

import (
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadConfigDefaults(t *testing.T) {
	cfg, err := loadConfig(env(map[string]string{
		envRepository: "b2:bucket:path",
		envPaths:      "/data, /etc/app ,",
		envExcludes:   "*.tmp,cache",
	}))
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if len(cfg.Backup.Paths) != 2 || cfg.Backup.Paths[1] != "/etc/app" {
		t.Errorf("paths = %v", cfg.Backup.Paths)
	}
	if len(cfg.Backup.Excludes) != 2 {
		t.Errorf("excludes = %v", cfg.Backup.Excludes)
	}
	if cfg.Schedule.Hour != 2 || cfg.Schedule.Minute != 30 || cfg.ListenAddr != ":8080" || cfg.ShutdownTimeout != 5*time.Minute || cfg.ResticBinary != "restic" {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
}

func TestLoadConfigErrors(t *testing.T) {
	valid := map[string]string{envRepository: "r", envPaths: "/data"}
	cases := map[string]struct {
		mutate  func(map[string]string)
		wantErr string
	}{
		"missing repo":     {func(m map[string]string) { delete(m, envRepository) }, envRepository},
		"missing paths":    {func(m map[string]string) { m[envPaths] = " , " }, envPaths},
		"bad schedule":     {func(m map[string]string) { m[envSchedule] = "nightly" }, envSchedule},
		"bad timeout":      {func(m map[string]string) { m[envShutdownTimeout] = "soon" }, envShutdownTimeout},
		"negative timeout": {func(m map[string]string) { m[envShutdownTimeout] = "-1s" }, envShutdownTimeout},
	}
	for name, c := range cases {
		m := map[string]string{}
		for k, v := range valid {
			m[k] = v
		}
		c.mutate(m)
		_, err := loadConfig(env(m))
		if err == nil || !strings.Contains(err.Error(), c.wantErr) {
			t.Errorf("%s: err = %v, want mention of %s", name, err, c.wantErr)
		}
	}
}
