package engine

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"backupmanager/internal/config"
)

type projectResult struct {
	project                        config.Project
	status, archive, hash, message string
	size                           int64
	auto                           []string
}
type runState struct {
	root, id, date, dir, work, mode, status, cleanup, capacity string
	started                                                    time.Time
	results                                                    []projectResult
	meta, metaHash                                             string
	localSize, remoteSize                                      int64
	code                                                       int
	l                                                          *logWriter
}

// Run creates verified snapshots, uploads and verifies each run, then prunes only after complete success.
func Run(ctx context.Context, root string, opts RunOptions, out io.Writer) (result error) {
	root, e := rootPath(root)
	if e != nil {
		return e
	}
	d, e := load(root)
	if e != nil {
		return e
	}
	var active []config.Project
	if opts.ProjectID != "" {
		p, ok := d.Project(opts.ProjectID)
		if !ok {
			return fail(2, "project %q is not configured", opts.ProjectID)
		}
		active = []config.Project{p}
	} else {
		for _, p := range d.Projects {
			if p.Enabled() {
				active = append(active, p)
			}
		}
	}
	if len(active) == 0 {
		return fail(2, "no enabled projects configured")
	}
	if e := checkBackupLayout(d, active); e != nil {
		return e
	}
	if opts.DryRun {
		l := &logWriter{out: out}
		for _, p := range active {
			if e := sourceCheck(p); e != nil {
				return fail(3, "project %s: %v", p.ID, e)
			}
			l.log("INFO", "dry-run", "project %s: %s (%s), excludes: %s; hooks will run only during a real backup", p.ID, p.Get("source"), p.Get("type"), strings.Join(lines(p.Exclude), ", "))
		}
		l.log("INFO", "dry-run", "would upload to %s; configuration, hooks, snapshots, and state were not changed", d.Global["onedrive_remote"])
		return ctx.Err()
	}
	for _, tool := range []string{"tar", "rclone"} {
		if _, e := exec.LookPath(tool); e != nil {
			return fail(1, "required command %s is unavailable", tool)
		}
	}
	lk, e := acquire(root, "backup")
	if e != nil {
		return e
	}
	defer lk.close()
	// Read again while holding the shared mutation lock to avoid backing up a stale configuration.
	d, e = load(root)
	if e != nil {
		return e
	}
	active = nil
	if opts.ProjectID != "" {
		p, ok := d.Project(opts.ProjectID)
		if !ok {
			return fail(2, "project disappeared from configuration")
		}
		active = []config.Project{p}
	} else {
		for _, p := range d.Projects {
			if p.Enabled() {
				active = append(active, p)
			}
		}
	}
	if len(active) == 0 {
		return fail(2, "no enabled projects configured")
	}
	if e := checkBackupLayout(d, active); e != nil {
		return e
	}
	mode := "manual"
	if opts.Automatic {
		mode = "automatic"
	}
	r := &runState{root: root, mode: mode, started: time.Now(), status: "FAILED", cleanup: "SKIPPED", capacity: "unknown"}
	for i := 0; i < 86400; i++ {
		ts := r.started.Add(time.Duration(i) * time.Second)
		r.id = ts.Format("20060102-150405")
		r.date = ts.Format("2006-01-02")
		r.dir = filepath.Join(d.Global["backup_dir"], r.date, r.id)
		if !exists(r.dir) {
			break
		}
		if i == 86399 {
			return fail(1, "cannot allocate unique run directory")
		}
	}
	r.work = filepath.Join(root, "cache", r.id)
	for _, p := range []string{r.dir, r.work} {
		if e := os.MkdirAll(p, 0700); e != nil {
			return fail(3, "create run directory: %v", e)
		}
	}
	r.l, e = newLogger(root, "backup", r.id, out)
	if e != nil {
		return e
	}
	defer r.l.file.Close()
	defer func() {
		if result != nil && r.code == 0 {
			r.code = ExitCode(result)
			r.status = "FAILED"
		}
		if result != nil && opts.ProjectID == "" && ctx.Err() == nil && r.cleanup != "OK" {
			if pe := pruneExpiredPartialLocal(ctx, d, r.id, r.l); pe != nil {
				r.l.log("WARN", "cleanup", "expired partial local cleanup failed: %v", pe)
			}
		}
		if e := r.writeState(); e != nil {
			r.l.log("ERROR", "state", "could not persist last-run: %v", e)
			if result == nil {
				result = fail(1, "write last-run: %v", e)
			}
		}
		r.l.log("INFO", "run", "finished %s (exit=%d); snapshot: %s", r.status, r.code, r.dir)
	}()
	r.l.log("INFO", "run", "starting backup %s, mode=%s, projects=%d", r.id, mode, len(active))
	free, known := remoteFree(ctx, d, r.l)
	if known {
		r.capacity = fmt.Sprint(free)
	}
	for _, p := range active {
		pr := projectResult{project: p, status: "pending"}
		if e := ctx.Err(); e != nil {
			pr.status = "failed"
			pr.message = "cancelled"
			r.results = append(r.results, pr)
			continue
		}
		if p.Get("heuristic") != "false" && d.Global["heuristic_mode"] != "off" && p.Get("type") != "file" {
			pr.auto = scanHeuristics(ctx, d, p, root, r.id, free, known, r.l)
		}
		backupProject(ctx, d, r, &pr)
		r.results = append(r.results, pr)
	}
	if e := ctx.Err(); e != nil {
		r.status = "INTERRUPTED"
		r.code = 130
		_ = r.writeManifest()
		return &operationError{130, e}
	}
	if e := r.createMetadata(); e != nil {
		r.l.log("WARN", "meta", "metadata snapshot failed: %v", e)
	}
	allOK := true
	for _, p := range r.results {
		if p.status != "ok" {
			allOK = false
		}
	}
	if !allOK {
		r.status = "PARTIAL"
		r.code = 3
		r.cleanup = "SKIPPED_PARTIAL"
	} else if opts.ProjectID != "" {
		r.status = "PROJECT_ONLY"
		r.cleanup = "SKIPPED_PROJECT_ONLY"
	} else {
		r.status = "SUCCESS"
	}
	if e := r.writeManifest(); e != nil {
		return fail(3, "write manifest: %v", e)
	}
	r.localSize = directorySize(r.dir)
	// Capacity failures preserve all history. Capacity reclamation is deliberately never attempted before success.
	if known && r.localSize > free {
		r.status = "CAPACITY_ERROR"
		r.code = 6
		_ = r.writeManifest()
		return fail(6, "remote capacity insufficient: snapshot=%d bytes, available after reserve=%d bytes; local snapshot preserved", r.localSize, free)
	}
	remote := remotePath(d, r.date, r.id)
	if e := retry(ctx, d, r.l, "upload", func() error {
		r.l.log("INFO", "upload", "uploading snapshot to %s", remote)
		return command(ctx, r.l, nil, "rclone", "copy", r.dir, remote, "--retries", "2", "--low-level-retries", "5", "--log-level", "ERROR")
	}); e != nil {
		r.status = "UPLOAD_ERROR"
		r.code = 4
		_ = r.writeManifest()
		return fail(4, "remote upload failed; local snapshot preserved: %v", e)
	}
	r.remoteSize = r.localSize
	// Download verification remains meaningful when a backend lacks a compatible native hash.
	r.l.log("INFO", "upload", "verifying uploaded files")
	if e := command(ctx, r.l, nil, "rclone", "check", r.dir, remote, "--one-way", "--download"); e != nil {
		r.status = "VERIFY_ERROR"
		r.code = 5
		_ = r.writeManifest()
		return fail(5, "remote verification failed; no completion marker or pruning: %v", e)
	}
	marker := "RUN_PARTIAL"
	if allOK && opts.ProjectID == "" {
		marker = "RUN_COMPLETE"
	}
	markerData := []byte(fmt.Sprintf("run_id=%s\nstatus=%s\ntime=%s\nversion=%s\n", r.id, marker, time.Now().Format(time.RFC3339), version))
	markerTemp := filepath.Join(r.work, marker)
	if e := atomicWrite(markerTemp, markerData); e != nil {
		return fail(4, "write completion marker: %v", e)
	}
	if e := retry(ctx, d, r.l, "marker", func() error {
		return command(ctx, r.l, nil, "rclone", "copyto", markerTemp, remote+"/"+marker, "--log-level", "ERROR")
	}); e != nil {
		r.status = "UPLOAD_ERROR"
		r.code = 4
		_ = r.writeManifest()
		return fail(4, "upload completion marker failed: %v", e)
	}
	if e := atomicWrite(filepath.Join(r.dir, marker), markerData); e != nil {
		return fail(4, "persist local completion marker: %v", e)
	}
	if allOK && opts.ProjectID == "" {
		if e := r.writeSuccess(); e != nil {
			return fail(1, "write last-success: %v", e)
		}
		r.cleanup = "OK"
		localErr := pruneLocal(ctx, d, r.id, r.l)
		remoteErr := pruneRemote(ctx, d, r.id, r.l)
		logErr := pruneLogs(d, root, r.l)
		if localErr != nil || remoteErr != nil || logErr != nil {
			r.cleanup = "WARN"
			r.status = "SUCCESS_WITH_WARNINGS"
			r.code = 10
			r.l.log("WARN", "cleanup", "retention incomplete: local=%v remote=%v logs=%v", localErr, remoteErr, logErr)
			return fail(10, "backup succeeded; retention cleanup needs attention")
		}
	}
	if r.code != 0 {
		return fail(r.code, "backup completed with failed projects; valid archives preserved in %s", r.dir)
	}
	return nil
}

func backupProject(ctx context.Context, d *config.Document, r *runState, p *projectResult) {
	p.status = "failed"
	r.l.log("INFO", p.project.ID, "preparing project")
	if e := sourceCheck(p.project); e != nil {
		p.message = e.Error()
		r.l.log("ERROR", p.project.ID, "%v", e)
		return
	}
	// Once starting hooks are attempted, the post hook is a finalizer even if pre fails or ctx is cancelled.
	defer func() {
		if e := hook(context.WithoutCancel(ctx), d, p.project, r.id, r.work, "backup_post", r.l); e != nil {
			p.status = "failed"
			p.message = strings.TrimSpace(p.message + "; post_hook_failed")
		}
	}()
	if e := hook(ctx, d, p.project, r.id, r.work, "backup_pre", r.l); e != nil {
		p.message = "pre_hook_failed"
		return
	}
	if e := retry(ctx, d, r.l, p.project.ID, func() error { return createArchive(ctx, r, p) }); e != nil {
		p.message = e.Error()
		r.l.log("ERROR", p.project.ID, "archive failed: %v", e)
		return
	}
	p.status = "ok"
	r.l.log("INFO", p.project.ID, "archive completed, %d bytes, SHA256=%s", p.size, p.hash)
}

func resolvedFuturePath(p string) (string, error) {
	parent := filepath.Clean(p)
	var missing []string
	for !exists(parent) && parent != "/" {
		missing = append(missing, filepath.Base(parent))
		parent = filepath.Dir(parent)
	}
	resolved, e := filepath.EvalSymlinks(parent)
	if e != nil {
		return "", e
	}
	for i := len(missing) - 1; i >= 0; i-- {
		resolved = filepath.Join(resolved, missing[i])
	}
	return resolved, nil
}

func checkBackupLayout(d *config.Document, projects []config.Project) error {
	storage, e := resolvedFuturePath(d.Global["backup_dir"])
	if e != nil {
		return fail(2, "resolve backup storage: %v", e)
	}
	for _, p := range projects {
		if p.Get("type") == "file" {
			continue
		}
		source, e := resolvedFuturePath(p.Get("source"))
		if e != nil {
			continue // Source availability is recorded as a project backup failure.
		}
		if within(storage, source) {
			return fail(2, "backup storage is inside project %s source; recursive snapshots are unsafe", p.ID)
		}
	}
	return nil
}
func createArchive(ctx context.Context, r *runState, p *projectResult) error {
	r.l.log("INFO", p.project.ID, "creating archive")
	name := p.project.ID + "-" + r.id + ".tar.gz"
	partial := filepath.Join(r.dir, "."+name+".partial")
	defer os.Remove(partial)
	args := []string{"-czf", partial, "--one-file-system"}
	src := filepath.Clean(p.project.Get("source"))
	if p.project.Get("type") == "file" {
		args = append(args, "-C", filepath.Dir(src), "--", filepath.Base(src))
	} else {
		args = append(args, "-C", src)
		for _, ex := range append(lines(p.project.Exclude), p.auto...) {
			args = append(args, "--exclude=./"+ex)
		}
		args = append(args, "--", ".")
	}
	b, e := capture(ctx, "tar", args...)
	if e != nil {
		var ee *exec.ExitError
		if !errors.As(e, &ee) || ee.ExitCode() != 1 {
			return fmt.Errorf("tar: %w; %s", e, scalar(string(b)))
		}
		r.l.log("WARN", p.project.ID, "files changed while tar was reading; checking archive integrity")
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	r.l.log("INFO", p.project.ID, "verifying archive integrity")
	normalized, e := normalizeArchiveLinks(ctx, partial, src)
	if e != nil {
		return fmt.Errorf("archive symlinks: %w", e)
	}
	if normalized > 0 {
		r.l.log("INFO", p.project.ID, "normalized %d internal absolute symlinks for portable restore", normalized)
	}
	if e = inspectArchive(partial, true, nil); e != nil {
		return fmt.Errorf("tar integrity: %w", e)
	}
	hash, e := hashFile(partial)
	if e != nil {
		return e
	}
	if e = os.Chmod(partial, 0600); e != nil {
		return e
	}
	if e = syncFile(partial); e != nil {
		return e
	}
	if e = os.Rename(partial, filepath.Join(r.dir, name)); e != nil {
		return e
	}
	info, e := os.Stat(filepath.Join(r.dir, name))
	if e != nil {
		return e
	}
	p.archive = name
	p.hash = hash
	p.size = info.Size()
	return nil
}
func syncFile(path string) error {
	f, e := os.OpenFile(path, os.O_RDWR, 0)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func (r *runState) createMetadata() error {
	name := "backup-manager-meta-" + r.id + ".tar.gz"
	partial := filepath.Join(r.dir, "."+name+".partial")
	f, e := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer os.Remove(partial)
	z := gzip.NewWriter(f)
	tw := tar.NewWriter(z)
	paths := []string{"backup.conf", "VERSION", "state/heuristics.conf", "state/last-run.conf", "state/last-success.conf"}
	for _, rel := range paths {
		p := filepath.Join(r.root, rel)
		if !plainFile(p) {
			continue
		}
		b, e := os.ReadFile(p)
		if e != nil {
			tw.Close()
			z.Close()
			f.Close()
			return e
		}
		h := &tar.Header{Name: rel, Mode: 0600, Typeflag: tar.TypeReg, Size: int64(len(b)), ModTime: time.Now()}
		if e = tw.WriteHeader(h); e == nil {
			_, e = tw.Write(b)
		}
		if e != nil {
			tw.Close()
			z.Close()
			f.Close()
			return e
		}
	}
	if e = tw.Close(); e == nil {
		e = z.Close()
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	if e = inspectArchive(partial, false, nil); e != nil {
		return e
	}
	r.metaHash, e = hashFile(partial)
	if e != nil {
		return e
	}
	if e = os.Rename(partial, filepath.Join(r.dir, name)); e != nil {
		return e
	}
	r.meta = name
	return nil
}
func (r *runState) writeManifest() error {
	var b strings.Builder
	host, _ := os.Hostname()
	fmt.Fprintf(&b, "[manifest]\nformat_version=2\nmanager_version=%s\nrun_id=%s\nhostname=%s\nstart=%s\nend=%s\nmode=%s\nstatus=%s\nexit_code=%d\nfailed_projects=%s\n\n", version, r.id, scalar(host), r.started.Format(time.RFC3339), time.Now().Format(time.RFC3339), r.mode, r.status, r.code, r.projectList(false))
	for _, p := range r.results {
		typ := p.project.Get("type")
		if typ == "" {
			typ = "dir"
		}
		fmt.Fprintf(&b, "[project:%s]\nproject_id=%s\nname=%s\nsource=%s\ntype=%s\nstatus=%s\narchive=%s\narchive_size=%d\nsha256=%s\nexclude=%s\nauto_exclude=%s\nerror=%s\n\n", p.project.ID, p.project.ID, scalar(p.project.Get("name")), scalar(p.project.Get("source")), typ, p.status, p.archive, p.size, p.hash, strings.Join(lines(p.project.Exclude), " "), strings.Join(p.auto, " "), scalar(p.message))
	}
	if r.meta != "" {
		fmt.Fprintf(&b, "[meta]\narchive=%s\nsha256=%s\n", r.meta, r.metaHash)
	}
	if e := atomicWrite(filepath.Join(r.dir, "manifest.conf"), []byte(b.String())); e != nil {
		return e
	}
	var sums strings.Builder
	for _, p := range r.results {
		if p.archive != "" {
			fmt.Fprintf(&sums, "%s  %s\n", p.hash, p.archive)
		}
	}
	if r.meta != "" {
		fmt.Fprintf(&sums, "%s  %s\n", r.metaHash, r.meta)
	}
	h, e := hashFile(filepath.Join(r.dir, "manifest.conf"))
	if e != nil {
		return e
	}
	fmt.Fprintf(&sums, "%s  manifest.conf\n", h)
	if e = atomicWrite(filepath.Join(r.dir, "manifest.sha256"), []byte(sums.String())); e != nil {
		return e
	}
	summary := fmt.Sprintf("Backup Manager %s\nRun: %s\nMode: %s\nStatus: %s\nSuccessful projects: %s\nFailed projects: %s\n", version, r.id, r.mode, r.status, r.projectList(true), r.projectList(false))
	return atomicWrite(filepath.Join(r.dir, "summary.txt"), []byte(summary))
}
func (r *runState) projectList(ok bool) string {
	var ids []string
	for _, p := range r.results {
		if (p.status == "ok") == ok {
			ids = append(ids, p.project.ID)
		}
	}
	return strings.Join(ids, " ")
}
func (r *runState) writeState() error {
	var auto []string
	for _, p := range r.results {
		for _, a := range p.auto {
			auto = append(auto, p.project.ID+":"+a)
		}
	}
	s := fmt.Sprintf("run_id=%s\nstart=%s\nend=%s\nduration_seconds=%d\nmode=%s\nstatus=%s\nexit_code=%d\nsuccess_projects=%s\nfailed_projects=%s\nwarnings=%d\nlocal_size_bytes=%d\nremote_upload_bytes=%d\nremote_capacity=%s\ncleanup_status=%s\nauto_excluded=%s\n", r.id, r.started.Format(time.RFC3339), time.Now().Format(time.RFC3339), int64(time.Since(r.started).Seconds()), r.mode, r.status, r.code, r.projectList(true), r.projectList(false), r.l.warnings, r.localSize, r.remoteSize, r.capacity, r.cleanup, strings.Join(auto, "|"))
	return atomicWrite(filepath.Join(r.root, "state", "last-run.conf"), []byte(s))
}
func (r *runState) writeSuccess() error {
	s := fmt.Sprintf("run_id=%s\ntime=%s\nsuccess_projects=%s\nlocal_size_bytes=%d\nremote_upload_bytes=%d\n", r.id, time.Now().Format(time.RFC3339), r.projectList(true), r.localSize, r.remoteSize)
	return atomicWrite(filepath.Join(r.root, "state", "last-success.conf"), []byte(s))
}

// Check verifies configuration, source types, required tools, and remote access without invoking hooks.
func Check(ctx context.Context, root string, out io.Writer) error {
	d, e := load(root)
	if e != nil {
		return e
	}
	l := &logWriter{out: out}
	for _, tool := range []string{"tar", "bash", "rclone"} {
		if _, e := exec.LookPath(tool); e != nil {
			return fail(1, "required command %s is unavailable", tool)
		}
		l.log("INFO", "check", "%s is available", tool)
	}
	for _, p := range d.Projects {
		if !p.Enabled() {
			continue
		}
		if e := sourceCheck(p); e != nil {
			return fail(2, "project %s: %v", p.ID, e)
		}
		l.log("INFO", "check", "project %s source is available", p.ID)
	}
	remote := d.Global["onedrive_remote"]
	if e := command(ctx, l, nil, "rclone", "lsf", remote, "--max-depth", "1"); e != nil {
		// A first backup may target a directory that has not been created yet.
		prefix, _, ok := strings.Cut(remote, ":")
		if !ok {
			return fail(4, "remote access check failed: %v", e)
		}
		if e := command(ctx, l, nil, "rclone", "lsf", prefix+":", "--max-depth", "1"); e != nil {
			return fail(4, "remote access check failed: %v", e)
		}
	}
	l.log("INFO", "check", "configuration and remote access verified")
	return nil
}
