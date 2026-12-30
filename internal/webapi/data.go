package webapi

import (
	"backupmanager/internal/config"
	"backupmanager/internal/presentation"
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type Map = map[string]any

var runPattern = regexp.MustCompile(`^\d{8}-\d{6}$`)
var datePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
var logPattern = regexp.MustCompile(`^backup-\d{8}-\d{6}\.log$`)
var logLinePattern = regexp.MustCompile(`^(\S+)\s+\[?(INFO|OK|WARN|ERROR|DEBUG)\]?\s+\[([^\]]+)\]\s*(.*)$`)

func metadata(data []byte) map[string]map[string]string {
	result := map[string]map[string]string{"_": {}}
	section := "_"
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		s := strings.TrimSpace(scanner.Text())
		if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, ";") {
			continue
		}
		if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
			section = strings.Trim(s, "[]")
			result[section] = map[string]string{}
			continue
		}
		if i := strings.Index(s, "="); i > 0 {
			result[section][strings.TrimSpace(s[:i])] = strings.TrimSpace(s[i+1:])
		}
	}
	return result
}
func readMetadata(path string) map[string]map[string]string {
	data, _ := os.ReadFile(path)
	return metadata(data)
}
func num(s string) int64                { v, _ := strconv.ParseInt(s, 10, 64); return v }
func entries(path string) []os.DirEntry { v, _ := os.ReadDir(path); return v }
func safeRegular(path string) bool      { s, e := os.Lstat(path); return e == nil && s.Mode().IsRegular() }
func SnapshotList(store string) []Map {
	result := []Map{}
	for _, date := range entries(store) {
		if !date.IsDir() || !datePattern.MatchString(date.Name()) {
			continue
		}
		for _, run := range entries(filepath.Join(store, date.Name())) {
			if !run.IsDir() || !runPattern.MatchString(run.Name()) {
				continue
			}
			path := filepath.Join(store, date.Name(), run.Name(), "manifest.conf")
			if !safeRegular(path) {
				continue
			}
			sections := readMetadata(path)
			m := sections["manifest"]
			if m["run_id"] != run.Name() {
				continue
			}
			projects := []Map{}
			var size int64
			keys := []string{}
			for key := range sections {
				if strings.HasPrefix(key, "project:") {
					keys = append(keys, key)
				}
			}
			sort.Strings(keys)
			for _, key := range keys {
				p := sections[key]
				amount := num(p["archive_size"])
				size += amount
				projects = append(projects, Map{"id": strings.TrimPrefix(key, "project:"), "name": p["name"], "source": p["source"], "status": p["status"], "sizeBytes": amount, "archive": p["archive"], "sha256": p["sha256"], "error": p["error"]})
			}
			start, _ := time.Parse(time.RFC3339, m["start"])
			end, _ := time.Parse(time.RFC3339, m["end"])
			duration := int64(0)
			if !start.IsZero() && !end.IsZero() && end.After(start) {
				duration = int64(end.Sub(start).Seconds())
			}
			result = append(result, Map{"id": run.Name(), "date": date.Name(), "start": m["start"], "end": m["end"], "status": m["status"], "mode": m["mode"], "durationSeconds": duration, "sizeBytes": size, "projects": projects, "hasChecksum": safeRegular(filepath.Join(filepath.Dir(path), "manifest.sha256"))})
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i]["id"].(string) > result[j]["id"].(string) })
	return result
}
func ReadLogs(root, selected string, limit int) (Map, error) {
	files := []string{}
	for _, entry := range entries(filepath.Join(root, "logs")) {
		if entry.Type().IsRegular() && logPattern.MatchString(entry.Name()) {
			files = append(files, entry.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(files)))
	file := selected
	if file == "" && len(files) > 0 {
		file = files[0]
	}
	if file == "" {
		return Map{"files": files, "file": "", "entries": []Map{}}, nil
	}
	found := false
	for _, f := range files {
		if f == file {
			found = true
		}
	}
	if !found {
		return nil, fmt.Errorf("日志不存在")
	}
	handle, err := os.Open(filepath.Join(root, "logs", file))
	if err != nil {
		return nil, err
	}
	defer handle.Close()
	info, _ := handle.Stat()
	if info.Size() > 256*1024 {
		handle.Seek(info.Size()-256*1024, io.SeekStart)
	}
	data, _ := io.ReadAll(io.LimitReader(handle, 256*1024))
	if info.Size() > 256*1024 {
		if first := strings.IndexByte(string(data), '\n'); first >= 0 {
			data = data[first+1:]
		}
	}
	events := presentation.ParseOutput(string(data), projectNames(root))
	start := 0
	if len(events) > limit {
		start = len(events) - limit
	}
	result := []Map{}
	for i, event := range events[start:] {
		entry := Map{"id": fmt.Sprintf("%s-%d", file, start+i), "time": event.Time, "level": event.Level, "project": event.Project, "projectName": event.ProjectName, "message": event.Message, "summary": event.Summary, "detail": event.Detail, "phase": event.Phase, "kind": event.Kind, "raw": event.Raw}
		result = append(result, entry)
	}
	return Map{"files": files, "file": file, "entries": result, "raw": string(data)}, nil
}
func ReadOverview(root string) (Map, error) {
	doc, err := config.Load(root)
	if err != nil {
		return nil, err
	}
	snapshots := SnapshotList(doc.Global["backup_dir"])
	state := readMetadata(filepath.Join(root, "state", "last-run.conf"))["_"]
	success := readMetadata(filepath.Join(root, "state", "last-success.conf"))["_"]
	logs, err := ReadLogs(root, "", 180)
	if err != nil {
		return nil, err
	}
	projects := []Map{}
	enabled := 0
	for _, p := range doc.Projects {
		if p.Enabled() {
			enabled++
		}
		var latest any
		for _, s := range snapshots {
			found := false
			for _, archive := range s["projects"].([]Map) {
				if archive["id"] == p.ID {
					v := Map{}
					for k, x := range archive {
						v[k] = x
					}
					v["runId"] = s["id"]
					v["time"] = s["start"]
					latest = v
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		exclude := p.Exclude
		if exclude == nil {
			exclude = []string{}
		}
		protect := p.Protect
		if protect == nil {
			protect = []string{}
		}
		projects = append(projects, Map{"id": p.ID, "name": p.Get("name"), "source": p.Get("source"), "type": p.Get("type"), "enabled": p.Enabled(), "heuristic": p.Get("heuristic") != "false", "excludes": exclude, "protects": protect, "latest": latest})
	}
	var total int64
	successful := 0
	for _, s := range snapshots {
		total += s["sizeBytes"].(int64)
		if s["status"] == "SUCCESS" {
			successful++
		}
	}
	var disk any
	var fs syscall.Statfs_t
	if syscall.Statfs(doc.Global["backup_dir"], &fs) == nil {
		disk = Map{"totalBytes": uint64(fs.Bsize) * fs.Blocks, "freeBytes": uint64(fs.Bsize) * fs.Bavail, "usedBytes": uint64(fs.Bsize) * (fs.Blocks - fs.Bfree)}
	}
	host, _ := os.Hostname()
	remoteSuccess := state["status"] == "SUCCESS" && num(state["remote_upload_bytes"]) > 0
	return Map{"host": host, "version": "3.0.0-go", "generatedAt": time.Now().UTC().Format(time.RFC3339), "revision": doc.Revision, "projects": projects, "snapshots": snapshots, "logs": logs, "schedule": scheduleOverview(root),
		"lastRun":     Map{"id": state["run_id"], "start": state["start"], "end": state["end"], "status": defaultString(state["status"], "UNKNOWN"), "durationSeconds": num(state["duration_seconds"]), "warnings": num(state["warnings"]), "sizeBytes": num(state["local_size_bytes"]), "successProjects": strings.Fields(state["success_projects"]), "failedProjects": strings.Fields(state["failed_projects"])},
		"lastSuccess": Map{"id": success["run_id"], "time": success["time"]}, "stats": Map{"totalBytes": total, "snapshotCount": len(snapshots), "enabledProjects": enabled, "successfulSnapshots": successful},
		"settings": Map{"backupDir": doc.Global["backup_dir"], "remotePath": doc.Global["onedrive_remote"], "localRetentionDays": num(doc.Global["local_retention_days"]), "remoteRetentionDays": num(doc.Global["remote_retention_days"]), "minLocalSnapshots": num(doc.Global["min_local_success_backups"]), "minRemoteSnapshots": num(doc.Global["min_remote_success_backups"]), "heuristicMode": doc.Global["heuristic_mode"], "retryCount": num(doc.Global["retry_count"]), "reservedSpaceGb": parseFloat(doc.Global["onedrive_reserved_space_gb"])},
		"disk":     disk, "remote": Map{"path": doc.Global["onedrive_remote"], "lastUploadedBytes": num(state["remote_upload_bytes"]), "lastRecordedFreeBytes": num(state["remote_capacity"]), "recordedAt": state["end"], "lastSyncSucceeded": remoteSuccess, "capacityLabel": ""}, "lockActive": lockActive(root)}, nil
}
func defaultString(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
func parseFloat(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }
func lockActive(root string) bool {
	path := config.LockPath(root)
	data := readMetadata(path + ".info")["_"]
	pid := num(data["pid"])
	return pid > 0 && syscall.Kill(int(pid), 0) == nil
}
