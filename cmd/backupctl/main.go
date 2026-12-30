package main

import (
	"backupmanager/internal/config"
	"backupmanager/internal/engine"
	"backupmanager/internal/schedule"
	"backupmanager/internal/webapi"
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const version = "3.0.0-go"

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	root := os.Getenv("BACKUP_MANAGER_ROOT")
	if root == "" {
		root = "/root/backup-manager"
	}
	root, _ = filepath.Abs(root)
	os.Setenv("PATH", filepath.Join(root, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	err := execute(ctx, root, os.Args[1:], os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(engine.ExitCode(err))
	}
}
func flags(name string, out io.Writer) *flag.FlagSet {
	set := flag.NewFlagSet(name, flag.ContinueOnError)
	set.SetOutput(out)
	return set
}
func help(out io.Writer) {
	fmt.Fprintln(out, `Backup Manager 3.0.0 · Go 备份与配置工具

用法: backupctl [命令]
  -web / web [--port 8787]   打开简化配置与日志界面
  run [--dry-run] [--project ID] [--automatic]
  status                    查看最近备份状态
  check                     检查配置与依赖
  project list|add|edit|enable|disable|remove|exclude|protect
  restore --local|--remote --run ID --project ID [--date 日期]
  restore --list|--history|--rollback
  remote status|list|verify|purge
  schedule install|modify|status|run|remove [HH:MM]
  logs [行数] [--raw]       查看中文日志或原始记录
  config show [--raw]|rollback
  init                      创建初始配置（已有配置不会覆盖）
  web-password              从标准输入设置 Web 登录口令

Web 界面关闭后，保存的配置继续用于命令行和定时备份。`)
}
func execute(ctx context.Context, root string, args []string, out io.Writer) error {
	if len(args) == 0 {
		return menu(ctx, root, out)
	}
	command := args[0]
	args = args[1:]
	switch command {
	case "--version", "-V", "version":
		fmt.Fprintln(out, "Backup Manager", version)
		return nil
	case "help", "--help", "-h":
		help(out)
		return nil
	case "init":
		return config.Init(root)
	case "web-password":
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 1024))
		if err != nil {
			return err
		}
		if err = webapi.SetPassword(root, strings.TrimSpace(string(data))); err != nil {
			return err
		}
		fmt.Fprintln(out, "Web 登录口令已更新，重启配置界面后生效。")
		return nil
	case "web", "-web", "--web":
		set := flags("web", out)
		port := set.Int("port", 8787, "本地端口")
		listen := set.String("listen", "", "完整监听地址")
		noOpen := set.Bool("no-open", false, "不自动打开浏览器")
		if err := set.Parse(args); err != nil {
			return err
		}
		if *port < 1024 || *port > 65535 {
			return fmt.Errorf("端口应为 1024 至 65535")
		}
		if *listen == "" {
			*listen = "127.0.0.1:" + strconv.Itoa(*port)
		}
		if _, err := os.Stat(filepath.Join(root, "backup.conf")); os.IsNotExist(err) {
			if err = config.Init(root); err != nil {
				return err
			}
		}
		return webapi.Serve(ctx, root, *listen, *noOpen, out)
	case "run":
		set := flags("run", out)
		project := set.String("project", "", "单个项目")
		dry := set.Bool("dry-run", false, "预演，不创建归档")
		automatic := set.Bool("automatic", false, "自动模式")
		if err := set.Parse(args); err != nil {
			return err
		}
		opts := engine.RunOptions{ProjectID: *project, DryRun: *dry, Automatic: *automatic}
		return runConsole(root, out, opts, func(writer io.Writer) error { return engine.Run(ctx, root, opts, writer) })
	case "check":
		return readableAction(root, out, "检查备份配置、项目来源与云端连接", func(writer io.Writer) error { return engine.Check(ctx, root, writer) })
	case "status":
		data, err := webapi.ReadOverview(root)
		if err != nil {
			return err
		}
		run := data["lastRun"].(map[string]any)
		fmt.Fprintf(out, "Backup Manager %s\n最近运行: %v\n状态: %v\n开始: %v\n结束: %v\n用时: %v 秒\n", version, displayValue(run["id"]), statusLabel(fmt.Sprint(run["status"])), displayValue(run["start"]), displayValue(run["end"]), run["durationSeconds"])
		doc, _ := config.Load(root)
		fmt.Fprintf(out, "配置项目: %d\n本地快照: %d\nWeb 配置: ./backup.sh -web\n", len(doc.Projects), len(data["snapshots"].([]webapi.Map)))
		return nil
	case "project":
		return projectCommand(root, args, out)
	case "restore":
		set := flags("restore", out)
		local := set.Bool("local", false, "")
		remote := set.Bool("remote", false, "")
		run := set.String("run", "", "")
		project := set.String("project", "", "")
		date := set.String("date", "", "")
		list := set.Bool("list", false, "")
		history := set.Bool("history", false, "")
		rollback := set.Bool("rollback", false, "")
		if err := set.Parse(args); err != nil {
			return err
		}
		if *list {
			doc, e := config.Load(root)
			if e != nil {
				return e
			}
			for _, snapshot := range webapi.SnapshotList(doc.Global["backup_dir"]) {
				fmt.Fprintf(out, "%v %v\n", snapshot["id"], statusLabel(fmt.Sprint(snapshot["status"])))
			}
			return nil
		}
		if *history {
			files, _ := os.ReadDir(filepath.Join(root, "restore-history"))
			for _, file := range files {
				fmt.Fprintln(out, file.Name())
			}
			return nil
		}
		if *rollback {
			return readableAction(root, out, "回滚最近一次恢复", func(writer io.Writer) error { return engine.RestoreRollback(ctx, root, writer) })
		}
		if !*local && !*remote {
			return fmt.Errorf("请指定 --local 或 --remote")
		}
		if *local && *remote {
			return fmt.Errorf("只选择一种恢复来源")
		}
		if *project == "" || *run == "" {
			return fmt.Errorf("请指定 --run 与 --project")
		}
		return readableAction(root, out, "恢复项目 · "+plainConsole(projectNames(root)[*project])+" · 快照 "+plainConsole(*run), func(writer io.Writer) error {
			return engine.Restore(ctx, root, engine.RestoreOptions{ProjectID: *project, RunID: *run, Date: *date, Remote: *remote}, writer)
		})
	case "remote":
		return remoteCommand(ctx, root, args, out)
	case "schedule":
		if len(args) == 0 {
			return fmt.Errorf("请选择 install|modify|status|run|remove")
		}
		switch args[0] {
		case "install", "modify", "set":
			if len(args) < 2 {
				return fmt.Errorf("请填写 HH:MM")
			}
			return schedule.Set(ctx, root, args[1], out)
		case "status":
			s, e := schedule.Read(root)
			if e != nil {
				return e
			}
			json.NewEncoder(out).Encode(s)
			return nil
		case "run", "run-now":
			opts := engine.RunOptions{Automatic: true}
			return runConsole(root, out, opts, func(writer io.Writer) error { return engine.Run(ctx, root, opts, writer) })
		case "remove", "uninstall":
			return schedule.Remove(ctx, root, out)
		}
		return fmt.Errorf("未知 schedule 命令")
	case "logs":
		return showLogs(root, args, out)
	case "config":
		if len(args) == 0 {
			return fmt.Errorf("请选择 show 或 rollback")
		}
		switch args[0] {
		case "show":
			if len(args) == 1 {
				return showConfig(root, out)
			}
			if len(args) != 2 || args[1] != "--raw" {
				return fmt.Errorf("用法：config show [--raw]")
			}
			data, e := os.ReadFile(filepath.Join(root, "backup.conf"))
			if e != nil {
				return e
			}
			fmt.Fprint(out, string(data))
			return nil
		case "rollback":
			return config.Rollback(root)
		}
		return fmt.Errorf("未知 config 命令")
	default:
		return fmt.Errorf("未知命令: %s，使用 help 查看帮助", command)
	}
}
func projectCommand(root string, args []string, out io.Writer) error {
	doc, err := config.Load(root)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return fmt.Errorf("请选择 project list|add|edit|enable|disable|remove")
	}
	sub := args[0]
	args = args[1:]
	if sub == "list" {
		fmt.Fprintln(out, "项目 ID\t名称\t状态\t类型\t来源")
		for _, p := range doc.Projects {
			enabled := "停用"
			if p.Enabled() {
				enabled = "启用"
			}
			kind := "文件夹"
			if p.Get("type") == "file" {
				kind = "文件"
			}
			fmt.Fprintf(out, "%s\t%s\t%s\t%s\t%s\n", p.ID, plainConsole(p.Get("name")), enabled, kind, plainConsole(p.Get("source")))
		}
		return nil
	}
	if len(args) == 0 {
		return fmt.Errorf("请指定项目 ID")
	}
	id := args[0]
	p, exists := doc.Project(id)
	if sub == "add" {
		if exists {
			return fmt.Errorf("项目已存在")
		}
		if len(args) < 3 {
			return fmt.Errorf("用法: project add ID 名称 路径 [dir|file]")
		}
		kind := "dir"
		if len(args) > 3 {
			kind = args[3]
		}
		doc.Projects = append(doc.Projects, config.Project{ID: id, Fields: map[string]string{"name": args[1], "source": args[2], "type": kind, "enabled": "true", "heuristic": "true"}})
		return config.Write(root, doc, doc.Revision)
	}
	if !exists {
		return fmt.Errorf("项目不存在")
	}
	if sub == "remove" {
		updated := []config.Project{}
		for _, item := range doc.Projects {
			if item.ID != id {
				updated = append(updated, item)
			}
		}
		doc.Projects = updated
		return config.Write(root, doc, doc.Revision)
	}
	if sub == "enable" || sub == "disable" {
		enabled := sub == "enable"
		_, err = config.SavePatch(root, config.Patch{Revision: doc.Revision, Project: &config.ProjectPatch{ID: id, Enabled: &enabled}})
		return err
	}
	if sub == "edit" {
		set := flags("project edit", out)
		name := set.String("name", p.Get("name"), "")
		source := set.String("source", p.Get("source"), "")
		kind := set.String("type", p.Get("type"), "")
		if err = set.Parse(args[1:]); err != nil {
			return err
		}
		_, err = config.SavePatch(root, config.Patch{Revision: doc.Revision, Project: &config.ProjectPatch{ID: id, Name: name, Source: source, Type: kind}})
		return err
	}
	if sub == "exclude" || sub == "protect" {
		if len(args) == 1 {
			values := p.Exclude
			if sub == "protect" {
				values = p.Protect
			}
			for _, v := range values {
				fmt.Fprintln(out, v)
			}
			return nil
		}
		values := args[1:]
		patch := &config.ProjectPatch{ID: id}
		if sub == "exclude" {
			patch.Excludes = &values
		} else {
			patch.Protects = &values
		}
		_, err = config.SavePatch(root, config.Patch{Revision: doc.Revision, Project: patch})
		return err
	}
	return fmt.Errorf("未知 project 命令")
}
func remoteCommand(ctx context.Context, root string, args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("请选择 remote status|list|verify|purge")
	}
	doc, err := config.Load(root)
	if err != nil {
		return err
	}
	if args[0] == "status" {
		cmd := exec.CommandContext(ctx, "rclone", "about", doc.Global["onedrive_remote"], "--json")
		cmd.Stdout = out
		cmd.Stderr = out
		return cmd.Run()
	}
	if args[0] == "list" {
		cmd := exec.CommandContext(ctx, "rclone", "lsf", doc.Global["onedrive_remote"], "--dirs-only", "--recursive")
		cmd.Stdout = out
		cmd.Stderr = out
		return cmd.Run()
	}
	return readableAction(root, out, "检查或维护云端备份", func(writer io.Writer) error { return engine.Remote(ctx, root, args, writer) })
}
func menu(ctx context.Context, root string, out io.Writer) error {
	info, _ := os.Stdin.Stat()
	if info == nil || info.Mode()&os.ModeCharDevice == 0 {
		help(out)
		return nil
	}
	reader := bufio.NewReader(os.Stdin)
	for {
		fmt.Fprintln(out, "\nBackup Manager · 备份管理\n\n查看与配置\n  1. 打开 Web 配置与日志\n  2. 查看最近备份状态\n  5. 查看中文日志\n\n执行任务\n  3. 立即备份启用项目\n  4. 检查配置与运行环境\n\n  0. 退出")
		fmt.Fprint(out, "选择: ")
		line, err := reader.ReadString('\n')
		if err != nil {
			return nil
		}
		choice := strings.TrimSpace(line)
		if choice == "0" {
			return nil
		}
		commands := map[string]string{"1": "web", "2": "status", "3": "run", "4": "check", "5": "logs"}
		if command, ok := commands[choice]; ok {
			if err := execute(ctx, root, []string{command}, out); err != nil {
				fmt.Fprintln(out, "错误：", plainConsole(err.Error()))
			}
			if ctx.Err() != nil {
				return nil
			}
			fmt.Fprint(out, "\n按 Enter 返回菜单（上方结果会保留）: ")
			if _, err := reader.ReadString('\n'); err != nil {
				return nil
			}
		} else {
			fmt.Fprintln(out, "请选择菜单中的数字。")
		}
	}
}
