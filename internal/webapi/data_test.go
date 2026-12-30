package webapi

import (
	"os"
	"path/filepath"
	"testing"
)

func fixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	store := filepath.Join(root, "backups")
	run := filepath.Join(store, "2026-10-11", "20261011-033000")
	os.MkdirAll(run, 0700)
	os.WriteFile(filepath.Join(root, "backup.conf"), []byte("[global]\nbackup_dir="+store+"\nonedrive_remote=drive:backup\n[project:vault]\nname=密码库\nsource="+filepath.Join(root, "vault")+"\nenabled=true\nbackup_pre_hook=secret-hook\n"), 0600)
	os.WriteFile(filepath.Join(run, "manifest.conf"), []byte("[manifest]\nrun_id=20261011-033000\nstart=2026-10-11T03:30:00Z\nend=2026-10-11T03:30:54Z\nstatus=SUCCESS\n[project:vault]\nname=密码库\nstatus=ok\narchive=vault.tar.gz\narchive_size=1024\nsha256=abc\n"), 0600)
	return root
}
func TestOverviewCompatibleMetadata(t *testing.T) {
	data, err := ReadOverview(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	snapshots := data["snapshots"].([]Map)
	if len(snapshots) != 1 || snapshots[0]["sizeBytes"] != int64(1024) {
		t.Fatalf("wrong snapshots: %#v", snapshots)
	}
	projects := data["projects"].([]Map)
	if projects[0]["name"] != "密码库" {
		t.Fatal(projects)
	}
	if _, ok := projects[0]["backup_pre_hook"]; ok {
		t.Fatal("secret leaked")
	}
}
func TestOverviewRejectsSymlinkSnapshot(t *testing.T) {
	root := fixture(t)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "manifest.conf"), []byte("[manifest]\nrun_id=20261012-033000\n"), 0600)
	os.Symlink(outside, filepath.Join(root, "backups", "2026-10-11", "20261012-033000"))
	data, err := ReadOverview(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(data["snapshots"].([]Map)) != 1 {
		t.Fatal("escaped store")
	}
}
func TestActionRejectsUnknownAndUnconfirmedRestore(t *testing.T) {
	root := fixture(t)
	for _, a := range []Action{{Action: "exec"}, {Action: "backup", ProjectID: "vault;id"}, {Action: "restore", ProjectID: "vault", RunID: "20261011-033000", Confirmation: ""}, {Action: "restore", ProjectID: "vault", RunID: "../etc", Confirmation: "密码库"}} {
		if err := ValidateAction(root, a); err == nil {
			t.Fatalf("allowed %#v", a)
		}
	}
}

func TestLogsParseLegacyAndGoLevels(t *testing.T) {
	root := fixture(t)
	os.MkdirAll(filepath.Join(root, "logs"), 0700)
	os.WriteFile(filepath.Join(root, "logs", "backup-20261012-033000.log"), []byte("2026-10-12T03:30:00Z INFO [run] legacy message\n2026-10-12T03:30:01Z [ERROR] [photos] new failure\n"), 0600)
	result, err := ReadLogs(root, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	entries := result["entries"].([]Map)
	if entries[1]["level"] != "ERROR" || entries[1]["project"] != "photos" || entries[1]["time"] == "" {
		t.Fatal("Go log level not parsed", entries)
	}
}
