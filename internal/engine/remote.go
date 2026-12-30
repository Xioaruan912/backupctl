package engine

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"backupmanager/internal/config"
)

func remotePath(d *config.Document, date, id string) string {
	return strings.TrimRight(d.Global["onedrive_remote"], "/") + "/" + date + "/" + id
}
func remoteFree(ctx context.Context, d *config.Document, l *logWriter) (int64, bool) {
	remote := d.Global["onedrive_remote"]
	b, e := capture(ctx, "rclone", "about", remote, "--json")
	if e != nil {
		prefix, _, ok := strings.Cut(remote, ":")
		if ok {
			b, e = capture(ctx, "rclone", "about", prefix+":", "--json")
		}
	}
	var a struct{ Free, Total, Used *int64 }
	if e != nil || json.Unmarshal(b, &a) != nil {
		l.log("WARN", "capacity", "remote quota is unavailable; upload will be attempted without deleting history")
		return 0, false
	}
	var free int64
	if a.Free != nil {
		free = *a.Free
	} else if a.Total != nil && a.Used != nil {
		free = *a.Total - *a.Used
	} else {
		l.log("WARN", "capacity", "remote did not report free space")
		return 0, false
	}
	if free < 0 {
		return 0, false
	}
	reserve, _ := strconv.ParseFloat(d.Global["onedrive_reserved_space_gb"], 64)
	free -= int64(reserve * (1 << 30))
	if free < 0 {
		free = 0
	}
	l.log("INFO", "capacity", "available after reserve: %d bytes", free)
	return free, true
}

type snapshot struct {
	date, id, path string
	complete       bool
	stamp          time.Time
}

func localSnapshots(base string) ([]snapshot, error) {
	dates, e := os.ReadDir(base)
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var out []snapshot
	for _, date := range dates {
		if !date.IsDir() || !validDate(date.Name()) {
			continue
		}
		dir := filepath.Join(base, date.Name())
		runs, e := os.ReadDir(dir)
		if e != nil {
			return nil, e
		}
		for _, r := range runs {
			if !r.IsDir() || !validRun(r.Name()) {
				continue
			}
			path := filepath.Join(dir, r.Name())
			stamp, _ := time.ParseInLocation("20060102-150405", r.Name(), time.Local)
			out = append(out, snapshot{date.Name(), r.Name(), path, plainFile(filepath.Join(path, "RUN_COMPLETE")) && plainFile(filepath.Join(path, "manifest.conf")), stamp})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id > out[j].id })
	return out, nil
}
func oldEnough(s snapshot, days int) bool {
	return time.Since(s.stamp) > time.Duration(days)*24*time.Hour
}

func pruneExpiredPartialLocal(ctx context.Context, d *config.Document, current string, l *logWriter) error {
	base := d.Global["backup_dir"]
	runs, e := localSnapshots(base)
	if e != nil {
		return e
	}
	days := intValue(d, "partial_retention_days", 2)
	for _, s := range runs {
		if e := ctx.Err(); e != nil {
			return e
		}
		if s.id == current || s.complete || !oldEnough(s, days) {
			continue
		}
		info, e := os.Lstat(s.path)
		if e != nil {
			return e
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("snapshot path changed")
		}
		l.log("INFO", "cleanup", "removing expired incomplete local run %s", s.id)
		if e = os.RemoveAll(s.path); e != nil {
			return e
		}
		_ = os.Remove(filepath.Dir(s.path))
	}
	return nil
}

func pruneLocal(ctx context.Context, d *config.Document, current string, l *logWriter) error {
	base := d.Global["backup_dir"]
	runs, e := localSnapshots(base)
	if e != nil {
		return e
	}
	min := intValue(d, "min_local_success_backups", 2)
	kept := 0
	for _, s := range runs {
		if e := ctx.Err(); e != nil {
			return e
		}
		if s.id == current {
			if s.complete {
				kept++
			}
			continue
		}
		if s.complete {
			kept++
			if kept <= min || !oldEnough(s, intValue(d, "local_retention_days", 7)) {
				continue
			}
		} else if !oldEnough(s, intValue(d, "partial_retention_days", 2)) {
			continue
		}
		// Never follow symlinks when traversing or deleting snapshot directories.
		info, e := os.Lstat(s.path)
		if e != nil {
			return e
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("snapshot path changed")
		}
		l.log("INFO", "cleanup", "removing expired local run %s", s.id)
		if e = os.RemoveAll(s.path); e != nil {
			return e
		}
		_ = os.Remove(filepath.Dir(s.path))
	}
	if d.Global["cleanup_legacy"] == "true" {
		dates, e := os.ReadDir(base)
		if e != nil {
			return e
		}
		for _, date := range dates {
			if !date.IsDir() || !validDate(date.Name()) {
				continue
			}
			stamp, _ := time.Parse("2006-01-02", date.Name())
			if time.Since(stamp) <= time.Duration(intValue(d, "local_retention_days", 7))*24*time.Hour {
				continue
			}
			dir := filepath.Join(base, date.Name())
			files, e := os.ReadDir(dir)
			if e != nil {
				return e
			}
			for _, f := range files {
				if !f.Type().IsRegular() || !(strings.HasSuffix(f.Name(), ".tar.gz") || strings.HasSuffix(f.Name(), ".sh")) {
					continue
				}
				l.log("INFO", "cleanup", "removing explicitly enabled expired legacy file %s", f.Name())
				if e := os.Remove(filepath.Join(dir, f.Name())); e != nil {
					return e
				}
			}
			_ = os.Remove(dir)
		}
	}
	return nil
}
func remoteList(ctx context.Context, path, kind string) ([]string, error) {
	args := []string{"lsf", path, "--max-depth", "1"}
	if kind != "" {
		args = append(args, kind)
	}
	b, e := capture(ctx, "rclone", args...)
	if e != nil {
		return nil, e
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		name := strings.TrimSuffix(strings.TrimSpace(line), "/")
		if name != "" {
			out = append(out, name)
		}
	}
	return out, nil
}
func remoteSnapshots(ctx context.Context, d *config.Document) ([]snapshot, error) {
	base := strings.TrimRight(d.Global["onedrive_remote"], "/")
	dates, e := remoteList(ctx, base, "--dirs-only")
	if e != nil {
		return nil, e
	}
	var out []snapshot
	for _, date := range dates {
		if !validDate(date) {
			continue
		}
		runs, e := remoteList(ctx, base+"/"+date, "--dirs-only")
		if e != nil {
			return nil, e
		}
		for _, id := range runs {
			if !validRun(id) {
				continue
			}
			path := base + "/" + date + "/" + id
			files, e := remoteList(ctx, path, "--files-only")
			if e != nil {
				return nil, e
			}
			marker, manifest := false, false
			for _, f := range files {
				if f == "RUN_COMPLETE" {
					marker = true
				}
				if f == "manifest.conf" {
					manifest = true
				}
			}
			stamp, _ := time.ParseInLocation("20060102-150405", id, time.Local)
			out = append(out, snapshot{date, id, path, marker && manifest, stamp})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id > out[j].id })
	return out, nil
}
func pruneRemote(ctx context.Context, d *config.Document, current string, l *logWriter) error {
	// Gather every candidate before deleting: an incomplete listing must never weaken minimum protection.
	runs, e := remoteSnapshots(ctx, d)
	if e != nil {
		return e
	}
	min := intValue(d, "min_remote_success_backups", 2)
	kept := 0
	for _, s := range runs {
		if s.id == current {
			if s.complete {
				kept++
			}
			continue
		}
		if s.complete {
			kept++
			if kept <= min || !oldEnough(s, intValue(d, "remote_retention_days", 4)) {
				continue
			}
		} else if !oldEnough(s, intValue(d, "partial_retention_days", 2)) {
			continue
		}
		l.log("INFO", "cleanup", "removing expired remote run %s", s.id)
		if e := command(ctx, l, nil, "rclone", "purge", s.path, "--log-level", "ERROR"); e != nil {
			return e
		}
		remaining, e := remoteList(ctx, strings.TrimSuffix(s.path, "/"+s.id), "")
		if e != nil {
			return e
		}
		if len(remaining) == 0 {
			_ = command(ctx, l, nil, "rclone", "rmdir", strings.TrimSuffix(s.path, "/"+s.id), "--log-level", "ERROR")
		}
	}
	if d.Global["cleanup_legacy"] == "true" {
		base := strings.TrimRight(d.Global["onedrive_remote"], "/")
		dates, e := remoteList(ctx, base, "--dirs-only")
		if e != nil {
			return e
		}
		for _, date := range dates {
			if !validDate(date) {
				continue
			}
			stamp, _ := time.Parse("2006-01-02", date)
			if time.Since(stamp) <= time.Duration(intValue(d, "remote_retention_days", 4))*24*time.Hour {
				continue
			}
			files, e := remoteList(ctx, base+"/"+date, "--files-only")
			if e != nil {
				return e
			}
			for _, f := range files {
				if strings.ContainsAny(f, "/\\") || !(strings.HasSuffix(f, ".tar.gz") || strings.HasSuffix(f, ".sh")) {
					continue
				}
				l.log("INFO", "cleanup", "deleting explicitly enabled expired legacy remote file %s/%s", date, f)
				if e := command(ctx, l, nil, "rclone", "deletefile", base+"/"+date+"/"+f, "--log-level", "ERROR"); e != nil {
					return e
				}
			}
		}
	}
	return nil
}
func pruneLogs(d *config.Document, root string, l *logWriter) error {
	dir := filepath.Join(root, "logs")
	files, e := os.ReadDir(dir)
	if e != nil {
		return e
	}
	cutoff := time.Now().Add(-time.Duration(intValue(d, "log_retention_days", 30)) * 24 * time.Hour)
	for _, f := range files {
		if !f.Type().IsRegular() || !strings.HasSuffix(f.Name(), ".log") {
			continue
		}
		info, e := f.Info()
		if e != nil {
			return e
		}
		if info.ModTime().Before(cutoff) {
			if e := os.Remove(filepath.Join(dir, f.Name())); e != nil {
				return e
			}
		}
	}
	return nil
}

// Remote implements status/list and validated snapshot verify/purge commands.
// A destructive purge requires a valid run ID and an explicit --yes flag.
func Remote(ctx context.Context, root string, args []string, out io.Writer) error {
	if len(args) == 0 {
		return fail(2, "remote operation required")
	}
	d, e := load(root)
	if e != nil {
		return e
	}
	if args[0] == "status" {
		return command(ctx, out, nil, "rclone", "about", d.Global["onedrive_remote"], "--json")
	}
	if args[0] == "list" {
		return command(ctx, out, nil, "rclone", "lsf", d.Global["onedrive_remote"], "--dirs-only", "--recursive")
	}
	if args[0] == "verify" || (args[0] == "purge" && len(args) > 1 && strings.HasPrefix(args[1], "--")) {
		flags := flag.NewFlagSet("remote "+args[0], flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		date := flags.String("date", "", "")
		run := flags.String("run", "", "")
		yes := flags.Bool("yes", false, "")
		if e := flags.Parse(args[1:]); e != nil || flags.NArg() != 0 {
			return fail(2, "invalid remote snapshot options")
		}
		if !validRun(*run) || (*date != "" && !validDate(*date)) {
			return fail(2, "remote snapshot operation requires a valid --run ID and optional --date")
		}
		if *date == "" {
			*date = dateFromRun(*run)
		}
		remote := remotePath(d, *date, *run)
		if args[0] == "verify" {
			local := filepath.Join(d.Global["backup_dir"], *date, *run)
			if !plainFile(filepath.Join(local, "manifest.conf")) {
				return fail(5, "local snapshot is required to verify this remote run")
			}
			if e := command(ctx, out, nil, "rclone", "check", local, remote, "--one-way", "--download"); e != nil {
				return fail(5, "remote snapshot verification failed: %v", e)
			}
			return nil
		}
		if !*yes {
			return fail(2, "remote purge requires --yes")
		}
		lk, e := acquire(root, "remote-purge")
		if e != nil {
			return e
		}
		defer lk.close()
		return command(ctx, out, nil, "rclone", "purge", remote, "--log-level", "ERROR")
	}
	switch args[0] {
	case "lsf", "lsjson", "about", "check", "version":
		return command(ctx, out, nil, "rclone", args...)
	case "purge", "deletefile", "rmdir":
		return fail(2, "remote deletion requires purge --run ID --yes snapshot options")
	default:
		return fail(2, "unsupported remote operation")
	}
}
