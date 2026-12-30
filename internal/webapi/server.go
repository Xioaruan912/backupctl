package webapi

import (
	"backupmanager/internal/config"
	"backupmanager/internal/schedule"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Options struct {
	Context      context.Context
	AllowRemote  bool
	Token        string
	OnShutdown   func()
	AllowedHosts []string
}
type Server struct {
	root          string
	assets        fs.FS
	opts          Options
	csrf, session string
	jobs          *Jobs
	rclone        *RcloneService
	saveMu        sync.Mutex
	loginMu       sync.Mutex
	failures      int
	lastFailure   time.Time
	password      *passwordRecord
	compressed    sync.Map
}

func NewServer(root string, assets fs.FS, opts Options) (*Server, error) {
	if opts.Context == nil {
		opts.Context = context.Background()
	}
	password, err := readPassword(root)
	if err != nil {
		return nil, err
	}
	if opts.AllowRemote && opts.Token == "" && password == nil {
		return nil, fmt.Errorf("非本地监听必须先设置访问口令或 BACKUP_WEB_TOKEN")
	}
	return &Server{root: root, assets: assets, opts: opts, password: password, csrf: randomID() + randomID(), session: randomID() + randomID(), jobs: NewJobs(opts.Context, root), rclone: NewRcloneService(root)}, nil
}
func (s *Server) Close() { s.rclone.Close() }
func respond(w http.ResponseWriter, code int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(data)
}
func apiError(w http.ResponseWriter, err error, code int) {
	if code == 0 {
		code = config.ErrorStatus(err)
		if code == 0 {
			code = 400
		}
	}
	respond(w, code, Map{"error": err.Error()})
}
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(v); err != nil {
		return fmt.Errorf("请求格式无效")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return fmt.Errorf("请求中有多余内容")
	}
	return nil
}
func (s *Server) authenticated(r *http.Request) bool {
	if s.opts.Token == "" && s.password == nil {
		return true
	}
	cookie, err := r.Cookie("backup_session")
	return err == nil && subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(s.session)) == 1
}
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		hostname := host
		if h, _, e := net.SplitHostPort(host); e == nil {
			hostname = h
		}
		allowedHost := hostname == "localhost" || hostname == "127.0.0.1" || hostname == "::1"
		for _, allowed := range s.opts.AllowedHosts {
			if strings.EqualFold(hostname, allowed) {
				allowedHost = true
			}
		}
		if !s.opts.AllowRemote && !allowedHost {
			apiError(w, fmt.Errorf("仅允许 localhost 访问"), 403)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'")
		api := strings.HasPrefix(r.URL.Path, "/api/")
		if api {
			w.Header().Set("Cache-Control", "no-store")
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			origin, e := url.Parse(r.Header.Get("Origin"))
			if e != nil || origin.Host != host || (origin.Scheme != "http" && origin.Scheme != "https") {
				apiError(w, fmt.Errorf("请求来源不受信任"), 403)
				return
			}
			if r.URL.Path != "/api/login" && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(s.csrf)) != 1 {
				apiError(w, fmt.Errorf("操作凭证已失效，请刷新"), 403)
				return
			}
		}
		if r.URL.Path == "/api/session" && r.Method == "GET" {
			respond(w, 200, Map{"required": s.opts.Token != "" || s.password != nil, "authenticated": s.authenticated(r)})
			return
		}
		if r.URL.Path == "/api/login" && r.Method == "POST" {
			s.login(w, r)
			return
		}
		if api && !s.authenticated(r) {
			apiError(w, fmt.Errorf("请输入访问密码登录"), 401)
			return
		}
		if !api {
			if r.Method != "GET" && r.Method != "HEAD" {
				w.WriteHeader(405)
				return
			}
			path := strings.TrimPrefix(r.URL.Path, "/")
			if path == "" {
				path = "index.html"
			}
			if _, err := fs.Stat(s.assets, path); err != nil {
				path = "index.html"
			}
			data, err := fs.ReadFile(s.assets, path)
			if err != nil {
				http.Error(w, "界面尚未构建", 503)
				return
			}
			if strings.HasPrefix(path, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			switch filepath.Ext(path) {
			case ".html":
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
			case ".js":
				w.Header().Set("Content-Type", "text/javascript")
			case ".css":
				w.Header().Set("Content-Type", "text/css")
			case ".woff2":
				w.Header().Set("Content-Type", "font/woff2")
			case ".svg":
				w.Header().Set("Content-Type", "image/svg+xml")
			}
			if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") && (strings.HasSuffix(path, ".js") || strings.HasSuffix(path, ".css") || strings.HasSuffix(path, ".html")) {
				w.Header().Set("Vary", "Accept-Encoding")
				w.Header().Set("Content-Encoding", "gzip")
				if cached, ok := s.compressed.Load(path); ok {
					data = cached.([]byte)
				} else {
					var buffer bytes.Buffer
					compressor := gzip.NewWriter(&buffer)
					compressor.Write(data)
					compressor.Close()
					data = buffer.Bytes()
					s.compressed.Store(path, data)
				}
			}
			w.Write(data)
			return
		}
		s.api(w, r)
	})
}
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Token string `json:"token"`
	}
	if err := decode(w, r, &input); err != nil {
		apiError(w, err, 400)
		return
	}
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if time.Since(s.lastFailure) > time.Minute {
		s.failures = 0
	}
	if s.failures >= 10 {
		apiError(w, fmt.Errorf("尝试过于频繁，请一分钟后重试"), 429)
		return
	}
	submitted := sha256.Sum256([]byte(input.Token))
	expected := sha256.Sum256([]byte(s.opts.Token))
	accepted := s.opts.Token == "" && s.password == nil
	if s.opts.Token != "" {
		accepted = subtle.ConstantTimeCompare(submitted[:], expected[:]) == 1
	} else if s.password != nil {
		accepted = s.password.verify(input.Token)
	}
	if !accepted {
		s.failures++
		s.lastFailure = time.Now()
		apiError(w, fmt.Errorf("访问密码不正确"), 401)
		return
	}
	s.failures = 0
	http.SetCookie(w, &http.Cookie{Name: "backup_session", Value: s.session, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil || trustedProxyHTTPS(r)})
	respond(w, 200, Map{"authenticated": true})
}
func (s *Server) api(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	stop := context.AfterFunc(s.opts.Context, cancel)
	defer stop()
	switch {
	case strings.HasPrefix(r.URL.Path, "/api/snapshots/") && r.Method == "GET":
		s.snapshotFiles(w, r, ctx)
	case r.URL.Path == "/api/overview" && r.Method == "GET":
		data, err := ReadOverview(s.root)
		if err != nil {
			apiError(w, err, 503)
			return
		}
		data["csrf"] = s.csrf
		data["jobs"] = s.jobs.List()
		respond(w, 200, data)
	case r.URL.Path == "/api/logs" && r.Method == "GET":
		data, err := ReadLogs(s.root, r.URL.Query().Get("file"), 180)
		if err != nil {
			apiError(w, err, 404)
			return
		}
		respond(w, 200, data)
	case strings.HasPrefix(r.URL.Path, "/api/jobs/") && r.Method == "GET":
		data, ok := s.jobs.Get(strings.TrimPrefix(r.URL.Path, "/api/jobs/"))
		if !ok {
			apiError(w, fmt.Errorf("任务不存在"), 404)
			return
		}
		respond(w, 200, data)
	case r.URL.Path == "/api/actions" && r.Method == "POST":
		var action Action
		if err := decode(w, r, &action); err != nil {
			apiError(w, err, 400)
			return
		}
		job, err := s.jobs.Start(action)
		if err != nil {
			code := 400
			if s.jobs.Active() {
				code = 409
			}
			apiError(w, err, code)
			return
		}
		respond(w, 202, job)
	case r.URL.Path == "/api/config" && r.Method == "POST":
		s.saveMu.Lock()
		defer s.saveMu.Unlock()
		if s.jobs.Active() {
			apiError(w, fmt.Errorf("任务正在运行，完成后再保存配置"), 409)
			return
		}
		var patch config.Patch
		if err := decode(w, r, &patch); err != nil {
			apiError(w, err, 400)
			return
		}
		result, err := config.SavePatch(s.root, patch)
		if err != nil {
			apiError(w, err, 0)
			return
		}
		respond(w, 200, result)
	case r.URL.Path == "/api/shutdown" && r.Method == "POST":
		if s.jobs.Active() {
			apiError(w, fmt.Errorf("任务正在运行，请完成后再关闭"), 409)
			return
		}
		respond(w, 200, Map{"message": "已保存配置会继续生效"})
		if s.opts.OnShutdown != nil {
			go func() { time.Sleep(150 * time.Millisecond); s.opts.OnShutdown() }()
		}
	case r.URL.Path == "/api/rclone/status" && r.Method == "GET":
		respond(w, 200, RcloneStatus(ctx, s.root))
	case r.URL.Path == "/api/rclone/config/start" && r.Method == "POST":
		var input struct {
			Name string `json:"name"`
		}
		if err := decode(w, r, &input); err != nil {
			apiError(w, err, 400)
			return
		}
		result, err := s.rclone.Begin(ctx, input.Name)
		if err != nil {
			apiError(w, err, 400)
			return
		}
		respond(w, 200, result)
	case r.URL.Path == "/api/rclone/config/continue" && r.Method == "POST":
		var input struct {
			SessionID       string `json:"sessionId"`
			Result          string `json:"result"`
			AuthorizationID string `json:"authorizationId"`
		}
		if err := decode(w, r, &input); err != nil {
			apiError(w, err, 400)
			return
		}
		result, err := s.rclone.Continue(ctx, input.SessionID, input.Result, input.AuthorizationID)
		if err != nil {
			apiError(w, err, 400)
			return
		}
		respond(w, 200, result)
	case r.URL.Path == "/api/rclone/authorize" && r.Method == "POST":
		result, err := s.rclone.StartAuth()
		if err != nil {
			apiError(w, err, 400)
			return
		}
		respond(w, 200, result)
	case strings.HasPrefix(r.URL.Path, "/api/rclone/authorize/") && r.Method == "GET":
		result, err := s.rclone.AuthStatus(strings.TrimPrefix(r.URL.Path, "/api/rclone/authorize/"))
		if err != nil {
			apiError(w, err, 404)
			return
		}
		respond(w, 200, result)
	case r.URL.Path == "/api/rclone/verify" && r.Method == "POST":
		var input struct {
			Remote string `json:"remote"`
			Upload bool   `json:"upload"`
		}
		if err := decode(w, r, &input); err != nil {
			apiError(w, err, 400)
			return
		}
		result, err := VerifyRemote(ctx, s.root, input.Remote, input.Upload)
		if err != nil {
			apiError(w, err, 400)
			return
		}
		respond(w, 200, result)
	default:
		apiError(w, fmt.Errorf("接口不存在"), 404)
	}
}
func scheduleOverview(root string) Map {
	status, err := schedule.Read(root)
	enabled := any(status.Enabled)
	state := "inactive"
	if status.Enabled {
		state = "active"
	}
	if err != nil {
		enabled = nil
		state = "unknown"
	}
	return Map{"time": defaultString(status.Time, "03:30"), "timezone": serverTimezone(), "enabled": enabled, "state": state, "nextRun": status.NextRun, "configured": status.Installed, "backend": status.Backend}
}

func serverTimezone() string {
	if zone := os.Getenv("TZ"); zone != "" {
		return zone
	}
	if data, err := os.ReadFile("/etc/timezone"); err == nil && strings.TrimSpace(string(data)) != "" {
		return strings.TrimSpace(string(data))
	}
	if path, err := os.Readlink("/etc/localtime"); err == nil {
		if index := strings.Index(path, "zoneinfo/"); index >= 0 {
			return path[index+9:]
		}
	}
	zone, _ := time.Now().Zone()
	return zone
}
func (s *Server) internalScheduler(ctx context.Context) {
	if os.Getenv("BACKUP_MANAGER_SCHEDULE_BACKEND") != "internal" {
		return
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			status, err := schedule.Read(s.root)
			if err != nil || !status.Enabled {
				continue
			}
			day, due, err := scheduledDayDue(s.root, status.Time, time.Now())
			if err == nil && due && !s.jobs.Active() && !lockActive(s.root) {
				if _, err := s.jobs.Start(Action{Action: "backup", Automatic: true}); err == nil {
					markScheduledDay(s.root, day)
				}
			}
		}
	}
}

func scheduledDayDue(root, hhmm string, now time.Time) (string, bool, error) {
	if !regexpTime(hhmm) {
		return "", false, fmt.Errorf("无效的计划时间")
	}
	day := now.Format("2006-01-02")
	if now.Format("15:04") < hhmm {
		return day, false, nil
	}
	previous, err := os.ReadFile(filepath.Join(root, "state", "scheduled-last-day"))
	if err != nil && !os.IsNotExist(err) {
		return "", false, err
	}
	return day, strings.TrimSpace(string(previous)) != day, nil
}

func markScheduledDay(root, day string) error {
	dir := filepath.Join(root, "state")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".scheduled-day-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	f.Chmod(0600)
	if _, err = f.WriteString(day); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	f.Close()
	return os.Rename(f.Name(), filepath.Join(dir, "scheduled-last-day"))
}
func Serve(parent context.Context, root, listen string, noOpen bool, out io.Writer) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	assets, err := fs.Sub(embeddedAssets(), "dist")
	if err != nil {
		return err
	}
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("监听地址无效")
	}
	local := host == "127.0.0.1" || host == "localhost" || host == "::1"
	allowed := []string{}
	if publicHost := os.Getenv("BACKUP_WEB_PUBLIC_HOST"); publicHost != "" {
		allowed = append(allowed, publicHost)
	}
	server, err := NewServer(root, assets, Options{Context: ctx, AllowRemote: !local, Token: os.Getenv("BACKUP_WEB_TOKEN"), OnShutdown: cancel, AllowedHosts: allowed})
	if err != nil {
		return err
	}
	defer server.Close()
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	httpServer := &http.Server{Handler: server.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384, BaseContext: func(net.Listener) context.Context { return ctx }}
	url := "http://" + listen
	fmt.Fprintf(out, "\nBackup Manager Go 配置界面: %s\n配置保存在 %s\nCtrl+C 或界面关闭按钮结束服务。\n", url, filepath.Join(root, "backup.conf"))
	if !noOpen && (os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "") {
		cmd := exec.Command("xdg-open", url)
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
		if cmd.Start() == nil {
			go cmd.Wait()
		}
	} else if local {
		_, port, _ := net.SplitHostPort(listen)
		fmt.Fprintf(out, "远程访问：ssh -L %s:127.0.0.1:%s 用户@服务器\n", port, port)
	}
	go server.internalScheduler(ctx)
	done := make(chan error, 1)
	go func() { done <- httpServer.Serve(listener) }()
	select {
	case err = <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		httpServer.Shutdown(shutdown)
		server.jobs.Wait()
		return nil
	}
}
