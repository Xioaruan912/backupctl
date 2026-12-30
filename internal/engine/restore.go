package engine

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"backupmanager/internal/config"
)

// Restore validates hashes and every tar member, stages contents, and keeps the original target for rollback.
func Restore(ctx context.Context, root string, opts RestoreOptions, out io.Writer) (result error) {
	root, e := rootPath(root)
	if e != nil {
		return e
	}
	if !projectIDPattern.MatchString(opts.ProjectID) {
		return fail(9, "a valid project ID is required")
	}
	if opts.RunID != "" && !validRun(opts.RunID) {
		return fail(9, "invalid run ID")
	}
	if opts.Date != "" && !validDate(opts.Date) {
		return fail(9, "invalid snapshot date")
	}
	d, e := load(root)
	if e != nil {
		return e
	}
	lk, e := acquire(root, "restore")
	if e != nil {
		return e
	}
	defer lk.close()
	d, e = load(root)
	if e != nil {
		return e
	}
	run, dir, e := selectRestore(ctx, root, d, opts, out)
	if e != nil {
		return e
	}
	if opts.Remote {
		defer os.RemoveAll(dir)
	}
	l, e := newLogger(root, "restore", time.Now().Format("20060102-150405"), out)
	if e != nil {
		return e
	}
	defer l.file.Close()
	manifest, e := readINI(filepath.Join(dir, "manifest.conf"))
	if e != nil {
		return fail(9, "read snapshot manifest: %v", e)
	}
	section := manifest["project:"+opts.ProjectID]
	if section == nil {
		return fail(9, "snapshot does not contain project %s", opts.ProjectID)
	}
	archive := section["archive"]
	if archive == "" || filepath.Base(archive) != archive || strings.ContainsAny(archive, "/\\\x00\r\n") || !strings.HasSuffix(archive, ".tar.gz") {
		return fail(9, "manifest contains an invalid archive name")
	}
	archivePath := filepath.Join(dir, archive)
	if !plainFile(archivePath) {
		return fail(9, "snapshot archive is absent or not a regular file")
	}
	p, configured := d.Project(opts.ProjectID)
	if !configured {
		p = config.Project{ID: opts.ProjectID, Fields: map[string]string{"name": section["name"], "source": section["source"], "type": section["type"]}}
	}
	target := filepath.Clean(p.Get("source"))
	typ := section["type"]
	if typ == "" {
		typ = "dir"
	}
	if typ != "dir" && typ != "file" {
		return fail(9, "invalid project type in manifest")
	}
	if configured && p.Get("type") != "" && p.Get("type") != typ {
		return fail(9, "configured project type differs from the snapshot")
	}
	if e := safeTarget(root, d.Global["backup_dir"], target); e != nil {
		return fail(9, "unsafe restore target: %v", e)
	}
	history := restoreRecord{root: root, run: run, project: opts.ProjectID, source: archivePath, target: target, sha: "VERIFY_FAILED", hooks: "none", status: "REJECTED"}
	defer func() {
		if e := history.write(); e != nil {
			l.log("ERROR", "restore", "cannot write restore history: %v", e)
			if result == nil {
				result = fail(9, "write restore history: %v", e)
			}
		}
	}()
	if e := verifyRestoreHash(dir, archive, section["sha256"], l); e != nil {
		return fail(9, "restore checksum rejected: %v", e)
	}
	var a archiveInfo
	if e := inspectArchive(archivePath, true, &a); e != nil {
		return fail(9, "unsafe or corrupt archive rejected: %v", e)
	}
	history.sha = "OK"
	var fileMember string
	if typ == "file" {
		for _, h := range a.headers {
			if h.Name == "." && h.Typeflag == '5' {
				continue
			}
			if !regularType(h) || strings.Contains(h.Name, "/") || fileMember != "" {
				return fail(9, "file project archive must contain exactly one regular file")
			}
			fileMember = h.Name
		}
		if fileMember == "" {
			return fail(9, "file project archive is empty")
		}
	}
	parent := filepath.Dir(target)
	if e := checkSpace(parent, a.size); e != nil {
		return fail(9, "insufficient restore staging space: %v", e)
	}
	if e := os.MkdirAll(parent, 0700); e != nil {
		return fail(9, "create target parent: %v", e)
	}
	if e := safeParents(target); e != nil {
		return fail(9, "unsafe target parent: %v", e)
	}
	stage, e := os.MkdirTemp(parent, ".backup-manager-restore-*")
	if e != nil {
		return fail(9, "create restore staging: %v", e)
	}
	defer os.RemoveAll(stage)
	if e := extractArchive(ctx, archivePath, stage, &a); e != nil {
		return fail(9, "restore staging failed; target unchanged: %v", e)
	}
	work := filepath.Join(root, "cache", "restore-"+run)
	if e := os.MkdirAll(work, 0700); e != nil {
		return fail(9, "create restore hook work directory: %v", e)
	}
	// Start/finalizer hooks bracket only the target swap, with post attempted even when pre fails or cancellation occurs.
	defer func() {
		if e := hook(context.WithoutCancel(ctx), d, p, run, work, "restore_post", l); e != nil {
			history.hooks = "post_failed"
			if history.status == "SUCCESS" {
				history.status = "OK_WITH_HOOK_WARNING"
			}
			if result == nil {
				result = e
			}
		}
	}()
	if e := hook(ctx, d, p, run, work, "restore_pre", l); e != nil {
		history.hooks = "pre_failed"
		history.status = "ABORTED"
		return e
	}
	history.hooks = "ok"
	if e := ctx.Err(); e != nil {
		history.status = "ABORTED"
		return &operationError{130, e}
	}
	// Verify the parent again after configured hooks, before renaming any user data.
	if e := safeParents(target); e != nil {
		return fail(9, "target parent changed: %v", e)
	}
	if s, e := os.Lstat(target); e == nil {
		if s.Mode()&os.ModeSymlink != 0 {
			return fail(9, "restore target is a symbolic link")
		}
		if typ == "dir" && !s.IsDir() || typ == "file" && !s.Mode().IsRegular() {
			return fail(9, "restore target type differs from project")
		}
		history.rollback = target + ".before-restore-" + time.Now().Format("20060102-150405.000000000")
		if e := os.Rename(target, history.rollback); e != nil {
			history.rollback = ""
			return fail(9, "preserve before-restore target: %v", e)
		}
		l.log("INFO", "restore", "previous target preserved at %s", history.rollback)
	} else if !os.IsNotExist(e) {
		return fail(9, "inspect restore target: %v", e)
	}
	stagedTarget := stage
	if typ == "file" {
		stagedTarget = filepath.Join(stage, fileMember)
	}
	if e := os.Rename(stagedTarget, target); e != nil {
		history.status = "ROLLED_BACK"
		if history.rollback != "" {
			if re := os.Rename(history.rollback, target); re != nil {
				history.status = "ROLLBACK_FAILED"
				return fail(9, "restore swap failed: %v; rollback remains at %s: %v", e, history.rollback, re)
			}
		}
		return fail(9, "restore swap failed; original target preserved: %v", e)
	}
	history.status = "SUCCESS"
	l.log("INFO", "restore", "restored project %s from snapshot %s", opts.ProjectID, run)
	return nil
}
func selectRestore(ctx context.Context, root string, d *config.Document, opts RestoreOptions, out io.Writer) (string, string, error) {
	id := opts.RunID
	date := opts.Date
	if id == "" {
		if opts.Remote {
			runs, e := remoteSnapshots(ctx, d)
			if e != nil {
				return "", "", fail(9, "list remote snapshots: %v", e)
			}
			for _, r := range runs {
				if date != "" && date != r.date {
					continue
				}
				// Read only the small manifest while selecting, before downloading an archive.
				b, e := capture(ctx, "rclone", "cat", r.path+"/manifest.conf")
				if e != nil {
					if ctx.Err() != nil {
						return "", "", fail(9, "remote snapshot selection cancelled: %v", ctx.Err())
					}
					continue
				}
				m, e := parseINI(b)
				if e == nil && m["project:"+opts.ProjectID]["archive"] != "" {
					id = r.id
					date = r.date
					break
				}
			}
		} else {
			runs, e := localSnapshots(d.Global["backup_dir"])
			if e != nil {
				return "", "", fail(9, "list local snapshots: %v", e)
			}
			for _, r := range runs {
				if date != "" && date != r.date {
					continue
				}
				m, e := readINI(filepath.Join(r.path, "manifest.conf"))
				if e == nil && m["project:"+opts.ProjectID]["archive"] != "" {
					id = r.id
					date = r.date
					break
				}
			}
		}
		if id == "" {
			return "", "", fail(9, "no matching snapshot found")
		}
	}
	if date == "" {
		date = dateFromRun(id)
	}
	if !opts.Remote {
		dir := filepath.Join(d.Global["backup_dir"], date, id)
		if e := safeParents(filepath.Join(dir, "manifest.conf")); e != nil {
			return "", "", fail(9, "unsafe snapshot path: %v", e)
		}
		if !plainFile(filepath.Join(dir, "manifest.conf")) {
			return "", "", fail(9, "snapshot manifest does not exist")
		}
		return id, dir, nil
	}
	cache := filepath.Join(root, "cache")
	if e := os.MkdirAll(cache, 0700); e != nil {
		return "", "", fail(9, "create restore cache: %v", e)
	}
	dir, e := os.MkdirTemp(cache, "remote-restore-"+id+"-")
	if e != nil {
		return "", "", e
	}
	if e := command(ctx, out, nil, "rclone", "copy", remotePath(d, date, id), dir, "--retries", "2", "--log-level", "ERROR"); e != nil {
		os.RemoveAll(dir)
		return "", "", fail(9, "download remote snapshot: %v", e)
	}
	if !plainFile(filepath.Join(dir, "manifest.conf")) {
		os.RemoveAll(dir)
		return "", "", fail(9, "remote snapshot has no regular manifest")
	}
	return id, dir, nil
}
func verifyRestoreHash(dir, name, expected string, l *logWriter) error {
	fromList := ""
	if plainFile(filepath.Join(dir, "manifest.sha256")) {
		b, e := os.ReadFile(filepath.Join(dir, "manifest.sha256"))
		if e != nil {
			return e
		}
		for _, line := range strings.Split(string(b), "\n") {
			if len(line) < 66 {
				continue
			}
			sum := line[:64]
			file := strings.TrimSpace(line[64:])
			file = strings.TrimPrefix(file, "*")
			if file == name {
				fromList = sum
			}
		}
		// Old Bash rewrote manifests after uploading; report manifest drift while requiring the target archive hash.
		for _, line := range strings.Split(string(b), "\n") {
			if len(line) < 66 {
				continue
			}
			file := strings.TrimSpace(line[64:])
			if file == "manifest.conf" {
				actual, e := hashFile(filepath.Join(dir, file))
				if e == nil && !strings.EqualFold(actual, line[:64]) {
					l.log("WARN", "restore", "manifest checksum differs; validating exact project archive checksum")
				}
			}
		}
	}
	if expected == "" {
		expected = fromList
	}
	if len(expected) != 64 {
		return fmt.Errorf("snapshot has no valid SHA256 for target archive")
	}
	if _, e := hex.DecodeString(expected); e != nil {
		return fmt.Errorf("invalid SHA256")
	}
	if fromList != "" && !strings.EqualFold(expected, fromList) {
		return fmt.Errorf("archive checksum declarations disagree")
	}
	actual, e := hashFile(filepath.Join(dir, name))
	if e != nil {
		return e
	}
	if !strings.EqualFold(expected, actual) {
		return fmt.Errorf("archive SHA256 mismatch")
	}
	l.log("INFO", "restore", "archive SHA256 verified")
	return nil
}
func within(p, base string) bool {
	p = filepath.Clean(p)
	base = filepath.Clean(base)
	return p == base || strings.HasPrefix(p, base+string(filepath.Separator))
}
func safeTarget(root, backups, target string) error {
	if !filepath.IsAbs(target) || filepath.Clean(target) == "/" {
		return fmt.Errorf("target must be a non-root absolute path")
	}
	target = filepath.Clean(target)
	switch target {
	case "/root", "/etc", "/var", "/usr", "/home", "/tmp", "/opt", "/bin", "/sbin", "/boot", "/dev", "/proc", "/sys", "/run":
		return fmt.Errorf("target is a protected system directory")
	}
	if within(root, target) || within(target, root) || within(backups, target) || within(target, backups) {
		return fmt.Errorf("target overlaps backup storage or manager root")
	}
	realTarget, e := resolvedFuturePath(target)
	if e != nil {
		return e
	}
	realRoot, e := resolvedFuturePath(root)
	if e != nil {
		return e
	}
	realBackups, e := resolvedFuturePath(backups)
	if e != nil {
		return e
	}
	if within(realRoot, realTarget) || within(realTarget, realRoot) || within(realBackups, realTarget) || within(realTarget, realBackups) {
		return fmt.Errorf("target physically overlaps backup storage or manager root")
	}
	return safeParents(target)
}
func safeParents(target string) error {
	for p := filepath.Dir(target); ; p = filepath.Dir(p) {
		info, e := os.Lstat(p)
		if e == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("symbolic link parent %s", p)
			}
			if !info.IsDir() {
				return fmt.Errorf("non-directory parent %s", p)
			}
		} else if !os.IsNotExist(e) {
			return e
		}
		if p == "/" || p == "." {
			break
		}
	}
	return nil
}
func checkSpace(path string, required int64) error {
	for !exists(path) && path != "/" {
		path = filepath.Dir(path)
	}
	var s syscall.Statfs_t
	if e := syscall.Statfs(path, &s); e != nil {
		return e
	}
	available := s.Bavail * uint64(s.Bsize)
	if required >= 0 && uint64(required) > available {
		return fmt.Errorf("need %d bytes, available %d", required, available)
	}
	return nil
}

type restoreRecord struct{ root, run, project, source, target, rollback, sha, hooks, status string }

func (h restoreRecord) write() error {
	s := fmt.Sprintf("time=%s\nrun_id=%s\nproject_id=%s\nsource=%s\ntarget=%s\nrollback_path=%s\nsha256_status=%s\nhook_status=%s\nfinal_status=%s\n", time.Now().Format(time.RFC3339), h.run, h.project, scalar(h.source), scalar(h.target), scalar(h.rollback), h.sha, h.hooks, h.status)
	name := "restore-" + time.Now().Format("20060102-150405.000000000") + ".conf"
	return atomicWrite(filepath.Join(h.root, "restore-history", name), []byte(s))
}

// RestoreRollback swaps the latest successful restore back to its preserved original target.
// The restored data is retained in a .rolledback-* sibling for inspection.
func RestoreRollback(ctx context.Context, root string, out io.Writer) (result error) {
	root, e := rootPath(root)
	if e != nil {
		return e
	}
	d, e := load(root)
	if e != nil {
		return e
	}
	lk, e := acquire(root, "restore-rollback")
	if e != nil {
		return e
	}
	defer lk.close()
	files, e := os.ReadDir(filepath.Join(root, "restore-history"))
	if e != nil {
		return fail(9, "read restore history: %v", e)
	}
	var record map[string]string
	for i := len(files) - 1; i >= 0; i-- {
		f := files[i]
		if !f.Type().IsRegular() || !strings.HasPrefix(f.Name(), "restore-") || !strings.HasSuffix(f.Name(), ".conf") {
			continue
		}
		m, e := readINI(filepath.Join(root, "restore-history", f.Name()))
		if e != nil {
			continue
		}
		h := m[""]
		if (h["final_status"] == "SUCCESS" || h["final_status"] == "OK_WITH_HOOK_WARNING") && h["rollback_path"] != "" && exists(h["rollback_path"]) {
			record = h
			break
		}
	}
	if record == nil {
		return fail(9, "no preserved successful restore is available for rollback")
	}
	target, rollback := record["target"], record["rollback_path"]
	if e := safeTarget(root, d.Global["backup_dir"], target); e != nil {
		return fail(9, "unsafe rollback target: %v", e)
	}
	if !strings.HasPrefix(rollback, target+".before-restore-") || filepath.Dir(rollback) != filepath.Dir(target) {
		return fail(9, "history contains an invalid rollback path")
	}
	if e := safeParents(rollback); e != nil {
		return fail(9, "unsafe rollback parent: %v", e)
	}
	s, e := os.Lstat(rollback)
	if e != nil || s.Mode()&os.ModeSymlink != 0 {
		return fail(9, "rollback source is missing or is a symbolic link")
	}
	id := record["run_id"]
	l, e := newLogger(root, "restore", time.Now().Format("20060102-150405"), out)
	if e != nil {
		return e
	}
	defer l.file.Close()
	h := restoreRecord{root: root, run: id, project: record["project_id"], source: rollback, target: target, sha: "PRESERVED_ORIGINAL", hooks: "none", status: "ABORTED"}
	defer func() {
		if e := h.write(); e != nil && result == nil {
			result = fail(9, "write rollback history: %v", e)
		}
	}()
	p, ok := d.Project(h.project)
	if !ok {
		p = config.Project{ID: h.project, Fields: map[string]string{"source": target, "name": h.project}}
	} else {
		fields := map[string]string{}
		for k, v := range p.Fields {
			fields[k] = v
		}
		fields["source"] = target
		p.Fields = fields
	}
	work := filepath.Join(root, "cache", "rollback-"+id)
	if e := os.MkdirAll(work, 0700); e != nil {
		return fail(9, "create rollback hook directory: %v", e)
	}
	defer func() {
		if e := hook(context.WithoutCancel(ctx), d, p, id, work, "restore_post", l); e != nil {
			h.hooks = "post_failed"
			if result == nil {
				result = e
			}
		}
	}()
	if e := hook(ctx, d, p, id, work, "restore_pre", l); e != nil {
		h.hooks = "pre_failed"
		return e
	}
	h.hooks = "ok"
	if e := ctx.Err(); e != nil {
		return &operationError{130, e}
	}
	if e := safeParents(target); e != nil {
		return fail(9, "rollback parent changed: %v", e)
	}
	saved := ""
	if info, e := os.Lstat(target); e == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fail(9, "rollback target is a symbolic link")
		}
		saved = target + ".rolledback-" + time.Now().Format("20060102-150405.000000000")
		if e := os.Rename(target, saved); e != nil {
			return fail(9, "preserve restored contents: %v", e)
		}
	} else if !os.IsNotExist(e) {
		return fail(9, "inspect rollback target: %v", e)
	}
	if e := os.Rename(rollback, target); e != nil {
		if saved != "" {
			if re := os.Rename(saved, target); re != nil {
				return fail(9, "rollback failed: %v; restored contents remain at %s: %v", e, saved, re)
			}
		}
		return fail(9, "rollback failed: %v", e)
	}
	h.rollback = saved
	h.status = "ROLLED_BACK"
	l.log("INFO", "restore", "rollback completed; restored contents preserved at %s", saved)
	return nil
}
