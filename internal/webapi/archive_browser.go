package webapi

import (
	"archive/tar"
	"backupmanager/internal/config"
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Each request scans afresh, so deletion or replacement never leaves a stale index.
// Limits include implicit directories and the entire expanded gzip stream.
const archiveIndexLimit = 100000
const archiveResponseLimit = 1000
const archiveExpandedLimit int64 = 8 << 30
const archiveNameLimit = 32 << 20
const archiveScanTimeout = 15 * time.Second

var browserProjectPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
var errArchiveLimit = errors.New("归档扫描达到安全上限（最多 100000 项、解压 8 GiB、路径索引 32 MiB、15 秒）；当前结果不完整且未完成完整性校验")

type ArchiveEntry struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Type       string `json:"type"`
	SizeBytes  int64  `json:"sizeBytes"`
	ModifiedAt string `json:"modifiedAt,omitempty"`
	LinkTarget string `json:"linkTarget,omitempty"`
}
type ArchiveListing struct {
	RunID      string         `json:"runId"`
	ProjectID  string         `json:"projectId"`
	Path       string         `json:"path"`
	Entries    []ArchiveEntry `json:"entries"`
	TotalFiles int64          `json:"totalFiles"`
	TotalBytes int64          `json:"totalBytes"`
	Truncated  bool           `json:"truncated"`
	Message    string         `json:"message,omitempty"`
}
type archiveBrowseError struct {
	status int
	err    error
}

func (e *archiveBrowseError) Error() string { return e.err.Error() }
func browseError(status int, message string) error {
	return &archiveBrowseError{status, errors.New(message)}
}

// openArchiveFile refuses every symlink component, including trusted-root ancestors.
// Walking with openat and O_NOFOLLOW also prevents path swaps between checks and open.
func openArchiveFile(filename string) (*os.File, error) {
	absolute, err := filepath.Abs(filename)
	if err != nil {
		return nil, err
	}
	components := strings.Split(strings.TrimPrefix(filepath.Clean(absolute), "/"), "/")
	fd, err := syscall.Open("/", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	for i, component := range components {
		flags := syscall.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC | syscall.O_NONBLOCK
		if i < len(components)-1 {
			flags |= syscall.O_DIRECTORY
		}
		next, openErr := syscall.Openat(fd, component, flags, 0)
		syscall.Close(fd)
		if openErr != nil {
			return nil, openErr
		}
		fd = next
	}
	file := os.NewFile(uintptr(fd), absolute)
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		file.Close()
		return nil, fmt.Errorf("只能读取普通归档文件")
	}
	return file, nil
}
func browserPath(raw string, rootOK bool) (string, error) {
	if len(raw) > 4096 || strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, "\\\x00\r\n") {
		return "", browseError(400, "归档路径无效")
	}
	for _, part := range strings.Split(raw, "/") {
		if part == ".." {
			return "", browseError(400, "归档路径不能跨出项目目录")
		}
	}
	clean := path.Clean(raw)
	if clean == "." {
		if rootOK {
			return "", nil
		}
		return "", browseError(400, "归档文件路径不能为空")
	}
	return clean, nil
}
func archiveManifest(store, runID, projectID string) (*os.File, error) {
	runTime, err := time.Parse("20060102-150405", runID)
	if err != nil || !runPattern.MatchString(runID) || !browserProjectPattern.MatchString(projectID) {
		return nil, browseError(400, "运行或项目标识无效")
	}
	runDir := filepath.Join(store, runTime.Format("2006-01-02"), runID)
	file, err := openArchiveFile(filepath.Join(runDir, "manifest.conf"))
	if err != nil {
		return nil, browseError(404, "快照不存在或路径不安全")
	}
	defer file.Close()
	// Manifest size is bounded before allocation; parse errors are never ignored.
	data, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return nil, browseError(400, "快照清单损坏或过大")
	}
	sections := map[string]map[string]string{}
	section := ""
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSpace(line[1 : len(line)-1])
			if _, exists := sections[section]; exists {
				return nil, browseError(400, "快照清单包含重复段")
			}
			sections[section] = map[string]string{}
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || section == "" || key == "" {
			return nil, browseError(400, "快照清单格式无效")
		}
		if _, exists := sections[section][key]; exists {
			return nil, browseError(400, "快照清单包含重复字段")
		}
		sections[section][key] = strings.TrimSpace(value)
	}
	if scanner.Err() != nil || sections["manifest"]["run_id"] != runID {
		return nil, browseError(400, "快照清单与运行标识不符")
	}
	project, ok := sections["project:"+projectID]
	if !ok {
		return nil, browseError(404, "项目不在此快照中")
	}
	archiveName, err := browserPath(project["archive"], false)
	if err != nil {
		return nil, err
	}
	file, err = openArchiveFile(filepath.Join(runDir, filepath.FromSlash(archiveName)))
	if err != nil {
		return nil, browseError(404, "本地归档不存在或路径不安全")
	}
	return file, nil
}

type archiveScanReader struct {
	ctx           context.Context
	reader        io.Reader
	remaining     int64
	total         int64
	trailingZeros int64
}

func (r *archiveScanReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.remaining <= 0 {
		return 0, errArchiveLimit
	}
	if int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}
	n, err := r.reader.Read(p)
	r.remaining -= int64(n)
	r.total += int64(n)
	zeros := 0
	for zeros < n && p[n-1-zeros] == 0 {
		zeros++
	}
	if zeros < n {
		r.trailingZeros = int64(zeros)
	} else {
		r.trailingZeros += int64(zeros)
	}
	return n, err
}
func scanArchive(ctx context.Context, file io.Reader, listing *ArchiveListing, maxEntries int, maxBytes int64) error {
	gz, err := gzip.NewReader(&archiveScanReader{ctx: ctx, reader: file, remaining: maxBytes})
	if err != nil {
		return err
	}
	defer gz.Close()
	expanded := &archiveScanReader{ctx: ctx, reader: gz, remaining: maxBytes}
	tr := tar.NewReader(expanded)
	// PAX sparse files generate logical hole bytes inside tar.Reader rather
	// than reading gzip. Bound and cancel that reader as well as the gzip stream.
	body := &archiveScanReader{ctx: ctx, reader: tr, remaining: maxBytes}
	logicalBytes := int64(0)
	index := map[string]ArchiveEntry{}
	explicit := map[string]bool{}
	nameBytes := 0
	headerCount := 0
	add := func(entry ArchiveEntry) error {
		old, exists := index[entry.Path]
		if exists {
			if old.Type != "directory" || entry.Type != "directory" {
				return fmt.Errorf("归档包含重复路径或非目录父路径: %s", entry.Path)
			}
			index[entry.Path] = entry
			return nil
		}
		if len(index) >= maxEntries || nameBytes+len(entry.Path)+len(entry.LinkTarget) > archiveNameLimit {
			return errArchiveLimit
		}
		nameBytes += len(entry.Path) + len(entry.LinkTarget)
		index[entry.Path] = entry
		return nil
	}
	partial := false
	completeTarEnd := false
	for {
		beforeHeader := expanded.total
		header, readErr := tr.Next()
		if readErr == io.EOF {
			completeTarEnd = expanded.total-beforeHeader >= 1024
			break
		}
		if readErr != nil {
			err = readErr
			break
		}
		headerCount++
		if headerCount > maxEntries {
			err = errArchiveLimit
			break
		}
		if header.Size < 0 {
			return fmt.Errorf("归档文件大小无效")
		}
		// Subtraction avoids overflowing on attacker-controlled logical sizes.
		if header.Size > maxBytes-logicalBytes {
			err = errArchiveLimit
			break
		}
		logicalBytes += header.Size
		name, nameErr := browserPath(header.Name, true)
		if nameErr != nil {
			return nameErr
		}
		kind := ""
		switch header.Typeflag {
		case tar.TypeDir:
			kind = "directory"
		case tar.TypeReg, tar.TypeRegA:
			kind = "file"
		case tar.TypeSymlink:
			kind = "symlink"
		case tar.TypeLink:
			kind = "file"
		default:
			return fmt.Errorf("归档包含不支持的文件类型")
		}
		if name == "" {
			if kind != "directory" {
				return fmt.Errorf("归档根路径不是目录")
			}
			continue
		}
		if explicit[name] && kind != "directory" {
			return fmt.Errorf("归档包含重复文件路径")
		}
		explicit[name] = true
		if len(header.Linkname) > 4096 || strings.ContainsAny(header.Linkname, "\x00\r\n") {
			return fmt.Errorf("归档链接目标无效")
		}
		entry := ArchiveEntry{Name: path.Base(name), Path: name, Type: kind, SizeBytes: header.Size}
		if kind != "file" {
			entry.SizeBytes = 0
		}
		if !header.ModTime.IsZero() {
			entry.ModifiedAt = header.ModTime.UTC().Format(time.RFC3339)
		}
		if header.Typeflag == tar.TypeSymlink || header.Typeflag == tar.TypeLink {
			entry.LinkTarget = header.Linkname
		}
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if old, exists := index[parent]; exists {
				if old.Type != "directory" {
					return fmt.Errorf("归档文件穿过符号链接或非目录: %s", parent)
				}
			} else if err = add(ArchiveEntry{Name: path.Base(parent), Path: parent, Type: "directory"}); err != nil {
				break
			}
		}
		if err != nil {
			break
		}
		if err = add(entry); err != nil {
			break
		}
		if kind == "file" {
			listing.TotalFiles++
		}
		if header.Typeflag == tar.TypeReg || header.Typeflag == tar.TypeRegA {
			listing.TotalBytes += header.Size
		}
		// Drain each body to check truncation, even for the last listed entry.
		if _, err = io.Copy(io.Discard, body); err != nil {
			break
		}
	}
	if err == nil {
		_, err = io.Copy(io.Discard, expanded)
	} // gzip CRC and trailer validation.
	// archive/tar permits EOF immediately after a payload; enforce tar's two
	// zero records so a truncated tar rewrapped in valid gzip cannot pass.
	if err == nil && (!completeTarEnd || expanded.total%512 != 0 || expanded.trailingZeros < 1024) {
		return fmt.Errorf("归档缺少完整 tar 结束记录")
	}
	if errors.Is(err, errArchiveLimit) || errors.Is(err, context.DeadlineExceeded) && ctx.Err() != nil {
		partial = true
		listing.Truncated = true
		listing.Message = errArchiveLimit.Error()
	} else if err != nil {
		return err
	}
	if listing.Path != "" {
		selected, exists := index[listing.Path]
		if !exists {
			if partial {
				return nil
			}
			return browseError(404, "归档目录不存在")
		}
		if selected.Type != "directory" {
			return browseError(400, "只能浏览归档目录，符号链接不会被跟随")
		}
	}
	listing.Entries = []ArchiveEntry{}
	for name, entry := range index {
		parent := path.Dir(name)
		if parent == "." {
			parent = ""
		}
		if parent == listing.Path {
			listing.Entries = append(listing.Entries, entry)
		}
	}
	sort.Slice(listing.Entries, func(i, j int) bool {
		a, b := listing.Entries[i], listing.Entries[j]
		if (a.Type == "directory") != (b.Type == "directory") {
			return a.Type == "directory"
		}
		return a.Name < b.Name
	})
	if len(listing.Entries) > archiveResponseLimit {
		listing.Entries = listing.Entries[:archiveResponseLimit]
		listing.Truncated = true
		if partial {
			listing.Message += "；此目录最多显示 1000 项"
		} else {
			listing.Message = "此目录最多显示 1000 项；文件总数和大小来自完整归档"
		}
	}
	return nil
}
func (s *Server) snapshotFiles(w http.ResponseWriter, r *http.Request, ctx context.Context) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/snapshots/"), "/")
	if len(parts) != 4 || parts[1] != "projects" || parts[3] != "files" {
		apiError(w, fmt.Errorf("快照浏览地址无效"), 400)
		return
	}
	selected, err := browserPath(r.URL.Query().Get("path"), true)
	if err != nil {
		apiError(w, err, 400)
		return
	}
	doc, err := config.Load(s.root)
	if err != nil {
		apiError(w, err, 503)
		return
	}
	file, err := archiveManifest(doc.Global["backup_dir"], parts[0], parts[2])
	if err != nil {
		snapshotBrowseError(w, err)
		return
	}
	defer file.Close()
	listing := ArchiveListing{RunID: parts[0], ProjectID: parts[2], Path: selected, Entries: []ArchiveEntry{}}
	scanContext, cancel := context.WithTimeout(ctx, archiveScanTimeout)
	defer cancel()
	err = scanArchive(scanContext, file, &listing, archiveIndexLimit, archiveExpandedLimit)
	if ctx.Err() != nil {
		apiError(w, ctx.Err(), 408)
		return
	}
	if err != nil {
		snapshotBrowseError(w, err)
		return
	}
	respond(w, 200, listing)
}
func snapshotBrowseError(w http.ResponseWriter, err error) {
	var typed *archiveBrowseError
	if errors.As(err, &typed) {
		apiError(w, err, typed.status)
		return
	}
	if errors.Is(err, context.Canceled) {
		apiError(w, err, 408)
		return
	}
	apiError(w, fmt.Errorf("归档损坏或无法读取: %w", err), 422)
}
