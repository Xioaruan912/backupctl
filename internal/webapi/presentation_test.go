package webapi

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestJobExecutionErrorAppearsAsVisibleFailureStep(t *testing.T) {
	root := fixture(t)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "rclone"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	jobs := NewJobs(context.Background(), root)
	job, err := jobs.Start(Action{Action: "check"})
	if err != nil {
		t.Fatal(err)
	}
	jobs.Wait()
	result, ok := jobs.Get(job.ID)
	if !ok || result.Status != "failed" {
		t.Fatalf("expected failed source check: %+v", result)
	}
	for _, event := range result.Events {
		if event.Level == "ERROR" && event.Kind != "detail" {
			return
		}
	}
	t.Fatalf("failure was hidden from the default view: %+v", result.Events)
}
