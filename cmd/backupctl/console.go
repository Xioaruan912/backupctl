package main

import (
	"backupmanager/internal/config"
	"backupmanager/internal/engine"
	"backupmanager/internal/presentation"
	"backupmanager/internal/webapi"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Engine logging still writes raw bytes to its log file before this presentation writer.
// Keep only the previous structured line to inherit context without retaining child output.
type consoleWriter struct {
	mu       sync.Mutex
	out      io.Writer
	names    map[string]string
	pending  string
	context  string
	snapshot string
	status   string
	rendered int
}

var structuredLine = regexp.MustCompile(`^\S+ \[(?:INFO|WARN|ERROR|DEBUG)\] \[[^]]+\] `)
var terminalEscape = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07]*(?:\x07|\x1b\\))`)
var longChecksum = regexp.MustCompile(`(?i)(?:SHA256=)?\b[0-9a-f]{64}\b`)

func plainConsole(text string) string {
	text = terminalEscape.ReplaceAllString(text, "")
	return strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, text)
}
func newConsoleWriter(out io.Writer, names map[string]string) *consoleWriter {
	return &consoleWriter{out: out, names: names}
}
func (w *consoleWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending += string(p)
	for {
		line, rest, ok := strings.Cut(w.pending, "\n")
		if !ok {
			break
		}
		w.pending = rest
		if err := w.line(strings.TrimSuffix(line, "\r")); err != nil {
			return len(p), err
		}
	}
	// Child processes may print a very long line: keep a bounded tail as detail.
	if len(w.pending) > 256*1024 {
		w.pending = w.pending[len(w.pending)-256*1024:]
	}
	return len(p), nil
}
func (w *consoleWriter) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.pending == "" {
		return nil
	}
	line := w.pending
	w.pending = ""
	return w.line(line)
}
func (w *consoleWriter) line(line string) error {
	if strings.TrimSpace(line) == "" {
		return nil
	}
	input := line
	if w.context != "" {
		input = w.context + "\n" + line
	}
	events := presentation.ParseOutput(input, w.names)
	if structuredLine.MatchString(line) {
		w.context = line
	}
	if len(events) == 0 {
		return nil
	}
	event := events[len(events)-1]
	// Snapshot locations and final states are accepted only from the engine's own structured result.
	if strings.Contains(line, "[run] finished ") {
		if _, snapshot, ok := strings.Cut(event.Message, "; snapshot: "); ok {
			w.snapshot = strings.TrimSpace(snapshot)
		}
		words := strings.Fields(event.Message)
		if len(words) > 1 {
			w.status = words[1]
		}
	}
	return w.event(event)
}
func (w *consoleWriter) event(event presentation.Event) error {
	level := strings.ToUpper(event.Level)
	if event.Kind == "detail" && level != "ERROR" && level != "WARN" {
		return nil
	}
	mark := "进行"
	if event.Kind == "result" || level == "OK" {
		mark = "完成"
	}
	if level == "WARN" {
		mark = "告警"
	}
	if level == "ERROR" {
		mark = "失败"
	}
	summary := event.Summary
	if level == "ERROR" {
		summary += " · " + longChecksum.ReplaceAllString(event.Message, "[校验值]")
	}
	if event.Kind == "detail" && (level == "ERROR" || level == "WARN") {
		summary = "补充错误：" + longChecksum.ReplaceAllString(event.Message, "[校验值]")
	}
	scope := ""
	if event.ProjectName != "" {
		scope = event.ProjectName + " · "
	} else if name := w.names[event.Project]; name != "" {
		scope = name + " · "
	}
	if strings.TrimSpace(summary) == "" {
		return nil
	}
	_, err := fmt.Fprintf(w.out, "[%s] %s%s\n", mark, plainConsole(scope), plainConsole(summary))
	w.rendered++
	return err
}
func projectNames(root string) map[string]string {
	names := map[string]string{}
	if doc, err := config.Load(root); err == nil {
		for _, p := range doc.Projects {
			names[p.ID] = p.Get("name")
		}
	}
	return names
}
func statusLabel(status string) string {
	switch strings.ToUpper(status) {
	case "SUCCESS":
		return "全部完成"
	case "SUCCESS_WITH_WARNINGS":
		return "备份完成，清理有告警"
	case "PROJECT_ONLY":
		return "所选项目完成"
	case "PARTIAL":
		return "部分完成，请检查失败项目"
	case "FAILED":
		return "失败"
	case "INTERRUPTED":
		return "已中断"
	case "UPLOAD_ERROR":
		return "云端上传失败，本地快照已保留"
	case "VERIFY_ERROR":
		return "云端校验失败，本地快照已保留"
	case "CAPACITY_ERROR":
		return "云端空间不足，本地快照已保留"
	case "OK":
		return "完成"
	default:
		return "尚无运行记录"
	}
}
func runConsole(ctxRoot string, out io.Writer, opts engine.RunOptions, action func(io.Writer) error) error {
	started := time.Now()
	title := "执行备份"
	if opts.DryRun {
		title = "备份预演（只检查，不执行 Hook、不创建快照）"
	} else if opts.Automatic {
		title = "执行定时备份"
	}
	fmt.Fprintln(out, "\n"+title)
	names := projectNames(ctxRoot)
	if doc, err := config.Load(ctxRoot); err == nil {
		enabled, selected := 0, 0
		for _, p := range doc.Projects {
			if p.Enabled() {
				enabled++
			}
			if (opts.ProjectID == "" && p.Enabled()) || opts.ProjectID == p.ID {
				selected++
			}
		}
		fmt.Fprintf(out, "启用项目：%d · 本次处理：%d\n", enabled, selected)
		for _, p := range doc.Projects {
			if (opts.ProjectID == "" && p.Enabled()) || opts.ProjectID == p.ID {
				fmt.Fprintf(out, "  %s · 来源：%s\n", plainConsole(p.Get("name")), plainConsole(p.Get("source")))
			}
		}
		fmt.Fprintf(out, "本地目的地：%s\n云端目的地：%s\n\n", plainConsole(doc.Global["backup_dir"]), plainConsole(doc.Global["onedrive_remote"]))
	}
	w := newConsoleWriter(out, names)
	err := action(w)
	flushErr := w.Flush()
	result := "全部完成"
	if opts.ProjectID != "" {
		result = "所选项目完成"
	}
	if opts.DryRun {
		result = "预演完成，未创建快照"
	}
	if w.status != "" {
		result = statusLabel(w.status)
	}
	if err != nil {
		result = "失败"
		switch engine.ExitCode(err) {
		case 3:
			if w.status == "PARTIAL" {
				result = "部分完成，请检查失败项目"
			}
		case 10:
			result = "备份完成，清理有告警"
		case 130:
			result = "已中断"
		}
		if w.status != "" && engine.ExitCode(err) != 3 && engine.ExitCode(err) != 130 {
			result = statusLabel(w.status)
		}
		fmt.Fprintf(out, "\n结果：%s · 用时：%s\n原因：%s\n", result, time.Since(started).Round(time.Millisecond), plainConsole(err.Error()))
	} else {
		fmt.Fprintf(out, "\n结果：%s · 用时：%s\n", result, time.Since(started).Round(time.Millisecond))
	}
	if w.snapshot != "" {
		fmt.Fprintf(out, "快照位置：%s\n仅校验通过的项目归档可用于恢复；可用 restore --list 查看快照。\n", plainConsole(w.snapshot))
	}
	if !opts.DryRun {
		fmt.Fprintf(out, "原始日志：%s（logs --raw 查看）\n", filepath.Join(ctxRoot, "logs"))
	}
	if err != nil {
		return err
	}
	return flushErr
}
func readableAction(root string, out io.Writer, title string, action func(io.Writer) error) error {
	fmt.Fprintln(out, title)
	w := newConsoleWriter(out, projectNames(root))
	err := action(w)
	flushErr := w.Flush()
	if err != nil {
		fmt.Fprintln(out, "结果：失败 · "+plainConsole(err.Error()))
		return err
	}
	fmt.Fprintln(out, "结果：完成")
	return flushErr
}
func showConfig(root string, out io.Writer) error {
	doc, err := config.Load(root)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "备份配置\n本地备份位置：%s\n云端备份位置：%s\n保留时间：本地 %s 天 · 云端 %s 天\n\n", plainConsole(doc.Global["backup_dir"]), plainConsole(doc.Global["onedrive_remote"]), doc.Global["local_retention_days"], doc.Global["remote_retention_days"])
	for _, p := range doc.Projects {
		enabled := "停用"
		if p.Enabled() {
			enabled = "启用"
		}
		kind := "文件夹"
		if p.Get("type") == "file" {
			kind = "文件"
		}
		fmt.Fprintf(out, "%s（%s）· %s · %s\n  来源：%s\n  排除规则：%d 条 · 保护规则：%d 条\n", plainConsole(p.Get("name")), p.ID, enabled, kind, plainConsole(p.Get("source")), len(p.Exclude), len(p.Protect))
	}
	fmt.Fprintln(out, "\n查看原始配置：config show --raw")
	return nil
}
func showLogs(root string, args []string, out io.Writer) error {
	limit := 40
	raw := false
	seenLimit := false
	for _, arg := range args {
		if arg == "--raw" {
			raw = true
			continue
		}
		n, err := strconv.Atoi(arg)
		if err != nil || n < 1 || n > 10000 || seenLimit {
			return fmt.Errorf("用法：logs [行数 1 至 10000] [--raw]")
		}
		limit = n
		seenLimit = true
	}
	// Reuse the server's selection/size bound, but read the selected file so --raw retains exact log text.
	data, err := webapi.ReadLogs(root, "", limit)
	if err != nil {
		return err
	}
	file, _ := data["file"].(string)
	if file == "" {
		fmt.Fprintln(out, "暂无日志。执行备份后可在这里查看过程。")
		return nil
	}
	f, err := os.Open(filepath.Join(root, "logs", file))
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() > 256*1024 {
		if _, err = f.Seek(info.Size()-256*1024, io.SeekStart); err != nil {
			return err
		}
	}
	text, err := io.ReadAll(io.LimitReader(f, 256*1024))
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimRight(string(text), "\n"), "\n")
	if len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	text = []byte(strings.Join(lines, "\n") + "\n")
	if raw {
		_, err = out.Write(text)
		return err
	}
	fmt.Fprintf(out, "日志：%s\n", file)
	w := newConsoleWriter(out, projectNames(root))
	if _, err = w.Write(text); err != nil {
		return err
	}
	if err = w.Flush(); err != nil {
		return err
	}
	if w.rendered == 0 {
		fmt.Fprintln(out, "所选日志包含补充输出。")
	}
	fmt.Fprintln(out, "查看完整原文：logs --raw")
	return nil
}

func displayValue(value any) string {
	text := fmt.Sprint(value)
	if text == "" || text == "<nil>" {
		return "暂无"
	}
	return plainConsole(text)
}
