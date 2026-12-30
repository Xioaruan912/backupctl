// Package config reads backup.conf as inert INI data and updates it atomically.
// Shell expansion is deliberately absent; only the backup engine may run hooks.
package config

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"
)

var (
	ErrConflict = errors.New("配置已被其他操作修改，请刷新后重新保存")
	ErrLocked   = errors.New("备份任务正在运行，请稍后保存配置")
	ErrNotFound = errors.New("项目不存在")
	projectID   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	fieldName   = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	remotePath  = regexp.MustCompile(`^[A-Za-z0-9_-]+:[^\r\n\x00]*$`)
)

var globalDefaults = map[string]string{
	"backup_dir": "/root/backup/backup", "onedrive_remote": "onedrive:backup",
	"local_retention_days": "7", "remote_retention_days": "4", "partial_retention_days": "2",
	"min_local_success_backups": "2", "min_remote_success_backups": "2", "retry_count": "3", "retry_delay": "10",
	"heuristic_mode": "smart", "heuristic_scan_depth": "2", "heuristic_auto_exclude_score": "85",
	"onedrive_reserved_space_gb": "2", "hook_timeout_seconds": "300", "log_retention_days": "30", "cleanup_legacy": "false",
}

// ErrorStatus gives HTTP handlers a stable status without exposing an HTTP dependency.
func ErrorStatus(err error) int {
	switch {
	case errors.Is(err, ErrConflict), errors.Is(err, ErrLocked):
		return 409
	case errors.Is(err, ErrNotFound):
		return 404
	default:
		return 400
	}
}

func revision(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func Parse(data []byte) (*Document, error) {
	if len(data) > 4*1024*1024 || strings.ContainsRune(string(data), 0) {
		return nil, fmt.Errorf("配置过大或包含 NUL 字符")
	}
	d := &Document{Global: make(map[string]string), Raw: string(data), Revision: revision(string(data))}
	scanner := bufio.NewScanner(strings.NewReader(d.Raw))
	scanner.Buffer(make([]byte, 4096), 4*1024*1024)
	section := ""
	projects := make(map[string]bool)
	seenGlobal := false
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if !strings.HasSuffix(line, "]") || strings.Count(line, "[") != 1 || strings.Count(line, "]") != 1 {
				return nil, fmt.Errorf("第 %d 行: 无效段名", lineNumber)
			}
			section = strings.TrimSpace(line[1 : len(line)-1])
			switch {
			case section == "global":
				if seenGlobal {
					return nil, fmt.Errorf("重复 global 段")
				}
				seenGlobal = true
			case strings.HasPrefix(section, "project:"):
				id := strings.TrimPrefix(section, "project:")
				if !projectID.MatchString(id) || projects[id] {
					return nil, fmt.Errorf("第 %d 行: 非法或重复项目 ID %q", lineNumber, id)
				}
				projects[id] = true
				d.Projects = append(d.Projects, Project{ID: id, Fields: make(map[string]string), Exclude: []string{}, Protect: []string{}})
			default:
				return nil, fmt.Errorf("第 %d 行: 未知段名 %q", lineNumber, section)
			}
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if !ok || !fieldName.MatchString(key) || section == "" {
			return nil, fmt.Errorf("第 %d 行: 无效配置字段", lineNumber)
		}
		if section == "global" {
			if _, exists := d.Global[key]; exists {
				return nil, fmt.Errorf("重复全局字段 %q", key)
			}
			d.Global[key] = value
			continue
		}
		p := &d.Projects[len(d.Projects)-1]
		switch key {
		case "exclude":
			p.Exclude = append(p.Exclude, value)
		case "protect":
			p.Protect = append(p.Protect, value)
		default:
			if _, exists := p.Fields[key]; exists {
				return nil, fmt.Errorf("项目 %s: 重复字段 %q", p.ID, key)
			}
			p.Fields[key] = value
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	applyDefaults(d)
	return d, nil
}

func applyDefaults(d *Document) {
	if d.Global == nil {
		d.Global = make(map[string]string)
	}
	for k, v := range globalDefaults {
		if _, ok := d.Global[k]; !ok {
			d.Global[k] = v
		}
	}
	for i := range d.Projects {
		p := &d.Projects[i]
		if p.Fields == nil {
			p.Fields = make(map[string]string)
		}
		for k, v := range map[string]string{"enabled": "true", "heuristic": "true", "type": "dir"} {
			if _, ok := p.Fields[k]; !ok {
				p.Fields[k] = v
			}
		}
	}
}

func Load(root string) (*Document, error) {
	data, err := os.ReadFile(filepath.Join(root, "backup.conf"))
	if err != nil {
		return nil, err
	}
	doc, err := Parse(data)
	if err != nil {
		return nil, err
	}
	if err := Validate(doc); err != nil {
		return nil, err
	}
	return doc, nil
}

func valueOK(value string, empty bool, max int) bool {
	return (empty || strings.TrimSpace(value) != "") && len(value) <= max && !strings.ContainsAny(value, "\r\n\x00")
}

func absolute(value, label string) error {
	if !valueOK(value, false, 4096) || !filepath.IsAbs(value) {
		return fmt.Errorf("%s需要具体文件或文件夹的绝对路径", label)
	}
	for _, part := range strings.Split(value, "/") {
		if part == ".." {
			return fmt.Errorf("%s不能包含父目录", label)
		}
	}
	switch filepath.Clean(value) {
	case "/", "/root", "/etc", "/usr", "/var", "/home", "/bin", "/sbin", "/dev", "/proc", "/sys":
		return fmt.Errorf("%s不能指向系统根目录", label)
	}
	return nil
}

func validateList(values []string) error {
	if len(values) > 100 {
		return fmt.Errorf("排除或保护规则最多 100 行")
	}
	for _, entry := range values {
		if !valueOK(entry, true, 1000) {
			return fmt.Errorf("规则包含无效字符或过长")
		}
		for _, item := range strings.FieldsFunc(entry, func(r rune) bool { return r == ' ' || r == '\t' || r == ',' }) {
			if filepath.IsAbs(item) || item == "." || strings.Contains(item, "//") {
				return fmt.Errorf("规则必须是项目内的相对路径: %s", item)
			}
			for _, part := range strings.Split(item, "/") {
				if part == ".." {
					return fmt.Errorf("规则不能跨出项目目录: %s", item)
				}
			}
		}
	}
	return nil
}

func Validate(d *Document) error {
	if d == nil {
		return fmt.Errorf("配置不能为空")
	}
	applyDefaults(d)
	for key, value := range d.Global {
		if !fieldName.MatchString(key) || !valueOK(value, true, 65536) {
			return fmt.Errorf("无效全局配置 %s", key)
		}
	}
	if err := absolute(d.Global["backup_dir"], "本地备份位置"); err != nil {
		return err
	}
	if !remotePath.MatchString(d.Global["onedrive_remote"]) {
		return fmt.Errorf("远端格式应为 remote:文件夹")
	}
	ranges := map[string][2]int{"local_retention_days": {0, 3650}, "remote_retention_days": {0, 3650}, "partial_retention_days": {0, 3650}, "min_local_success_backups": {1, 1000}, "min_remote_success_backups": {1, 1000}, "retry_count": {0, 10}, "retry_delay": {1, 3600}, "heuristic_scan_depth": {1, 5}, "heuristic_auto_exclude_score": {0, 100}, "hook_timeout_seconds": {1, 86400}, "log_retention_days": {1, 3650}}
	for key, limits := range ranges {
		value, err := strconv.Atoi(d.Global[key])
		if err != nil || value < limits[0] || value > limits[1] {
			return fmt.Errorf("%s必须为 %d 至 %d 的整数", key, limits[0], limits[1])
		}
	}
	reserved, err := strconv.ParseFloat(d.Global["onedrive_reserved_space_gb"], 64)
	if err != nil || math.IsNaN(reserved) || math.IsInf(reserved, 0) || reserved < 0 {
		return fmt.Errorf("onedrive_reserved_space_gb必须为非负数字")
	}
	if mode := d.Global["heuristic_mode"]; mode != "smart" && mode != "manual" && mode != "off" {
		return fmt.Errorf("heuristic_mode只能为 smart/manual/off")
	}
	if b := d.Global["cleanup_legacy"]; b != "true" && b != "false" {
		return fmt.Errorf("cleanup_legacy只能为 true/false")
	}
	seen := make(map[string]bool)
	for _, p := range d.Projects {
		if !projectID.MatchString(p.ID) || seen[p.ID] {
			return fmt.Errorf("非法或重复项目 ID %q", p.ID)
		}
		seen[p.ID] = true
		for k, v := range p.Fields {
			if !fieldName.MatchString(k) || !valueOK(v, true, 65536) {
				return fmt.Errorf("项目 %s: 无效字段 %s", p.ID, k)
			}
		}
		if !valueOK(p.Get("name"), false, 4096) || utf8.RuneCountInString(p.Get("name")) > 120 {
			return fmt.Errorf("项目 %s名称不能为空或超过 120 字符", p.ID)
		}
		if err := absolute(p.Get("source"), "项目来源"); err != nil {
			return err
		}
		if kind := p.Get("type"); kind != "dir" && kind != "file" {
			return fmt.Errorf("项目 %s: type只能为 dir/file", p.ID)
		}
		for _, key := range []string{"enabled", "heuristic"} {
			if b := p.Get(key); b != "true" && b != "false" {
				return fmt.Errorf("项目 %s: %s只能为 true/false", p.ID, key)
			}
		}
		if err := validateList(p.Exclude); err != nil {
			return err
		}
		if err := validateList(p.Protect); err != nil {
			return err
		}
	}
	return nil
}

// LockPath is shared with the engine, including isolated roots used for tests.
func LockPath(root string) string {
	if configured := os.Getenv("BACKUP_MANAGER_LOCK_FILE"); configured != "" {
		return configured
	}
	absoluteRoot, _ := filepath.Abs(root)
	canonicalRoot := filepath.Clean(absoluteRoot)
	if resolved, err := filepath.EvalSymlinks(canonicalRoot); err == nil {
		canonicalRoot = resolved
	}
	if canonicalRoot == "/root/backup-manager" {
		return "/run/lock/backup-manager.lock"
	}
	return filepath.Join(canonicalRoot, "state", "run.lock")
}

func withLock(root string, action func() error) error {
	path := LockPath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return ErrLocked
		}
		return err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return action()
}

func atomicWrite(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".backup-config-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func writeUnlocked(root string, doc *Document, expected string) error {
	path := filepath.Join(root, "backup.conf")
	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if expected == "" || expected != revision(string(current)) {
		return ErrConflict
	}
	raw, err := render(doc)
	if err != nil {
		return err
	}
	parsed, err := Parse([]byte(raw))
	if err != nil {
		return err
	}
	if err := Validate(parsed); err != nil {
		return err
	}
	if err := atomicWrite(path+".bak", current, 0600); err != nil {
		return err
	}
	return atomicWrite(path, []byte(raw), 0600)
}

func Write(root string, doc *Document, expectedRevision string) error {
	if err := Validate(doc); err != nil {
		return err
	}
	return withLock(root, func() error { return writeUnlocked(root, doc, expectedRevision) })
}

// updateSection retains every unchanged line verbatim, including hooks and comments.
func updateSection(raw, section string, updates map[string][]string) string {
	if len(updates) == 0 {
		return raw
	}
	newline := "\n"
	if strings.Contains(raw, "\r\n") {
		newline = "\r\n"
	}
	lines := strings.Split(raw, newline)
	start, end := -1, len(lines)
	for i, line := range lines {
		s := strings.TrimSpace(line)
		if sectionHeading(s) == section {
			start = i
			continue
		}
		if start >= 0 && i > start && strings.HasPrefix(s, "[") {
			end = i
			break
		}
	}
	keys := make([]string, 0, len(updates))
	for k := range updates {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	replacement := []string{}
	for _, k := range keys {
		values := updates[k]
		if len(values) == 0 {
			values = []string{""}
		}
		for _, v := range values {
			replacement = append(replacement, k+"="+v)
		}
	}
	if start < 0 {
		return strings.TrimRight(raw, "\r\n") + newline + newline + "[" + section + "]" + newline + strings.Join(replacement, newline) + newline
	}
	remaining := []string{}
	for _, line := range lines[start+1 : end] {
		s := strings.TrimSpace(line)
		if !strings.HasPrefix(s, "#") && !strings.HasPrefix(s, ";") {
			key, _, ok := strings.Cut(s, "=")
			if _, changed := updates[strings.TrimSpace(key)]; ok && changed {
				continue
			}
		}
		remaining = append(remaining, line)
	}
	result := append([]string{}, lines[:start+1]...)
	result = append(result, replacement...)
	result = append(result, remaining...)
	result = append(result, lines[end:]...)
	return strings.Join(result, newline)
}

func render(doc *Document) (string, error) {
	base, err := Parse([]byte(doc.Raw))
	if err != nil {
		return "", err
	}
	raw := doc.Raw
	keep := make(map[string]bool)
	for _, p := range doc.Projects {
		keep[p.ID] = true
	}
	for _, p := range base.Projects {
		if !keep[p.ID] {
			raw = removeSection(raw, "project:"+p.ID)
		}
	}
	updates := map[string][]string{}
	for k, v := range doc.Global {
		if base.Global[k] != v || (doc.Raw == "" && k == "backup_dir") {
			updates[k] = []string{v}
		}
	}
	raw = updateSection(raw, "global", updates)
	for _, p := range doc.Projects {
		old, exists := base.Project(p.ID)
		u := map[string][]string{}
		for k, v := range p.Fields {
			if !exists || old.Fields[k] != v {
				u[k] = []string{v}
			}
		}
		if !exists || !reflect.DeepEqual(p.Exclude, old.Exclude) {
			u["exclude"] = p.Exclude
		}
		if !exists || !reflect.DeepEqual(p.Protect, old.Protect) {
			u["protect"] = p.Protect
		}
		raw = updateSection(raw, "project:"+p.ID, u)
	}
	return raw, nil
}

func removeSection(raw, section string) string {
	newline := "\n"
	if strings.Contains(raw, "\r\n") {
		newline = "\r\n"
	}
	lines := strings.Split(raw, newline)
	removing := false
	remaining := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			removing = sectionHeading(trimmed) == section
		}
		// Comments carry operator context, even when an associated project is removed.
		if !removing || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") || trimmed == "" {
			remaining = append(remaining, line)
		}
	}
	return strings.Join(remaining, newline)
}

func sectionHeading(line string) string {
	if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
		return strings.TrimSpace(line[1 : len(line)-1])
	}
	return ""
}

func patchInteger(value any, max int) (string, error) {
	var number float64
	switch v := value.(type) {
	case float64:
		number = v
	case float32:
		number = float64(v)
	case int:
		number = float64(v)
	case int64:
		number = float64(v)
	case json.Number:
		n, err := v.Float64()
		if err != nil {
			return "", err
		}
		number = n
	default:
		return "", fmt.Errorf("必须为整数")
	}
	if math.IsNaN(number) || math.IsInf(number, 0) || number != math.Trunc(number) || number < 0 || number > float64(max) {
		return "", fmt.Errorf("整数必须在 0 至 %d 之间", max)
	}
	return strconv.Itoa(int(number)), nil
}

func SavePatch(root string, patch Patch) (SaveResult, error) {
	result := SaveResult{}
	err := withLock(root, func() error {
		doc, err := Load(root)
		if err != nil {
			return err
		}
		if patch.Revision == "" || patch.Revision != doc.Revision {
			return ErrConflict
		}
		if patch.DeleteProject != nil && (patch.Global != nil || patch.Project != nil) {
			return fmt.Errorf("删除项目不能与其他配置操作一起保存")
		}
		if len(patch.Global) == 0 && patch.Project == nil && patch.DeleteProject == nil {
			return fmt.Errorf("没有需要保存的配置")
		}
		if dp := patch.DeleteProject; dp != nil {
			if !projectID.MatchString(dp.ID) {
				return fmt.Errorf("项目标识无效")
			}
			p, exists := doc.Project(dp.ID)
			if !exists {
				return ErrNotFound
			}
			if dp.Confirmation != p.Get("name") {
				return fmt.Errorf("请输入完整项目名称确认删除")
			}
			for i := range doc.Projects {
				if doc.Projects[i].ID == dp.ID {
					doc.Projects = append(doc.Projects[:i], doc.Projects[i+1:]...)
					break
				}
			}
			result.ProjectID = dp.ID
		}
		mapping := map[string]string{"backupDir": "backup_dir", "remotePath": "onedrive_remote", "localRetentionDays": "local_retention_days", "remoteRetentionDays": "remote_retention_days", "heuristicMode": "heuristic_mode", "retryCount": "retry_count"}
		for key, value := range patch.Global {
			field, ok := mapping[key]
			if !ok {
				return fmt.Errorf("不支持配置字段 %s", key)
			}
			if key == "localRetentionDays" || key == "remoteRetentionDays" || key == "retryCount" {
				max := 3650
				if key == "retryCount" {
					max = 10
				}
				n, err := patchInteger(value, max)
				if err != nil {
					return err
				}
				doc.Global[field] = n
			} else {
				s, ok := value.(string)
				if !ok || !valueOK(s, false, 4096) {
					return fmt.Errorf("%s必须为非空字符串", key)
				}
				doc.Global[field] = strings.TrimSpace(s)
			}
		}
		if pp := patch.Project; pp != nil {
			id := pp.ID
			index := -1
			if id != "" {
				if !projectID.MatchString(id) {
					return fmt.Errorf("项目标识无效")
				}
				for i, p := range doc.Projects {
					if p.ID == id {
						index = i
						break
					}
				}
				if index < 0 {
					return ErrNotFound
				}
			} else {
				if pp.Name == nil || pp.Source == nil || pp.Type == nil {
					return fmt.Errorf("新增项目需要名称、来源和类型")
				}
				for {
					var bytes [4]byte
					if _, err := rand.Read(bytes[:]); err != nil {
						return err
					}
					id = "project-" + hex.EncodeToString(bytes[:])
					if _, exists := doc.Project(id); !exists {
						break
					}
				}
				doc.Projects = append(doc.Projects, Project{ID: id, Fields: map[string]string{"enabled": "true", "heuristic": "true"}, Exclude: []string{}, Protect: []string{}})
				index = len(doc.Projects) - 1
			}
			p := &doc.Projects[index]
			for key, value := range map[string]*string{"name": pp.Name, "source": pp.Source, "type": pp.Type} {
				if value != nil {
					if !valueOK(*value, false, 4096) {
						return fmt.Errorf("项目 %s包含无效字符或为空", key)
					}
					p.Fields[key] = strings.TrimSpace(*value)
				}
			}
			for key, value := range map[string]*bool{"enabled": pp.Enabled, "heuristic": pp.Heuristic} {
				if value != nil {
					p.Fields[key] = strconv.FormatBool(*value)
				}
			}
			if pp.Excludes != nil {
				values, err := patchList(*pp.Excludes)
				if err != nil {
					return err
				}
				p.Exclude = values
			}
			if pp.Protects != nil {
				values, err := patchList(*pp.Protects)
				if err != nil {
					return err
				}
				p.Protect = values
			}
			result.ProjectID = id
		}
		if err := Validate(doc); err != nil {
			return err
		}
		if err := writeUnlocked(root, doc, patch.Revision); err != nil {
			return err
		}
		saved, err := Load(root)
		if err != nil {
			return err
		}
		result.Revision = saved.Revision
		result.Message = "配置已保存，命令行会使用最新配置"
		if patch.DeleteProject != nil {
			result.Message = "项目配置已删除，源文件和历史备份保留"
		}
		return nil
	})
	return result, err
}

func patchList(values []string) ([]string, error) {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if !valueOK(value, false, 1000) {
			return nil, fmt.Errorf("排除和保护规则不能为空或包含换行")
		}
		result = append(result, strings.TrimSpace(value))
	}
	if err := validateList(result); err != nil {
		return nil, err
	}
	return result, nil
}

func Init(root string) error {
	for _, dir := range []string{"", "state", "cache", "logs", "restore-history"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			return err
		}
	}
	return withLock(root, func() error {
		path := filepath.Join(root, "backup.conf")
		if _, err := os.Stat(path); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
		doc, _ := Parse([]byte("# Backup Manager 配置；值为普通文本，只有显式 Hook 会执行。\n[global]\n"))
		if dir := os.Getenv("BACKUP_MANAGER_BACKUP_DIR"); dir != "" {
			doc.Global["backup_dir"] = dir
		}
		if remote := os.Getenv("BACKUP_MANAGER_REMOTE"); remote != "" {
			doc.Global["onedrive_remote"] = remote
		}
		if err := Validate(doc); err != nil {
			return err
		}
		keys := make([]string, 0, len(doc.Global))
		for k := range doc.Global {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var text strings.Builder
		text.WriteString(doc.Raw)
		for _, k := range keys {
			fmt.Fprintf(&text, "%s=%s\n", k, doc.Global[k])
		}
		return atomicWrite(path, []byte(text.String()), 0600)
	})
}

func Rollback(root string) error {
	return withLock(root, func() error {
		current, err := Load(root)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(filepath.Join(root, "backup.conf.bak"))
		if err != nil {
			return err
		}
		doc, err := Parse(data)
		if err != nil {
			return err
		}
		if err := Validate(doc); err != nil {
			return err
		}
		return writeUnlocked(root, doc, current.Revision)
	})
}
