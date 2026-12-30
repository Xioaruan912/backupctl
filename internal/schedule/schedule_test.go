package schedule

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInternalSchedulePersistsAcrossReadAndRemoval(t *testing.T) {
	root := t.TempDir()
	t.Setenv("BACKUP_MANAGER_SCHEDULE_BACKEND", "internal")
	var output bytes.Buffer
	if err := Set(context.Background(), root, "03:45", &output); err != nil {
		t.Fatal(err)
	}
	status, err := Read(root)
	if err != nil {
		t.Fatal(err)
	}
	if !status.Installed || !status.Enabled || status.Time != "03:45" || status.Backend != "internal" {
		t.Fatalf("wrong status %#v", status)
	}
	if next, err := time.Parse(time.RFC3339, status.NextRun); err != nil || !next.After(time.Now()) {
		t.Fatalf("invalid next run: %s", status.NextRun)
	} else if next.In(time.Local).Format("15:04") != "03:45" {
		t.Fatalf("next run does not honor selected time: %s", status.NextRun)
	}
	info, err := os.Stat(filepath.Join(root, "state", "schedule.json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("schedule permissions: %v", err)
	}
	if err := Remove(context.Background(), root, &output); err != nil {
		t.Fatal(err)
	}
	status, err = Read(root)
	if err != nil || status.Enabled {
		t.Fatalf("schedule remained enabled: %#v %v", status, err)
	}
}

func TestNextDailyTimeAcrossDayBoundary(t *testing.T) {
	zone := time.FixedZone("UTC+8", 8*60*60)
	for _, tc := range []struct{ now, want string }{
		{"2026-10-12T03:44:59+08:00", "2026-10-12T03:45:00+08:00"},
		{"2026-10-12T03:45:00+08:00", "2026-10-13T03:45:00+08:00"},
		{"2026-10-12T23:59:59+08:00", "2026-10-13T03:45:00+08:00"},
	} {
		now, _ := time.Parse(time.RFC3339, tc.now)
		next, err := Next("03:45", now.In(zone))
		if err != nil || next.Format(time.RFC3339) != tc.want {
			t.Fatalf("Next(%s) = %s, %v; want %s", tc.now, next.Format(time.RFC3339), err, tc.want)
		}
	}
}

func TestSetRejectsInvalidTimeWithoutWriting(t *testing.T) {
	root := t.TempDir()
	t.Setenv("BACKUP_MANAGER_SCHEDULE_BACKEND", "internal")
	for _, invalid := range []string{"3:00", "24:00", "12:60", "03:00\nExecStart=evil", ""} {
		if err := Set(context.Background(), root, invalid, nil); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "state", "schedule.json")); !os.IsNotExist(err) {
		t.Fatal("invalid schedule wrote state")
	}
}

func TestSystemdUnitsUseExecutableAndExplicitConfigRoot(t *testing.T) {
	root := t.TempDir()
	units := filepath.Join(root, "units")
	bin := filepath.Join(root, "commands")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	// Only the external system manager is replaced; unit rendering and persistence are real.
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\ncase \"$1\" in is-enabled) echo enabled;; esac\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("BACKUP_MANAGER_SYSTEMD_DIR", units)
	t.Setenv("BACKUP_MANAGER_SCHEDULE_BACKEND", "systemd")
	t.Setenv("BACKUP_MANAGER_EXECUTABLE", "/opt/backup manager/bin/backupctl")
	if err := Set(context.Background(), root, "21:08", nil); err != nil {
		t.Fatal(err)
	}
	service, err := os.ReadFile(filepath.Join(units, "backup-manager.service"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(service), `ExecStart="/opt/backup manager/bin/backupctl" run --automatic`) || !strings.Contains(string(service), "BACKUP_MANAGER_ROOT="+root) || strings.Contains(string(service), "bash") {
		t.Fatalf("wrong service: %s", service)
	}
	status, err := Read(root)
	if err != nil {
		t.Fatal(err)
	}
	if !status.Installed || !status.Enabled || status.Time != "21:08" {
		t.Fatalf("wrong status %#v", status)
	}
	if err := Remove(context.Background(), root, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(units, "backup-manager.timer")); !os.IsNotExist(err) {
		t.Fatal("remove left timer")
	}
}
