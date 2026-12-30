package presentation

import (
	"strings"
	"testing"
)

func TestBackupStepsUseReadableNamesAndSizes(t *testing.T) {
	events := ParseOutput("2026-10-12T08:26:05Z [INFO] [run] starting backup 20261012-082605, mode=manual, projects=6\n2026-10-12T08:26:07Z [INFO] [vault] running backup_pre hook\n2026-10-12T08:26:08Z [INFO] [vault] archive completed, 1048576 bytes, SHA256=abcdef\n", map[string]string{"vault": "密码库"})
	if len(events) != 3 || !strings.Contains(events[0].Summary, "6 个项目") {
		t.Fatalf("start: %+v", events)
	}
	if events[1].ProjectName != "密码库" || events[1].Phase != "prepare" || events[1].Kind == "detail" {
		t.Fatalf("project: %+v", events[1])
	}
	if !strings.Contains(events[2].Summary, "1.0 MiB") || strings.Contains(events[2].Summary, "SHA256") || events[2].Phase != "archive" {
		t.Fatalf("archive: %+v", events[2])
	}
}
func TestUnknownHookOutputInheritsContextWithoutInventingStep(t *testing.T) {
	events := ParseOutput("2026-10-12T08:26:07Z INFO [vault] running backup_pre hook\nvault container stopped\n", map[string]string{"vault": "密码库"})
	if len(events) != 2 || events[1].Time != events[0].Time || events[1].ProjectName != "密码库" || events[1].Kind != "detail" || events[1].Detail != "vault container stopped" {
		t.Fatalf("unexpected: %+v", events)
	}
}
func TestPartialAndFailedResultsNeverReportSuccess(t *testing.T) {
	for _, status := range []string{"PARTIAL", "FAILED", "PROJECT_ONLY", "SUCCESS", "SUCCESS_WITH_WARNINGS"} {
		e := ParseOutput("2026-10-12T08:27:00Z [INFO] [run] finished "+status+" (exit=3); snapshot: /backups/2026-10-12/20261012-082605", nil)[0]
		if e.Kind != "result" {
			t.Fatal(e)
		}
		if (status == "PARTIAL" || status == "FAILED") && (e.Level == "OK" || strings.Contains(e.Summary, "全部备份成功")) {
			t.Fatal(e)
		}
		if status == "PARTIAL" && !strings.Contains(e.Summary, "部分") {
			t.Fatal(e)
		}
		if status == "SUCCESS_WITH_WARNINGS" && (e.Level != "WARN" || !strings.Contains(e.Summary, "备份完成")) {
			t.Fatal(e)
		}
	}
}
func TestCheckAndExternalToolMessages(t *testing.T) {
	e := ParseOutput("2026-10-12T08:26:07Z [INFO] [check] project vault source is available\n2026-10-12T08:26:08Z [INFO] [check] configuration and remote access verified\n2026/10/12 08:27:00 NOTICE: OneDrive root 'backup': 9 matching files\n", map[string]string{"vault": "密码库"})
	if e[0].ProjectName != "密码库" || e[0].Phase != "check" || !strings.Contains(e[0].Summary, "可访问") {
		t.Fatal(e)
	}
	if e[1].Kind != "result" || e[1].Level != "OK" {
		t.Fatal(e[1])
	}
	if e[2].Kind == "detail" || !strings.Contains(e[2].Summary, "9") || e[2].Time == "" {
		t.Fatal(e[2])
	}
}

func TestLongRunningWorkHasExplicitStages(t *testing.T) {
	for message, phase := range map[string]string{"creating archive": "archive", "verifying archive integrity": "verify", "verifying uploaded files": "verify"} {
		event := ParseOutput("2026-10-12T08:26:07Z [INFO] [vault] "+message, nil)[0]
		if event.Kind == "detail" || event.Phase != phase {
			t.Fatalf("missing live stage for %q: %+v", message, event)
		}
	}
}

func TestLegacyChineseLogsRemainReadable(t *testing.T) {
	events := ParseOutput("2026-10-11T06:44:47+00:00 INFO [vault] 开始备份项目: 密码库 (vault)\n2026-10-11T06:44:48+00:00 OK [vault] 项目备份完成: vault (421.25 KiB)\n2026-10-11T06:45:37+00:00 INFO [run] 结束: SUCCESS (exit=0, 耗时 54s)\n", map[string]string{"vault": "密码库"})
	if events[0].Kind == "detail" || events[1].Phase != "archive" || events[2].Kind != "result" || events[2].Level != "OK" {
		t.Fatal(events)
	}
}
