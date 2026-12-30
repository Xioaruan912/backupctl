package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const fixture = "# keep this comment\n[global]\nbackup_dir=/tmp/backups\nonedrive_remote=drive:backups\nretry_delay=17\n\n[project:demo]\nname=Demo\nsource=/tmp/source\nbackup_pre_hook=printf '%s' $(touch /tmp/should-never-run)\nexclude=cache *.tmp\nexclude=logs\nprotect=important.db\n"

func tempConfig(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("BACKUP_MANAGER_LOCK_FILE", filepath.Join(root, "manager.lock"))
	if err := os.WriteFile(filepath.Join(root, "backup.conf"), []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestParseDefaultsAndInertValues(t *testing.T) {
	doc, err := Parse([]byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Global["remote_retention_days"] != "4" || doc.Global["min_local_success_backups"] != "2" {
		t.Fatalf("missing Bash defaults: %#v", doc.Global)
	}
	p := doc.Projects[0]
	if p.Get("type") != "dir" || !p.Enabled() || p.Get("heuristic") != "true" {
		t.Fatalf("missing project defaults: %#v", p)
	}
	if len(p.Exclude) != 2 || p.Exclude[0] != "cache *.tmp" || p.Protect[0] != "important.db" {
		t.Fatalf("lists were lost: %#v", p)
	}
	if !strings.Contains(p.Get("backup_pre_hook"), "$(touch") || doc.Raw != fixture {
		t.Fatal("hook or original text was altered")
	}
}

func TestParseRejectsAmbiguousOrMalformedSyntax(t *testing.T) {
	for _, bad := range []string{"[global]\nretry_count=1\nretry_count=2\n", "[project:demo]\n[project:demo]\n", "[project:../escape]\n", "[else]\na=b\n", "[global]\nmissing separator\n", "retry_count=2\n", "[global]\nbackup_dir=/tmp/\x00evil\n"} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("accepted malformed input %q", bad)
		}
	}
}

func TestValidateRejectsUnsafePathsAndInvalidRanges(t *testing.T) {
	for _, tc := range []struct{ key, value string }{{"backup_dir", "/"}, {"backup_dir", "/tmp/../etc"}, {"retry_count", "11"}, {"remote_retention_days", "3651"}, {"cleanup_legacy", "yes"}, {"onedrive_remote", "bad remote:path"}, {"onedrive_reserved_space_gb", "NaN"}, {"heuristic_mode", "aggressive"}} {
		doc, _ := Parse([]byte(fixture))
		doc.Global[tc.key] = tc.value
		if err := Validate(doc); err == nil {
			t.Errorf("accepted %s=%s", tc.key, tc.value)
		}
	}
	for _, path := range []string{"../outside", "/etc/passwd", "cache/../../private", "a//b", "."} {
		doc, _ := Parse([]byte(fixture))
		doc.Projects[0].Exclude = []string{path}
		if err := Validate(doc); err == nil {
			t.Errorf("accepted exclude %q", path)
		}
	}
}

func TestSavePatchPreservesCommentsHooksAndBackup(t *testing.T) {
	root := tempConfig(t)
	doc, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	name := "Updated"
	excludes := []string{"cache", "logs/*.old"}
	result, err := SavePatch(root, Patch{Revision: doc.Revision, Global: map[string]any{"retryCount": float64(2)}, Project: &ProjectPatch{ID: "demo", Name: &name, Excludes: &excludes}})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Revision == doc.Revision || result.Revision != saved.Revision || saved.Global["retry_count"] != "2" || saved.Projects[0].Get("name") != "Updated" {
		t.Fatal("patch was not saved")
	}
	for _, keep := range []string{"# keep this comment", "retry_delay=17", "backup_pre_hook=printf '%s' $(touch /tmp/should-never-run)", "protect=important.db"} {
		if !strings.Contains(saved.Raw, keep) {
			t.Errorf("lost %q", keep)
		}
	}
	bak, _ := os.ReadFile(filepath.Join(root, "backup.conf.bak"))
	if string(bak) != fixture {
		t.Fatal("backup did not preserve original bytes")
	}
	for _, file := range []string{"backup.conf", "backup.conf.bak"} {
		info, _ := os.Stat(filepath.Join(root, file))
		if info.Mode().Perm() != 0600 {
			t.Errorf("%s mode %o", file, info.Mode().Perm())
		}
	}
	if _, err := SavePatch(root, Patch{Revision: doc.Revision, Global: map[string]any{"retryCount": 3}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale patch error=%v", err)
	}
}

func TestSavePatchGeneratesIDAndRejectsUnrecognizedValues(t *testing.T) {
	root := tempConfig(t)
	doc, _ := Load(root)
	name, source, kind := "项目：例子", "/tmp/another-source", "file"
	result, err := SavePatch(root, Patch{Revision: doc.Revision, Project: &ProjectPatch{Name: &name, Source: &source, Type: &kind}})
	if err != nil {
		t.Fatal(err)
	}
	saved, _ := Load(root)
	p, ok := saved.Project(result.ProjectID)
	if !ok || result.ProjectID == "" || p.Get("name") != name || !p.Enabled() {
		t.Fatalf("project not added: %#v", result)
	}
	for _, global := range []map[string]any{{"unexpected": "x"}, {"retryCount": 1.5}, {"retryCount": "3"}, {"backupDir": "/root"}} {
		if _, err := SavePatch(root, Patch{Revision: saved.Revision, Global: global}); err == nil {
			t.Errorf("accepted invalid patch %#v", global)
		}
	}
}

func TestWriteSharesBackupLock(t *testing.T) {
	root := tempConfig(t)
	doc, _ := Load(root)
	f, err := os.OpenFile(filepath.Join(root, "manager.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	if err := Write(root, doc, doc.Revision); !errors.Is(err, ErrLocked) {
		t.Fatalf("lock error=%v", err)
	}
	actual, _ := os.ReadFile(filepath.Join(root, "backup.conf"))
	if string(actual) != fixture {
		t.Fatal("locked write changed file")
	}
}

func TestWriteDeletesProjectAndPreservesOtherSections(t *testing.T) {
	root := tempConfig(t)
	text := fixture + "\n# second project comment\n[project:second]\nname=Second\nsource=/tmp/second\nbackup_post_hook=printf keep\n"
	if err := os.WriteFile(filepath.Join(root, "backup.conf"), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	doc.Projects = doc.Projects[1:]
	if err := Write(root, doc, doc.Revision); err != nil {
		t.Fatal(err)
	}
	saved, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Projects) != 1 || saved.Projects[0].ID != "second" {
		t.Fatalf("project deletion not saved: %#v", saved.Projects)
	}
	if !strings.Contains(saved.Raw, "backup_post_hook=printf keep") || !strings.Contains(saved.Raw, "# keep this comment") || !strings.Contains(saved.Raw, "# second project comment") {
		t.Fatal("other comments/hooks were lost")
	}
}

func TestSavePatchSupportsWhitespaceHeadingsAndCRLF(t *testing.T) {
	root := tempConfig(t)
	input := strings.ReplaceAll(strings.ReplaceAll(fixture, "[global]", "[ global ]"), "\n", "\r\n")
	if err := os.WriteFile(filepath.Join(root, "backup.conf"), []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SavePatch(root, Patch{Revision: doc.Revision, Global: map[string]any{"retryCount": 2}}); err != nil {
		t.Fatal(err)
	}
	saved, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Global["retry_count"] != "2" || !strings.Contains(saved.Raw, "[ global ]\r\n") || strings.Contains(strings.ReplaceAll(saved.Raw, "\r\n", ""), "\n") {
		t.Fatal("heading or newline style lost")
	}
}

func TestSavePatchRejectsProjectNewlinesAndBlankRules(t *testing.T) {
	root := tempConfig(t)
	doc, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	badName, badSource, badType := "Demo\n", "/tmp/source\r\n", "dir\n"
	emptyRules := []string{" "}
	for _, project := range []*ProjectPatch{{ID: "demo", Name: &badName}, {ID: "demo", Source: &badSource}, {ID: "demo", Type: &badType}, {ID: "demo", Excludes: &emptyRules}} {
		if _, err := SavePatch(root, Patch{Revision: doc.Revision, Project: project}); err == nil {
			t.Errorf("accepted malformed project patch %#v", project)
		}
		current, _ := Load(root)
		if current.Revision != doc.Revision {
			t.Fatal("invalid patch changed configuration")
		}
	}
}

func TestProjectNameLimitCountsChineseCharacters(t *testing.T) {
	root := tempConfig(t)
	doc, _ := Load(root)
	name := strings.Repeat("备", 100)
	if _, err := SavePatch(root, Patch{Revision: doc.Revision, Project: &ProjectPatch{ID: "demo", Name: &name}}); err != nil {
		t.Fatal(err)
	}
	saved, _ := Load(root)
	if saved.Projects[0].Get("name") != name {
		t.Fatal("Chinese project name was altered")
	}
	tooLong := strings.Repeat("备", 121)
	if _, err := SavePatch(root, Patch{Revision: saved.Revision, Project: &ProjectPatch{ID: "demo", Name: &tooLong}}); err == nil {
		t.Fatal("accepted more than 120 characters")
	}
}

func TestLockPathResolvesRootAliasesBeforeChoosingLegacyLock(t *testing.T) {
	t.Setenv("BACKUP_MANAGER_LOCK_FILE", "")
	if _, err := os.Stat("/root/backup-manager"); os.IsNotExist(err) {
		t.Skip("legacy root is absent")
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink("/root/backup-manager", alias); err != nil {
		t.Fatal(err)
	}
	// Resolving the lock pathname reads metadata only; this test never acquires the production lock.
	if got := LockPath(alias); got != "/run/lock/backup-manager.lock" {
		t.Fatalf("alias selected a different backup lock: %s", got)
	}
}

func TestInitDoesNotOverwriteAndRollbackRestores(t *testing.T) {
	root := tempConfig(t)
	if err := Init(root); err != nil {
		t.Fatal(err)
	}
	doc, _ := Load(root)
	if doc.Raw != fixture {
		t.Fatal("init overwrote existing config")
	}
	if _, err := SavePatch(root, Patch{Revision: doc.Revision, Global: map[string]any{"retryCount": 1}}); err != nil {
		t.Fatal(err)
	}
	if err := Rollback(root); err != nil {
		t.Fatal(err)
	}
	restored, _ := Load(root)
	if restored.Raw != fixture {
		t.Fatal("rollback did not restore original")
	}
	fresh := t.TempDir()
	t.Setenv("BACKUP_MANAGER_LOCK_FILE", filepath.Join(fresh, "lock"))
	t.Setenv("BACKUP_MANAGER_BACKUP_DIR", "/data/backups")
	if err := Init(fresh); err != nil {
		t.Fatal(err)
	}
	initialized, err := Load(fresh)
	if err != nil {
		t.Fatal(err)
	}
	if initialized.Global["backup_dir"] != "/data/backups" || len(initialized.Projects) != 0 {
		t.Fatal("wrong initial configuration")
	}
}

func deletePatch(t *testing.T, revision, operation string) Patch {
	t.Helper()
	var patch Patch
	if err := json.Unmarshal([]byte(`{"revision":"`+revision+`",`+operation+`}`), &patch); err != nil {
		t.Fatal(err)
	}
	return patch
}

func TestDeleteProjectPatchPreservesDataAndOtherSections(t *testing.T) {
	root := tempConfig(t)
	source := filepath.Join(root, "source")
	history := filepath.Join(root, "history.tar.gz")
	for _, file := range []string{source, history} {
		if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	original := fixture + "\n# second comment\n[project:second]\nname=Second\nsource=/tmp/second\nbackup_post_hook=printf keep\n"
	if err := os.WriteFile(filepath.Join(root, "backup.conf"), []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	doc, _ := Load(root)
	result, err := SavePatch(root, deletePatch(t, doc.Revision, `"deleteProject":{"id":"demo","confirmation":"Demo"}`))
	if err != nil {
		t.Fatal(err)
	}
	saved, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := saved.Project("demo"); exists {
		t.Fatal("deleted project remains")
	}
	if len(saved.Projects) != 1 || result.ProjectID != "demo" || result.Revision != saved.Revision {
		t.Fatalf("bad result %#v", result)
	}
	for _, text := range []string{"# keep this comment", "# second comment", "retry_delay=17", "backup_post_hook=printf keep"} {
		if !strings.Contains(saved.Raw, text) {
			t.Fatalf("lost %q", text)
		}
	}
	backup, _ := os.ReadFile(filepath.Join(root, "backup.conf.bak"))
	if string(backup) != original {
		t.Fatal("backup changed")
	}
	for _, file := range []string{"backup.conf", "backup.conf.bak"} {
		info, _ := os.Stat(filepath.Join(root, file))
		if info.Mode().Perm() != 0600 {
			t.Fatal("unsafe config permissions")
		}
	}
	for _, file := range []string{source, history} {
		data, err := os.ReadFile(file)
		if err != nil || string(data) != "keep" {
			t.Fatal("source or backup was changed")
		}
	}
	if _, err := SavePatch(root, deletePatch(t, doc.Revision, `"deleteProject":{"id":"second","confirmation":"Second"}`)); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale revision: %v", err)
	}
}

func TestDeleteProjectRejectsConfirmationMissingAndMixedOperations(t *testing.T) {
	root := tempConfig(t)
	doc, _ := Load(root)
	for _, operation := range []string{
		`"deleteProject":{"id":"demo","confirmation":""}`,
		`"deleteProject":{"id":"demo","confirmation":" Demo "}`,
		`"deleteProject":{"id":"demo","confirmation":"Wrong"}`,
		`"deleteProject":{"id":"../demo","confirmation":"Demo"}`,
		`"deleteProject":{"id":"demo","confirmation":"Demo"},"global":{"retryCount":2}`,
		`"deleteProject":{"id":"demo","confirmation":"Demo"},"global":{}`,
		`"deleteProject":{"id":"demo","confirmation":"Demo"},"project":{"id":"demo"}`,
	} {
		if _, err := SavePatch(root, deletePatch(t, doc.Revision, operation)); err == nil {
			t.Errorf("accepted %s", operation)
		}
		data, _ := os.ReadFile(filepath.Join(root, "backup.conf"))
		if string(data) != fixture {
			t.Fatal("rejected operation changed config")
		}
	}
	if _, err := SavePatch(root, deletePatch(t, doc.Revision, `"deleteProject":{"id":"missing","confirmation":"Missing"}`)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing project: %v", err)
	}
	lock, err := os.OpenFile(LockPath(root), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	if _, err := SavePatch(root, deletePatch(t, doc.Revision, `"deleteProject":{"id":"demo","confirmation":"Demo"}`)); !errors.Is(err, ErrLocked) {
		t.Fatalf("shared lock: %v", err)
	}
}
