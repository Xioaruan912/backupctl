package webapi

import (
	"archive/zip"
	"backupmanager/internal/config"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

func rclonePath(root string) (string, error) {
	if p := os.Getenv("RCLONE_BINARY"); p != "" {
		return p, nil
	}
	local := filepath.Join(root, "bin", "rclone")
	if safeRegular(local) {
		return local, nil
	}
	return exec.LookPath("rclone")
}
func rcloneCommand(ctx context.Context, root string, args ...string) ([]byte, error) {
	binary, err := rclonePath(root)
	if err != nil {
		return nil, fmt.Errorf("尚未安装 rclone，请先在云盘连接中安装")
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("rclone 操作失败: %s", strings.TrimSpace(stderr.String()))
	}
	return output, nil
}
func rcloneConfigPath() string {
	if p := os.Getenv("RCLONE_CONFIG"); p != "" {
		return p
	}
	dir, _ := os.UserConfigDir()
	return filepath.Join(dir, "rclone", "rclone.conf")
}
func RcloneStatus(ctx context.Context, root string) Map {
	result := Map{"installed": false, "version": "", "remotes": []string{}, "configPath": rcloneConfigPath(), "headless": os.Getenv("BACKUP_MANAGER_SCHEDULE_BACKEND") == "internal"}
	timeout, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if output, err := rcloneCommand(timeout, root, "version"); err == nil {
		result["installed"] = true
		result["version"] = strings.Split(strings.TrimSpace(string(output)), "\n")[0]
	}
	if result["installed"] == true {
		if output, err := rcloneCommand(timeout, root, "listremotes"); err == nil {
			remotes := []string{}
			for _, s := range strings.Fields(string(output)) {
				remotes = append(remotes, strings.TrimSuffix(s, ":"))
			}
			result["remotes"] = remotes
		}
	}
	return result
}
func download(ctx context.Context, url, path string, max int64) error {
	request, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	client := &http.Client{Timeout: 180 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return fmt.Errorf("下载失败: HTTP %d", response.StatusCode)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	n, err := io.Copy(f, io.LimitReader(response.Body, max+1))
	if n > max {
		return fmt.Errorf("下载文件超过大小限制")
	}
	return err
}
func InstallRclone(ctx context.Context, root string, out io.Writer) error {
	if _, err := rclonePath(root); err == nil {
		return fmt.Errorf("rclone 已安装，无需重复安装")
	}
	arch := runtime.GOARCH
	if arch != "amd64" && arch != "arm64" && arch != "arm" {
		return fmt.Errorf("暂不支持此 CPU 架构")
	}
	if runtime.GOOS != "linux" {
		return fmt.Errorf("自动安装当前支持 Linux")
	}
	temp, err := os.MkdirTemp("", "backup-rclone-install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	fmt.Fprintln(out, "从 rclone 官方下载站查询版本...")
	versionFile := filepath.Join(temp, "version")
	if err = download(ctx, "https://downloads.rclone.org/version.txt", versionFile, 4096); err != nil {
		return err
	}
	versionBytes, _ := os.ReadFile(versionFile)
	version := strings.TrimPrefix(strings.TrimSpace(string(versionBytes)), "rclone ")
	if !regexp.MustCompile(`^v\d+\.\d+\.\d+$`).MatchString(version) {
		return fmt.Errorf("下载站返回了无效版本")
	}
	name := fmt.Sprintf("rclone-%s-linux-%s.zip", version, arch)
	base := "https://downloads.rclone.org/" + version + "/"
	sumFile := filepath.Join(temp, "checksums")
	if err = download(ctx, base+"SHA256SUMS", sumFile, 1024*1024); err != nil {
		return err
	}
	sums, _ := os.ReadFile(sumFile)
	digest := ""
	for _, line := range strings.Split(string(sums), "\n") {
		parts := strings.Fields(line)
		if len(parts) == 2 && strings.TrimPrefix(parts[1], "*") == name {
			digest = parts[0]
		}
	}
	if digest == "" {
		return fmt.Errorf("未找到官方 SHA256 校验值")
	}
	fmt.Fprintf(out, "下载 %s，随后校验 SHA256...\n", version)
	archive := filepath.Join(temp, name)
	if err = download(ctx, base+name, archive, 128*1024*1024); err != nil {
		return err
	}
	if err = installRcloneArchive(archive, filepath.Join(root, "bin"), digest); err != nil {
		return err
	}
	fmt.Fprintln(out, "rclone 安装完成，可以开始连接云盘。")
	return nil
}
func installRcloneArchive(archive, binDir, digest string) error {
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	hash := sha256.New()
	_, err = io.Copy(hash, file)
	file.Close()
	if err != nil {
		return err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != digest {
		return fmt.Errorf("SHA256 校验失败，未安装")
	}
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer reader.Close()
	for _, entry := range reader.File {
		if filepath.Base(entry.Name) != "rclone" || entry.FileInfo().IsDir() {
			continue
		}
		if entry.UncompressedSize64 > 256*1024*1024 {
			return fmt.Errorf("可执行文件过大")
		}
		stream, err := entry.Open()
		if err != nil {
			return err
		}
		defer stream.Close()
		if err = os.MkdirAll(binDir, 0700); err != nil {
			return err
		}
		tmp, err := os.CreateTemp(binDir, ".rclone-")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		_, err = io.Copy(tmp, io.LimitReader(stream, 256*1024*1024+1))
		if err != nil {
			tmp.Close()
			return err
		}
		tmp.Chmod(0700)
		tmp.Sync()
		tmp.Close()
		return os.Rename(tmp.Name(), filepath.Join(binDir, "rclone"))
	}
	return fmt.Errorf("压缩包中没有 rclone 可执行文件")
}

type rcloneSession struct {
	ID, Name, Stage, State, OriginalHash string
	Question                             Map
	Created                              time.Time
}
type authorization struct {
	ID, URL, Token, Error string
	Ready                 bool
	cancel                context.CancelFunc
}
type RcloneService struct {
	root     string
	mu       sync.Mutex
	sessions map[string]*rcloneSession
	auth     *authorization
}

func NewRcloneService(root string) *RcloneService {
	return &RcloneService{root: root, sessions: map[string]*rcloneSession{}}
}
func fileHash(path string) string {
	data, _ := os.ReadFile(path)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}
func sanitizeQuestion(raw Map) Map {
	option, _ := raw["Option"].(map[string]any)
	if option == nil {
		option = Map{}
	}
	name, _ := option["Name"].(string)
	value := option["Default"]
	if option["IsPassword"] == true || strings.Contains(name, "token") || strings.Contains(name, "secret") {
		value = ""
	}
	examples := option["Examples"]
	if examples == nil {
		examples = []Map{}
	}
	return Map{"state": defaultAny(raw["State"], ""), "name": name, "help": defaultAny(option["Help"], ""), "default": defaultAny(value, ""), "examples": examples, "required": option["Required"] == true, "password": option["IsPassword"] == true || strings.Contains(name, "token"), "error": defaultAny(raw["Error"], "")}
}
func defaultAny(v, f any) any {
	if v == nil {
		return f
	}
	return v
}
func (s *RcloneService) Begin(ctx context.Context, name string) (Map, error) {
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`).MatchString(name) {
		return nil, fmt.Errorf("连接名称只能包含字母、数字、下划线或短横线")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := rcloneConfigPath()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if _, exists := metadata(data)[name]; exists {
		return nil, fmt.Errorf("该连接已存在，请使用其他名称，或选择已有连接")
	}
	if len(s.sessions) >= 8 {
		return nil, fmt.Errorf("未完成的连接过多，请重启界面后重试")
	}
	dir := filepath.Join(s.root, "cache")
	os.MkdirAll(dir, 0700)
	stage, err := os.CreateTemp(dir, ".rclone-config-")
	if err != nil {
		return nil, err
	}
	stage.Chmod(0600)
	stage.Write(data)
	stage.Close()
	session := &rcloneSession{ID: randomID(), Name: name, Stage: stage.Name(), OriginalHash: fmt.Sprintf("%x", sha256.Sum256(data)), Created: time.Now()}
	output, err := rcloneCommand(ctx, s.root, "config", "create", name, "onedrive", "config_is_local", "false", "--non-interactive", "--config", session.Stage)
	if err != nil {
		os.Remove(session.Stage)
		return nil, fmt.Errorf("连接初始化失败，请检查 rclone 版本")
	}
	s.sessions[session.ID] = session
	return s.apply(session, output)
}
func (s *RcloneService) Continue(ctx context.Context, id, result, authID string) (Map, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session := s.sessions[id]
	if session == nil || time.Since(session.Created) > 30*time.Minute {
		return nil, fmt.Errorf("授权步骤已过期，请重新连接")
	}
	if session.State == "__commit__" {
		return s.apply(session, []byte(`{"State":""}`))
	}
	if authID != "" {
		if s.auth == nil || s.auth.ID != authID || !s.auth.Ready {
			return nil, fmt.Errorf("浏览器授权尚未完成")
		}
		result = s.auth.Token
	}
	if len(result) > 64*1024 {
		return nil, fmt.Errorf("授权内容过长")
	}
	output, err := rcloneCommand(ctx, s.root, "config", "update", session.Name, "--continue", "--state", session.State, "--result", result, "--non-interactive", "--config", session.Stage)
	if err != nil {
		return nil, fmt.Errorf("授权回答未被接受，请核对授权结果或重新连接")
	}
	return s.apply(session, output)
}
func (s *RcloneService) apply(session *rcloneSession, output []byte) (Map, error) {
	raw := Map{}
	if len(bytes.TrimSpace(output)) > 0 {
		if err := json.Unmarshal(output, &raw); err != nil {
			return nil, fmt.Errorf("无法读取 rclone 配置步骤")
		}
	}
	question := sanitizeQuestion(raw)
	session.State, _ = question["state"].(string)
	question["sessionId"] = session.ID
	question["remote"] = session.Name
	question["complete"] = session.State == ""
	session.Question = question
	if session.State == "" {
		unlock, err := cloudConfigLock(s.root)
		if err != nil {
			session.State = "__commit__"
			return nil, err
		}
		defer unlock()
		path := rcloneConfigPath()
		if fileHash(path) != session.OriginalHash {
			return nil, fmt.Errorf("云盘配置在授权期间发生变化，请重新连接，避免覆盖已有设置")
		}
		data, err := os.ReadFile(session.Stage)
		if err != nil {
			return nil, err
		}
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
		if prior, err := os.ReadFile(path); err == nil {
			if err = os.WriteFile(path+".web.bak", prior, 0600); err != nil {
				return nil, err
			}
		}
		temp, err := os.CreateTemp(filepath.Dir(path), ".rclone-save-")
		if err != nil {
			return nil, err
		}
		defer os.Remove(temp.Name())
		temp.Chmod(0600)
		if _, err = temp.Write(data); err != nil {
			temp.Close()
			return nil, err
		}
		temp.Sync()
		temp.Close()
		if err = os.Rename(temp.Name(), path); err != nil {
			return nil, err
		}
		os.Remove(session.Stage)
		delete(s.sessions, session.ID)
	}
	return question, nil
}

type authWriter struct {
	s    *RcloneService
	body strings.Builder
	auth *authorization
}

func (w *authWriter) Write(data []byte) (int, error) {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	if w.auth == nil {
		w.auth = w.s.auth
	}
	if w.auth != w.s.auth {
		return len(data), nil
	}
	if w.body.Len() < 128*1024 {
		w.body.Write(data)
	}
	text := w.body.String()
	if w.s.auth != nil {
		if url := regexp.MustCompile(`http://(?:127\.0\.0\.1|localhost):53682/[^\s]+`).FindString(text); url != "" {
			w.s.auth.URL = strings.TrimRight(url, ".,")
		}
		if matches := regexp.MustCompile(`(?s)--->\s*(.+?)\s*<---`).FindStringSubmatch(text); len(matches) > 1 {
			w.s.auth.Token = strings.TrimSpace(matches[1])
			w.s.auth.Ready = true
		}
	}
	return len(data), nil
}
func (s *RcloneService) StartAuth() (Map, error) {
	s.mu.Lock()
	if s.auth != nil && !s.auth.Ready && s.auth.Error == "" {
		s.mu.Unlock()
		return nil, fmt.Errorf("已有授权正在进行")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	auth := &authorization{ID: randomID(), cancel: cancel}
	s.auth = auth
	s.mu.Unlock()
	path, err := rclonePath(s.root)
	if err != nil {
		cancel()
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, "authorize", "onedrive", "--auth-no-open-browser")
	writer := &authWriter{s: s, auth: auth}
	cmd.Stdout = writer
	cmd.Stderr = writer
	if err = cmd.Start(); err != nil {
		cancel()
		s.mu.Lock()
		auth.Error = "无法启动授权"
		s.mu.Unlock()
		return nil, err
	}
	go func() {
		err := cmd.Wait()
		cancel()
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil && !auth.Ready {
			auth.Error = "授权未完成或已超时，可重试或粘贴其他设备的授权结果"
		}
	}()
	return Map{"id": auth.ID, "url": "", "ready": false}, nil
}
func (s *RcloneService) AuthStatus(id string) (Map, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.auth == nil || s.auth.ID != id {
		return nil, fmt.Errorf("授权不存在")
	}
	return Map{"id": id, "url": s.auth.URL, "ready": s.auth.Ready, "error": s.auth.Error}, nil
}
func (s *RcloneService) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, session := range s.sessions {
		os.Remove(session.Stage)
	}
	if s.auth != nil && s.auth.cancel != nil {
		s.auth.cancel()
	}
}
func VerifyRemote(ctx context.Context, root, remote string, upload bool) (Map, error) {
	unlock, err := cloudConfigLock(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if !regexp.MustCompile(`^[A-Za-z0-9_-]+:[^\r\n\x00]*$`).MatchString(remote) || strings.Contains(remote, "..") {
		return nil, fmt.Errorf("请选择有效的云盘连接与文件夹")
	}
	name := strings.SplitN(remote, ":", 2)[0]
	status := RcloneStatus(ctx, root)
	found := false
	for _, n := range status["remotes"].([]string) {
		if n == name {
			found = true
		}
	}
	if !found {
		return nil, fmt.Errorf("云盘连接不存在")
	}
	output, err := rcloneCommand(ctx, root, "about", remote, "--json")
	if err != nil {
		return nil, err
	}
	capacity := Map{}
	if err = json.Unmarshal(output, &capacity); err != nil {
		return nil, err
	}
	result := Map{"connected": true, "capacity": capacity, "uploadVerified": false, "checkedAt": time.Now().UTC().Format(time.RFC3339)}
	if !upload {
		return result, nil
	}
	temp, err := os.CreateTemp("", "backup-upload-test-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(temp.Name())
	temp.Chmod(0600)
	payload := []byte("Backup Manager connection test " + randomID() + "\n")
	temp.Write(payload)
	temp.Close()
	remoteFile := strings.TrimRight(remote, "/") + "/.backup-manager-test-" + randomID() + ".txt"
	if _, err = rcloneCommand(ctx, root, "copyto", temp.Name(), remoteFile); err != nil {
		return nil, err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, e := rcloneCommand(cleanup, root, "deletefile", remoteFile); e != nil {
			result["cleanupWarning"] = "验证成功，但测试文件删除失败：" + remoteFile
		}
	}()
	downloaded, err := rcloneCommand(ctx, root, "cat", remoteFile)
	if err != nil {
		return nil, err
	}
	if sha256.Sum256(downloaded) != sha256.Sum256(payload) {
		return nil, fmt.Errorf("上传后下载校验不一致")
	}
	result["uploadVerified"] = true
	return result, nil
}

func cloudConfigLock(root string) (func(), error) {
	path := config.LockPath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, config.ErrLocked
	}
	return func() { syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, nil
}
