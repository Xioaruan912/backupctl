package webapi

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDailyScheduleRetainsDueRunAfterBusyMinuteAndAcrossRestart(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 10, 12, 3, 35, 0, 0, time.UTC)
	day, due, err := scheduledDayDue(root, "03:30", now)
	if err != nil || !due || day != "2026-10-12" {
		t.Fatalf("missed due run: %s %t %v", day, due, err)
	}
	if err := markScheduledDay(root, day); err != nil {
		t.Fatal(err)
	}
	_, due, err = scheduledDayDue(root, "03:30", now)
	if err != nil || due {
		t.Fatal("restart duplicates accepted run")
	}
	_, due, err = scheduledDayDue(root, "03:30", now.Add(24*time.Hour))
	if err != nil || !due {
		t.Fatal("next day missing")
	}
	data, _ := os.ReadFile(filepath.Join(root, "state", "scheduled-last-day"))
	if string(data) != day {
		t.Fatal("marker missing")
	}
}
func TestDailyScheduleDoesNotRunBeforeConfiguredTime(t *testing.T) {
	_, due, err := scheduledDayDue(t.TempDir(), "03:30", time.Date(2026, 10, 12, 3, 0, 0, 0, time.UTC))
	if err != nil || due {
		t.Fatal("ran too soon")
	}
}
