package main

import (
	"backupmanager/internal/engine"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Rendering a partial Write would duplicate stages and expose raw checksums.
func TestConsoleWaitsForCompleteLineAndHidesRawDetails(t *testing.T) {
	var out bytes.Buffer
	w := newConsoleWriter(&out, map[string]string{"notes": "工作笔记"})
	first := "2026-10-12T10:00:00Z [INFO] [notes] archive completed, 1024 bytes, SHA256="
	w.Write([]byte(first))
	if out.Len() != 0 {
		t.Fatalf("partial line was displayed: %q", out.String())
	}
	w.Write([]byte(strings.Repeat("a", 64) + "\nHook says hello\n"))
	w.Flush()
	got := out.String()
	if !strings.Contains(got, "工作笔记") || !strings.Contains(got, "归档") {
		t.Fatalf("missing project/phase: %q", got)
	}
	if strings.Contains(got, "SHA256") || strings.Contains(got, "Hook says") || strings.Contains(got, "\x1b") {
		t.Fatalf("raw detail leaked: %q", got)
	}
	if strings.Count(got, "归档") != 1 {
		t.Fatalf("stage displayed more than once: %q", got)
	}
}

// Unknown hook output must never be represented as a successful stage.
func TestConsoleUnknownOutputDoesNotInventSuccess(t *testing.T) {
	var out bytes.Buffer
	w := newConsoleWriter(&out, nil)
	w.Write([]byte("Hook custom data\n2026-10-12T10:00:00Z [ERROR] [notes] unexpected failure\n"))
	w.Flush()
	got := out.String()
	if strings.Contains(got, "完成") || strings.Contains(got, "成功") || strings.Contains(got, "Hook custom") {
		t.Fatalf("invented stage: %q", got)
	}
	if !strings.Contains(got, "错误") && !strings.Contains(got, "失败") {
		t.Fatalf("error hidden: %q", got)
	}
}

func cliFixture(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	source := filepath.Join(root, "source")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	text := "[global]\nbackup_dir=" + filepath.Join(root, "snapshots") + "\nonedrive_remote=test:backup\n[project:notes]\nname=工作笔记\nsource=" + source + "\n"
	if err := os.WriteFile(filepath.Join(root, "backup.conf"), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return root, source
}

func TestDryRunShowsScopeWithoutWritingSnapshot(t *testing.T) {
	root, source := cliFixture(t)
	var out bytes.Buffer
	if err := execute(context.Background(), root, []string{"run", "--dry-run"}, &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"预演", "工作笔记", source, "test:backup", "用时"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %q", want, got)
		}
	}
	if strings.Contains(got, "would upload") || strings.Contains(got, "\x1b") {
		t.Errorf("raw output leaked: %q", got)
	}
	if _, err := os.Stat(filepath.Join(root, "snapshots")); !os.IsNotExist(err) {
		t.Fatalf("dry run wrote snapshot: %v", err)
	}
}

func TestDryRunFailurePreservesExitCode(t *testing.T) {
	root, source := cliFixture(t)
	os.Remove(source)
	var out bytes.Buffer
	err := execute(context.Background(), root, []string{"run", "--dry-run"}, &out)
	if engine.ExitCode(err) != 3 {
		t.Fatalf("code=%d err=%v", engine.ExitCode(err), err)
	}
	if !strings.Contains(out.String(), "失败") {
		t.Fatalf("failure result missing: %q", out.String())
	}
}

func TestLogsReadableDefaultAndRawOption(t *testing.T) {
	root, _ := cliFixture(t)
	os.Mkdir(filepath.Join(root, "logs"), 0700)
	raw := "2026-10-12T10:00:00Z [INFO] [notes] archive completed, 1024 bytes, SHA256=" + strings.Repeat("a", 64) + "\n"
	if err := os.WriteFile(filepath.Join(root, "logs", "backup-20261012-100000.log"), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := execute(context.Background(), root, []string{"logs", "10"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "工作笔记") || strings.Contains(out.String(), "SHA256") {
		t.Fatalf("unreadable logs: %q", out.String())
	}
	out.Reset()
	if err := execute(context.Background(), root, []string{"logs", "--raw", "10"}, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != raw {
		t.Fatalf("raw logs not preserved: %q", out.String())
	}
}

func TestStatusAndConfigShowUseReadableLabels(t *testing.T) {
	root, _ := cliFixture(t)
	os.Mkdir(filepath.Join(root, "state"), 0700)
	os.WriteFile(filepath.Join(root, "state", "last-run.conf"), []byte("run_id=20261012-100000\nstatus=PARTIAL\nstart=2026-10-12T10:00:00Z\nend=2026-10-12T10:01:00Z\nduration_seconds=60\n"), 0600)
	var out bytes.Buffer
	if err := execute(context.Background(), root, []string{"status"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "部分") || strings.Contains(out.String(), "PARTIAL") {
		t.Fatalf("raw status: %q", out.String())
	}
	out.Reset()
	if err := execute(context.Background(), root, []string{"config", "show"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "本地") || !strings.Contains(out.String(), "工作笔记") || strings.Contains(out.String(), "[global]") {
		t.Fatalf("raw config: %q", out.String())
	}
	out.Reset()
	if err := execute(context.Background(), root, []string{"config", "show", "--raw"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "[global]") {
		t.Fatalf("raw config missing: %q", out.String())
	}
}

func TestConsoleErrorsRetainActionableReason(t *testing.T) {
	var out bytes.Buffer
	w := newConsoleWriter(&out, nil)
	w.Write([]byte("2026-10-12T10:00:00Z [ERROR] [notes] unexpected failure: permission denied\n"))
	if !strings.Contains(out.String(), "permission denied") {
		t.Fatalf("error reason hidden: %q", out.String())
	}
}

func TestCompletedStageAndTerminalSafeOutput(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	t.Setenv("TERM", "dumb")
	var out bytes.Buffer
	w := newConsoleWriter(&out, map[string]string{"notes": "\x1b[31m工作笔记\x1b[0m"})
	w.Write([]byte("2026-10-12T10:00:00Z [INFO] [notes] archive completed, 1024 bytes, SHA256=" + strings.Repeat("a", 64) + "\n"))
	if !strings.Contains(out.String(), "[完成]") || strings.Contains(out.String(), "\x1b") {
		t.Fatalf("stage status/terminal controls: %q", out.String())
	}
}
