package engine

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fixture struct{ root, source, backups, remote, commandLog string }

func setup(t *testing.T, projectFields, globalFields string) fixture {
	t.Helper()
	base := t.TempDir()
	f := fixture{root: filepath.Join(base, "manager"), source: filepath.Join(base, "source with spaces"), backups: filepath.Join(base, "backups"), remote: filepath.Join(base, "remote"), commandLog: filepath.Join(base, "rclone.log")}
	for _, p := range []string{f.root, f.source, f.remote} {
		must(t, os.MkdirAll(p, 0700))
	}
	must(t, os.WriteFile(filepath.Join(f.source, "keep.txt"), []byte("original\n"), 0600))
	conf := fmt.Sprintf("[global]\nbackup_dir=%s\nonedrive_remote=fake:backups\nretry_count=1\nretry_delay=1\nonedrive_reserved_space_gb=0\nheuristic_mode=off\nhook_timeout_seconds=1\ncleanup_legacy=false\n%s\n[project:alpha]\nname=Alpha\nenabled=true\ntype=dir\nsource=%s\nheuristic=false\n%s\n", f.backups, globalFields, f.source, projectFields)
	must(t, os.WriteFile(filepath.Join(f.root, "backup.conf"), []byte(conf), 0600))
	bindir := filepath.Join(base, "bin")
	must(t, os.Mkdir(bindir, 0700))
	must(t, os.WriteFile(filepath.Join(bindir, "rclone"), []byte(fakeRclone), 0700))
	t.Setenv("PATH", bindir+":"+os.Getenv("PATH"))
	t.Setenv("FAKE_RCLONE_ROOT", f.remote)
	t.Setenv("FAKE_RCLONE_LOG", f.commandLog)
	t.Setenv("BACKUP_MANAGER_LOCK_FILE", filepath.Join(base, "lock"))
	t.Setenv("FAKE_RCLONE_FAIL", "")
	t.Setenv("FAKE_RCLONE_FREE", "100000000000")
	return f
}
func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func read(t *testing.T, p string) string {
	t.Helper()
	b, e := os.ReadFile(p)
	must(t, e)
	return string(b)
}
func lastRun(t *testing.T, f fixture) string {
	t.Helper()
	s := read(t, filepath.Join(f.root, "state", "last-run.conf"))
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(l, "run_id=") {
			return strings.TrimPrefix(l, "run_id=")
		}
	}
	t.Fatal("no run_id")
	return ""
}
func runDir(f fixture, id string) string {
	d := id[:4] + "-" + id[4:6] + "-" + id[6:8]
	return filepath.Join(f.backups, d, id)
}
func entries(t *testing.T, p string) map[string]string {
	t.Helper()
	f, e := os.Open(p)
	must(t, e)
	defer f.Close()
	z, e := gzip.NewReader(f)
	must(t, e)
	defer z.Close()
	tr := tar.NewReader(z)
	out := map[string]string{}
	for {
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		must(t, e)
		b, e := io.ReadAll(tr)
		must(t, e)
		out[strings.TrimPrefix(h.Name, "./")] = string(b)
	}
	return out
}
func oldRun(t *testing.T, f fixture, id string, complete bool) string {
	t.Helper()
	p := runDir(f, id)
	must(t, os.MkdirAll(p, 0700))
	must(t, os.WriteFile(filepath.Join(p, "manifest.conf"), []byte("[manifest]\nstatus=SUCCESS\n"), 0600))
	if complete {
		must(t, os.WriteFile(filepath.Join(p, "RUN_COMPLETE"), []byte("ok"), 0600))
	}
	return p
}

func TestFullRunAndRestorePreserveRollback(t *testing.T) {
	f := setup(t, "exclude=skip\nprotect=keep.txt", "")
	must(t, os.Mkdir(filepath.Join(f.source, "skip"), 0700))
	must(t, os.WriteFile(filepath.Join(f.source, "skip", "ignored.txt"), []byte("ignored"), 0600))
	var output bytes.Buffer
	must(t, Run(context.Background(), f.root, RunOptions{}, &output))
	id := lastRun(t, f)
	dir := runDir(f, id)
	if _, e := os.Stat(filepath.Join(dir, "RUN_COMPLETE")); e != nil {
		t.Fatalf("missing completion: %v; log: %s", e, &output)
	}
	manifest := read(t, filepath.Join(dir, "manifest.conf"))
	if !strings.Contains(manifest, "format_version=2") || !strings.Contains(manifest, "status=SUCCESS") {
		t.Fatalf("manifest: %s", manifest)
	}
	files := entries(t, filepath.Join(dir, "alpha-"+id+".tar.gz"))
	if files["keep.txt"] != "original\n" {
		t.Fatal(files)
	}
	if _, ok := files["skip/ignored.txt"]; ok {
		t.Fatal("excluded file archived")
	}
	if !strings.Contains(read(t, filepath.Join(f.remote, "backups", id[:4]+"-"+id[4:6]+"-"+id[6:8], id, "manifest.conf")), "status=SUCCESS") {
		t.Fatal("remote manifest differs")
	}
	must(t, os.WriteFile(filepath.Join(f.source, "keep.txt"), []byte("modified\n"), 0600))
	must(t, Restore(context.Background(), f.root, RestoreOptions{ProjectID: "alpha", RunID: id}, &output))
	if read(t, filepath.Join(f.source, "keep.txt")) != "original\n" {
		t.Fatal("restore did not replace contents")
	}
	rolls, e := filepath.Glob(f.source + ".before-restore-*")
	must(t, e)
	if len(rolls) != 1 || read(t, filepath.Join(rolls[0], "keep.txt")) != "modified\n" {
		t.Fatal("missing rollback copy", rolls)
	}
}
func TestDryRunDoesNotExecuteHooksOrChangeState(t *testing.T) {
	f := setup(t, "backup_pre_hook=touch \"$BACKUP_SOURCE/hook-ran\"", "")
	must(t, Run(context.Background(), f.root, RunOptions{DryRun: true}, io.Discard))
	for _, p := range []string{f.backups, filepath.Join(f.root, "state"), filepath.Join(f.root, "logs"), filepath.Join(f.source, "hook-ran"), f.commandLog} {
		if _, e := os.Stat(p); !os.IsNotExist(e) {
			t.Fatalf("dry-run changed %s", p)
		}
	}
}
func TestFailedUploadPreservesSnapshotsAndLastSuccess(t *testing.T) {
	f := setup(t, "", "local_retention_days=0\nremote_retention_days=0\nmin_local_success_backups=1")
	old := oldRun(t, f, "20000101-000000", true)
	must(t, os.MkdirAll(filepath.Join(f.root, "state"), 0700))
	must(t, os.WriteFile(filepath.Join(f.root, "state", "last-success.conf"), []byte("sentinel"), 0600))
	t.Setenv("FAKE_RCLONE_FAIL", "copy")
	err := Run(context.Background(), f.root, RunOptions{}, io.Discard)
	if ExitCode(err) != 4 {
		t.Fatalf("want upload code 4: %v (%d)", err, ExitCode(err))
	}
	if read(t, filepath.Join(f.root, "state", "last-success.conf")) != "sentinel" {
		t.Fatal("updated last-success on failure")
	}
	if _, e := os.Stat(old); e != nil {
		t.Fatal("pruned after failure", e)
	}
	if strings.Contains(read(t, f.commandLog), "purge") {
		t.Fatal("remote pruned on upload failure")
	}
	id := lastRun(t, f)
	if !strings.Contains(read(t, filepath.Join(runDir(f, id), "manifest.conf")), "status=UPLOAD_ERROR") {
		t.Fatal("failure not recorded")
	}
	if _, e := os.Stat(filepath.Join(runDir(f, id), "RUN_COMPLETE")); !os.IsNotExist(e) {
		t.Fatal("failure marked complete")
	}
}
func TestSingleProjectNeverUpdatesLastSuccessOrPrunes(t *testing.T) {
	f := setup(t, "", "local_retention_days=0\nmin_local_success_backups=1")
	old := oldRun(t, f, "20000101-000000", true)
	must(t, os.MkdirAll(filepath.Join(f.root, "state"), 0700))
	must(t, os.WriteFile(filepath.Join(f.root, "state", "last-success.conf"), []byte("sentinel"), 0600))
	must(t, Run(context.Background(), f.root, RunOptions{ProjectID: "alpha"}, io.Discard))
	id := lastRun(t, f)
	if read(t, filepath.Join(f.root, "state", "last-success.conf")) != "sentinel" {
		t.Fatal("single-project updated last-success")
	}
	if _, e := os.Stat(old); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(runDir(f, id), "RUN_PARTIAL")); e != nil {
		t.Fatal(e)
	}
}
func TestRetentionProtectsMinimumAndLegacyFolders(t *testing.T) {
	f := setup(t, "", "local_retention_days=1\nmin_local_success_backups=2\nremote_retention_days=1\nmin_remote_success_backups=2")
	a := oldRun(t, f, "20000101-000000", true)
	b := oldRun(t, f, "20000102-000000", true)
	c := oldRun(t, f, "20000103-000000", true)
	legacy := filepath.Join(f.backups, "1999-01-01")
	must(t, os.MkdirAll(legacy, 0700))
	must(t, os.WriteFile(filepath.Join(legacy, "legacy.tar.gz"), []byte("legacy"), 0600))
	for _, p := range []string{a, b, c} {
		dest := filepath.Join(f.remote, "backups", filepath.Base(filepath.Dir(p)), filepath.Base(p))
		must(t, os.MkdirAll(dest, 0700))
		must(t, os.WriteFile(filepath.Join(dest, "RUN_COMPLETE"), []byte("ok"), 0600))
		must(t, os.WriteFile(filepath.Join(dest, "manifest.conf"), []byte("old"), 0600))
	}
	must(t, Run(context.Background(), f.root, RunOptions{}, io.Discard))
	for _, p := range []string{a, b} {
		if _, e := os.Stat(p); !os.IsNotExist(e) {
			t.Fatal("old snapshot not pruned", p)
		}
	}
	for _, p := range []string{c, legacy} {
		if _, e := os.Stat(p); e != nil {
			t.Fatal("protected path removed", p, e)
		}
	}
	if _, e := os.Stat(filepath.Join(f.remote, "backups", "2000-01-03", "20000103-000000")); e != nil {
		t.Fatal("remote minimum not protected", e)
	}
}
func TestPostHookRunsAfterFailedPreHook(t *testing.T) {
	f := setup(t, "backup_pre_hook=printf pre >> \"$BACKUP_SOURCE/events\"; exit 9\nbackup_post_hook=printf post >> \"$BACKUP_SOURCE/events\"", "")
	err := Run(context.Background(), f.root, RunOptions{}, io.Discard)
	if err == nil {
		t.Fatal("pre hook failure was accepted")
	}
	if read(t, filepath.Join(f.source, "events")) != "prepost" {
		t.Fatal("post hook not guaranteed")
	}
}
func TestCancellationStillRunsPostHookAndReleasesLock(t *testing.T) {
	f := setup(t, "backup_pre_hook=touch \"$BACKUP_SOURCE/started\"; sleep 30\nbackup_post_hook=printf post > \"$BACKUP_SOURCE/events\"", "")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, f.root, RunOptions{}, io.Discard) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, e := os.Stat(filepath.Join(f.source, "started")); e == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancellation ignored")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancel did not kill hook process group")
	}
	if read(t, filepath.Join(f.source, "events")) != "post" {
		t.Fatal("post hook skipped on cancellation")
	}
	cfg := read(t, filepath.Join(f.root, "backup.conf"))
	cfg = strings.ReplaceAll(cfg, "sleep 30", "true")
	must(t, os.WriteFile(filepath.Join(f.root, "backup.conf"), []byte(cfg), 0600))
	must(t, Run(context.Background(), f.root, RunOptions{}, io.Discard))
}
func makeArchive(t *testing.T, f fixture, headers []*tar.Header, contents []string) string {
	t.Helper()
	id := "20010101-000000"
	dir := runDir(f, id)
	must(t, os.MkdirAll(dir, 0700))
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	tw := tar.NewWriter(z)
	for i, h := range headers {
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(contents[i]))
		}
		must(t, tw.WriteHeader(h))
		if h.Typeflag == tar.TypeReg {
			_, e := tw.Write([]byte(contents[i]))
			must(t, e)
		}
	}
	must(t, tw.Close())
	must(t, z.Close())
	sum := sha256.Sum256(b.Bytes())
	name := "alpha-" + id + ".tar.gz"
	must(t, os.WriteFile(filepath.Join(dir, name), b.Bytes(), 0600))
	manifest := fmt.Sprintf("[manifest]\nformat_version=2\nrun_id=%s\n[project:alpha]\nsource=%s\ntype=dir\narchive=%s\nsha256=%s\n", id, f.source, name, hex.EncodeToString(sum[:]))
	must(t, os.WriteFile(filepath.Join(dir, "manifest.conf"), []byte(manifest), 0600))
	return id
}
func TestRestoreRejectsUnsafeTarMembersBeforeHooksOrWrites(t *testing.T) {
	cases := []struct {
		name     string
		headers  []*tar.Header
		contents []string
	}{
		{"traversal", []*tar.Header{{Name: "../escape", Typeflag: tar.TypeReg, Mode: 0600}}, []string{"bad"}},
		{"absolute", []*tar.Header{{Name: "/tmp/escape", Typeflag: tar.TypeReg, Mode: 0600}}, []string{"bad"}},
		{"external symlink", []*tar.Header{{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "../../escape"}}, []string{""}},
		{"member through symlink", []*tar.Header{{Name: "a", Typeflag: tar.TypeSymlink, Linkname: "."}, {Name: "a/file", Typeflag: tar.TypeReg, Mode: 0600}}, []string{"", "bad"}},
		{"symlink resolution escape", []*tar.Header{{Name: "a", Typeflag: tar.TypeSymlink, Linkname: "."}, {Name: "b", Typeflag: tar.TypeSymlink, Linkname: "a/../escape"}}, []string{"", ""}},
		{"external hardlink", []*tar.Header{{Name: "file", Typeflag: tar.TypeLink, Linkname: "../escape"}}, []string{""}},
		{"device", []*tar.Header{{Name: "device", Typeflag: tar.TypeChar}}, []string{""}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			f := setup(t, "restore_pre_hook=touch \"$BACKUP_SOURCE/hook-ran\"", "")
			id := makeArchive(t, f, tt.headers, tt.contents)
			err := Restore(context.Background(), f.root, RestoreOptions{ProjectID: "alpha", RunID: id}, io.Discard)
			if ExitCode(err) != 9 {
				t.Fatalf("unsafe restore accepted or wrong code: %v", err)
			}
			if read(t, filepath.Join(f.source, "keep.txt")) != "original\n" {
				t.Fatal("target changed")
			}
			if _, e := os.Stat(filepath.Join(f.source, "hook-ran")); !os.IsNotExist(e) {
				t.Fatal("hook ran before unsafe rejection")
			}
			rolls, _ := filepath.Glob(f.source + ".before-restore-*")
			if len(rolls) > 0 {
				t.Fatal("target moved before validation")
			}
		})
	}
}
func TestRestoreRejectsChecksumMismatch(t *testing.T) {
	f := setup(t, "", "")
	id := makeArchive(t, f, []*tar.Header{{Name: "good", Typeflag: tar.TypeReg, Mode: 0600}}, []string{"good"})
	p := filepath.Join(runDir(f, id), "alpha-"+id+".tar.gz")
	file, e := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0600)
	must(t, e)
	_, e = file.Write([]byte("tampered"))
	must(t, e)
	must(t, file.Close())
	if err := Restore(context.Background(), f.root, RestoreOptions{ProjectID: "alpha", RunID: id}, io.Discard); ExitCode(err) != 9 {
		t.Fatalf("checksum mismatch accepted: %v", err)
	}
	if read(t, filepath.Join(f.source, "keep.txt")) != "original\n" {
		t.Fatal("target modified")
	}
}
func TestRestorePreservesSafeInternalLinks(t *testing.T) {
	f := setup(t, "", "")
	id := makeArchive(t, f, []*tar.Header{{Name: "data", Typeflag: tar.TypeDir, Mode: 0700}, {Name: "data/file", Typeflag: tar.TypeReg, Mode: 0600}, {Name: "link", Typeflag: tar.TypeSymlink, Linkname: "data/file"}, {Name: "hard", Typeflag: tar.TypeLink, Linkname: "data/file"}}, []string{"", "payload", "", ""})
	must(t, Restore(context.Background(), f.root, RestoreOptions{ProjectID: "alpha", RunID: id}, io.Discard))
	if read(t, filepath.Join(f.source, "link")) != "payload" || read(t, filepath.Join(f.source, "hard")) != "payload" {
		t.Fatal("links lost")
	}
}
func TestRemoteRestoreUsesDownloadedVerifiedArchive(t *testing.T) {
	f := setup(t, "", "")
	must(t, Run(context.Background(), f.root, RunOptions{}, io.Discard))
	id := lastRun(t, f)
	must(t, os.RemoveAll(runDir(f, id)))
	must(t, os.WriteFile(filepath.Join(f.source, "keep.txt"), []byte("changed"), 0600))
	must(t, Restore(context.Background(), f.root, RestoreOptions{ProjectID: "alpha", RunID: id, Remote: true}, io.Discard))
	if read(t, filepath.Join(f.source, "keep.txt")) != "original\n" {
		t.Fatal("remote restore failed")
	}
}
func TestCapacityFailureNeverDeletesSnapshots(t *testing.T) {
	f := setup(t, "", "")
	old := oldRun(t, f, "20000101-000000", true)
	t.Setenv("FAKE_RCLONE_FREE", "1")
	if err := Run(context.Background(), f.root, RunOptions{}, io.Discard); ExitCode(err) != 6 {
		t.Fatalf("capacity error not reported: %v", err)
	}
	if _, e := os.Stat(old); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(read(t, f.commandLog), "purge") {
		t.Fatal("capacity failure pruned snapshots")
	}
}
func TestRestoreRejectsRunPathTraversal(t *testing.T) {
	f := setup(t, "", "")
	if err := Restore(context.Background(), f.root, RestoreOptions{ProjectID: "alpha", RunID: "../../etc"}, io.Discard); ExitCode(err) != 9 {
		t.Fatal("bad run ID accepted", err)
	}
}
func TestCheckReadsConfigurationWithoutRunningHooks(t *testing.T) {
	f := setup(t, "backup_pre_hook=touch \"$BACKUP_SOURCE/hook-ran\"", "")
	must(t, Check(context.Background(), f.root, io.Discard))
	if _, e := os.Stat(filepath.Join(f.source, "hook-ran")); !os.IsNotExist(e) {
		t.Fatal("check ran hooks")
	}
}

const fakeRclone = `#!/usr/bin/env python3
import sys,os,json,shutil,hashlib
args=sys.argv[1:]; command=args[0]
with open(os.environ['FAKE_RCLONE_LOG'],'a') as f:f.write(json.dumps(args)+'\n')
if command==os.environ.get('FAKE_RCLONE_FAIL'):sys.exit(3)
def mapped(p):return os.path.join(os.environ['FAKE_RCLONE_ROOT'],p.split(':',1)[1].lstrip('/')) if p.startswith('fake:') else p
def files(p):
 out={}
 for root,ds,fs in os.walk(p):
  for name in fs:
   q=os.path.join(root,name)
   with open(q,'rb') as f:out[os.path.relpath(q,p)]=hashlib.sha256(f.read()).hexdigest()
 return out
if command=='about':print(json.dumps({'total':100000000000,'used':0,'free':int(os.environ['FAKE_RCLONE_FREE'])}))
elif command=='version':print('rclone v-test')
elif command=='cat':
 with open(mapped(args[1]),'rb') as f:sys.stdout.buffer.write(f.read())
elif command=='copy':
 src,dest=map(mapped,args[1:3]);os.makedirs(dest,exist_ok=True)
 for name in os.listdir(src):
  s,d=os.path.join(src,name),os.path.join(dest,name)
  if os.path.isdir(s):shutil.copytree(s,d,dirs_exist_ok=True)
  else:shutil.copy2(s,d)
elif command=='copyto':
 src,dest=map(mapped,args[1:3]);os.makedirs(os.path.dirname(dest),exist_ok=True);shutil.copy2(src,dest)
elif command=='check':
 src,dest=map(mapped,args[1:3]);a,b=files(src),files(dest)
 if any(k not in b or v!=b[k] for k,v in a.items()):sys.exit(1)
elif command=='lsf':
 p=mapped(args[1])
 if not os.path.exists(p):sys.exit(1)
 if os.path.isfile(p):print(os.path.basename(p))
 else:
  for name in sorted(os.listdir(p)):
   isdir=os.path.isdir(os.path.join(p,name))
   if '--dirs-only' in args and not isdir:continue
   if '--files-only' in args and isdir:continue
   print(name+('/' if isdir else ''))
elif command=='purge':shutil.rmtree(mapped(args[1]))
elif command=='rmdir':os.rmdir(mapped(args[1]))
else:sys.exit(2)
`

func TestRestoreRollbackPreservesRestoredDataAndReturnsOriginal(t *testing.T) {
	f := setup(t, "", "")
	must(t, Run(context.Background(), f.root, RunOptions{}, io.Discard))
	id := lastRun(t, f)
	must(t, os.WriteFile(filepath.Join(f.source, "keep.txt"), []byte("before"), 0600))
	must(t, Restore(context.Background(), f.root, RestoreOptions{ProjectID: "alpha", RunID: id}, io.Discard))
	must(t, RestoreRollback(context.Background(), f.root, io.Discard))
	if read(t, filepath.Join(f.source, "keep.txt")) != "before" {
		t.Fatal("rollback did not return original data")
	}
	saved, _ := filepath.Glob(f.source + ".rolledback-*")
	if len(saved) != 1 || read(t, filepath.Join(saved[0], "keep.txt")) != "original\n" {
		t.Fatal("restored data not preserved", saved)
	}
}
func TestRestorePostHookRunsAfterPreFailure(t *testing.T) {
	f := setup(t, "restore_pre_hook=printf pre >> \"$BACKUP_SOURCE/events\"; exit 9\nrestore_post_hook=printf post >> \"$BACKUP_SOURCE/events\"", "")
	id := makeArchive(t, f, []*tar.Header{{Name: "restored", Typeflag: tar.TypeReg, Mode: 0600}}, []string{"restored"})
	if err := Restore(context.Background(), f.root, RestoreOptions{ProjectID: "alpha", RunID: id}, io.Discard); err == nil {
		t.Fatal("pre failure accepted")
	}
	if read(t, filepath.Join(f.source, "events")) != "prepost" {
		t.Fatal("restore finalizer skipped")
	}
	if read(t, filepath.Join(f.source, "keep.txt")) != "original\n" {
		t.Fatal("target changed despite pre failure")
	}
}
func TestVerificationAndMarkerFailuresNeverMarkCompleteOrPrune(t *testing.T) {
	for _, command := range []string{"check", "copyto"} {
		t.Run(command, func(t *testing.T) {
			f := setup(t, "", "local_retention_days=0\nmin_local_success_backups=1")
			old := oldRun(t, f, "20000101-000000", true)
			t.Setenv("FAKE_RCLONE_FAIL", command)
			err := Run(context.Background(), f.root, RunOptions{}, io.Discard)
			want := 5
			if command == "copyto" {
				want = 4
			}
			if ExitCode(err) != want {
				t.Fatalf("wrong failure code: %v", err)
			}
			id := lastRun(t, f)
			if _, e := os.Stat(filepath.Join(runDir(f, id), "RUN_COMPLETE")); !os.IsNotExist(e) {
				t.Fatal("failed run marked complete")
			}
			if _, e := os.Stat(old); e != nil {
				t.Fatal("failure pruned snapshot")
			}
			if _, e := os.Stat(filepath.Join(f.root, "state", "last-success.conf")); !os.IsNotExist(e) {
				t.Fatal("failure updated last-success")
			}
		})
	}
}
func TestConcurrentBackupIsRejectedBySharedLock(t *testing.T) {
	f := setup(t, "backup_pre_hook=touch \"$BACKUP_SOURCE/started\"; sleep 30\nbackup_post_hook=true", "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, f.root, RunOptions{}, io.Discard) }()
	deadline := time.Now().Add(time.Second)
	for !exists(filepath.Join(f.source, "started")) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !exists(filepath.Join(f.source, "started")) {
		t.Fatal("first backup did not acquire lock")
	}
	if e := Run(context.Background(), f.root, RunOptions{}, io.Discard); ExitCode(e) != 8 {
		t.Fatalf("concurrent backup accepted: %v", e)
	}
	cancel()
	<-done
}
func TestFileProjectRoundTrip(t *testing.T) {
	f := setup(t, "", "")
	p := filepath.Join(f.source, "keep.txt")
	conf := read(t, filepath.Join(f.root, "backup.conf"))
	conf = strings.Replace(conf, "type=dir", "type=file", 1)
	conf = strings.Replace(conf, "source="+f.source, "source="+p, 1)
	must(t, os.WriteFile(filepath.Join(f.root, "backup.conf"), []byte(conf), 0600))
	must(t, Run(context.Background(), f.root, RunOptions{}, io.Discard))
	id := lastRun(t, f)
	must(t, os.WriteFile(p, []byte("before"), 0600))
	must(t, Restore(context.Background(), f.root, RestoreOptions{ProjectID: "alpha", RunID: id}, io.Discard))
	if read(t, p) != "original\n" {
		t.Fatal("file restore failed")
	}
	roll, _ := filepath.Glob(p + ".before-restore-*")
	if len(roll) != 1 || read(t, roll[0]) != "before" {
		t.Fatal("file rollback missing")
	}
}
func TestDottedLegacyProjectIDCanRestore(t *testing.T) {
	f := setup(t, "", "")
	conf := strings.Replace(read(t, filepath.Join(f.root, "backup.conf")), "project:alpha", "project:app.prod", 1)
	must(t, os.WriteFile(filepath.Join(f.root, "backup.conf"), []byte(conf), 0600))
	id := makeArchive(t, f, []*tar.Header{{Name: "data", Typeflag: tar.TypeReg, Mode: 0600}}, []string{"data"})
	manifest := filepath.Join(runDir(f, id), "manifest.conf")
	must(t, os.WriteFile(manifest, []byte(strings.Replace(read(t, manifest), "project:alpha", "project:app.prod", 1)), 0600))
	must(t, Restore(context.Background(), f.root, RestoreOptions{ProjectID: "app.prod", RunID: id}, io.Discard))
}
func TestRestoreRejectsSymlinkTargetParents(t *testing.T) {
	f := setup(t, "", "")
	id := makeArchive(t, f, []*tar.Header{{Name: "data", Typeflag: tar.TypeReg, Mode: 0600}}, []string{"data"})
	alias := filepath.Join(filepath.Dir(f.source), "alias")
	must(t, os.Symlink(f.source, alias))
	conf := strings.Replace(read(t, filepath.Join(f.root, "backup.conf")), "source="+f.source, "source="+filepath.Join(alias, "child"), 1)
	must(t, os.WriteFile(filepath.Join(f.root, "backup.conf"), []byte(conf), 0600))
	if e := Restore(context.Background(), f.root, RestoreOptions{ProjectID: "alpha", RunID: id}, io.Discard); ExitCode(e) != 9 {
		t.Fatal("symlink parent accepted", e)
	}
	if exists(filepath.Join(f.source, "child")) {
		t.Fatal("wrote through symlink parent")
	}
}

func TestRemoteSnapshotCommandsValidateAndVerify(t *testing.T) {
	f := setup(t, "", "")
	must(t, Run(context.Background(), f.root, RunOptions{}, io.Discard))
	id := lastRun(t, f)
	must(t, Remote(context.Background(), f.root, []string{"verify", "--run", id}, io.Discard))
	if e := Remote(context.Background(), f.root, []string{"purge", "--run", id}, io.Discard); e == nil {
		t.Fatal("purge accepted without --yes")
	}
	if e := Remote(context.Background(), f.root, []string{"purge", "fake:backups/../../other"}, io.Discard); e == nil {
		t.Fatal("traversal purge accepted")
	}
	remoteArchive := filepath.Join(f.remote, "backups", dateFromRun(id), id, "alpha-"+id+".tar.gz")
	must(t, os.WriteFile(remoteArchive, []byte("corrupt"), 0600))
	if e := Remote(context.Background(), f.root, []string{"verify", "--run", id}, io.Discard); ExitCode(e) != 5 {
		t.Fatal("remote corruption was accepted", e)
	}
	must(t, Remote(context.Background(), f.root, []string{"purge", "--run", id, "--yes"}, io.Discard))
	if exists(filepath.Dir(remoteArchive)) {
		t.Fatal("purge did not remove selected remote run")
	}
	if !exists(runDir(f, id)) {
		t.Fatal("remote purge removed local run")
	}
}

func TestBackupRejectsStorageInsideSourceBeforeHooks(t *testing.T) {
	f := setup(t, "backup_pre_hook=touch \"$BACKUP_SOURCE/hook-ran\"", "")
	bad := filepath.Join(f.source, "snapshots")
	conf := strings.Replace(read(t, filepath.Join(f.root, "backup.conf")), "backup_dir="+f.backups, "backup_dir="+bad, 1)
	must(t, os.WriteFile(filepath.Join(f.root, "backup.conf"), []byte(conf), 0600))
	if e := Run(context.Background(), f.root, RunOptions{}, io.Discard); ExitCode(e) != 2 {
		t.Fatal("recursive backup source accepted", e)
	}
	if exists(bad) || exists(filepath.Join(f.source, "hook-ran")) {
		t.Fatal("unsafe backup changed source before rejecting it")
	}
}
func TestHeuristicsRespectProtectAndSensitiveFiles(t *testing.T) {
	f := setup(t, "protect=downloads", "")
	for _, dir := range []string{"downloads", "secrets", "cache"} {
		must(t, os.Mkdir(filepath.Join(f.source, dir), 0700))
		must(t, os.WriteFile(filepath.Join(f.source, dir, "data.tmp"), []byte("data"), 0600))
	}
	must(t, os.WriteFile(filepath.Join(f.source, "secrets", "private.key"), []byte("secret"), 0600))
	conf := read(t, filepath.Join(f.root, "backup.conf"))
	conf = strings.Replace(conf, "heuristic_mode=off", "heuristic_mode=smart\nheuristic_auto_exclude_score=0", 1)
	conf = strings.Replace(conf, "heuristic=false", "heuristic=true", 1)
	must(t, os.WriteFile(filepath.Join(f.root, "backup.conf"), []byte(conf), 0600))
	d, e := load(f.root)
	must(t, e)
	p, ok := d.Project("alpha")
	if !ok {
		t.Fatal("project missing")
	}
	auto := scanHeuristics(context.Background(), d, p, f.root, "20000101-000000", 0, true, &logWriter{out: io.Discard})
	for _, path := range auto {
		if path == "downloads" || path == "secrets" {
			t.Fatal("hard protected candidate excluded", auto)
		}
	}
	state := read(t, filepath.Join(f.root, "state", "heuristics.conf"))
	if !strings.Contains(state, "entry.alpha.downloads.status=PROTECTED") || !strings.Contains(state, "entry.alpha.secrets.status=PROTECTED") {
		t.Fatal("protection metadata missing", state)
	}
}

func TestRestoreRejectsManagerStorageTargets(t *testing.T) {
	f := setup(t, "", "")
	if e := safeTarget(f.root, f.backups, filepath.Join(f.root, "state")); e == nil {
		t.Fatal("restoring over manager state was accepted")
	}
}

func TestRemotePurgeAlwaysRequiresExplicitSnapshotConfirmation(t *testing.T) {
	f := setup(t, "", "")
	id := "20000101-000000"
	remote := filepath.Join(f.remote, "backups", dateFromRun(id), id)
	must(t, os.MkdirAll(remote, 0700))
	if e := Remote(context.Background(), f.root, []string{"purge", "fake:backups/" + dateFromRun(id) + "/" + id}, io.Discard); e == nil {
		t.Fatal("raw purge bypassed --yes confirmation")
	}
	if !exists(remote) {
		t.Fatal("unconfirmed remote snapshot deleted")
	}
}

func TestRestorePreservesArchivePermissionBits(t *testing.T) {
	f := setup(t, "", "")
	id := makeArchive(t, f, []*tar.Header{{Name: "shared", Typeflag: tar.TypeDir, Mode: 02770}, {Name: "shared/executable", Typeflag: tar.TypeReg, Mode: 04750}, {Name: "sticky", Typeflag: tar.TypeDir, Mode: 01777}}, []string{"", "payload", ""})
	must(t, Restore(context.Background(), f.root, RestoreOptions{ProjectID: "alpha", RunID: id}, io.Discard))
	shared, e := os.Stat(filepath.Join(f.source, "shared"))
	must(t, e)
	file, e := os.Stat(filepath.Join(f.source, "shared", "executable"))
	must(t, e)
	sticky, e := os.Stat(filepath.Join(f.source, "sticky"))
	must(t, e)
	if shared.Mode()&os.ModeSetgid == 0 || file.Mode()&os.ModeSetuid == 0 || sticky.Mode()&os.ModeSticky == 0 {
		t.Fatalf("permission bits lost: dir=%v file=%v sticky=%v", shared.Mode(), file.Mode(), sticky.Mode())
	}
}

func TestBackupDoesNotCompleteOrPruneUnrestorableProject(t *testing.T) {
	f := setup(t, "", "local_retention_days=0\nmin_local_success_backups=1")
	old := oldRun(t, f, "20000101-000000", true)
	must(t, os.Symlink("/etc/passwd", filepath.Join(f.source, "external")))
	e := Run(context.Background(), f.root, RunOptions{}, io.Discard)
	if ExitCode(e) != 3 {
		t.Fatal("unrestorable archive accepted as complete", e)
	}
	id := lastRun(t, f)
	if exists(filepath.Join(runDir(f, id), "RUN_COMPLETE")) || exists(filepath.Join(f.root, "state", "last-success.conf")) {
		t.Fatal("unrestorable project authorized success/pruning")
	}
	if !exists(old) {
		t.Fatal("usable history pruned")
	}
}
func TestRestoreCanonicalizesTrailingSlashSource(t *testing.T) {
	f := setup(t, "", "")
	must(t, Run(context.Background(), f.root, RunOptions{}, io.Discard))
	id := lastRun(t, f)
	must(t, os.WriteFile(filepath.Join(f.source, "keep.txt"), []byte("changed"), 0600))
	conf := strings.Replace(read(t, filepath.Join(f.root, "backup.conf")), "source="+f.source, "source="+f.source+"/", 1)
	must(t, os.WriteFile(filepath.Join(f.root, "backup.conf"), []byte(conf), 0600))
	must(t, Restore(context.Background(), f.root, RestoreOptions{ProjectID: "alpha", RunID: id}, io.Discard))
	if read(t, filepath.Join(f.source, "keep.txt")) != "original\n" {
		t.Fatal("restore with trailing source slash failed")
	}
	rolls, _ := filepath.Glob(f.source + ".before-restore-*")
	if len(rolls) != 1 {
		t.Fatal("rollback created in wrong parent", rolls)
	}
}
func TestBackupRejectsSymlinkSourceWithTrailingSlash(t *testing.T) {
	f := setup(t, "", "")
	alias := filepath.Join(filepath.Dir(f.source), "alias")
	must(t, os.Symlink(f.source, alias))
	conf := strings.Replace(read(t, filepath.Join(f.root, "backup.conf")), "source="+f.source, "source="+alias+"/", 1)
	must(t, os.WriteFile(filepath.Join(f.root, "backup.conf"), []byte(conf), 0600))
	if e := Run(context.Background(), f.root, RunOptions{}, io.Discard); ExitCode(e) != 3 {
		t.Fatal("source symlink check bypassed by trailing slash", e)
	}
}

func TestRestoreProtectionUsesPhysicalManagerAndStoragePaths(t *testing.T) {
	f := setup(t, "", "")
	must(t, os.MkdirAll(f.backups, 0700))
	backupAlias := filepath.Join(filepath.Dir(f.backups), "backup-alias")
	rootAlias := filepath.Join(filepath.Dir(f.root), "root-alias")
	must(t, os.Symlink(f.backups, backupAlias))
	must(t, os.Symlink(f.root, rootAlias))
	if e := safeTarget(f.root, backupAlias, filepath.Join(f.backups, "project")); e == nil {
		t.Fatal("physical backup storage protection bypassed through alias")
	}
	if e := safeTarget(rootAlias, f.backups, filepath.Join(f.root, "state")); e == nil {
		t.Fatal("physical manager root protection bypassed through alias")
	}
}

func TestRemoteLatestRestoreFindsSnapshotContainingRequestedProject(t *testing.T) {
	f := setup(t, "", "")
	must(t, Run(context.Background(), f.root, RunOptions{}, io.Discard))
	first := lastRun(t, f)
	conf := read(t, filepath.Join(f.root, "backup.conf")) + "\n[project:beta]\nname=Beta\nenabled=true\ntype=dir\nsource=" + f.source + "\nheuristic=false\n"
	must(t, os.WriteFile(filepath.Join(f.root, "backup.conf"), []byte(conf), 0600))
	must(t, Run(context.Background(), f.root, RunOptions{ProjectID: "beta"}, io.Discard))
	second := lastRun(t, f)
	if first == second {
		t.Fatal("snapshot run ID collision")
	}
	must(t, os.WriteFile(filepath.Join(f.source, "keep.txt"), []byte("changed"), 0600))
	must(t, Restore(context.Background(), f.root, RestoreOptions{ProjectID: "alpha", Remote: true}, io.Discard))
	if read(t, filepath.Join(f.source, "keep.txt")) != "original\n" {
		t.Fatal("did not choose latest matching remote project")
	}
}

func TestBackupRejectsSymlinkSourceParents(t *testing.T) {
	f := setup(t, "", "")
	child := filepath.Join(f.source, "child")
	must(t, os.Mkdir(child, 0700))
	must(t, os.WriteFile(filepath.Join(child, "data"), []byte("data"), 0600))
	alias := filepath.Join(filepath.Dir(f.source), "alias")
	must(t, os.Symlink(f.source, alias))
	conf := strings.Replace(read(t, filepath.Join(f.root, "backup.conf")), "source="+f.source, "source="+filepath.Join(alias, "child"), 1)
	must(t, os.WriteFile(filepath.Join(f.root, "backup.conf"), []byte(conf), 0600))
	if e := Run(context.Background(), f.root, RunOptions{}, io.Discard); ExitCode(e) != 3 {
		t.Fatal("unrestorable symlink source parent accepted", e)
	}
}
func TestEngineRootResolvesManagerAlias(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	alias := filepath.Join(base, "alias")
	must(t, os.Mkdir(root, 0700))
	must(t, os.Symlink(root, alias))
	resolved, e := rootPath(alias)
	must(t, e)
	if resolved != root {
		t.Fatalf("manager alias was not resolved: %s", resolved)
	}
}

func TestBackupNormalizesInternalAbsoluteLinksWithoutCopyingExcludedTargets(t *testing.T) {
	f := setup(t, "exclude=releases", "")
	release := filepath.Join(f.source, "releases", strings.Repeat("player-", 24))
	must(t, os.MkdirAll(release, 0700))
	must(t, os.WriteFile(filepath.Join(release, "excluded.txt"), []byte("excluded release payload"), 0600))
	must(t, os.Mkdir(filepath.Join(f.source, "links"), 0700))
	must(t, os.Symlink(release, filepath.Join(f.source, "current")))
	must(t, os.Symlink(release, filepath.Join(f.source, "links", "current")))
	must(t, Run(context.Background(), f.root, RunOptions{}, io.Discard))
	id := lastRun(t, f)
	archive := filepath.Join(runDir(f, id), "alpha-"+id+".tar.gz")
	var info archiveInfo
	must(t, inspectArchive(archive, true, &info))
	relativeRelease := filepath.ToSlash(filepath.Join("releases", filepath.Base(release)))
	if info.members["current"].Linkname != relativeRelease || info.members["links/current"].Linkname != "../"+relativeRelease {
		t.Fatalf("link targets were not safely normalized: root=%q nested=%q", info.members["current"].Linkname, info.members["links/current"].Linkname)
	}
	for name := range info.members {
		if name == "releases" || strings.HasPrefix(name, "releases/") {
			t.Fatalf("excluded release was copied: %s", name)
		}
	}
	original, e := os.Readlink(filepath.Join(f.source, "current"))
	must(t, e)
	if original != release {
		t.Fatal("backup modified original link", original)
	}
	must(t, Restore(context.Background(), f.root, RestoreOptions{ProjectID: "alpha", RunID: id}, io.Discard))
	restored, e := os.Readlink(filepath.Join(f.source, "current"))
	must(t, e)
	nested, e := os.Readlink(filepath.Join(f.source, "links", "current"))
	must(t, e)
	if restored != relativeRelease || nested != "../"+relativeRelease {
		t.Fatalf("restored link targets: %q %q", restored, nested)
	}
	if _, e := os.Stat(filepath.Join(f.source, "current")); !os.IsNotExist(e) {
		t.Fatal("excluded release unexpectedly restored", e)
	}
	if !exists(filepath.Join(runDir(f, id), "RUN_COMPLETE")) {
		t.Fatal("compatible internal links prevented full success")
	}
}
func TestBackupRejectsAbsoluteInternalLinkResolvingOutsideProject(t *testing.T) {
	f := setup(t, "exclude=escape", "")
	outside := filepath.Join(filepath.Dir(f.source), "outside")
	must(t, os.Mkdir(outside, 0700))
	must(t, os.WriteFile(filepath.Join(outside, "data"), []byte("external"), 0600))
	must(t, os.Symlink(outside, filepath.Join(f.source, "escape")))
	must(t, os.Symlink(filepath.Join(f.source, "escape", "data"), filepath.Join(f.source, "current")))
	if e := Run(context.Background(), f.root, RunOptions{}, io.Discard); ExitCode(e) != 3 {
		t.Fatal("physically external absolute link was accepted", e)
	}
}
func TestBackupRejectsAbsoluteLinkParentTraversal(t *testing.T) {
	f := setup(t, "", "")
	must(t, os.Mkdir(filepath.Join(f.source, "releases"), 0700))
	must(t, os.Symlink(f.source+"/releases/../keep.txt", filepath.Join(f.source, "current")))
	if e := Run(context.Background(), f.root, RunOptions{}, io.Discard); ExitCode(e) != 3 {
		t.Fatal("absolute traversal link was accepted", e)
	}
}

func TestFailurePrunesExpiredPartialButPreservesCompleteSnapshots(t *testing.T) {
	f := setup(t, "", "")
	oldComplete := oldRun(t, f, "20000101-000000", true)
	oldPartial := oldRun(t, f, "20000102-000000", false)
	t.Setenv("FAKE_RCLONE_FREE", "1")
	if err := Run(context.Background(), f.root, RunOptions{}, io.Discard); ExitCode(err) != 6 {
		t.Fatalf("capacity error not reported: %v", err)
	}
	if _, e := os.Stat(oldComplete); e != nil {
		t.Fatalf("complete snapshot should be preserved: %v", e)
	}
	if _, e := os.Stat(oldPartial); !os.IsNotExist(e) {
		t.Fatalf("expired partial snapshot should be pruned, got err=%v", e)
	}
}
