// Package presentation turns retained diagnostic output into readable task events.
package presentation

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type Event struct {
	Time        string `json:"time"`
	Level       string `json:"level"`
	Project     string `json:"project"`
	ProjectName string `json:"projectName"`
	Message     string `json:"message"`
	Summary     string `json:"summary"`
	Detail      string `json:"detail"`
	Phase       string `json:"phase"`
	Kind        string `json:"kind"`
	Raw         string `json:"raw"`
}

var linePattern = regexp.MustCompile(`^(\S+)\s+\[?(INFO|OK|WARN|ERROR|DEBUG)\]?\s+\[([^\]]+)\]\s*(.*)$`)
var toolLine = regexp.MustCompile(`^(\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2})\s+(NOTICE|INFO|ERROR|WARNING|DEBUG):\s*(.*)$`)
var startPattern = regexp.MustCompile(`starting backup (\S+), mode=(\S+), projects=(\d+)`)
var archivePattern = regexp.MustCompile(`archive completed, (\d+) bytes`)
var finishPattern = regexp.MustCompile(`finished (\S+) \(exit=(\d+)\); snapshot: (.*)`)
var checkProject = regexp.MustCompile(`^project (\S+) source is available$`)
var retryPattern = regexp.MustCompile(`attempt (\d+)/(\d+) failed; retry in (\d+)s`)
var matchingPattern = regexp.MustCompile(`(\d+) matching files`)
var restorePattern = regexp.MustCompile(`restored project (\S+) from snapshot (\S+)`)
var capacityPattern = regexp.MustCompile(`available after reserve: (\d+) bytes`)
var previewPattern = regexp.MustCompile(`^project ([^:]+): (.*) \((dir|file)\), excludes:`)
var projectErrorPattern = regexp.MustCompile(`^project ([a-z0-9._-]+):`)
var legacyFinishPattern = regexp.MustCompile(`^结束: (\S+) \(exit=(\d+), 耗时 ([^)]+)\)`)
var scopeNames = map[string]string{"run": "本次备份", "check": "环境检查", "upload": "云端同步", "cleanup": "历史清理", "capacity": "云盘空间", "meta": "恢复信息", "state": "任务记录", "dry-run": "预演检查", "restore": "恢复任务", "schedule": "定时计划"}

func Bytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	value := float64(n)
	units := []string{"KiB", "MiB", "GiB", "TiB"}
	i := 0
	value /= unit
	for value >= unit && i < len(units)-1 {
		value /= unit
		i++
	}
	return fmt.Sprintf("%.1f %s", value, units[i])
}
func ParseOutput(output string, names map[string]string) []Event {
	events := []Event{}
	lastTime, lastProject, lastPhase := "", "run", "detail"
	for _, raw := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		e := Event{Time: lastTime, Level: "INFO", Project: lastProject, Message: raw, Detail: raw, Raw: raw, Phase: lastPhase, Kind: "detail", Summary: "程序补充输出"}
		if m := linePattern.FindStringSubmatch(raw); len(m) > 0 {
			e.Time, e.Level, e.Project, e.Message = m[1], m[2], m[3], m[4]
			lastTime, lastProject = e.Time, e.Project
			describe(&e, names)
		} else if m := toolLine.FindStringSubmatch(raw); len(m) > 0 {
			if ts, err := time.ParseInLocation("2006/01/02 15:04:05", m[1], time.UTC); err == nil {
				e.Time = ts.Format(time.RFC3339)
			}
			e.Message = m[3]
			if m[2] == "ERROR" {
				e.Level = "ERROR"
			} else if m[2] == "WARNING" {
				e.Level = "WARN"
			}
			if match := matchingPattern.FindStringSubmatch(e.Message); len(match) > 0 {
				e.Kind = "step"
				e.Phase = "verify"
				e.Level = "OK"
				e.Project = "upload"
				e.Summary = "云端校验通过：" + match[1] + " 个文件内容一致"
				e.Detail = "上传后已将本地归档与云端文件进行内容核对。"
			}
			if e.Level == "ERROR" {
				e.Kind = "step"
				e.Phase = "upload"
				e.Summary = "云端同步遇到问题"
				e.Detail = e.Message
			}
		}
		if name := names[e.Project]; name != "" {
			e.ProjectName = name
		} else if name := scopeNames[e.Project]; name != "" {
			e.ProjectName = name
		} else {
			e.ProjectName = e.Project
		}
		if e.Kind != "detail" {
			lastPhase = e.Phase
		}
		events = append(events, e)
	}
	return events
}
func describe(e *Event, names map[string]string) {
	m := e.Message
	set := func(phase, summary, detail string) {
		e.Kind = "step"
		e.Phase = phase
		e.Summary = summary
		e.Detail = detail
	}
	switch {
	case legacyFinishPattern.MatchString(m):
		match := legacyFinishPattern.FindStringSubmatch(m)
		set("result", "备份任务已结束", "用时 "+match[3])
		e.Kind = "result"
		switch match[1] {
		case "SUCCESS":
			e.Level = "OK"
			e.Summary = "全部备份成功"
		case "SUCCESS_WITH_WARNINGS":
			e.Level = "WARN"
			e.Summary = "备份完成，有步骤需要留意"
		case "PROJECT_ONLY":
			e.Level = "OK"
			e.Summary = "所选项目备份完成"
		case "PARTIAL":
			e.Level = "WARN"
			e.Summary = "部分项目未完成，请检查失败项目"
		default:
			e.Level = "ERROR"
			e.Summary = "备份未完成，请检查失败步骤"
		}
	case strings.HasPrefix(m, "开始备份项目:"):
		set("prepare", "开始处理这个项目", "")
	case strings.HasPrefix(m, "开始备份"):
		set("prepare", "开始执行备份任务", "")
	case strings.HasPrefix(m, "项目备份完成:"):
		size := ""
		if at := strings.LastIndex(m, "("); at >= 0 {
			size = strings.TrimSuffix(m[at+1:], ")")
		}
		set("archive", "项目文件已打包"+func() string {
			if size != "" {
				return " · " + size
			}
			return ""
		}(), "")
		e.Level = "OK"
	case strings.HasPrefix(m, "执行 backup_pre hook"):
		set("prepare", "执行备份前准备", "按已保存的项目设置运行准备脚本。")
	case strings.HasPrefix(m, "执行 backup_post hook"):
		set("prepare", "执行项目收尾步骤", "按项目设置完成收尾工作。")
	case strings.Contains(m, "hook 完成"):
		set("prepare", "项目脚本已完成", "")
		e.Level = "OK"
	case strings.Contains(m, "远端校验通过"):
		set("verify", "云端文件校验通过", "")
		e.Level = "OK"
	case strings.Contains(m, "清理") && chineseMessage(m):
		set("cleanup", m, "")
	case m == "preparing project":
		set("prepare", "开始处理这个项目", "检查备份来源，并按项目设置准备文件。")
	case m == "creating archive":
		set("archive", "正在打包项目文件", "正在读取要保存的文件，文件较多时这一步会持续一段时间。")
	case m == "verifying archive integrity":
		set("verify", "正在校验本地归档", "检查归档能否完整读取，并记录恢复时使用的校验值。")
	case m == "verifying uploaded files":
		set("verify", "正在核对云端文件", "通过回读比较本地与云端内容，校验通过后才确认同步完成。")
	case startPattern.MatchString(m):
		match := startPattern.FindStringSubmatch(m)
		mode := "手动任务"
		if match[2] == "automatic" {
			mode = "定时任务"
		}
		set("prepare", "开始备份 "+match[3]+" 个项目", mode+"。接下来逐个打包文件，再同步到云端。")
	case archivePattern.MatchString(m):
		match := archivePattern.FindStringSubmatch(m)
		n, _ := strconv.ParseInt(match[1], 10, 64)
		set("archive", "归档已生成 · "+Bytes(n), "已校验归档结构，并记录用于恢复验证的文件校验值。")
		e.Level = "OK"
	case finishPattern.MatchString(m):
		match := finishPattern.FindStringSubmatch(m)
		e.Kind = "result"
		e.Phase = "result"
		e.Detail = "本地恢复点：" + match[3]
		switch match[1] {
		case "SUCCESS":
			e.Level = "OK"
			e.Summary = "全部备份成功，本地与云端已完成核对"
		case "SUCCESS_WITH_WARNINGS":
			e.Level = "WARN"
			e.Summary = "备份完成，历史清理需要留意"
		case "UPLOAD_ERROR":
			e.Level = "ERROR"
			e.Summary = "本地快照已生成，云端上传未完成"
		case "VERIFY_ERROR":
			e.Level = "ERROR"
			e.Summary = "云端文件校验未通过，请检查同步结果"
		case "CAPACITY_ERROR":
			e.Level = "ERROR"
			e.Summary = "云盘可用空间不足，本次同步未完成"
		case "INTERRUPTED":
			e.Level = "WARN"
			e.Summary = "备份任务已中断"
		case "PROJECT_ONLY":
			e.Level = "OK"
			e.Summary = "所选项目备份完成"
		case "PARTIAL":
			e.Level = "WARN"
			e.Summary = "部分项目未完成，请检查失败项目"
		default:
			e.Level = "ERROR"
			e.Summary = "备份未完成，请检查失败步骤"
		}
		if match[2] == "130" {
			e.Level = "WARN"
			e.Summary = "备份任务已取消"
		}
	case checkProject.MatchString(m):
		match := checkProject.FindStringSubmatch(m)
		e.Project = match[1]
		set("check", "备份来源可访问", "已找到项目配置的文件或文件夹。")
		e.Level = "OK"
	case m == "configuration and remote access verified":
		set("check", "环境检查通过，可以执行备份", "配置有效，所需工具与云端连接均已检查。")
		e.Level = "OK"
		e.Kind = "result"
	case strings.HasSuffix(m, " is available") && e.Project == "check":
		tool := strings.TrimSuffix(m, " is available")
		label := map[string]string{"tar": "归档工具", "bash": "项目脚本支持", "rclone": "云盘同步工具"}[tool]
		if label == "" {
			label = tool
		}
		set("check", label+"已就绪", tool+" 可以正常调用。")
		e.Level = "OK"
	case previewPattern.MatchString(m):
		match := previewPattern.FindStringSubmatch(m)
		e.Project = match[1]
		set("check", "预演检查通过：备份来源可访问", match[2]+"。预演不会创建备份或执行项目脚本。")
		e.Level = "OK"
	case strings.HasPrefix(m, "would upload to "):
		dest := strings.Split(strings.TrimPrefix(m, "would upload to "), ";")[0]
		set("check", "预演完成，计划上传到 "+dest, "尚未创建归档、执行项目脚本或修改已保存配置。")
		e.Kind = "result"
		e.Level = "OK"
	case retryPattern.MatchString(m):
		match := retryPattern.FindStringSubmatch(m)
		set("prepare", "步骤失败，"+match[3]+" 秒后重试", "第 "+match[1]+" / "+match[2]+" 次尝试未完成，程序会自动重试。")
		e.Level = "WARN"
	case strings.HasPrefix(m, "running ") && strings.Contains(m, " hook"):
		if strings.Contains(m, "backup_pre") {
			set("prepare", "执行备份前准备", "正在运行这个项目配置的准备脚本，例如暂时停止服务。")
		} else if strings.Contains(m, "backup_post") {
			set("prepare", "执行项目收尾步骤", "正在运行项目配置的收尾脚本，例如恢复服务。")
		} else {
			set("restore", "执行恢复相关的项目脚本", "按该项目已保存的配置运行。")
		}
	case strings.Contains(m, " hook completed"):
		if strings.Contains(m, "backup_pre") {
			set("prepare", "项目准备完成", "准备脚本已成功结束，可以继续打包。")
		} else if strings.Contains(m, "backup_post") {
			set("prepare", "项目收尾完成", "收尾脚本已成功结束。该结果不代表归档本身成功。")
		} else {
			set("restore", "恢复脚本已完成", "项目脚本已成功结束。")
		}
		e.Level = "OK"
	case strings.Contains(m, " hook failed"):
		set("prepare", "项目脚本执行失败", "准备或收尾脚本未正常结束。展开原始记录查看具体错误。")
		e.Level = "ERROR"
	case strings.HasPrefix(m, "archive failed:"):
		explanation := "打包或校验没有通过。请查看详细错误并检查项目路径和权限。"
		if strings.Contains(m, "symlink") {
			explanation = "归档中的链接无法安全恢复，请检查它是否指向项目目录外。"
		}
		set("archive", "归档失败", explanation)
		e.Level = "ERROR"
	case strings.HasPrefix(m, "uploading snapshot to "):
		set("upload", "正在同步快照到云端", strings.TrimPrefix(m, "uploading snapshot to "))
	case capacityPattern.MatchString(m):
		match := capacityPattern.FindStringSubmatch(m)
		n, _ := strconv.ParseInt(match[1], 10, 64)
		set("prepare", "云盘安全可用空间："+Bytes(n), "已扣除配置要求的预留空间。")
	case strings.HasPrefix(m, "removing expired local run "):
		set("cleanup", "清理过期的本地恢复点", "移除恢复点 "+strings.TrimPrefix(m, "removing expired local run ")+"，按当前保留规则执行。")
	case strings.HasPrefix(m, "removing expired remote run "):
		set("cleanup", "清理过期的云端恢复点", "移除云端恢复点 "+strings.TrimPrefix(m, "removing expired remote run ")+"。")
	case strings.Contains(m, "expired legacy"):
		set("cleanup", "清理已允许删除的过期旧版备份", "依据已启用的旧版备份清理设置执行。")
	case strings.HasPrefix(m, "normalized "):
		set("archive", "已处理项目内部链接", "归档使用可移植的相对链接，源目录的链接保持原样。")
	case strings.Contains(m, "files changed while tar was reading"):
		set("archive", "打包时文件发生变化，正在检查完整性", "程序会验证归档，完整性不通过时不会将它记为成功。")
		e.Level = "WARN"
	case strings.HasPrefix(m, "automatically excluding "):
		set("analyze", "根据空间规则排除可省略内容", m)
		e.Level = "WARN"
	case strings.Contains(m, "heuristic scan skipped"):
		set("analyze", "缓存分析未执行", "本次未能完成自动分析，详细原因见原始记录。")
		e.Level = "WARN"
	case strings.Contains(m, "retention incomplete"):
		set("cleanup", "历史备份清理未全部完成", "新的备份与历史清理分别记录。请查看清理错误。")
		e.Level = "WARN"
	case strings.Contains(m, "remote quota is unavailable") || strings.Contains(m, "did not report free space"):
		set("prepare", "云盘未提供可用空间信息", "程序会尝试上传，并保留历史备份。")
		e.Level = "WARN"
	case restorePattern.MatchString(m):
		match := restorePattern.FindStringSubmatch(m)
		e.Project = match[1]
		set("restore", "项目已从快照恢复", "恢复点："+match[2])
		e.Kind = "result"
		e.Level = "OK"
	case m == "archive SHA256 verified":
		set("verify", "恢复归档校验通过", "归档内容与已记录的校验值一致，可以继续恢复。")
		e.Level = "OK"
	case strings.HasPrefix(m, "previous target preserved at "):
		set("restore", "已保留恢复前的文件副本", strings.TrimPrefix(m, "previous target preserved at "))
	case strings.HasPrefix(m, "rollback completed"):
		set("restore", "已回滚恢复操作", m)
		e.Kind = "result"
		e.Level = "OK"
	case e.Level == "ERROR":
		phase := phaseFor(e.Project)
		if match := projectErrorPattern.FindStringSubmatch(m); len(match) > 0 {
			e.Project = match[1]
		}
		summary, explanation := "此步骤执行失败", "请展开原始记录查看原因，再检查该步骤相关的路径、权限或连接。"
		if strings.Contains(m, "source unavailable") || strings.Contains(m, "no such file or directory") {
			summary = "备份来源不存在或不可访问"
			explanation = "请检查项目配置的完整路径，并确认文件或文件夹仍然存在。"
		}
		if strings.Contains(m, "permission denied") {
			summary = "没有访问文件的权限"
			explanation = "请检查备份来源和保存目录的访问权限。"
		}
		if strings.Contains(m, "no enabled projects") {
			summary = "尚未启用任何备份项目"
			explanation = "先添加项目并开启自动备份，再执行完整备份。"
		}
		if strings.Contains(m, "holds the lock") {
			summary = "已有备份或配置任务正在执行"
			explanation = "等当前任务结束后重试，避免同时修改同一份数据。"
		}
		set(phase, summary, explanation)
	case e.Level == "WARN":
		set(phaseFor(e.Project), "此步骤需要留意", "程序记录了一条提示，详细情况见原始记录。")
	case chineseMessage(m):
		set(phaseFor(e.Project), m, "")
	}
}
func chineseMessage(message string) bool {
	for _, r := range strings.TrimSpace(message) {
		return unicode.Is(unicode.Han, r)
	}
	return false
}
func phaseFor(scope string) string {
	switch scope {
	case "upload":
		return "upload"
	case "cleanup":
		return "cleanup"
	case "restore":
		return "restore"
	case "check", "dry-run":
		return "check"
	case "capacity", "run":
		return "prepare"
	default:
		return "archive"
	}
}
