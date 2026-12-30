package webapi

import (
	"backupmanager/internal/config"
	"backupmanager/internal/engine"
	"backupmanager/internal/presentation"
	"backupmanager/internal/schedule"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

type Action struct {
	Action       string `json:"action"`
	ProjectID    string `json:"projectId,omitempty"`
	RunID        string `json:"runId,omitempty"`
	DryRun       bool   `json:"dryRun,omitempty"`
	Enabled      *bool  `json:"enabled,omitempty"`
	Time         string `json:"time,omitempty"`
	Confirmation string `json:"confirmation,omitempty"`
	Automatic    bool   `json:"-"`
}

func ValidateAction(root string, a Action) error {
	doc, err := config.Load(root)
	if err != nil {
		return err
	}
	p, exists := doc.Project(a.ProjectID)
	if a.ProjectID != "" && !exists {
		return fmt.Errorf("项目不存在")
	}
	switch a.Action {
	case "backup", "check", "remote-status", "rclone-install":
		return nil
	case "project-toggle":
		if !exists || a.Enabled == nil {
			return fmt.Errorf("请选择项目和启用状态")
		}
		return nil
	case "schedule":
		if !regexpTime(a.Time) {
			return fmt.Errorf("执行时间必须是 HH:MM")
		}
		return nil
	case "restore":
		if !exists || !runPattern.MatchString(a.RunID) || a.Confirmation != p.Get("name") {
			return fmt.Errorf("请输入完整项目名称确认恢复")
		}
		for _, s := range SnapshotList(doc.Global["backup_dir"]) {
			if s["id"] == a.RunID {
				for _, entry := range s["projects"].([]Map) {
					if entry["id"] == p.ID && entry["status"] == "ok" && entry["archive"] != "" {
						return nil
					}
				}
			}
		}
		return fmt.Errorf("快照中没有可恢复的归档")
	default:
		return fmt.Errorf("不支持此操作")
	}
}
func regexpTime(s string) bool { _, e := time.Parse("15:04", s); return e == nil && len(s) == 5 }

type Job struct {
	ID          string               `json:"id"`
	Action      string               `json:"action"`
	Status      string               `json:"status"`
	StartedAt   string               `json:"startedAt"`
	EndedAt     string               `json:"endedAt"`
	ExitCode    *int                 `json:"exitCode"`
	Output      string               `json:"output"`
	Args        []string             `json:"args"`
	Events      []presentation.Event `json:"events"`
	Title       string               `json:"title"`
	CurrentStep string               `json:"currentStep"`
	Summary     string               `json:"summary"`
}
type Jobs struct {
	mu     sync.Mutex
	list   []*Job
	active string
	root   string
	ctx    context.Context
	wg     sync.WaitGroup
}

func NewJobs(ctx context.Context, root string) *Jobs {
	return &Jobs{root: root, ctx: ctx, list: []*Job{}}
}
func randomID() string       { data := make([]byte, 16); rand.Read(data); return hex.EncodeToString(data) }
func (j *Jobs) Active() bool { j.mu.Lock(); defer j.mu.Unlock(); return j.active != "" }
func (j *Jobs) List() []Job {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := []Job{}
	for i := len(j.list) - 1; i >= 0; i-- {
		out = append(out, presentJob(*j.list[i], j.root))
	}
	return out
}
func (j *Jobs) Get(id string) (Job, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, job := range j.list {
		if job.ID == id {
			return presentJob(*job, j.root), true
		}
	}
	return Job{}, false
}

type jobWriter struct {
	jobs *Jobs
	job  *Job
}

func (w jobWriter) Write(b []byte) (int, error) {
	w.jobs.mu.Lock()
	defer w.jobs.mu.Unlock()
	w.job.Output += string(b)
	if len(w.job.Output) > 256*1024 {
		w.job.Output = w.job.Output[len(w.job.Output)-256*1024:]
	}
	return len(b), nil
}
func (j *Jobs) Start(a Action) (Job, error) {
	if err := ValidateAction(j.root, a); err != nil {
		return Job{}, err
	}
	j.mu.Lock()
	if j.active != "" {
		j.mu.Unlock()
		return Job{}, fmt.Errorf("已有任务正在运行，请等待完成")
	}
	job := &Job{ID: randomID(), Action: a.Action, Status: "running", StartedAt: time.Now().UTC().Format(time.RFC3339), Args: actionArgs(a)}
	j.active = job.ID
	j.list = append(j.list, job)
	if len(j.list) > 30 {
		j.list = j.list[1:]
	}
	copy := presentJob(*job, j.root)
	j.wg.Add(1)
	j.mu.Unlock()
	go func() {
		defer j.wg.Done()
		out := jobWriter{j, job}
		err := j.execute(a, out)
		code := engine.ExitCode(err)
		if err != nil {
			scope := a.Action
			if scope == "backup" {
				scope = "run"
			}
			fmt.Fprintf(out, "%s [ERROR] [%s] %s\n", time.Now().UTC().Format(time.RFC3339), scope, err.Error())
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		job.ExitCode = &code
		job.Status = "success"
		if err != nil {
			job.Status = "failed"
		}
		job.EndedAt = time.Now().UTC().Format(time.RFC3339)
		j.active = ""
	}()
	return copy, nil
}
func actionArgs(a Action) []string {
	args := []string{a.Action}
	if a.Action == "backup" {
		args = []string{"run"}
		if a.DryRun {
			args = append(args, "--dry-run")
		}
		if a.Automatic {
			args = append(args, "--automatic")
		}
		if a.ProjectID != "" {
			args = append(args, "--project", a.ProjectID)
		}
	}
	if a.Action == "restore" {
		args = []string{"restore", "--local", "--run", a.RunID, "--project", a.ProjectID}
	}
	return args
}
func (j *Jobs) execute(a Action, out io.Writer) error {
	switch a.Action {
	case "backup":
		return engine.Run(j.ctx, j.root, engine.RunOptions{ProjectID: a.ProjectID, DryRun: a.DryRun, Automatic: a.Automatic}, out)
	case "restore":
		return engine.Restore(j.ctx, j.root, engine.RestoreOptions{ProjectID: a.ProjectID, RunID: a.RunID}, out)
	case "check":
		return engine.Check(j.ctx, j.root, out)
	case "schedule":
		return schedule.Set(j.ctx, j.root, a.Time, out)
	case "remote-status":
		doc, e := config.Load(j.root)
		if e != nil {
			return e
		}
		data, e := rcloneCommand(j.ctx, j.root, "about", doc.Global["onedrive_remote"], "--json")
		if e == nil {
			fmt.Fprintln(out, string(data))
		}
		return e
	case "rclone-install":
		return InstallRclone(j.ctx, j.root, out)
	case "project-toggle":
		doc, e := config.Load(j.root)
		if e != nil {
			return e
		}
		_, e = config.SavePatch(j.root, config.Patch{Revision: doc.Revision, Project: &config.ProjectPatch{ID: a.ProjectID, Enabled: a.Enabled}})
		return e
	}
	return fmt.Errorf("不支持 %s", strings.TrimSpace(a.Action))
}
func (j *Jobs) Wait() { j.wg.Wait() }
