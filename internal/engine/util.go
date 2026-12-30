// Package engine orchestrates backups and safe restores without sourcing configuration or shell scripts.
package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"backupmanager/internal/config"
)

type RunOptions struct {
	ProjectID         string
	DryRun, Automatic bool
}
type RestoreOptions struct {
	ProjectID, RunID, Date string
	Remote                 bool
}
type operationError struct {
	code int
	err  error
}

func (e *operationError) Error() string { return e.err.Error() }
func (e *operationError) Unwrap() error { return e.err }
func fail(code int, format string, args ...any) error {
	return &operationError{code, fmt.Errorf(format, args...)}
}

// ExitCode preserves the original command exit-code contract.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var e *operationError
	if errors.As(err, &e) {
		return e.code
	}
	if errors.Is(err, context.Canceled) {
		return 130
	}
	return 1
}

const version = "3.0.0-go"

var runIDPattern = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}$`)
var projectIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

func validRun(id string) bool {
	if !runIDPattern.MatchString(id) {
		return false
	}
	_, e := time.ParseInLocation("20060102-150405", id, time.Local)
	return e == nil
}
func validDate(d string) bool {
	if len(d) != 10 {
		return false
	}
	_, e := time.Parse("2006-01-02", d)
	return e == nil
}
func dateFromRun(id string) string { return id[:4] + "-" + id[4:6] + "-" + id[6:8] }
func intValue(d *config.Document, key string, fallback int) int {
	n, e := strconv.Atoi(d.Global[key])
	if e != nil {
		return fallback
	}
	return n
}
func lines(list []string) []string {
	var out []string
	for _, item := range list {
		out = append(out, strings.FieldsFunc(item, func(c rune) bool { return c == ',' || c == ' ' || c == '\t' || c == '\n' || c == '\r' })...)
	}
	return out
}
func scalar(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ", "\x00", " ").Replace(s)
}
func hashFile(path string) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return "", e
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func atomicWrite(path string, b []byte) error {
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".write-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	if e = os.Rename(f.Name(), path); e != nil {
		return e
	}
	if d, e := os.Open(filepath.Dir(path)); e == nil {
		defer d.Close()
		return d.Sync()
	}
	return nil
}
func readINI(path string) (map[string]map[string]string, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	return parseINI(b)
}
func parseINI(b []byte) (map[string]map[string]string, error) {
	if len(b) > 16<<20 {
		return nil, fmt.Errorf("manifest too large")
	}
	out := map[string]map[string]string{"": {}}
	sec := ""
	for _, raw := range strings.Split(string(b), "\n") {
		l := strings.TrimSpace(raw)
		if l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, ";") {
			continue
		}
		if strings.HasPrefix(l, "[") && strings.HasSuffix(l, "]") {
			sec = l[1 : len(l)-1]
			if _, ok := out[sec]; !ok {
				out[sec] = map[string]string{}
			}
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			return nil, fmt.Errorf("invalid manifest line")
		}
		out[sec][strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out, nil
}
func exists(path string) bool    { _, e := os.Lstat(path); return e == nil }
func plainFile(path string) bool { s, e := os.Lstat(path); return e == nil && s.Mode().IsRegular() }
func directorySize(path string) int64 {
	var size int64
	_ = filepath.WalkDir(path, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return nil
		}
		if d.Type().IsRegular() {
			if s, e := d.Info(); e == nil {
				size += s.Size()
			}
		}
		return nil
	})
	return size
}

type logWriter struct {
	mu       sync.Mutex
	out      io.Writer
	file     *os.File
	warnings int
}

func (l *logWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_, _ = l.file.Write(p)
	}
	if l.out != nil {
		return l.out.Write(p)
	}
	return len(p), nil
}
func (l *logWriter) log(level, scope, format string, args ...any) {
	if level == "WARN" {
		l.warnings++
	}
	fmt.Fprintf(l, "%s [%s] [%s] %s\n", time.Now().Format(time.RFC3339), level, scope, fmt.Sprintf(format, args...))
}
func newLogger(root, kind, id string, out io.Writer) (*logWriter, error) {
	dir := filepath.Join(root, "logs")
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	f, e := os.OpenFile(filepath.Join(dir, kind+"-"+id+".log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if e != nil {
		return nil, e
	}
	return &logWriter{out: out, file: f}, nil
}

type lock struct {
	file *os.File
	path string
}

func acquire(root, mode string) (*lock, error) {
	p := config.LockPath(root)
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		return nil, fail(8, "create lock directory: %v", e)
	}
	f, e := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, fail(8, "open operation lock: %v", e)
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		f.Close()
		return nil, fail(8, "another backup, restore, or configuration change holds the lock")
	}
	info := fmt.Sprintf("pid=%d\nmode=%s\nstart=%s\n", os.Getpid(), mode, time.Now().Format(time.RFC3339))
	if e = atomicWrite(p+".info", []byte(info)); e != nil {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
		return nil, fail(8, "write lock info: %v", e)
	}
	return &lock{f, p}, nil
}
func (l *lock) close() {
	os.Remove(l.path + ".info")
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	_ = l.file.Close()
}

// command gives each child its own process group so cancellation also terminates hook grandchildren.
func command(ctx context.Context, out io.Writer, env []string, name string, args ...string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	c := exec.CommandContext(ctx, name, args...)
	c.Stdout = out
	c.Stderr = out
	if env != nil {
		c.Env = append(os.Environ(), env...)
	}
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error {
		if c.Process == nil {
			return nil
		}
		e := syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
		if e == syscall.ESRCH {
			return os.ErrProcessDone
		}
		return e
	}
	c.WaitDelay = 2 * time.Second
	e := c.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return e
}
func capture(ctx context.Context, name string, args ...string) ([]byte, error) {
	var b synchronizedBuffer
	e := command(ctx, &b, nil, name, args...)
	return b.bytes(), e
}

// os/exec may write stdout and stderr concurrently.
type synchronizedBuffer struct {
	mu sync.Mutex
	b  []byte
}

func (b *synchronizedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.b = append(b.b, p...)
	return len(p), nil
}
func (b *synchronizedBuffer) bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.b...)
}
func retry(ctx context.Context, d *config.Document, l *logWriter, scope string, fn func() error) error {
	max := intValue(d, "retry_count", 3)
	if max < 1 {
		max = 1
	}
	delay := intValue(d, "retry_delay", 10)
	if delay < 0 {
		delay = 0
	}
	var err error
	for i := 0; i < max; i++ {
		if e := ctx.Err(); e != nil {
			return e
		}
		if err = fn(); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if i+1 == max {
			break
		}
		seconds := delay
		for j := 0; j < i && seconds < 300; j++ {
			seconds *= 2
		}
		if seconds > 300 {
			seconds = 300
		}
		l.log("WARN", scope, "attempt %d/%d failed; retry in %ds", i+1, max, seconds)
		timer := time.NewTimer(time.Duration(seconds) * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return err
}
func hook(ctx context.Context, d *config.Document, p config.Project, run, work, phase string, l *logWriter) error {
	cmd := strings.TrimSpace(p.Get(phase + "_hook"))
	if cmd == "" {
		return nil
	}
	seconds := intValue(d, "hook_timeout_seconds", 300)
	if seconds < 1 {
		seconds = 1
	}
	hctx, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer cancel()
	l.log("INFO", p.ID, "running %s hook", phase)
	env := []string{"BACKUP_PROJECT_ID=" + p.ID, "BACKUP_PROJECT_NAME=" + p.Get("name"), "BACKUP_SOURCE=" + p.Get("source"), "BACKUP_RUN_ID=" + run, "BACKUP_WORK_DIR=" + work, "BACKUP_PHASE=" + phase}
	// Configured commands are intentionally executable hook data; configuration parsing never executes them.
	if e := command(hctx, l, env, "bash", "-o", "pipefail", "-c", cmd); e != nil {
		l.log("ERROR", p.ID, "%s hook failed: %v", phase, e)
		return fail(7, "%s hook failed for %s: %v", phase, p.ID, e)
	}
	l.log("INFO", p.ID, "%s hook completed", phase)
	return nil
}
func sourceCheck(p config.Project) error {
	if e := safeParents(filepath.Clean(p.Get("source"))); e != nil {
		return fmt.Errorf("source cannot be safely restored: %w", e)
	}
	s, e := os.Lstat(filepath.Clean(p.Get("source")))
	if e != nil {
		return fmt.Errorf("source unavailable: %w", e)
	}
	if s.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("source is a symbolic link")
	}
	typ := p.Get("type")
	if typ == "" {
		typ = "dir"
	}
	if typ == "dir" && !s.IsDir() {
		return fmt.Errorf("source is not a directory")
	}
	if typ == "file" && !s.Mode().IsRegular() {
		return fmt.Errorf("source is not a regular file")
	}
	if typ != "dir" && typ != "file" {
		return fmt.Errorf("unsupported project type")
	}
	return nil
}
func load(root string) (*config.Document, error) {
	d, e := config.Load(root)
	if e != nil {
		return nil, fail(2, "configuration: %v", e)
	}
	return d, nil
}
func rootPath(root string) (string, error) {
	p, e := filepath.Abs(root)
	if e != nil {
		return "", e
	}
	return resolvedFuturePath(filepath.Clean(p))
}
