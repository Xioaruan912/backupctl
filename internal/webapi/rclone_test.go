package webapi

import (
	"archive/zip"
	"backupmanager/internal/config"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestRcloneInstallChecksDigestBeforeReplacingBinary(t *testing.T) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	file, _ := writer.Create("rclone-version-linux-amd64/rclone")
	file.Write([]byte("binary"))
	writer.Close()
	root := t.TempDir()
	path := filepath.Join(root, "rclone.zip")
	os.WriteFile(path, archive.Bytes(), 0600)
	if err := installRcloneArchive(path, filepath.Join(root, "bin"), "bad"); err == nil {
		t.Fatal("accepted invalid digest")
	}
	sum := sha256.Sum256(archive.Bytes())
	if err := installRcloneArchive(path, filepath.Join(root, "bin"), fmt.Sprintf("%x", sum)); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "bin", "rclone"))
	if err != nil || info.Mode().Perm()&0100 == 0 {
		t.Fatal("not executable")
	}
}

func TestRcloneConfigurationStagesUntilAuthorizationCompletes(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "rclone.conf")
	prior := "[existing]\ntype=onedrive\ntoken=keep-private\n"
	os.WriteFile(path, []byte(prior), 0600)
	t.Setenv("RCLONE_CONFIG", path)
	binary := filepath.Join(root, "fake-rclone")
	os.WriteFile(binary, []byte(`#!/bin/bash
set -eu
stage=""
previous=""
for arg in "$@"; do if [[ "$previous" == --config ]]; then stage="$arg"; fi; previous="$arg"; done
if [[ "$1 $2" == "config create" ]]; then
  printf '\n[%s]\ntype=onedrive\ntoken=authorized-secret\n' "$3" >> "$stage"
  printf '%s\n' '{"State":"token-step","Option":{"Name":"config_token","Default":"private-default","IsPassword":true}}'
elif [[ "$1 $2" == "config update" ]]; then
  printf '%s\n' '{"State":""}'
else exit 1; fi
`), 0700)
	t.Setenv("RCLONE_BINARY", binary)
	service := NewRcloneService(root)
	defer service.Close()
	next, err := service.Begin(context.Background(), "newcloud")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != prior {
		t.Fatal("unfinished auth modified current config")
	}
	if next["default"] != "" {
		t.Fatal("secret sent to browser")
	}
	complete, err := service.Continue(context.Background(), next["sessionId"].(string), "private-answer", "")
	if err != nil {
		t.Fatal(err)
	}
	if complete["complete"] != true {
		t.Fatal("incomplete")
	}
	data, _ = os.ReadFile(path)
	if !strings.Contains(string(data), "[existing]") || !strings.Contains(string(data), "[newcloud]") {
		t.Fatal("lost config")
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatal("unsafe permissions")
	}
}
func TestRcloneConfigResponsesNeverExposeTokens(t *testing.T) {
	response := sanitizeQuestion(map[string]any{"State": "next", "Option": map[string]any{"Name": "config_token", "Default": "secret-token", "IsPassword": true, "Help": "paste token"}})
	if response["default"] != "" {
		t.Fatal("token leaked")
	}
}

func TestStaleAuthorizationWriterCannotCompleteAnotherAccount(t *testing.T) {
	service := NewRcloneService(t.TempDir())
	old := &authorization{ID: "old"}
	service.auth = old
	writer := &authWriter{s: service}
	writer.Write([]byte("---> old-account-token <---"))
	next := &authorization{ID: "new"}
	service.auth = next
	writer.Write([]byte("trailing output"))
	if next.Ready || next.Token != "" {
		t.Fatal("old authorization contaminated new account")
	}
}

func TestRcloneCommitHonorsBackupLock(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "rclone.conf")
	os.WriteFile(path, []byte("[existing]\ntoken=private\n"), 0600)
	t.Setenv("RCLONE_CONFIG", path)
	stage := filepath.Join(root, "staging")
	os.WriteFile(stage, []byte("[new]\ntoken=authorized\n"), 0600)
	lockPath := config.LockPath(root)
	os.MkdirAll(filepath.Dir(lockPath), 0700)
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	service := NewRcloneService(root)
	defer service.Close()
	session := &rcloneSession{ID: "test", Name: "new", Stage: stage, OriginalHash: fileHash(path)}
	service.sessions[session.ID] = session
	if _, err = service.apply(session, []byte(`{"State":""}`)); err == nil {
		t.Fatal("committed cloud config during backup")
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "[existing]") {
		t.Fatal("old config was replaced")
	}
}

func TestUploadVerificationChecksContentAndCleansTestFile(t *testing.T) {
	root := t.TempDir()
	remoteDir := filepath.Join(root, "remote")
	os.Mkdir(remoteDir, 0700)
	t.Setenv("TEST_REMOTE_DIR", remoteDir)
	binary := filepath.Join(root, "rclone")
	os.WriteFile(binary, []byte(`#!/bin/bash
set -eu
case "$1" in
 version) printf 'rclone fake\n';;
 listremotes) printf 'drive:\n';;
 about) printf '{"total":10000,"free":9000}\n';;
 copyto) cp "$2" "$TEST_REMOTE_DIR/$(basename "$3")";;
 cat) cat "$TEST_REMOTE_DIR/$(basename "$2")";;
 deletefile) rm "$TEST_REMOTE_DIR/$(basename "$2")";;
 *) exit 1;;
esac
`), 0700)
	t.Setenv("RCLONE_BINARY", binary)
	result, err := VerifyRemote(context.Background(), root, "drive:backups", true)
	if err != nil {
		t.Fatal(err)
	}
	if result["uploadVerified"] != true {
		t.Fatal("upload not verified")
	}
	files, _ := os.ReadDir(remoteDir)
	if len(files) != 0 {
		t.Fatal("test files left behind")
	}
}
