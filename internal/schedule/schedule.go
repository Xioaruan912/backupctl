// Package schedule owns persistent daily schedules for systemd and container mode.
package schedule

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type Status struct {
	Installed   bool   `json:"installed"`
	Enabled     bool   `json:"enabled"`
	Time        string `json:"time"`
	Backend     string `json:"backend"`
	NextRun     string `json:"nextRun,omitempty"`
	ServicePath string `json:"servicePath,omitempty"`
	TimerPath   string `json:"timerPath,omitempty"`
}

var dailyTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func backend() string {
	if os.Getenv("BACKUP_MANAGER_SCHEDULE_BACKEND") == "internal" {
		return "internal"
	}
	return "systemd"
}
func unitDir() string {
	if dir := os.Getenv("BACKUP_MANAGER_SYSTEMD_DIR"); dir != "" {
		return dir
	}
	return "/etc/systemd/system"
}
func statePath(root string) string { return filepath.Join(root, "state", "schedule.json") }

// Next returns the next occurrence in the server's local timezone.
func Next(hhmm string, now time.Time) (time.Time, error) {
	if !dailyTime.MatchString(hhmm) {
		return time.Time{}, fmt.Errorf("时间必须为 HH:MM，例如 03:30")
	}
	parsed, _ := time.Parse("15:04", hhmm)
	next := time.Date(now.Year(), now.Month(), now.Day(), parsed.Hour(), parsed.Minute(), 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next, nil
}

func writeFile(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".schedule-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, path)
}

func systemdQuoted(value string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`).Replace(value) + `"`
}

func Set(ctx context.Context, root, hhmm string, out io.Writer) error {
	if _, err := Next(hhmm, time.Now()); err != nil {
		return err
	}
	if backend() == "internal" {
		status := Status{Installed: true, Enabled: true, Time: hhmm, Backend: "internal"}
		data, err := json.MarshalIndent(status, "", "  ")
		if err != nil {
			return err
		}
		if err := writeFile(statePath(root), append(data, '\n'), 0600); err != nil {
			return err
		}
		if out != nil {
			fmt.Fprintf(out, "已设置每天 %s 自动备份；Web 服务运行时生效。\n", hhmm)
		}
		return nil
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	executable := os.Getenv("BACKUP_MANAGER_EXECUTABLE")
	if executable == "" {
		executable, err = os.Executable()
		if err != nil {
			return err
		}
	}
	if !filepath.IsAbs(executable) || strings.ContainsAny(root+executable, "\r\n\x00") {
		return fmt.Errorf("配置根目录和可执行文件必须是安全的绝对路径")
	}
	service := "[Unit]\nDescription=Backup Manager\nWants=network-online.target\nAfter=network-online.target\n\n[Service]\nType=oneshot\nEnvironment=" + systemdQuoted("BACKUP_MANAGER_ROOT="+root) + "\nExecStart=" + systemdQuoted(executable) + " run --automatic\nUMask=0077\nNice=10\nIOSchedulingClass=best-effort\nIOSchedulingPriority=7\n"
	for _, key := range []string{"RCLONE_CONFIG", "BACKUP_MANAGER_LOCK_FILE"} {
		if value := os.Getenv(key); value != "" {
			if strings.ContainsAny(value, "\r\n\x00") {
				return fmt.Errorf("环境变量 %s包含非法字符", key)
			}
			service += "Environment=" + systemdQuoted(key+"="+value) + "\n"
		}
	}
	timer := "[Unit]\nDescription=Backup Manager Daily Timer\n\n[Timer]\nOnCalendar=*-*-* " + hhmm + ":00\nPersistent=true\nUnit=backup-manager.service\n\n[Install]\nWantedBy=timers.target\n"
	if err := writeFile(filepath.Join(unitDir(), "backup-manager.service"), []byte(service), 0644); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(unitDir(), "backup-manager.timer"), []byte(timer), 0644); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "--now", "backup-manager.timer"}, {"restart", "backup-manager.timer"}} {
		if err := runSystemctl(ctx, out, args...); err != nil {
			return err
		}
	}
	if out != nil {
		fmt.Fprintf(out, "已设置 systemd 每天 %s 自动备份。\n", hhmm)
	}
	return nil
}

func runSystemctl(ctx context.Context, out io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, "systemctl", args...)
	data, err := cmd.CombinedOutput()
	if out != nil {
		out.Write(data)
	}
	if err != nil {
		return fmt.Errorf("systemctl %s失败: %s: %w", strings.Join(args, " "), strings.TrimSpace(string(data)), err)
	}
	return nil
}

func Read(root string) (Status, error) {
	status := Status{Backend: backend()}
	if status.Backend == "internal" {
		data, err := os.ReadFile(statePath(root))
		if os.IsNotExist(err) {
			return status, nil
		}
		if err != nil {
			return status, err
		}
		if err := json.Unmarshal(data, &status); err != nil {
			return status, err
		}
		status.Backend = "internal"
		if status.Enabled {
			next, err := Next(status.Time, time.Now())
			if err != nil {
				return status, err
			}
			status.NextRun = next.Format(time.RFC3339)
		}
		return status, nil
	}
	status.ServicePath = filepath.Join(unitDir(), "backup-manager.service")
	status.TimerPath = filepath.Join(unitDir(), "backup-manager.timer")
	data, err := os.ReadFile(status.TimerPath)
	if os.IsNotExist(err) {
		return status, nil
	}
	if err != nil {
		return status, err
	}
	status.Installed = true
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "OnCalendar=*-*-* "); ok {
			status.Time = strings.TrimSuffix(value, ":00")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	enabled, err := exec.CommandContext(ctx, "systemctl", "is-enabled", "backup-manager.timer").Output()
	status.Enabled = err == nil && (strings.TrimSpace(string(enabled)) == "enabled" || strings.TrimSpace(string(enabled)) == "enabled-runtime")
	if status.Enabled && dailyTime.MatchString(status.Time) {
		next, _ := Next(status.Time, time.Now())
		status.NextRun = next.Format(time.RFC3339)
	}
	return status, nil
}

func Remove(ctx context.Context, root string, out io.Writer) error {
	if backend() == "internal" {
		if err := os.Remove(statePath(root)); err != nil && !os.IsNotExist(err) {
			return err
		}
		if out != nil {
			fmt.Fprintln(out, "已停用容器定时备份。")
		}
		return nil
	}
	if err := runSystemctl(ctx, out, "disable", "--now", "backup-manager.timer"); err != nil {
		return err
	}
	for _, name := range []string{"backup-manager.timer", "backup-manager.service"} {
		if err := os.Remove(filepath.Join(unitDir(), name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return runSystemctl(ctx, out, "daemon-reload")
}

func Run(ctx context.Context, root string, out io.Writer) error {
	if backend() == "internal" {
		return fmt.Errorf("容器模式请使用 run 命令或界面的立即备份")
	}
	return runSystemctl(ctx, out, "start", "backup-manager.service")
}
