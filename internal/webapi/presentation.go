package webapi

import (
	"backupmanager/internal/config"
	"backupmanager/internal/presentation"
)

func projectNames(root string) map[string]string {
	names := map[string]string{}
	if doc, err := config.Load(root); err == nil {
		for _, p := range doc.Projects {
			names[p.ID] = p.Get("name")
		}
		for _, snapshot := range SnapshotList(doc.Global["backup_dir"]) {
			for _, archive := range snapshot["projects"].([]Map) {
				id := archive["id"].(string)
				if names[id] == "" {
					names[id] = archive["name"].(string)
				}
			}
		}
	}
	return names
}

func presentJob(job Job, root string) Job {
	titles := map[string]string{"backup": "备份任务", "check": "运行环境检查", "restore": "恢复文件", "remote-status": "云盘连接检查", "rclone-install": "安装云盘工具", "schedule": "修改定时计划", "project-toggle": "更新备份项目"}
	job.Title = titles[job.Action]
	if job.Title == "" {
		job.Title = "管理任务"
	}
	job.Events = presentation.ParseOutput(job.Output, projectNames(root))
	if len(job.Events) > 600 {
		job.Events = job.Events[len(job.Events)-600:]
	}
	job.CurrentStep = "正在启动任务"
	for i := len(job.Events) - 1; i >= 0; i-- {
		if job.Events[i].Kind != "detail" {
			job.CurrentStep = job.Events[i].Summary
			break
		}
	}
	switch job.Status {
	case "running":
		job.Summary = "任务进行中，完成的步骤会依次显示。"
	case "success":
		job.Summary = job.Title + "已完成"
	default:
		job.Summary = job.Title + "未全部完成，请检查失败步骤。"
	}
	for i := len(job.Events) - 1; i >= 0; i-- {
		if job.Events[i].Kind == "result" {
			job.Summary = job.Events[i].Summary
			break
		}
	}
	// A late failure must never retain an earlier successful check as the overall result.
	if job.Status == "failed" && (job.ExitCode == nil || *job.ExitCode != 10) {
		job.Summary = job.Title + "未全部完成，请检查失败步骤。"
	}
	return job
}
